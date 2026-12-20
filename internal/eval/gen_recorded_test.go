// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

func reply(text string) *core.Response {
	return &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}, FinishReason: "stop"}
}

func TestRecordedCandidate(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(smokeRules()...)
	callID := core.NewID()
	cases := evaltest.Cases(3)
	cases[0].Recorded, cases[0].Meta.CallID = reply("GOOD recorded one"), callID
	cases[1].Recorded = reply("BAD recorded two")
	e.Dataset(t, "gold", "support.reply", cases...)
	e.Suite(t, "smoke", "gold", goodRegex)

	run := doneRun(t, e, core.StartRun{Suite: "smoke", Candidates: []string{"recorded"}})
	got := resultsByCase(t, e, run.ID)
	for c, want := range map[string]struct {
		output, genCall string
		score           float64
	}{"c01": {"GOOD recorded one", callID, 1}, "c02": {"BAD recorded two", "", 0}} {
		r := got[c]
		if r.Status != core.ResultOK || outputOf(r) != want.output || r.GenCallID != want.genCall || r.CostUSD != 0 || r.LatencyMS != 0 ||
			r.ConfigHash != "" || r.ReusedFrom != "" || r.Score == nil || *r.Score != want.score {
			t.Errorf("result %s: status %s output %q gen call %q cost %v config %q score %v; want ok %q %q, nothing paid, scored %v",
				c, r.Status, outputOf(r), r.GenCallID, r.CostUSD, r.ConfigHash, r.Score, want.output, want.genCall, want.score)
		}
	}
	if r := got["c03"]; r.Status != core.ResultSkipped || r.ErrorKind != "no_recorded" || r.Output != nil || r.Score != nil || len(r.Scores) != 0 {
		t.Errorf("c03, with nothing recorded: status %s kind %q output %v scores %+v; want skipped, no_recorded", r.Status, r.ErrorKind, r.Output, r.Scores)
	}
	cs := run.Summary.Candidates[0]
	if cs.N != 3 || cs.Scored != 2 || cs.Skipped != 1 || cs.Errors != 0 || cs.Generated != 0 || cs.CostUSD != 0 || run.SpentUSD != 0 {
		t.Fatalf("summary %+v spent %v, want 2 scored and 1 skipped, nothing generated or paid", cs, run.SpentUSD)
	}
	if n := ledgerRows(t, e, run.ID); n != 0 || len(e.Fake.Requests()) != 0 {
		t.Fatalf("%d ledger rows and %d vendor requests, want none", n, len(e.Fake.Requests()))
	}
}

func TestRecordedRunCandidate(t *testing.T) {
	e := smokeEnv(t, 10)
	src := doneRun(t, e, defaultRun)
	// c11 comes after the source run, which so has no result for it.
	body, _ := json.Marshal([]core.Case{evaltest.Case("c11", "[q11] question 11")})
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/datasets/gold/cases", string(body), core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("add c11: %d %s", resp.StatusCode, out)
	}
	cand := "recorded:" + src.ID + "/variant:default"
	run := doneRun(t, e, core.StartRun{Suite: "smoke", Candidates: []string{cand}, Split: core.SplitAll})
	sources := resultsByCase(t, e, src.ID)
	got := resultsByCase(t, e, run.ID)
	if len(got) != 11 {
		t.Fatalf("%d results, want 11", len(got))
	}
	for c, r := range got {
		if c == "c11" {
			if r.Status != core.ResultSkipped || r.ErrorKind != "no_recorded" {
				t.Errorf("c11, with no source result: status %s kind %q, want skipped, no_recorded", r.Status, r.ErrorKind)
			}
			continue
		}
		s := sources[c]
		if r.Status != core.ResultReused || r.ReusedFrom != s.ID || r.GenCallID != s.GenCallID || r.CostUSD != 0 ||
			outputOf(r) != outputOf(s) || r.Candidate != cand || len(r.Scores) != 1 {
			t.Errorf("result %s: status %s from %s gen call %s output %q cost %v; want reused from %s with %s and %q",
				c, r.Status, r.ReusedFrom, r.GenCallID, outputOf(r), r.CostUSD, s.ID, s.GenCallID, outputOf(s))
		}
	}
	if cs := run.Summary.Candidates[0]; cs.Reused != 10 || cs.Skipped != 1 || cs.Generated != 0 || run.SpentUSD != 0 {
		t.Fatalf("summary %+v spent %v, want 10 reused and 1 skipped, nothing paid", cs, run.SpentUSD)
	}
	if n := ledgerRows(t, e, run.ID); n != 0 || len(e.Fake.Requests()) != 10 {
		t.Fatalf("%d ledger rows of the run and %d vendor requests, want none and the source run's 10", n, len(e.Fake.Requests()))
	}

	unknown := core.NewID()
	start, _ := json.Marshal(core.StartRun{Suite: "smoke", Candidates: []string{"recorded:" + unknown + "/variant:default"}})
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", string(start))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(out), "run "+unknown+" does not exist") {
		t.Fatalf("a recorded run that does not exist: %d %s, want 400 naming it", resp.StatusCode, out)
	}
}
