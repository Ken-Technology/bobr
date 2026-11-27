// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fromtraces_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/fromtraces"
)

// fakeStore answers traces of one root span each, with text kept under "cap-<trace id>", and no ledger row.
type fakeStore struct {
	core.Store
	ids []string
}

func (s fakeStore) ListTraces(_ context.Context, _ string, _ core.TraceFilter) ([]core.TraceSummary, string, error) {
	out := make([]core.TraceSummary, len(s.ids))
	for i, id := range s.ids {
		out[i] = core.TraceSummary{TraceID: id, Tenant: "acme"}
	}
	return out, "", nil
}

func (s fakeStore) GetTrace(_ context.Context, _, id string) (*core.TraceSummary, error) {
	if !slices.Contains(s.ids, id) {
		return nil, core.Errorf(core.ErrNotFound, "trace %s", id)
	}
	return &core.TraceSummary{TraceID: id, Name: "invoke_agent shop-bot", Tenant: "acme", DurationMS: 100}, nil
}

func (s fakeStore) TraceSpans(_ context.Context, _, id string) ([]core.SpanRecord, error) {
	if !slices.Contains(s.ids, id) {
		return nil, nil
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return []core.SpanRecord{{ID: "cap-" + id, TraceID: id, SpanID: "a000000000000001", Name: "invoke_agent shop-bot", Type: "agent",
		StartedAt: at, EndedAt: at.Add(time.Second), Status: "ok", HasText: true}}, nil
}

func (s fakeStore) ListCalls(context.Context, string, core.CallFilter) ([]core.CallRow, string, error) {
	return nil, "", nil
}

func (s fakeStore) GetObject(context.Context, string, core.Kind, string) (*core.Object, error) {
	return nil, core.Errorf(core.ErrNotFound, "no settings")
}

// fakeReader answers each trace's root text; the traces in silent keep no output.
type fakeReader struct{ silent map[string]bool }

func (r fakeReader) Read(_ context.Context, _, id string) ([]byte, []byte, bool, error) {
	trace := strings.TrimPrefix(id, "cap-")
	out := []byte(`{"bobr.output":"answer ` + trace + `"}`)
	if r.silent[trace] {
		out = []byte(`{}`)
	}
	return []byte(`{"bobr.input":"question ` + trace + `"}`), out, false, nil
}

// byKey answers ids sorted by fromtraces.Key.
func byKey(ids []string) []string {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b string) int {
		ka, kb := fromtraces.Key(a), fromtraces.Key(b)
		return bytes.Compare(ka[:], kb[:])
	})
	return out
}

func caseIDs(cases []core.Case) []string {
	var ids []string
	for _, c := range cases {
		ids = append(ids, c.ID)
	}
	return ids
}

// Sample 3 of 10 takes the 3 smallest keys; one refused as no_text gives its place to the fourth.
func TestFromTracesSample(t *testing.T) {
	var ids []string
	for i := range 10 {
		ids = append(ids, fmt.Sprintf("%032x", i+1))
	}
	st, ctx := fakeStore{ids: ids}, context.Background()
	in := fromtraces.Input{Subject: core.SubjectTrace, Where: []core.Filter{{Key: "tag", Op: core.FilterEq, Values: []string{"vip"}}},
		Since: time.Now().Add(-time.Hour), Sample: 3, Expected: true}
	sorted := byKey(ids)

	cases, skipped, err := fromtraces.Collect(ctx, st, fakeReader{}, "demo", in)
	if want := []string{"t-" + sorted[0], "t-" + sorted[1], "t-" + sorted[2]}; err != nil || !reflect.DeepEqual(caseIDs(cases), want) || len(skipped) != 0 {
		t.Fatalf("cases %v, skipped %v, %v; want %v", caseIDs(cases), skipped, err, want)
	}
	c := cases[0]
	if c.Meta.TraceID != sorted[0] || c.Meta.Tenant != "acme" || c.Trace == nil || c.Trace.TraceID != sorted[0] ||
		len(c.Input.Messages) != 1 || c.Input.Messages[0].Role != core.RoleUser || c.Input.Messages[0].Content[0].Text != "question "+sorted[0] ||
		c.Recorded == nil || len(c.Recorded.Content) != 1 || c.Recorded.Content[0].Text != "answer "+sorted[0] {
		t.Fatalf("case %+v", c)
	}
	if want, _ := json.Marshal(c.Recorded); !bytes.Equal(c.Expected, want) {
		t.Fatalf("expected %s, want the recorded answer %s", c.Expected, want)
	}

	cases, skipped, err = fromtraces.Collect(ctx, st, fakeReader{silent: map[string]bool{sorted[1]: true}}, "demo", in)
	if want := []string{"t-" + sorted[0], "t-" + sorted[2], "t-" + sorted[3]}; err != nil || !reflect.DeepEqual(caseIDs(cases), want) ||
		!reflect.DeepEqual(skipped, map[string]int{core.SkipNoText: 1}) {
		t.Fatalf("with one refused: cases %v, skipped %v, %v; want %v", caseIDs(cases), skipped, err, want)
	}

	// Trace ids: an unknown one is not_found; a repeated one is one case.
	in = fromtraces.Input{Subject: core.SubjectTrace, TraceIDs: []string{ids[0], ids[0], strings.Repeat("e", 32)}, Sample: 500}
	cases, skipped, err = fromtraces.Collect(ctx, st, fakeReader{}, "demo", in)
	if err != nil || !reflect.DeepEqual(caseIDs(cases), []string{"t-" + ids[0]}) || cases[0].Expected != nil ||
		!reflect.DeepEqual(skipped, map[string]int{core.SkipNotFound: 1}) {
		t.Fatalf("trace ids: cases %v, skipped %v, %v", caseIDs(cases), skipped, err)
	}

	// The key is sha256 of the salt and the id, the same on every run.
	if k := fromtraces.Key(ids[0]); k != sha256.Sum256([]byte("bobr:from-traces:v1"+ids[0])) || k != fromtraces.Key(ids[0]) {
		t.Fatalf("Key(%s) = %x", ids[0], k)
	}
}

func TestFromTracesSessionIDs(t *testing.T) {
	if got := fromtraces.SessionCaseID("sess-42"); got != "s-sess-42" {
		t.Fatalf("sess-42: %s", got)
	}
	got := fromtraces.SessionCaseID("sess 42")
	sum := sha256.Sum256([]byte("sess 42"))
	if want := fmt.Sprintf("s-%x", sum[:16]); got != want || len(got) != 34 || !core.ValidName(got) {
		t.Fatalf("sess 42: %s, want %s", got, want)
	}
}

// pagedStore answers ListTraces in pages of 200 and counts the pages read.
type pagedStore struct {
	fakeStore
	pages *int
}

func (s pagedStore) ListTraces(_ context.Context, _ string, f core.TraceFilter) ([]core.TraceSummary, string, error) {
	*s.pages++
	from, _ := strconv.Atoi(f.Cursor)
	var out []core.TraceSummary
	for _, id := range s.ids[from:min(from+200, len(s.ids))] {
		out = append(out, core.TraceSummary{TraceID: id})
	}
	if from+200 >= len(s.ids) {
		return out, "", nil
	}
	return out, strconv.Itoa(from + 200), nil
}

// Where reads at most 1,000 traces, and makes at most Sample cases (500).
func TestFromTracesReadCap(t *testing.T) {
	var ids []string
	for i := range 1200 {
		ids = append(ids, fmt.Sprintf("%032x", i+1))
	}
	pages := 0
	st := pagedStore{fakeStore{ids: ids}, &pages}
	cases, skipped, err := fromtraces.Collect(context.Background(), st, fakeReader{}, "demo", fromtraces.Input{Subject: core.SubjectTrace,
		Where: []core.Filter{{Key: "tag", Op: core.FilterEq, Values: []string{"vip"}}}, Since: time.Now().Add(-time.Hour), Sample: core.FromTracesMaxSample})
	if err != nil || len(cases) != 500 || len(skipped) != 0 || pages != 5 {
		t.Fatalf("%d cases, skipped %v, %d pages, %v", len(cases), skipped, pages, err)
	}
	read := map[string]bool{}
	for _, id := range ids[:1000] {
		read["t-"+id] = true
	}
	want := byKey(ids[:1000])[:500]
	for i, c := range cases {
		if !read[c.ID] || c.ID != "t-"+want[i] {
			t.Fatalf("case %d is %s, want t-%s: a trace past the first 1000 was read", i, c.ID, want[i])
		}
	}
}

// tenantStore holds one session of 60 traces, a minute apart, whose first trace's tenant is "first" and the rest's
// "later"; the summaries of the traces in unsummarized are not stored yet, so GetTrace answers not found.
type tenantStore struct {
	fakeStore
	unsummarized map[string]bool
}

func (s tenantStore) tenant(id string) string {
	if id == s.ids[0] {
		return "first"
	}
	return "later"
}

func (s tenantStore) ListTraces(_ context.Context, _ string, _ core.TraceFilter) ([]core.TraceSummary, string, error) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]core.TraceSummary, len(s.ids))
	for i, id := range s.ids {
		out[i] = core.TraceSummary{TraceID: id, SessionID: "sess-1", Tenant: s.tenant(id), StartedAt: at.Add(time.Duration(i) * time.Minute)}
	}
	slices.Reverse(out) // newest first, as the store lists
	return out, "", nil
}

func (s tenantStore) GetTrace(ctx context.Context, project, id string) (*core.TraceSummary, error) {
	if s.unsummarized[id] {
		return nil, core.Errorf(core.ErrNotFound, "trace %s has no summary", id)
	}
	sum, err := s.fakeStore.GetTrace(ctx, project, id)
	if err == nil {
		sum.Tenant, sum.SessionID = s.tenant(id), "sess-1"
	}
	return sum, err
}

func (s tenantStore) TraceSpans(ctx context.Context, project, id string) ([]core.SpanRecord, error) {
	spans, err := s.fakeStore.TraceSpans(ctx, project, id)
	for i := range spans {
		spans[i].Tenant = s.tenant(id)
	}
	return spans, err
}

// A case's tenant is its trace's, even before the trace's summary is stored, and a session case's is its first
// trace's, not the first of its last 50.
func TestFromTracesTenant(t *testing.T) {
	var ids []string
	for i := range 60 {
		ids = append(ids, fmt.Sprintf("%032x", i+1))
	}
	st, ctx := tenantStore{fakeStore{ids: ids}, map[string]bool{ids[0]: true}}, context.Background()
	cases, _, err := fromtraces.Collect(ctx, st, fakeReader{}, "demo", fromtraces.Input{Subject: core.SubjectTrace, TraceIDs: ids[:2], Sample: 2})
	tenants := map[string]string{}
	for _, c := range cases {
		tenants[c.Meta.TraceID] = c.Meta.Tenant
	}
	if err != nil || !reflect.DeepEqual(tenants, map[string]string{ids[0]: "first", ids[1]: "later"}) {
		t.Fatalf("trace cases' tenants %v (%v), want first for the unsummarized trace", tenants, err)
	}
	cases, _, err = fromtraces.Collect(ctx, st, fakeReader{}, "demo", fromtraces.Input{Subject: core.SubjectSession, TraceIDs: ids[59:], Sample: 1})
	if err != nil || len(cases) != 1 || cases[0].Meta.SessionID != "sess-1" || cases[0].Meta.Tenant != "first" {
		t.Fatalf("session cases %+v (%v), want one of sess-1 with tenant first", cases, err)
	}
}
