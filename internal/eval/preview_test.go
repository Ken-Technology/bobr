// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/testspend"
)

// TestPreviewWritesNothing: a preview of a start at the daily cap answers the run paused until midnight, as Start
// would write it, with its cap and what each candidate runs, but writes no run and opens no test spend counter; a
// preview refuses what Start refuses.
func TestPreviewWritesNothing(t *testing.T) {
	ctx := context.Background()
	e := spendEnv(t, 2, map[string]any{"daily_cap_usd": 0.01, "run_cap_usd": 2})
	spendDay(t, e, "earlier", 0.01)
	svc := e.Srv.Parts.Evals.(*eval.Service)
	p := core.Principal{Project: e.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
	counters := func() int {
		t.Helper()
		var n int
		if err := e.Srv.Store.Pool().QueryRow(ctx, `SELECT count(*) FROM test_spend_runs WHERE project = $1`,
			e.Srv.Project).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := counters()

	run, err := svc.Preview(ctx, p, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if err != nil {
		t.Fatal(err)
	}
	midnight := testspend.NextMidnight(time.Now())
	if run.Status != core.RunPaused || run.StopReason != core.StopDailyCap || run.ResumeAt == nil || !run.ResumeAt.Equal(midnight) {
		t.Errorf("preview %s (%s) resuming at %v, want paused by daily_cap until %s", run.Status, run.StopReason, run.ResumeAt, midnight)
	}
	if run.CapUSD != 2 || run.Dataset != "gold" || len(run.Candidates) != 1 {
		t.Errorf("preview cap %v, dataset %q, %d candidates; want 2, gold and 1", run.CapUSD, run.Dataset, len(run.Candidates))
	}
	if ran := run.Candidates[0].Ran; ran == nil || ran.Model != "small-1" {
		t.Errorf("preview's candidate ran %+v, want small-1", ran)
	}
	if _, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("the previewed run's id reads %v, want not found", err)
	}
	if n := counters(); n != before {
		t.Errorf("a preview took the test spend counters from %d to %d", before, n)
	}
	if n := len(e.Fake.Requests()); n != 0 {
		t.Errorf("a preview sent %d requests to the vendor", n)
	}

	for _, in := range []core.StartRun{
		{Suite: "nope", Candidates: []string{"stable"}},
		{Suite: "smoke", Candidates: []string{"stable"}, Repeats: 11},
		{Suite: "smoke", Candidates: []string{"stable"}, Split: "train"},
	} {
		_, perr := svc.Preview(ctx, p, in)
		_, serr := svc.Start(ctx, p, in)
		if perr == nil || serr == nil || perr.Error() != serr.Error() || !errors.Is(perr, core.ErrInvalid) {
			t.Errorf("%+v: preview %v, start %v, want the same invalid error", in, perr, serr)
		}
	}
}

// TestPreviewRefusesACapAboveTheRunCap: a change key's preview with a cap above tests.run_cap_usd is refused as its
// start is, forbidden, and opens no counter; an admin's preview keeps the cap it asked for.
func TestPreviewRefusesACapAboveTheRunCap(t *testing.T) {
	ctx := context.Background()
	e := spendEnv(t, 1, map[string]any{"run_cap_usd": 5})
	svc := e.Srv.Parts.Evals.(*eval.Service)
	p := core.Principal{Project: e.Srv.Project, Name: "dev", Kind: "key", Role: core.RoleChange}
	in := core.StartRun{Suite: "smoke", Candidates: []string{"stable"}, CapUSD: 6}

	_, perr := svc.Preview(ctx, p, in)
	_, serr := svc.Start(ctx, p, in)
	if perr == nil || serr == nil || perr.Error() != serr.Error() || !errors.Is(perr, core.ErrForbidden) {
		t.Errorf("a change key's cap above the run cap: preview %v, start %v, want the same forbidden error", perr, serr)
	}
	p.Role = core.RoleAdmin
	run, err := svc.Preview(ctx, p, in)
	if err != nil || run.CapUSD != 6 {
		t.Fatalf("an admin's preview with cap 6: %+v %v", run, err)
	}
	var counters int
	if err := e.Srv.Store.Pool().QueryRow(ctx, `SELECT count(*) FROM test_spend_runs WHERE project = $1`,
		e.Srv.Project).Scan(&counters); err != nil || counters != 0 {
		t.Errorf("previews opened %d test spend counters (%v), want 0", counters, err)
	}
}
