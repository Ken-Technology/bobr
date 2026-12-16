// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestRescorePreviewSaysTooFewCases: a rescore's preview, like a start's, says a rescore on fewer cases than the gate's
// min_n will read undecided; its suite has a code check, so it does not say that no score counts.
func TestRescorePreviewSaysTooFewCases(t *testing.T) {
	e := rescoreEnv(t, 10)
	parent := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if parent.Status != core.RunDone {
		t.Fatalf("the parent run ended %s (%s)", parent.Status, parent.StopReason)
	}
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+parent.ID+"/rescore?dry_run=true", "")
	dsWant(t, "rescore preview", resp, body, http.StatusOK)
	pv := dsDecode[core.EvalRunPreview](t, body)
	want := "this run scores 10 cases, fewer than the 20 its gate needs (min_n): the run will read undecided"
	if pv.Run.Kind != core.RunKindRescore || pv.Tested.Cases != 10 || !slices.Contains(pv.Notes, want) {
		t.Errorf("rescore preview: kind %s, %d cases, notes %q; want a rescore of 10 cases with %q", pv.Run.Kind, pv.Tested.Cases, pv.Notes, want)
	}
	if slices.ContainsFunc(pv.Notes, func(n string) bool { return strings.HasPrefix(n, "no score counts") }) {
		t.Errorf("rescore preview of a suite with a code check: notes %q, want no line that no score counts", pv.Notes)
	}
}
