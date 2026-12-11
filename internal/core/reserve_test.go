// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"testing"
	"time"
)

// TestReserveCut: only the timeout or cancel of an uncommitted attempt the reserve ended becomes a reserve cut. A
// vendor's own answer that came as the reserve ended keeps its kind, and so does any error on a context the
// reserve did not end.
func TestReserveCut(t *testing.T) {
	cut, cancel := WithReserve(context.Background(), time.Now())
	defer cancel()
	<-cut.Done()
	if at, ok := ReserveAt(cut); !ok || at.IsZero() {
		t.Fatalf("ReserveAt = %v, %v", at, ok)
	}
	live, stop := WithReserve(context.Background(), time.Now().Add(time.Hour))
	defer stop()
	limited := &VendorError{Kind: ErrRateLimit, HTTPStatus: 429, RetryAfter: time.Second}
	for _, c := range []struct {
		name      string
		ctx       context.Context
		err       *VendorError
		committed bool
		reserve   bool
	}{
		{"timeout at the reserve", cut, &VendorError{Kind: ErrTimeout, Message: "timed out"}, false, true},
		{"cancel at the reserve", cut, &VendorError{Kind: ErrCanceled}, false, true},
		{"already marked", live, &VendorError{Kind: ErrTimeout, Reserve: true}, false, true},
		{"a vendor 429 as the reserve ended", cut, limited, false, false},
		{"committed", cut, &VendorError{Kind: ErrTimeout}, true, false},
		{"timeout before the reserve", live, &VendorError{Kind: ErrTimeout}, false, false},
		{"no reserve", context.Background(), &VendorError{Kind: ErrTimeout}, false, false},
	} {
		got := ReserveCut(c.ctx, c.err, c.committed)
		if got.Reserve != c.reserve || c.reserve && (got.Kind != ErrTimeout || got.Message != ErrReserve.Error()) || !c.reserve && got != c.err {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if ReserveCut(cut, nil, false) != nil {
		t.Error("a success became an error")
	}
}
