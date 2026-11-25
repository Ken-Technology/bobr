// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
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
