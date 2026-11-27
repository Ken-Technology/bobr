// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"os"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// TestFileCandidateReplacesLive: a file's override replaces the live one of the same name, its group document
// replaces the live group, and two of its overrides of the same scope merge in the byte order of their names,
// whatever their order in the file.
func TestFileCandidateReplacesLive(t *testing.T) {
	cases := evaltest.Cases(3)
	cases[0].Meta.Tenant, cases[2].Meta.Tenant = "t2", "t3"
	e := fileEnv(t, cases)
	e.Put(t, core.KindOverride, "t2-short", core.OverrideSpec{Tenant: "t2", Operation: "support.reply", Settings: core.Settings{MaxTokens: 32}})
	override := func(tenant string, maxTokens int) core.OverrideSpec {
		return core.OverrideSpec{Tenant: tenant, Operation: "support.reply", Settings: core.Settings{MaxTokens: maxTokens}}
	}
	path := writeFile(t,
		doc(t, core.KindOverride, "t2-short", override("t2", 48)),
		doc(t, core.KindGroup, "support", core.GroupSpec{Settings: core.Settings{MaxTokens: 16}}),
		doc(t, core.KindOverride, "t3-b", override("t3", 40)), // after t3-a in byte order, so it wins
		doc(t, core.KindOverride, "t3-a", override("t3", 24)),
	)
	text, _ := os.ReadFile(path)

	checkLive := liveUnchanged(t, e)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"file:" + path + "#support.reply"}, Files: map[string]string{path: string(text)}})
	if run.Status != core.RunDone || run.Summary == nil || run.Summary.Candidates[0].Passed != 3 {
		t.Fatalf("status %s (%s), summary %+v; want done with 3 passed", run.Status, run.StopReason, run.Summary)
	}
	// c01 (t2) gets the file's t2-short, c02 (no tenant) the file's group, c03 (t3) t3-b.
	if seen := vendorSaw(t, e); seen["small-1/48"] != 1 || seen["small-1/16"] != 1 || seen["small-1/40"] != 1 || len(seen) != 3 {
		t.Fatalf("the vendor saw %v, want small-1 with max tokens 48, 16 and 40", seen)
	}
	checkLive()
}
