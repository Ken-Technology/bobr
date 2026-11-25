// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package verdict

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// SweepJobName and SweepEvery are the sweep job's name and period. wire.go builds the api.Job: this package
// does not import internal/api.
const (
	SweepJobName = "adapters.verdict_sweep"
	SweepEvery   = time.Hour
)

// Sweep deletes the verdict rows whose expires_at is before now and the rollup rows older than 400 days.
// It logs the count at Info when it deleted any. Its error is the store's.
func Sweep(ctx context.Context, st core.VerdictStore, now time.Time, log *slog.Logger) error {
	n, err := st.SweepVerdicts(ctx, now)
	if n > 0 {
		log.Info(fmt.Sprintf("verdicts: deleted %d expired rows", n))
	}
	return err
}
