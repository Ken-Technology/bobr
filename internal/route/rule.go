// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route

import (
	"context"
	"errors"

	"github.com/Ken-Technology/bobr/internal/core"
)

// openedKey is the context key of the Declines the outermost router counts the call with (Rule).
type openedKey struct{}

// Opened counts a vendor that a router around the engine left out of the call for a reason a retry can change,
// such as a billing hold or a full pool member, into the Declines of the call (Rule), so the call's error drops the
// field a vendor declined. With no Rule around the caller it does nothing.
func Opened(ctx context.Context) {
	if d, ok := ctx.Value(openedKey{}).(*Declines); ok {
		d.Open()
	}
}

// Rule wraps the outermost router: it counts every attempt of the call, over every run of the engine, and every
// vendor a router inside left out for a reason a retry can change (Opened), and drops the field a vendor declined
// (VendorError.Declined) from the call's error when any of them is open. It never adds one: a router inside may
// have dropped it for a reason it did not report, such as the call's time running out before a try. An error of a
// committed attempt comes back as it is. It also keeps when the call made its first try and when it first tried each
// route vendor with retry_ms, so the engine holds each to its budget, and every retry to core.MaxRetryMS from the
// call's first try, however many times a router inside runs it, and whether a budget ran out, so every later error of
// the call carries VendorError.Waited.
func Rule(inner core.Router) core.Router { return rule{inner: inner} }

type rule struct{ inner core.Router }

func (r rule) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	var d Declines
	committed := false
	ctx = context.WithValue(context.WithValue(ctx, openedKey{}, &d), budgetsKey{}, &retryBudgets{})
	err := r.inner.Do(ctx, snap, res, h, send, func(a core.Attempt) {
		if a.Err != nil {
			d.Add(a.Err)
		}
		committed = a.Committed
		onAttempt(a)
	})
	var ve *core.VendorError
	if !d.open || committed || !errors.As(err, &ve) || ve.Declined == "" {
		return err
	}
	out := *ve
	out.Declined = ""
	return &out
}
