// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestJudgeVerdicts: judge helpful's scores across a dev run and a held-out run, newest first, a page at a time,
// with held-out detail hidden from a change key; then a new judge version, read on its own and beside the old.
func TestJudgeVerdicts(t *testing.T) {
	ctx := context.Background()
	ce := newCalEnv(t, 10)
	path := "/admin/v1/eval/judges/helpful/verdicts"
	get := func(query string, auth ...string) (int, core.JudgeVerdicts, []byte) {
		t.Helper()
		resp, out := ce.Srv.Do(t, "GET", path+query, "", auth...)
		var v core.JudgeVerdicts
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(out, &v); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode, v, out
	}

	status, v, out := get("")
	if status != http.StatusOK || v.Judge != "helpful" || v.Version == 0 || len(v.Verdicts) != 0 || v.NextCursor != "" ||
		!strings.Contains(string(out), `"verdicts":[]`) {
		t.Fatalf("before any run: %d %s", status, out)
	}
	version := v.Version

	dev := ce.judgeRun(t)
	held := ce.Run(t, core.StartRun{Suite: "judged", Candidates: []string{"variant:default"}, Split: core.SplitHoldout})
	if held.Status != core.RunDone {
		t.Fatalf("held-out run %s: %s (%s), want done", held.ID, held.Status, held.StopReason)
	}

	// What the store holds: one judge score per result, keyed by run and case.
	want := map[string]core.EvalResult{}
	for _, run := range []*core.EvalRun{dev, held} {
		byID := map[string]core.EvalResult{}
		for _, r := range ce.Results(t, run.ID) {
			byID[r.ID] = r
		}
		scores, err := ce.Srv.Store.ListScores(ctx, ce.Keys(), ce.Srv.Project, core.ScoreFilter{RunID: run.ID, Source: core.ScoreSourceJudge})
		if err != nil {
			t.Fatal(err)
		}
		for _, sc := range scores {
			r := byID[sc.ResultID]
			want[run.ID+"/"+r.CaseID] = r
		}
	}
	if len(want) != 40 {
		t.Fatalf("%d judge scores stored, want 40 (34 dev, 6 held out)", len(want))
	}

	got := map[string]core.JudgeVerdict{}
	var last time.Time
	cursor := ""
	for page := 0; ; page++ {
		q := "?limit=7"
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		status, v, out = get(q)
		if status != http.StatusOK || v.Version != version || len(v.Verdicts) > 7 || page > 10 {
			t.Fatalf("page %d: %d %s, want version %d", page, status, out, version)
		}
		for _, jv := range v.Verdicts {
			if !last.IsZero() && jv.At.After(last) {
				t.Errorf("%s/%s at %s comes after one at %s: want newest first", jv.Run, jv.Case, jv.At, last)
			}
			last = jv.At
			key := jv.Run + "/" + jv.Case
			if _, twice := got[key]; twice {
				t.Errorf("%s listed twice", key)
			}
			got[key] = jv
		}
		if v.NextCursor == "" {
			break
		}
		cursor = v.NextCursor
	}
	if len(got) != len(want) {
		t.Fatalf("%d verdicts listed, want %d", len(got), len(want))
	}
	for key, r := range want {
		jv, ok := got[key]
		heldOut := r.Split == core.SplitHoldout
		switch {
		case !ok:
			t.Errorf("%s not listed", key)
		case jv.Candidate != r.Candidate || jv.Criterion != "helpful" || jv.Version != version || jv.HeldOut != heldOut || jv.State == "":
			t.Errorf("%s: %+v, want candidate %s, criterion helpful, version %d, a state and held_out %v", key, jv, r.Candidate,
				version, heldOut)
		}
	}
	if jv := got[dev.ID+"/c14"]; jv.Choice != "yes" || jv.State != core.StateScored || jv.Reason != "answers it" || jv.Answer != "GOOD reply" {
		t.Errorf("c14 on the dev run: %+v, want yes, answers it, GOOD reply", jv)
	}
	if jv := got[dev.ID+"/c12"]; jv.Choice != "no" || jv.Reason != "does not answer" || jv.Answer != "BAD reply" {
		t.Errorf("c12 on the dev run: %+v, want no, does not answer, BAD reply", jv)
	}
	if jv := got[dev.ID+"/c05"]; jv.State != core.StateGraderError || jv.Choice != "" {
		t.Errorf("c05 on the dev run: %+v, want a grader error", jv)
	}

	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(ce.Srv.MustCLI(t, "key", "create", "verdicts-change", "--role", "change", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	status, v, out = get("?limit=100", "Authorization", "Bearer "+created.Key)
	if status != http.StatusOK || len(v.Verdicts) != len(want) {
		t.Fatalf("a change key: %d %s, want all %d verdicts", status, out, len(want))
	}
	hidden := 0
	for _, jv := range v.Verdicts {
		switch {
		case jv.Run == held.ID:
			hidden++
			if !jv.HeldOut || jv.Case != "" || jv.Call != "" || jv.Reason != "" || jv.Answer != "" || jv.State == "" {
				t.Errorf("a held-out verdict for a change key: %+v, want held_out, a state, and no case, call, reason or answer", jv)
			}
		case jv.HeldOut || jv.Case == "" || jv.Answer == "":
			t.Errorf("a dev verdict for a change key: %+v, want its case and answer", jv)
		}
	}
	if hidden != 6 {
		t.Errorf("%d held-out verdicts for a change key, want 6", hidden)
	}

	for _, c := range []struct{ query, says string }{
		{"?cursor=nope", `cursor "nope" is not a score id`},
		{"?limit=101", "limit must be 1 to 100"},
		{"?version=0", "version must be a whole number of 1 or more"},
		{"?version=x", "version must be a whole number of 1 or more"},
	} {
		status, _, out = get(c.query)
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out, &e); err != nil || status != http.StatusBadRequest || e.Error.Message != c.says {
			t.Errorf("%s: %d %s, want 400 saying %q", c.query, status, out, c.says)
		}
	}
	if resp, body := ce.Srv.Do(t, "GET", "/admin/v1/eval/judges/nobody/verdicts", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a missing judge: %d %s, want 404", resp.StatusCode, body)
	}

	printedOut := ce.Srv.MustCLI(t, "judge", "verdicts", "helpful", "--limit", "3")
	if !strings.HasPrefix(printedOut, fmt.Sprintf("judge helpful v%d\nWHEN", version)) || strings.Count(printedOut, "\n") != 6 ||
		!strings.Contains(printedOut, "more: --cursor ") {
		t.Errorf("bobr judge verdicts --limit 3 printed\n%s\nwant the judge line, a header, three rows and a more line", printedOut)
	}

	// A new judge version: the route reads it by default, and the old one on request.
	spec := helpfulJudge()
	spec.MaxTokens = 500
	ce.Put(t, core.KindJudge, "helpful", spec)
	if status, v, out = get(""); status != http.StatusOK || v.Version <= version || len(v.Verdicts) != 0 {
		t.Errorf("after the judge changed: %d %s, want a version after %d with no verdicts", status, out, version)
	}
	if status, v, out = get(fmt.Sprintf("?version=%d&limit=100", version)); status != http.StatusOK || v.Version != version ||
		len(v.Verdicts) != len(want) {
		t.Errorf("version %d after the judge changed: %d %s, want its %d verdicts", version, status, out, len(want))
	}
}

// TestJudgeVerdictsReadKey: a read key gets held-out verdicts without their case, call, reason or answer, an admin key
// gets them whole, and a version the judge never had is an empty page that names it. Beside it, the run's results
// route keeps hiding held-out results from the read key as before.
func TestJudgeVerdictsReadKey(t *testing.T) {
	ce := newCalEnv(t, 10)
	held := ce.Run(t, core.StartRun{Suite: "judged", Candidates: []string{"variant:default"}, Split: core.SplitHoldout})
	if held.Status != core.RunDone {
		t.Fatalf("held-out run %s: %s (%s), want done", held.ID, held.Status, held.StopReason)
	}
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(ce.Srv.MustCLI(t, "key", "create", "verdicts-read", "--role", "read", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	reader := []string{"Authorization", "Bearer " + created.Key}
	read := func(path string, auth ...string) (int, []byte) {
		t.Helper()
		resp, out := ce.Srv.Do(t, "GET", path, "", auth...)
		return resp.StatusCode, out
	}

	for _, who := range []struct {
		name string
		auth []string
		sees bool
	}{{"an admin key", nil, true}, {"a read key", reader, false}} {
		status, out := read("/admin/v1/eval/judges/helpful/verdicts?limit=100", who.auth...)
		var v core.JudgeVerdicts
		if err := json.Unmarshal(out, &v); err != nil || status != http.StatusOK || len(v.Verdicts) != 6 {
			t.Fatalf("%s: %d %s, want the 6 held-out verdicts", who.name, status, out)
		}
		for _, jv := range v.Verdicts {
			detail := jv.Case != "" && jv.Reason != "" && jv.Answer != ""
			if !jv.HeldOut || jv.Run != held.ID || jv.Candidate != "variant:default" || jv.State == "" || detail != who.sees ||
				(!who.sees && (jv.Case != "" || jv.Call != "" || jv.Reason != "" || jv.Answer != "")) {
				t.Errorf("%s: %+v, want held_out, run, candidate and state, with detail %v", who.name, jv, who.sees)
			}
		}
	}

	status, out := read("/admin/v1/eval/judges/helpful/verdicts?version=99", reader...)
	if status != http.StatusOK || string(out) != `{"judge":"helpful","version":99,"verdicts":[]}`+"\n" {
		t.Errorf("a version the judge never had: %d %q, want an empty page naming version 99", status, out)
	}

	status, out = read("/admin/v1/eval/runs/"+held.ID+"/results", reader...)
	var results struct {
		Results []core.EvalResult `json:"results"`
	}
	if err := json.Unmarshal(out, &results); err != nil || status != http.StatusOK || len(results.Results) != 0 {
		t.Errorf("the held-out run's results for a read key: %d %s, want none", status, out)
	}
	if status, out = read("/admin/v1/eval/runs/"+held.ID+"/results?split=holdout", reader...); status != http.StatusForbidden {
		t.Errorf("the held-out split for a read key: %d %s, want 403", status, out)
	}
}

// TestJudgeVerdictsHideAnExpiredAnswer: a verdict whose result's output expired a minute ago shows no answer and no
// reason, as a run's cases show none, even before the hourly expire loop deletes them; its choice and state stay. A
// verdict not yet expired keeps both, and bobr judge verdicts prints the expired one with neither.
func TestJudgeVerdictsHideAnExpiredAnswer(t *testing.T) {
	ce := newCalEnv(t, 10)
	dev := ce.judgeRun(t)
	if _, err := ce.Srv.Store.Pool().Exec(context.Background(), `UPDATE eval_results SET output_expires_at = now() - interval '1 minute'
		WHERE run_id = $1 AND case_id = 'c14'`, dev.ID); err != nil {
		t.Fatal(err)
	}
	resp, out := ce.Srv.Do(t, "GET", "/admin/v1/eval/judges/helpful/verdicts?limit=100", "")
	var v core.JudgeVerdicts
	if resp.StatusCode != http.StatusOK || json.Unmarshal(out, &v) != nil {
		t.Fatalf("verdicts: %d %s", resp.StatusCode, out)
	}
	got := map[string]core.JudgeVerdict{}
	for _, jv := range v.Verdicts {
		got[jv.Case] = jv
	}
	if jv, ok := got["c14"]; !ok || jv.Answer != "" || jv.Reason != "" || jv.Choice != "yes" || jv.State != core.StateScored {
		t.Errorf("c14, its output expired a minute ago: %+v (listed %v), want its choice and state with no answer or reason", jv, ok)
	}
	if jv := got["c12"]; jv.Answer != "BAD reply" || jv.Reason != "does not answer" {
		t.Errorf("c12, not expired: %+v, want its answer and reason", jv)
	}
	printedOut := ce.Srv.MustCLI(t, "judge", "verdicts", "helpful", "--limit", "100")
	for _, line := range strings.Split(printedOut, "\n") {
		if f := strings.Fields(line); len(f) > 3 && f[3] == "c14" && (strings.Contains(line, "answers it") || strings.Contains(line, "GOOD reply")) {
			t.Errorf("bobr judge verdicts printed %q for c14, want no reason and no answer", line)
		}
	}
}
