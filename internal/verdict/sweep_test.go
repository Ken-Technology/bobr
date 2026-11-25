// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package verdict_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/verdict"
)

func TestVerdictSweep(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	logs := &logLines{}
	st := &memStore{swept: 3}
	if err := verdict.Sweep(context.Background(), st, now, slog.New(logs)); err != nil {
		t.Fatal(err)
	}
	if !st.sweptAt.Equal(now) {
		t.Fatalf("SweepVerdicts got %v, want %v", st.sweptAt, now)
	}
	if lines := logs.all(); len(lines) != 1 || lines[0].level != slog.LevelInfo || lines[0].msg != "verdicts: deleted 3 expired rows" {
		t.Fatalf("lines %+v", lines)
	}

	// Nothing deleted logs nothing; the store's error is Sweep's.
	boom := errors.New("the database is down")
	logs = &logLines{}
	st = &memStore{sweepErr: boom}
	if err := verdict.Sweep(context.Background(), st, now, slog.New(logs)); !errors.Is(err, boom) {
		t.Fatalf("Sweep: %v, want the store's error", err)
	}
	if lines := logs.all(); len(lines) != 0 {
		t.Fatalf("lines %+v", lines)
	}

	if verdict.SweepJobName != "adapters.verdict_sweep" || verdict.SweepEvery != time.Hour {
		t.Fatalf("job %q every %v", verdict.SweepJobName, verdict.SweepEvery)
	}
}
