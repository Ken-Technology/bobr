// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package hold

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// openGate lets every target through.
type openGate struct{}

func (openGate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	return func(core.Usage, *core.VendorError) {}, nil
}

// TestDeclinedWithAHeldKey, on the real route engine under route.Rule as the server wires it: fake-c declines a
// field the caller set. With fake-d's key held, the hold leaves fake-d out, and fake-d may serve the call once the
// key is paid, so the call's error keeps no Declined (the caller gets a 5xx, not 400 bad_request). With no hold,
// fake-d declines too, and the error keeps it.
func TestDeclinedWithAHeldKey(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, tc := range []struct {
		name  string
		held  bool
		tried []string
		keep  bool
	}{
		{"fake-d held", true, []string{"fake-c"}, false},
		{"no hold", false, []string{"fake-d", "fake-c"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if tc.held {
				f.h.hold(key{"p1", "fake-d", ""}, f.clock.Now())
			}
			r := route.Rule(f.h.Wrap(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}))
			send := func(_ context.Context, tg core.Target) core.Attempt { return core.Attempt{Target: tg, Err: declined} }
			var tried []string
			err := r.Do(context.Background(), snapOf("p1", 1), resolved(), core.RouteHints{}, send, func(a core.Attempt) {
				tried = append(tried, a.Target.Vendor)
			})
			if !slices.Equal(tried, tc.tried) {
				t.Fatalf("tried %v, want %v", tried, tc.tried)
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				t.Fatalf("err %v, want a *core.VendorError", err)
			}
			if got := ve.Declined != ""; got != tc.keep || ve.Kind != core.ErrUnavailable {
				t.Fatalf("err %#v, want Declined kept %v", ve, tc.keep)
			}
		})
	}
}
