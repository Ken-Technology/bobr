// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const fcPath = "/admin/v1/eval/datasets/from-prod"

// fcResult is addCasesFromCalls' answer.
type fcResult struct {
	Added                int  `json:"added"`
	Changed              int  `json:"changed"`
	Unchanged            int  `json:"unchanged"`
	Calls                int  `json:"calls"`
	SkippedNoCapture     int  `json:"skipped_no_capture"`
	SkippedZeroRetention int  `json:"skipped_zero_retention"`
	Sampled              int  `json:"sampled"`
	Capped               bool `json:"capped"`
}

// fcCall is a native call to support.reply asking question n.
func fcCall(n int) string {
	return fmt.Sprintf(`{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"invented question %03d"}]}]}}`, n)
}

// fcStart is bobr on the evals fake vendor with 30 production calls on support.reply (capture is on
// by default), 5 more tagged with run try-1, and the empty dataset from-prod for support.reply. It
// answers the tagged calls' ids.
func fcStart(t *testing.T) (*evaltest.Env, map[string]bool) {
	t.Helper()
	env := evaltest.Start(t)
	for i := range 30 {
		nativeCallOK(t, env.Srv, fcCall(i))
	}
	tagged := map[string]bool{}
	for i := range 5 {
		tagged[nativeCallOK(t, env.Srv, fcCall(100+i), core.HeaderRun, "try-1").CallID] = true
	}
	env.Dataset(t, "from-prod", "support.reply")
	return env, tagged
}

// fcBody is a from-calls body: since an hour ago, then more (each starting with a comma).
func fcBody(more string) string {
	return `{"since":"` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `"` + more + `}`
}

// fcCases lists the dataset's cases, both sides, with the admin key, as of asOf when it is set.
func fcCases(t *testing.T, srv *servertest.Server, asOf time.Time) []core.Case {
	t.Helper()
	q := "?include_holdout=true"
	if !asOf.IsZero() {
		q += "&as_of=" + url.QueryEscape(asOf.UTC().Format(time.RFC3339Nano))
	}
	resp, body := srv.Do(t, "GET", fcPath+"/cases"+q, "")
	dsWant(t, "list cases", resp, body, http.StatusOK)
	return dsDecode[struct {
		Cases []core.Case `json:"cases"`
	}](t, body).Cases
}

func fcChanges(t *testing.T, srv *servertest.Server) int {
	t.Helper()
	ch, err := srv.Store.ListChanges(context.Background(), "demo", core.KindDataset, "from-prod", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return len(ch)
}

// fcKey creates a key of role and answers it.
func fcKey(t *testing.T, srv *servertest.Server, name, role string) string {
	t.Helper()
	var created struct {
		Key string `json:"key"`
	}
	out := srv.MustCLI(t, "key", "create", name, "--role", role, "--json")
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v: %s", err, out)
	}
	return created.Key
}

func TestFromCallsAddsCases(t *testing.T) {
	env, tagged := fcStart(t)
	srv := env.Srv
	changes := fcChanges(t, srv)

	resp, body := srv.Do(t, "POST", fcPath+"/from-calls", fcBody(`,"sample":10`), dsReason, "from prod")
	dsWant(t, "from calls", resp, body, http.StatusOK)
	if got := dsDecode[fcResult](t, body); got != (fcResult{Added: 10, Calls: 30, Sampled: 10}) {
		t.Fatalf("from calls: %s", body)
	}
	cases := fcCases(t, srv, time.Time{})
	if len(cases) != 10 {
		t.Fatalf("%d cases, want 10", len(cases))
	}
	for _, c := range cases {
		if c.Recorded == nil || len(c.Recorded.Content) == 0 || c.Meta.CallID != c.ID || c.Expected != nil || tagged[c.ID] {
			t.Fatalf("case %s: recorded %v, meta %+v, expected %s, tagged %v", c.ID, c.Recorded, c.Meta, c.Expected, tagged[c.ID])
		}
		if txt := c.Input.Messages[0].Content[0].Text; !strings.HasPrefix(txt, "invented question 0") || c.Input.Stream || c.Input.Format != "" {
			t.Fatalf("case %s input %+v", c.ID, c.Input)
		}
	}

	resp, body = srv.Do(t, "POST", fcPath+"/from-calls", fcBody(`,"sample":10`), dsReason, "from prod again")
	dsWant(t, "from calls again", resp, body, http.StatusOK)
	if got := dsDecode[fcResult](t, body); got != (fcResult{Unchanged: 10, Calls: 30, Sampled: 10}) {
		t.Fatalf("from calls again: %s", body)
	}
	if n := fcChanges(t, srv); n != changes+1 {
		t.Fatalf("%d dataset change rows, want %d: one for the two writes", n, changes+1)
	}
}

func TestFromCallsExpectedRecorded(t *testing.T) {
	env, _ := fcStart(t)
	resp, body := env.Srv.Do(t, "POST", fcPath+"/from-calls", fcBody(`,"sample":5,"expected":"recorded"`), dsReason, "test")
	dsWant(t, "from calls", resp, body, http.StatusOK, `"added":5`)
	cases := fcCases(t, env.Srv, time.Time{})
	if len(cases) != 5 {
		t.Fatalf("%d cases, want 5", len(cases))
	}
	for _, c := range cases {
		var exp core.Response
		if err := json.Unmarshal(c.Expected, &exp); err != nil || c.Recorded == nil || !reflect.DeepEqual(exp, *c.Recorded) {
			t.Fatalf("case %s: expected %s, recorded %+v", c.ID, c.Expected, c.Recorded)
		}
	}
}

func TestFromCallsDryRun(t *testing.T) {
	env, _ := fcStart(t)
	changes := fcChanges(t, env.Srv)
	resp, body := env.Srv.Do(t, "POST", fcPath+"/from-calls?dry_run=true", fcBody(`,"sample":10`), dsReason, "test")
	dsWant(t, "dry run", resp, body, http.StatusOK)
	if got := dsDecode[fcResult](t, body); got.Added != 10 || got.Sampled != 10 {
		t.Fatalf("dry run: %s", body)
	}
	if cases := fcCases(t, env.Srv, time.Time{}); len(cases) != 0 || fcChanges(t, env.Srv) != changes {
		t.Fatalf("the dry run wrote %d cases", len(cases))
	}
}

// With no sample, a request takes every call found up to the most a sample may be, so it never holds more
// captures than that, and writes them in chunks.
func TestFromCallsNoSampleIsCapped(t *testing.T) {
	env, _ := fcStart(t)
	defer api.SetFromCallsLimits(7, 3)()
	changes := fcChanges(t, env.Srv)
	resp, body := env.Srv.Do(t, "POST", fcPath+"/from-calls", fcBody(""), dsReason, "test")
	dsWant(t, "no sample", resp, body, http.StatusOK)
	if got := dsDecode[fcResult](t, body); got != (fcResult{Added: 7, Calls: 30, Sampled: 7}) {
		t.Fatalf("no sample: %s", body)
	}
	if cases := fcCases(t, env.Srv, time.Time{}); len(cases) != 7 {
		t.Fatalf("%d cases, want 7", len(cases))
	}
	if n := fcChanges(t, env.Srv); n != changes+3 {
		t.Fatalf("%d dataset change rows, want %d: one per write of at most 3 cases", n, changes+3)
	}
	resp, body = env.Srv.Do(t, "POST", fcPath+"/from-calls", fcBody(`,"sample":8`), dsReason, "test")
	dsWant(t, "a sample above the cap", resp, body, http.StatusBadRequest, "sample is at most 7")
}

// writeOnlyCapturer keeps captures but cannot read them back.
type writeOnlyCapturer struct{ core.Capturer }

func TestFromCallsCapturesOff(t *testing.T) {
	env := evaltest.Start(t, func(p *api.Parts) { p.Capturer = writeOnlyCapturer{p.Capturer} })
	env.Dataset(t, "from-prod", "support.reply")
	resp, body := env.Srv.Do(t, "POST", fcPath+"/from-calls", fcBody(""), dsReason, "test")
	dsWant(t, "captures off", resp, body, http.StatusBadRequest, `"invalid"`, "captures are off on this server")
}

func TestFromCallsSensitive(t *testing.T) {
	env, _ := fcStart(t)
	resp, body := env.Srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"sensitive":true}}`, dsReason, "test")
	dsWant(t, "mark sensitive", resp, body, http.StatusOK)
	resp, body = env.Srv.Do(t, "POST", fcPath+"/from-calls", fcBody(`,"sample":10`), dsReason, "test")
	dsWant(t, "a sensitive operation", resp, body, http.StatusBadRequest, `"invalid"`,
		"operation support.reply is sensitive: its calls are never stored, so no case can be made from them")
}

func TestFromCallsValidation(t *testing.T) {
	env := evaltest.Start(t)
	srv := env.Srv
	env.Dataset(t, "from-prod", "support.reply")
	if _, _, err := srv.Store.CreateDataset(context.Background(), "demo",
		core.Dataset{Name: "labels.helpful", Kind: core.DatasetLabels, Rubric: "helpful"}, core.Audit{Reason: "test", Actor: "q", ActorKind: "system"}, false); err != nil {
		t.Fatal(err)
	}
	hourAgo := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for _, c := range []struct{ path, body, want string }{
		{fcPath, fcBody(`,"sample":10001`), "sample is at most 10000"},
		{fcPath, fcBody(`,"sample":-1`), "sample is at least 0"},
		{fcPath, `{"since":"` + hourAgo + `","until":"2020-01-01T00:00:00Z"}`, "since must be before until"},
		{fcPath, `{"until":"` + hourAgo + `"}`, "since is required"},
		{fcPath, `{"since":"yesterday"}`, "since must be an RFC 3339 time"},
		{fcPath, fcBody(`,"expected":"other"`), `expected must be \"\" or recorded`},
		{fcPath, fcBody(`,"operation":"support.other"`), "dataset from-prod is for operation support.reply"},
		{fcPath, fcBody(`,"limit":3`), "the body is not the JSON this route takes"},
		{"/admin/v1/eval/datasets/labels.helpful", fcBody(""), "dataset labels.helpful holds labels; only the label queue writes it"},
	} {
		resp, body := srv.Do(t, "POST", c.path+"/from-calls", c.body, dsReason, "test")
		dsWant(t, c.body, resp, body, http.StatusBadRequest, `"invalid"`, c.want)
	}
	resp, body := srv.Do(t, "POST", fcPath+"/from-calls", fcBody(""), dsReason, longNote)
	dsWant(t, "a long note", resp, body, http.StatusBadRequest, tooLongNote)
	resp, body = srv.Do(t, "POST", "/admin/v1/eval/datasets/nope/from-calls", fcBody(""), dsReason, "test")
	dsWant(t, "a missing dataset", resp, body, http.StatusNotFound, "dataset nope not found")
	readKey := fcKey(t, srv, "fc-read", "read")
	resp, body = srv.Do(t, "POST", fcPath+"/from-calls", fcBody(""), dsReason, "test", "Authorization", "Bearer "+readKey)
	dsWant(t, "a read key", resp, body, http.StatusForbidden, `"forbidden"`)
	resp, body = srv.Do(t, "POST", fcPath+"/revert", `{}`, dsReason, "test", "Authorization", "Bearer "+readKey)
	dsWant(t, "revert with a read key", resp, body, http.StatusForbidden, `"forbidden"`)
}

func TestRevertRoute(t *testing.T) {
	env, _ := fcStart(t)
	srv := env.Srv
	asChange := []string{dsReason, "revert the bad add", core.HeaderOnBehalf, "OPS-1", "Authorization", "Bearer " + fcKey(t, srv, "fc-change", "change")}
	resp, body := srv.Do(t, "POST", fcPath+"/from-calls", fcBody(`,"sample":10`), asChange...)
	dsWant(t, "the good add", resp, body, http.StatusOK, `"added":10`)
	var between time.Time
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT clock_timestamp()`).Scan(&between); err != nil {
		t.Fatal(err)
	}
	good := fcCases(t, srv, between)
	resp, body = srv.Do(t, "POST", fcPath+"/from-calls", fcBody(`,"sample":20`), asChange...)
	dsWant(t, "the bad add", resp, body, http.StatusOK, `"added":10`, `"unchanged":10`)

	for body, want := range map[string]string{
		`{"to":"yesterday"}`: "to must be an RFC 3339 time",
		`{"to":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`: "is in the future",
		`{"since":"2026-01-01T00:00:00Z"}`:                                      "the body is not the JSON this route takes",
	} {
		resp, got := srv.Do(t, "POST", fcPath+"/revert", body, asChange...)
		dsWant(t, "revert "+body, resp, got, http.StatusBadRequest, `"invalid"`, want)
	}
	resp, body = srv.Do(t, "POST", fcPath+"/revert", `{}`, asChange...)
	dsWant(t, "revert", resp, body, http.StatusOK)
	if strings.TrimSpace(string(body)) != `{"added":0,"changed":0,"removed":10,"unchanged":10}` {
		t.Fatalf("revert: %s", body)
	}
	now := fcCases(t, srv, time.Time{})
	if len(now) != 10 || !reflect.DeepEqual(caseIDs(now), caseIDs(good)) {
		t.Fatalf("after the revert: %v, want %v", caseIDs(now), caseIDs(good))
	}
}

func caseIDs(cases []core.Case) []string {
	out := make([]string, len(cases))
	for i, c := range cases {
		out[i] = c.ID
	}
	return out
}
