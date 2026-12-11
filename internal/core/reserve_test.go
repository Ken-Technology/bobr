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

// TestCanReserve: a reserve needs two tiers a live call walks, those with a sync entry; a tier of flex or batch
// entries only, or with no entry, is not one.
func TestCanReserve(t *testing.T) {
	live, batch := []RouteVendor{{Vendor: "v1"}}, []RouteVendor{{Vendor: "v2", Lane: LaneBatch}}
	flex := []RouteVendor{{Vendor: "v3", Lane: LaneFlex}}
	for _, c := range []struct {
		name  string
		route []Tier
		want  bool
	}{
		{"two tiers", []Tier{{Vendors: live}, {Vendors: live}}, true},
		{"a batch tier between", []Tier{{Vendors: live}, {Vendors: batch}, {Vendors: live}}, true},
		{"one tier", []Tier{{Vendors: live}}, false},
		{"a batch tier", []Tier{{Vendors: live}, {Vendors: batch}}, false},
		{"a flex tier", []Tier{{Vendors: flex}, {Vendors: live}}, false},
		{"flex beside sync", []Tier{{Vendors: []RouteVendor{flex[0], live[0]}}, {Vendors: live}}, true},
		{"an empty tier", []Tier{{Vendors: live}, {}}, false},
		{"no route", nil, false},
	} {
		if got := CanReserve(c.route); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
