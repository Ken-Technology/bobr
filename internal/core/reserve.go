// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"errors"
	"slices"
	"time"
)

// MaxReserveMS is the most a model's reserve_ms, or X-Bobr-Reserve-Ms, may keep: the longest call deadline.
const MaxReserveMS = 600_000

// ErrReserve is the cause of an attempt's context that the route's reserve_ms ended (WithReserve), and the
// message of that attempt's error.
var ErrReserve = errors.New("bobr: cut short to keep the route's reserve_ms for its last tier")

type reserveKey struct{}

// WithReserve is ctx for an attempt on a tier before the route's last: it ends at at, with cause ErrReserve, and
// ReserveAt reports at, so a stream, which drops the router's deadline on its attempt, can keep it until its
// first content.
func WithReserve(ctx context.Context, at time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadlineCause(context.WithValue(ctx, reserveKey{}, at), at, ErrReserve)
}

// CanReserve reports whether route may keep a reserve_ms: it has at least two tiers a live call walks, so one comes
// before the last for the reserve to cut. Those are the tiers with a sync entry: a live call's route drops flex and
// batch entries (EffectiveRoute), so a tier of those only is not one. The validator refuses reserve_ms on any other
// route, and a family's build drops it there, so the two never disagree.
func CanReserve(route []Tier) bool {
	live := 0
	for _, tier := range route {
		if slices.ContainsFunc(tier.Vendors, func(rv RouteVendor) bool { return rv.LaneOf() == LaneSync }) {
			live++
		}
	}
	return live >= 2
}

// FirstTier is the index of route's first tier with a vendor, the tier a call tries first: a tier a call's input left
// with no entry (max_input_tokens) is passed over. 0 when none has one.
func FirstTier(route []Tier) int {
	for i, tier := range route {
		if len(tier.Vendors) > 0 {
			return i
		}
	}
	return 0
}

// LastTier is the index of route's last tier with a vendor, the tier a reserve keeps time for; 0 when none has one.
func LastTier(route []Tier) int {
	last := len(route) - 1
	for last > 0 && len(route[last].Vendors) == 0 {
		last--
	}
	return max(last, 0)
}

// ReserveCut is err as the route's reserve left it. When err already carries Reserve, or is the timeout or cancel
// of an uncommitted attempt whose context, ctx, ended with ErrReserve, it is a timeout with Reserve set; else it is
// err, so a vendor's own answer that came as the reserve ended keeps its kind.
func ReserveCut(ctx context.Context, err *VendorError, committed bool) *VendorError {
	if err == nil || committed {
		return err
	}
	if err.Reserve || (err.Kind == ErrTimeout || err.Kind == ErrCanceled) && errors.Is(context.Cause(ctx), ErrReserve) {
		return &VendorError{Kind: ErrTimeout, Reserve: true, Message: ErrReserve.Error()}
	}
	return err
}

// ReserveAt is the time WithReserve set on ctx, and whether it set one.
func ReserveAt(ctx context.Context) (time.Time, bool) {
	at, ok := ctx.Value(reserveKey{}).(time.Time)
	return at, ok
}
