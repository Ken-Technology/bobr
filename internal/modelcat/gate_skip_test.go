// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"slices"
	"testing"
)

// After a planner move to acme/swift-3 and a revert, the planner does not move the family there again by itself.
func TestSkipGateSkipsMovedBefore(t *testing.T) {
	ctx := context.Background()
	s, st := manualSetup(t, "latest", "swift-3")
	manualPlanMove(t, s, st)
	if _, err := s.Revert(ctx, revertReq(0)); err != nil {
		t.Fatal(err)
	}

	rr := &RunResult{}
	if err := s.plan(ctx, "demo", rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := st.snap.Families["swift"].Current; got != "swift-2" || len(rr.Moves) != 0 || len(st.moves) != 1 {
		t.Fatalf("after the revert the planner moved: family on %s, run moves %+v, stored moves %+v", got, rr.Moves, st.moves)
	}

	p, err := s.loadPlan(ctx, "demo", "swift", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if v := skipGate(ctx, s, p, swift3()); v.Kind != "skip" || v.Reason != "swift moved to acme/swift-3 before" {
		t.Errorf("gate 40 on acme/swift-3: %+v", v)
	}
	if v := skipGate(ctx, s, p, p.Members[0]); v.Kind != "pass" {
		t.Errorf("gate 40 on %s, never moved to: %+v", p.Members[0].ID, v)
	}

	fs, err := s.FamilyStatus(ctx, "demo", "swift")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fs.Skipped, []string{"acme/swift-3"}) || fs.Current != "swift-2" {
		t.Errorf("status %+v, want skipped [acme/swift-3]", fs)
	}
}
