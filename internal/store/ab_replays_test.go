// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestReplaysSaveAndLatest: LatestReplay answers the newest replay of one phase of one experiment in one project
// that started at or after the phase's start, and an error wrapping ErrNotFound for a phase with none.
func TestReplaysSaveAndLatest(t *testing.T) {
	ctx := context.Background()
	st := reportStore(t)
	for _, r := range []struct {
		project string
		phase   int
		run     string
	}{
		{"demo", 2, "run-older"}, {"demo", 2, "run-newer"}, {"demo", 1, "run-phase-1"}, {"other", 2, "run-other"},
	} {
		if err := st.SaveReplay(ctx, r.project, "draft-concise", r.phase, r.run, "ds-"+r.run); err != nil {
			t.Fatalf("save %s: %v", r.run, err)
		}
	}
	// The newer row of phase 2 in demo is the one saved last; push the older one a minute back so the order
	// does not hang on two rows of the same transaction time.
	if _, err := st.Pool().Exec(ctx, `UPDATE ab_replays SET started_at = started_at - interval '1 minute' WHERE project = 'demo' AND run_id = 'run-older'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE ab_replays SET started_at = started_at + interval '1 hour' WHERE project = 'other'`); err != nil {
		t.Fatal(err)
	}

	got, err := st.LatestReplay(ctx, "demo", "draft-concise", 2, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if got.RunID != "run-newer" || got.Dataset != "ds-run-newer" || got.Phase != 2 || got.StartedAt.IsZero() ||
		time.Since(got.StartedAt) > time.Hour || got.Summary != nil || got.Gate != nil || got.Changed != nil {
		t.Fatalf("latest of phase 2 = %+v, want run-newer of demo", got)
	}
	if got, err := st.LatestReplay(ctx, "demo", "draft-concise", 1, time.Time{}); err != nil || got.RunID != "run-phase-1" || got.Phase != 1 {
		t.Fatalf("latest of phase 1 = %+v, %v; want run-phase-1", got, err)
	}
	if got, err := st.LatestReplay(ctx, "demo", "draft-concise", 3, time.Time{}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("latest of phase 3 = %+v, %v; want an error wrapping ErrNotFound", got, err)
	}
	if got, err := st.LatestReplay(ctx, "demo", "other-experiment", 2, time.Time{}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("latest of another experiment = %+v, %v; want an error wrapping ErrNotFound", got, err)
	}

	// A phase that started after every replay of its number: the replays are an earlier experiment's of the same
	// name. One that started at the newest replay's start still has it.
	if none, err := st.LatestReplay(ctx, "demo", "draft-concise", 2, got.StartedAt.Add(time.Microsecond)); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("latest of a phase that started after the replays = %+v, %v; want an error wrapping ErrNotFound", none, err)
	}
	if again, err := st.LatestReplay(ctx, "demo", "draft-concise", 2, got.StartedAt); err != nil || again.RunID != "run-newer" {
		t.Fatalf("latest of a phase that started at the newest replay = %+v, %v; want run-newer", again, err)
	}
}
