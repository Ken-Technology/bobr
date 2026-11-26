// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The lane resolver as wire.go builds it: a call on lane flex reaches fake-a with service tier flex at the flex
// price, its config names the lane and keeps the sync endpoints; a call whose requirement tenancy puts on the
// config (inside the lane resolver) is refused on flex with kind privacy, and runs on sync.
func TestWiredLaneResolver(t *testing.T) {
	var a *api.API
	srv := servertest.Start(t, func(p *api.Parts) { p.Bind = append(p.Bind, func(x *api.API) { a = x }) })
	fa := fakevendor.Start(t)
	srv.RegisterSlice(t, fa, nil)
	srv.MustCLI(t, "set", "model", "small-1", "--patch", execRoute, "--reason", "r")
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"privacy":{"no_training":"account","evidence":"assumed for this test, not proven"}}`, "--reason", "r")
	in := func(lane, privacy string) api.CallInput {
		return api.CallInput{Principal: core.Principal{Project: srv.Project, Name: "app-key", Kind: "key", Role: core.RoleCall},
			Operation: "support.reply", Lane: lane, Privacy: privacy, Request: &core.Request{Messages: []core.Message{
				{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hello"}}}}}}
	}

	res := a.Call(context.Background(), in(core.LaneFlex, ""))
	if res.Err != nil || res.Resolved == nil || res.Resolved.Lane != core.LaneFlex || len(res.Resolved.Model.Route) != 1 ||
		res.Resolved.Model.Route[0].Vendors[0].LaneOf() != core.LaneFlex {
		t.Fatalf("flex call: %v %+v", res.Err, res.Resolved)
	}
	if _, ok := res.Resolved.Vendors["fake-b"]; !ok || len(res.Resolved.Vendors) != 2 {
		t.Fatalf("the flex config's vendors %+v, want the sync endpoints", res.Resolved.Vendors)
	}
	reqs := chats(fa)
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"service_tier":"flex"`) {
		t.Fatalf("requests %+v", reqs)
	}
	srv.Settle(t)
	if n := sqlInt(t, srv, `SELECT count(*) FROM calls WHERE call_id = $1 AND lane = 'flex' AND status = 'ok' AND cost_usd = $2
		AND config_hash = $3`, res.CallID, fakeFlexCost, res.Resolved.ConfigHash); n != 1 {
		t.Fatalf("%d flex ledger rows, want 1", n)
	}

	res = a.Call(context.Background(), in(core.LaneFlex, "no-training"))
	var ve *core.VendorError
	if !errors.As(res.Err, &ve) || ve.Kind != core.ErrPrivacy ||
		ve.Message != "lane flex cannot meet a privacy requirement: the call runs on sync only" {
		t.Fatalf("flex with a requirement: %v", res.Err)
	}
	if len(chats(fa)) != 1 {
		t.Fatal("a call refused on flex reached the vendor")
	}
	srv.Settle(t)
	if n := sqlInt(t, srv, `SELECT count(*) FROM calls WHERE call_id = $1 AND lane = 'flex' AND status = 'refused' AND error_kind = 'privacy'`,
		res.CallID); n != 1 {
		t.Fatalf("%d refused flex rows, want 1", n)
	}

	res = a.Call(context.Background(), in(core.LaneSync, "no-training"))
	if res.Err != nil || res.Resolved.Lane != "" || res.Resolved.Privacy.Empty() {
		t.Fatalf("sync with a requirement: %v %+v", res.Err, res.Resolved)
	}
}
