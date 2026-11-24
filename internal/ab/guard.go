// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ab

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Guard wraps st so that an experiment's state changes only through ctx marked by StateChange.
// Task 02 replaces the bodies; keep the exported signatures.
func Guard(st core.Store) core.Store { return &guard{Store: st} }

type guard struct{ core.Store }

type stateChangeKey struct{}

// StateChange marks ctx as allowed to change an experiment's state (start, stop, conclude, auto-stop).
func StateChange(ctx context.Context) context.Context {
	return context.WithValue(ctx, stateChangeKey{}, true)
}
