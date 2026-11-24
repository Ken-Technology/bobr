// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple

import "github.com/Ken-Technology/bobr/internal/core"

// Observers tells each observer about every call, in order. Each must return at once, as
// core.CallObserver says, so one slow observer never holds the others back. An empty list hears nothing.
type Observers []core.CallObserver

var _ core.CallObserver = Observers{}

// CallEnded calls each observer's CallEnded in order.
func (obs Observers) CallEnded(e core.CallEnd) {
	for _, o := range obs {
		o.CallEnded(e)
	}
}
