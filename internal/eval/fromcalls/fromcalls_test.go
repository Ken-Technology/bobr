// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fromcalls

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeStore answers ListCalls from rows in pages of the filter's limit (or of page, when set) and
// records each filter.
type fakeStore struct {
	core.Store
	rows    []core.CallRow
	page    int
	filters []core.CallFilter
}

func (s *fakeStore) ListCalls(_ context.Context, _ string, f core.CallFilter) ([]core.CallRow, string, error) {
	s.filters = append(s.filters, f)
	start := 0
	if f.Cursor != "" {
		start, _ = strconv.Atoi(f.Cursor)
	}
	n := f.Limit
	if s.page > 0 {
		n = s.page
	}
	end := min(start+n, len(s.rows))
	next := ""
	if end < len(s.rows) {
		next = strconv.Itoa(end)
	}
	return s.rows[start:end], next, nil
}

// capture is what fakeCaptures answers for one call.
type capture struct {
	req, resp []byte
	truncated bool
	err       error
}

// fakeCaptures answers a call's capture from set, else a request and response naming the call, else
// core.ErrNotFound for a call in missing. It records each call read.
type fakeCaptures struct {
	set  map[string]capture
	read []string
}

func (c *fakeCaptures) Read(_ context.Context, project, callID string) ([]byte, []byte, bool, error) {
	c.read = append(c.read, callID)
	if got, ok := c.set[callID]; ok {
		return got.req, got.resp, got.truncated, got.err
	}
	return capturedRequest(callID), capturedResponse(callID), false, nil
}

func capturedRequest(callID string) []byte {
	temp := 0.2
	b, _ := json.Marshal(core.Request{
		System:    []core.ContentPart{{Type: core.PartText, Text: "be brief"}},
		Messages:  []core.Message{{Role: "user", Content: []core.ContentPart{{Type: core.PartText, Text: "question of " + callID}}}},
		MaxTokens: 300, Temperature: &temp, Thinking: core.ThinkingLow, Stream: true, PromptCacheKey: "pk", SessionID: "s1",
		Format: "openai", Extra: map[string]json.RawMessage{"user": json.RawMessage(`"u1"`)},
	})
	return b
}

func capturedResponse(callID string) []byte {
	b, _ := json.Marshal(core.Response{ID: "r-" + callID, VendorModel: "small-1",
		Content: []core.ContentPart{{Type: core.PartText, Text: "answer of " + callID}}, FinishReason: "stop"})
	return b
}

// row is a production row of call id with a capture.
func row(id string) core.CallRow {
	return core.CallRow{CallID: id, Attempt: 1, Operation: "support.reply", Variant: "default", Status: "ok",
		Source: core.SourceGateway, HasCapture: true, Tenant: "acme", Entity: "ticket-" + id, UnitKey: "u-" + id}
}

func rows(n int) []core.CallRow {
	out := make([]core.CallRow, n)
	for i := range out {
		out[i] = row(fmt.Sprintf("call-%02d", i+1))
	}
	return out
}

func ids(cases []core.Case) []string {
	out := make([]string, len(cases))
	for i, c := range cases {
		out[i] = c.ID
	}
	slices.Sort(out)
	return out
}

// smallest is the n ids of rs with the smallest sha256("bobr:from-calls:v1" + id), sorted by id.
func smallest(rs []core.CallRow, n int) []string {
	all := make([]string, len(rs))
	for i, r := range rs {
		all[i] = r.CallID
	}
	slices.SortFunc(all, func(a, b string) int {
		ka, kb := sha256.Sum256([]byte("bobr:from-calls:v1"+a)), sha256.Sum256([]byte("bobr:from-calls:v1"+b))
		return bytes.Compare(ka[:], kb[:])
	})
	out := all[:n]
	slices.Sort(out)
	return out
}

func collect(t *testing.T, st *fakeStore, caps *fakeCaptures, in Input) ([]core.Case, Funnel) {
	t.Helper()
	if in.Project == "" {
		in.Project = "demo"
	}
	cases, f, err := Collect(context.Background(), st, caps, in)
	if err != nil {
		t.Fatal(err)
	}
	return cases, f
}

func TestCollectFilter(t *testing.T) {
	since := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(24 * time.Hour)
	st := &fakeStore{rows: rows(600)}
	collect(t, st, &fakeCaptures{}, Input{Operation: "support.reply", Status: "ok", Tenant: "acme", Experiment: "tone",
		Since: since, Until: until, Sample: 1})
	if len(st.filters) != 2 {
		t.Fatalf("%d pages read, want 2", len(st.filters))
	}
	f := st.filters[0]
	if f.Source != core.SourceGateway || f.Tagged == nil || *f.Tagged || f.Limit != 500 || f.Cursor != "" ||
		f.Operation != "support.reply" || f.Status != "ok" || f.Tenant != "acme" || f.Experiment != "tone" ||
		!f.Since.Equal(since) || !f.Until.Equal(until) {
		t.Fatalf("filter %+v", f)
	}
	if st.filters[1].Cursor != "500" {
		t.Fatalf("the second page's cursor is %q, want the first page's next", st.filters[1].Cursor)
	}
}

func TestCollectVariant(t *testing.T) {
	rs := rows(6)
	for i := range rs {
		if i%2 == 1 {
			rs[i].Variant = "concise"
		}
	}
	cases, f := collect(t, &fakeStore{rows: rs}, &fakeCaptures{}, Input{Variant: "concise"})
	if got := ids(cases); !slices.Equal(got, []string{"call-02", "call-04", "call-06"}) || f.Calls != 3 || f.Sampled != 3 {
		t.Fatalf("cases %v, funnel %+v", got, f)
	}
}

func TestCollectDedupe(t *testing.T) {
	failed := row("call-01")
	failed.Status, failed.HasCapture = "error", false
	answered := row("call-01")
	answered.Attempt = 2
	st := &fakeStore{rows: []core.CallRow{answered, failed}, page: 1}
	cases, f := collect(t, st, &fakeCaptures{}, Input{})
	if len(cases) != 1 || cases[0].ID != "call-01" || f != (Funnel{Calls: 1, Sampled: 1}) {
		t.Fatalf("cases %v, funnel %+v", ids(cases), f)
	}
}

func TestCollectSkips(t *testing.T) {
	rs := rows(6)
	rs[0].HasCapture = false
	rs[1].Sensitive = true
	rs[2].Privacy = "zdr"
	rs[3].Privacy = "zdr, region=eu" // the ledger keeps the whole requirement
	rs[4].Privacy = "no-training, region=eu"
	caps := &fakeCaptures{}
	cases, f := collect(t, &fakeStore{rows: rs}, caps, Input{})
	if got := ids(cases); !slices.Equal(got, []string{"call-05", "call-06"}) {
		t.Fatalf("cases %v", got)
	}
	if f != (Funnel{Calls: 6, SkippedNoCapture: 2, SkippedZeroRetention: 2, Sampled: 2}) {
		t.Fatalf("funnel %+v", f)
	}
	if got := slices.Sorted(slices.Values(caps.read)); !slices.Equal(got, []string{"call-05", "call-06"}) {
		t.Fatalf("captures read %v, want only call-05's and call-06's", caps.read)
	}
}

func TestCollectSampleDeterministic(t *testing.T) {
	rs := rows(30)
	want := smallest(rs, 10)
	for i := range 3 {
		shuffled := slices.Clone(rs)
		rand.New(rand.NewPCG(uint64(i), 7)).Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		cases, f := collect(t, &fakeStore{rows: shuffled}, &fakeCaptures{}, Input{Sample: 10})
		if got := ids(cases); !slices.Equal(got, want) || f.Sampled != 10 || f.Calls != 30 {
			t.Fatalf("order %d: cases %v, want %v; funnel %+v", i, got, want, f)
		}
	}
	cases, _ := collect(t, &fakeStore{rows: rs}, &fakeCaptures{}, Input{Sample: 12})
	got := ids(cases)
	if len(got) != 12 {
		t.Fatalf("sample 12 took %d", len(got))
	}
	for _, id := range want {
		if !slices.Contains(got, id) {
			t.Fatalf("sample 12 %v lost %s of sample 10", got, id)
		}
	}
	if cases, f := collect(t, &fakeStore{rows: rs}, &fakeCaptures{}, Input{}); len(cases) != 30 || f.Sampled != 30 {
		t.Fatalf("sample 0 took %d, funnel %+v", len(cases), f)
	}
	for _, r := range rs {
		if Key(r.CallID) != sha256.Sum256([]byte("bobr:from-calls:v1"+r.CallID)) {
			t.Fatalf("Key(%s) is not sha256 of the prefix and the id", r.CallID)
		}
	}
}

func TestCollectReplacesUnreadable(t *testing.T) {
	rs := rows(30)
	byKey := smallest(rs, 30)
	slices.SortFunc(byKey, func(a, b string) int { ka, kb := Key(a), Key(b); return bytes.Compare(ka[:], kb[:]) })
	caps := &fakeCaptures{set: map[string]capture{
		byKey[0]: {err: core.Errorf(core.ErrNotFound, "no capture for call %s", byKey[0])},
		byKey[4]: {req: capturedRequest(byKey[4]), resp: capturedResponse(byKey[4]), truncated: true},
	}}
	cases, f := collect(t, &fakeStore{rows: rs}, caps, Input{Sample: 10})
	want := slices.DeleteFunc(slices.Clone(byKey[:12]), func(id string) bool { return id == byKey[0] || id == byKey[4] })
	slices.Sort(want)
	if got := ids(cases); !slices.Equal(got, want) || f.Sampled != 10 || f.SkippedNoCapture != 2 {
		t.Fatalf("cases %v, want %v; funnel %+v", got, want, f)
	}
	if len(caps.read) != 12 {
		t.Fatalf("%d captures read, want 12", len(caps.read))
	}
}

func TestCollectUndecodable(t *testing.T) {
	rs := rows(4)
	caps := &fakeCaptures{set: map[string]capture{
		"call-01": {req: []byte("not json"), resp: capturedResponse("call-01")},
		"call-02": {req: capturedRequest("call-02"), resp: []byte(`["a list"]`)},
		"call-03": {req: []byte(`{"messages":[]}`), resp: capturedResponse("call-03")},
	}}
	cases, f := collect(t, &fakeStore{rows: rs}, caps, Input{})
	if got := ids(cases); !slices.Equal(got, []string{"call-04"}) || f.SkippedNoCapture != 3 || f.Sampled != 1 {
		t.Fatalf("cases %v, funnel %+v", got, f)
	}
}

func TestCollectReadError(t *testing.T) {
	caps := &fakeCaptures{set: map[string]capture{"call-01": {err: errors.New("connection reset")}}}
	_, _, err := Collect(context.Background(), &fakeStore{rows: rows(1)}, caps, Input{Project: "demo"})
	if err == nil || !strings.Contains(err.Error(), "call-01") || strings.Contains(err.Error(), "question") {
		t.Fatalf("error %v, want one naming call-01 and no text", err)
	}
}

func TestCollectCaseShape(t *testing.T) {
	r := row("call-07")
	for _, expected := range []bool{false, true} {
		cases, _ := collect(t, &fakeStore{rows: []core.CallRow{r}}, &fakeCaptures{}, Input{ExpectedRecorded: expected})
		if len(cases) != 1 {
			t.Fatalf("%d cases", len(cases))
		}
		c := cases[0]
		var want core.Request
		if err := json.Unmarshal(capturedRequest("call-07"), &want); err != nil {
			t.Fatal(err)
		}
		want.Stream, want.PromptCacheKey, want.SessionID, want.Format, want.Extra = false, "", "", "", nil
		gotIn, _ := json.Marshal(c.Input)
		wantIn, _ := json.Marshal(want)
		if c.ID != "call-07" || !bytes.Equal(gotIn, wantIn) {
			t.Fatalf("case %s input %s, want %s", c.ID, gotIn, wantIn)
		}
		if c.Input.Messages[0].Content[0].Text != "question of call-07" || c.Input.MaxTokens != 300 || c.Input.Thinking != core.ThinkingLow {
			t.Fatalf("input %s lost what was sent", gotIn)
		}
		rec, _ := json.Marshal(c.Recorded)
		if c.Recorded == nil || !bytes.Equal(rec, capturedResponse("call-07")) {
			t.Fatalf("recorded %s", rec)
		}
		switch {
		case !expected && c.Expected != nil:
			t.Fatalf("expected %s without ExpectedRecorded", c.Expected)
		case expected && !bytes.Equal(c.Expected, rec):
			t.Fatalf("expected %s, want the recorded output %s", c.Expected, rec)
		}
		if c.Meta != (core.CaseMeta{Tenant: "acme", Entity: "ticket-call-07", Unit: "u-call-07", CallID: "call-07"}) {
			t.Fatalf("meta %+v", c.Meta)
		}
	}
}

func TestCollectScanLimit(t *testing.T) {
	defer func(n int) { scanLimit = n }(scanLimit)
	scanLimit = 7
	st := &fakeStore{rows: rows(20), page: 3}
	cases, f := collect(t, st, &fakeCaptures{}, Input{})
	if len(cases) != 7 || f.Calls != 7 || !f.Capped || len(st.filters) != 3 {
		t.Fatalf("%d cases, %d pages, funnel %+v; want 7 cases from 3 pages, capped", len(cases), len(st.filters), f)
	}
	st = &fakeStore{rows: rows(7), page: 3}
	if _, f = collect(t, st, &fakeCaptures{}, Input{}); f.Capped || f.Calls != 7 {
		t.Fatalf("exactly the limit: funnel %+v, want not capped", f)
	}
}
