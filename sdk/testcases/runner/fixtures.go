// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The operations the variant cases use, on top of the acceptance slice. support.ab has three variants:
// default and b at weight 50 (b with max tokens 64), and cand at weight 0 (max tokens 32), which only a
// call naming it runs. support.locked has none; lockResolver marks its config no_direct_fallback.
// support.cached, for the cache cases, has the response cache on at temperature 0, so an identical
// call with a tenant is a hit.
const (
	abOperation     = "support.ab"
	lockedOperation = "support.locked"
	cachedOperation = "support.cached"
)

// The tenancy cases' fixtures (registerTenancyFixtures): model alt-1, a copy of small-1; operation support.pickable on
// small-1, whose allow-list lets a call pick alt-1; and tenant t-dead, whose own key for fake-a (sk-dead) fake-a refuses.
// The key is exclusive, so a call for t-dead never moves on to the operator's key: it ends tenant_key_rejected.
const (
	pickableOperation = "support.pickable"
	altModel          = "alt-1"
	deadTenant        = "t-dead"
)

// registerCaseOperations writes support.ab, support.locked and support.cached through the admin API.
func registerCaseOperations(t *testing.T, srv *servertest.Server) {
	t.Helper()
	specs := map[string]string{
		abOperation: `{"group":"support","type":"chat","settings":{"model":"small-1","max_tokens":512},"variants":[` +
			`{"name":"default","weight":50},{"name":"b","weight":50,"settings":{"max_tokens":64}},` +
			`{"name":"cand","weight":0,"settings":{"max_tokens":32}}]}`,
		lockedOperation: `{"group":"support","type":"chat","settings":{"model":"small-1","max_tokens":512}}`,
		cachedOperation: `{"group":"support","type":"chat","settings":{"model":"small-1","max_tokens":512,"temperature":0,"cache":{"response":true}}}`,
	}
	for _, name := range []string{abOperation, lockedOperation, cachedOperation} {
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/"+name, `{"spec":`+specs[name]+`}`, core.HeaderReason, "sdk cases")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("register %s: %d %s", name, resp.StatusCode, body)
		}
	}
	registerTenancyFixtures(t, srv)
}

// registerTenancyFixtures writes the tenancy cases' fixtures through the admin API: model alt-1 with small-1's spec,
// operation support.pickable, fake-a's privacy claims (zdr and no training for the whole account, region eu-west-1),
// and t-dead's exclusive key sk-dead for fake-a, stored without a check.
func registerTenancyFixtures(t *testing.T, srv *servertest.Server) {
	t.Helper()
	do := func(method, path, body string) []byte {
		t.Helper()
		resp, b := srv.Do(t, method, path, body, core.HeaderReason, "sdk cases")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
		return b
	}
	var small struct {
		Spec json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(do("GET", "/admin/v1/objects/model/small-1", ""), &small); err != nil || len(small.Spec) == 0 {
		t.Fatalf("read model small-1: %v", err)
	}
	do("PUT", "/admin/v1/objects/model/"+altModel, `{"spec":`+string(small.Spec)+`}`)
	do("PUT", "/admin/v1/objects/operation/"+pickableOperation, `{"spec":{"group":"support","type":"chat",`+
		`"settings":{"model":"small-1","max_tokens":512,"picks":{"models":[{"model":"`+altModel+`"}]}}}}`)
	do("PATCH", "/admin/v1/objects/vendor/fake-a", `{"patch":{"privacy":{"zdr":"account","no_training":"account",`+
		`"regions":["eu-west-1"],"evidence":"invented for the sdk cases"}}}`)
	do("PUT", "/admin/v1/tenants/"+deadTenant+"/keys/fake-a", `{"key":"sk-dead","verify":false,"mode":"exclusive"}`)
}

// lockResolver is a servertest tweak: configs of support.locked come back with NoDirectFallback set,
// as a hard budget or a privacy rule will set it once those exist.
func lockResolver(p *api.Parts) { p.Resolver = lockedResolver{p.Resolver} }

type lockedResolver struct{ core.Resolver }

func (l lockedResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := l.Resolver.Resolve(ctx, snap, in)
	if err != nil || res.Operation != lockedOperation {
		return res, err
	}
	c := *res // the wired resolver may share res; change a copy
	c.NoDirectFallback = true
	return &c, nil
}
