// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"math"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestRunChecks: GET /admin/v1/eval/runs/{id}/checks answers each check's cases, passes, errors and mean per
// candidate, and 404 for a run that does not exist.
func TestRunChecks(t *testing.T) {
	e := rtEnv(t, 3)
	e.Model(t, "large-1", 1, 2, core.Capabilities{})
	e.Rules(
		fakevendor.Rule{Model: "large-1", Contains: "[q01]", Reply: fakevendor.Reply{Text: "bad reply"}},
		fakevendor.Rule{Model: "large-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable", "model:large-1"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/checks", "")
	dsWant(t, "checks", resp, body, http.StatusOK, `"item_pass":0.5`, `"kind":"code"`)
	got := dsDecode[core.RunCheckResults](t, body)
	if got.Run != run.ID || len(got.Checks) != 1 {
		t.Fatalf("checks %+v, want one check of run %s", got, run.ID)
	}
	c := got.Checks[0]
	if c.Name != "good" || c.Criterion != "" || c.Kind != core.CheckKindCode || len(c.Sides) != 2 {
		t.Fatalf("check %+v", c)
	}
	for i, w := range []struct {
		cand   string
		passed int
		mean   float64
	}{{"stable", 3, 1}, {"model:large-1", 2, 2.0 / 3}} {
		s := c.Sides[i]
		if s.Candidate != w.cand || s.Cases != 3 || s.Passed != w.passed || s.Errors != 0 || s.Mean == nil || math.Abs(*s.Mean-w.mean) > 1e-9 {
			t.Errorf("side %d %+v, want %s with %d of 3 passed, mean %.3f", i, s, w.cand, w.passed, w.mean)
		}
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+core.NewID()+"/checks", "")
	dsWant(t, "checks of a missing run", resp, body, http.StatusNotFound)
}
