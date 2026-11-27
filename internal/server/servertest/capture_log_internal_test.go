// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"log/slog"
	"testing"
)

// A server of an earlier test can build its logger while a later test calls CaptureLog: under -race, the switch
// they share is read and written without a race.
func TestCaptureLogSwitchRace(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			_ = withCaptured(slog.Default())
		}
	}()
	t.Run("capture", func(t *testing.T) { CaptureLog(t) })
	<-done
}
