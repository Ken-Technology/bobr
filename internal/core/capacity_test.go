// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPoolSpecValidate(t *testing.T) {
	model := func(pool string) json.RawMessage {
		return json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"x"}],"pool":` + pool + `}]}`)
	}
	decoded, err := DecodeSpec(KindModel, model(`{"initial":4,"min":1,"queue_ms":600000}`))
	if err != nil {
		t.Fatalf("a valid pool: %v", err)
	}
	if p := decoded.(*ModelSpec).Route[0].Pool; p == nil || *p != (PoolSpec{Initial: 4, Min: 1, QueueMS: 600000}) {
		t.Fatalf("pool decoded as %+v", p)
	}
	for _, pool := range []string{`{"queue_ms":600001}`, `{"min":5,"initial":2}`, `{"initial":-1}`, `{"min":-1}`, `{"queue_ms":-1}`} {
		_, err := DecodeSpec(KindModel, model(pool))
		if err == nil || !strings.Contains(err.Error(), "route[0].pool") {
			t.Errorf("pool %s: %v, want a problem with route[0].pool", pool, err)
		}
	}
	if _, err := DecodeSpec(KindModel, model(`{"pools":1}`)); err == nil {
		t.Error("an unknown pool field was accepted")
	}
}

// TestSyncRouteKeepsPool checks that the effective route keeps a tier's pool, both when the route has only sync
// entries and when syncRoute builds new tiers without the flex and batch ones.
func TestSyncRouteKeepsPool(t *testing.T) {
	pool := &PoolSpec{Initial: 4}
	a := RouteVendor{Vendor: "fake-a", VendorModel: "x"}
	b := RouteVendor{Vendor: "fake-b", VendorModel: "x"}
	flex := RouteVendor{Vendor: "fake-a", VendorModel: "x", Lane: LaneFlex}
	for name, route := range map[string][]Tier{
		"sync only": {{Vendors: []RouteVendor{a, b}, Pool: pool}},
		"with flex": {{Vendors: []RouteVendor{a, flex, b}, Pool: pool}, {Vendors: []RouteVendor{flex}}},
	} {
		live, err := EffectiveRoute("small-1", route, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(live) != 1 || live[0].Pool != pool || len(live[0].Vendors) != 2 {
			t.Errorf("%s: effective route %+v, want one tier of two with the pool", name, live)
		}
	}
}

func TestWatchRateLimit(t *testing.T) {
	ctx, last := WatchRateLimit(context.Background())
	if _, ok := last(); ok {
		t.Error("a watch with no report answers true")
	}
	ReportRateLimit(ctx, VendorRateLimit{LimitRequests: 10, RemainingRequests: 9})
	want := VendorRateLimit{LimitRequests: 100, RemainingRequests: 42, LimitTokens: 1000, RemainingTokens: 7, ResetRequests: 3, ResetTokens: 4}
	ReportRateLimit(ctx, want)
	if got, ok := last(); !ok || got != want {
		t.Errorf("last report %+v, %v; want %+v, true", got, ok, want)
	}
	ReportRateLimit(context.Background(), want) // no watch: does nothing
}
