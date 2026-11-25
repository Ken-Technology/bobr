// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeResolver answers the same config, or error, for every call.
type fakeResolver struct {
	res   *core.Resolved
	err   error
	calls int
}

func (f *fakeResolver) Resolve(context.Context, *core.Snapshot, core.ResolveInput) (*core.Resolved, error) {
	f.calls++
	return f.res, f.err
}

func imageResolved(typ core.OperationType) *core.Resolved {
	return &core.Resolved{Type: typ, ModelName: "img-1", ConfigHash: "h1", Model: core.ModelSpec{
		Types: []core.OperationType{typ},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{
				{Vendor: "v-none", VendorModel: "m"},
				{Vendor: "v-own", VendorModel: "m", On: map[core.ErrorKind]core.Action{core.ErrTimeout: core.ActionNextVendor}},
			}},
			{Vendors: []core.RouteVendor{
				{Vendor: "v-other", VendorModel: "m", On: map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}},
			}},
		},
	}}
}

func TestImageTimeoutDefaults(t *testing.T) {
	ctx := context.Background()
	inner := imageResolved(core.TypeImage)
	before := imageResolved(core.TypeImage) // what inner holds, to see it unchanged
	fake := &fakeResolver{res: inner}
	got, err := TimeoutDefaults(fake).Resolve(ctx, &core.Snapshot{}, core.ResolveInput{Type: core.TypeImage})
	if err != nil || fake.calls != 1 {
		t.Fatalf("Resolve: %v, inner calls %d", err, fake.calls)
	}
	if got == inner {
		t.Fatal("the wrapper returned the inner config, not a copy")
	}
	want := []map[core.ErrorKind]core.Action{
		{core.ErrTimeout: core.ActionStop},
		{core.ErrTimeout: core.ActionNextVendor},
		{core.ErrRateLimit: core.ActionRetry, core.ErrTimeout: core.ActionStop},
	}
	var on []map[core.ErrorKind]core.Action
	for _, tier := range got.Model.Route {
		for _, rv := range tier.Vendors {
			on = append(on, rv.On)
		}
	}
	if len(on) != len(want) {
		t.Fatalf("route vendors %d, want %d", len(on), len(want))
	}
	for i := range want {
		if !maps.Equal(on[i], want[i]) {
			t.Errorf("route vendor %d: on %v, want %v", i, on[i], want[i])
		}
	}
	if got.ConfigHash != "h1" || got.ModelName != "img-1" || got.Type != core.TypeImage {
		t.Errorf("the copy changed other fields: %+v", got)
	}
	if !reflect.DeepEqual(inner, before) {
		t.Errorf("the inner config changed:\n got  %+v\n want %+v", inner, before)
	}

	// A chat call and an error come back as the inner resolver gave them.
	chat := imageResolved(core.TypeChat)
	fake = &fakeResolver{res: chat}
	if got, err := TimeoutDefaults(fake).Resolve(ctx, &core.Snapshot{}, core.ResolveInput{}); err != nil || got != chat ||
		!reflect.DeepEqual(chat, imageResolved(core.TypeChat)) {
		t.Errorf("chat: got %+v, %v; want the inner config unchanged", got, err)
	}
	boom := errors.New("boom")
	fake = &fakeResolver{err: boom}
	if got, err := TimeoutDefaults(fake).Resolve(ctx, &core.Snapshot{}, core.ResolveInput{Type: core.TypeImage}); got != nil || err != boom {
		t.Errorf("error: got %+v, %v; want nil, boom", got, err)
	}
}
