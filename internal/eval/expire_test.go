// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestExpireLoop(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 2)
	run := doneRun(t, e, defaultRun)
	for _, r := range e.Results(t, run.ID) {
		// The executor keeps an output for the project's tests.output_days, 90 by default, from the run's start.
		if want := run.CreatedAt.AddDate(0, 0, 90); r.OutputExpiresAt == nil || !r.OutputExpiresAt.Equal(want) {
			t.Fatalf("result %s expires at %v, want %s", r.CaseID, r.OutputExpiresAt, want)
		}
	}
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_results SET output_expires_at = now() - interval '1 hour'
		WHERE run_id = $1 AND case_id = 'c01'`, run.ID); err != nil {
		t.Fatal(err)
	}
	loopRound(t, e, "expire")
	got := resultsByCase(t, e, run.ID)
	expired, kept := got["c01"], got["c02"]
	if expired.Output != nil || len(expired.Scores) != 1 || expired.Scores[0].Reason != "" || expired.Scores[0].Value == nil ||
		expired.Score == nil || expired.State != core.StateScored || expired.OutputMAC == "" {
		t.Errorf("c01 after the expiry: output %v scores %+v score %v state %s; want no output, no reason, its numbers kept",
			expired.Output, expired.Scores, expired.Score, expired.State)
	}
	if kept.Output == nil || len(kept.Scores) != 1 || kept.Scores[0].Reason == "" {
		t.Errorf("c02, not expired: output %v scores %+v; want both kept", kept.Output, kept.Scores)
	}
	if !kept.OutputExpiresAt.After(time.Now()) {
		t.Errorf("c02 expires at %s, want later", kept.OutputExpiresAt)
	}
}
