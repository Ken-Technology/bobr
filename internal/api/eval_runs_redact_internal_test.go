// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestRedactRun: for a key that does not see held-out detail, redactRun drops every held-out flip from the full
// and the code diffs and counts them in holdout_flips, keeping a larger count the summary had; a person and an
// admin key get the run unchanged.
func TestRedactRun(t *testing.T) {
	flips := func() []core.Flip {
		return []core.Flip{
			{CaseID: "c01", Split: core.SplitDev, Passes: "variant:default"},
			{CaseID: "c09", Split: core.SplitHoldout, Passes: "model:small-2"},
			{CaseID: "c25", Split: core.SplitHoldout, Passes: "variant:default"},
		}
	}
	run := func() *core.EvalRun {
		return &core.EvalRun{ID: "r1", Summary: &core.RunSummary{
			Diffs: []core.PairedDiff{
				{Candidate: "model:small-2", Baseline: "variant:default", Flips: flips()},
				{Candidate: "model:small-3", Baseline: "variant:default", HoldoutFlips: 5,
					Flips: []core.Flip{{CaseID: "c09", Split: core.SplitHoldout, Passes: "variant:default"}}},
			},
			CodeDiffs: []core.PairedDiff{{Candidate: "model:small-2", Baseline: "variant:default", Flips: flips()}},
		}}
	}
	for _, p := range []core.Principal{{Kind: "user", Role: core.RoleRead}, {Kind: "key", Role: core.RoleAdmin}} {
		if got := redactRun(run(), p); !reflect.DeepEqual(got, run()) {
			t.Errorf("%s %s: the run changed: %+v", p.Kind, p.Role, got.Summary)
		}
	}
	for _, role := range []core.Role4Key{core.RoleRead, core.RoleChange} {
		got := redactRun(run(), core.Principal{Kind: "key", Role: role}).Summary
		for name, d := range map[string]core.PairedDiff{"diffs[0]": got.Diffs[0], "code_diffs[0]": got.CodeDiffs[0]} {
			if !slices.Equal(d.Flips, flips()[:1]) || d.HoldoutFlips != 2 {
				t.Errorf("a %s key, %s: flips %+v, holdout_flips %d; want the dev flip c01 and 2", role, name, d.Flips, d.HoldoutFlips)
			}
		}
		if d := got.Diffs[1]; d.Flips != nil || d.HoldoutFlips != 5 {
			t.Errorf("a %s key, diffs[1]: flips %+v, holdout_flips %d; want none and the summary's 5", role, d.Flips, d.HoldoutFlips)
		}
	}
	if got := redactRun(&core.EvalRun{ID: "r2"}, core.Principal{Kind: "key", Role: core.RoleRead}); got.Summary != nil {
		t.Errorf("a run with no summary: %+v", got.Summary)
	}
}
