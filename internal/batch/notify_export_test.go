// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// SetNotifyTimeout sets the most one channel's send takes until the test ends. A test that calls it must not run
// in parallel.
func SetNotifyTimeout(t testing.TB, d time.Duration) {
	t.Helper()
	prev := notifyTimeout
	notifyTimeout = d
	t.Cleanup(func() { notifyTimeout = prev })
}

// Announce tells the Announcer step of the server whose batch parts p are that job ended, as a round would, then
// waits for the sends it started, as the batch's Drain does.
func Announce(ctx context.Context, p api.BatchParts, job *core.BatchJob) {
	e := envOf(p)
	tk := e.tick(time.Time{})
	tk.Now = tk.clock().Now().UTC() // the server's clock, as a round reads it
	e.Steps.Announcer.Announce(ctx, tk, job)
	e.sends.Wait(context.Background())
}
