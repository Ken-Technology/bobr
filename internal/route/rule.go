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

// Opened counts, into the Declines of the call (Rule), a vendor the call's route does not hold that may serve the
// call on a retry, such as those of the model a budget's switch moved the call from: the call's error then drops the
// field a vendor declined, whatever the route's vendors answered. With no Rule around the caller it does nothing.
func Opened(ctx context.Context) {
	if d, ok := ctx.Value(openedKey{}).(*Declines); ok {
		d.Open()
	}
}

// LeftOut counts, into the Declines of the call (Rule), an entry of tier tier of the call's route that a router
// around the engine left out for a reason a retry can change, such as a billing hold or a full pool member. The
// call's error drops the field a vendor declined for it unless the engine would not have reached the entry: after a
// failure no retry changes, a vendor's stop rule ended the call in the entry's tier or an earlier one, or its
// next_tier rule left the entry's tier.
// With no Rule around the caller it does nothing.
func LeftOut(ctx context.Context, tier int) {
	if d, ok := ctx.Value(openedKey{}).(*Declines); ok {
		d.LeftOut(tier)
	}
}

// Rule wraps the outermost router: it counts every attempt of the call, over every run of the engine, and every
// vendor a router inside left out for a reason a retry can change (LeftOut, Opened), and drops the field a vendor
// declined (VendorError.Declined) from the call's error when any of them is open (Declines). It never adds one: a
// router inside may have dropped it for a reason it did not report, such as the call's time running out before a
// try. An error of a committed attempt comes back as it is.
func Rule(inner core.Router) core.Router { return rule{inner: inner} }

type rule struct{ inner core.Router }

func (r rule) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	var d Declines
	committed := false
	err := r.inner.Do(context.WithValue(ctx, openedKey{}, &d), snap, res, h, send, func(a core.Attempt) {
		d.Add(a)
		committed = a.Committed
		onAttempt(a)
	})
	var ve *core.VendorError
	if !d.isOpen() || committed || !errors.As(err, &ve) || ve.Declined == "" {
		return err
	}
	out := *ve
	out.Declined = ""
	return &out
}
