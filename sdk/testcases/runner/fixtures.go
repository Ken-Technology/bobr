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
//
// The budget cases add two operations, each under a budget of one call a month. support.capped is
// under capped-hard, a hard budget: budget_blocked_is_final's second call is blocked, and
// budget_check reads its bucket before and after one call. support.soft is under soft-cap, a soft
// budget: budget_header's second call goes ahead and carries X-Bobr-Budget with action over. With a
// limit of one call, the second call is over whatever the hold estimate: the first call's attempt
// counts 1 from the moment it is admitted until its row is counted.
const (
	abOperation     = "support.ab"
	lockedOperation = "support.locked"
	cachedOperation = "support.cached"
	cappedOperation = "support.capped"
	softOperation   = "support.soft"
	hardBudget      = "capped-hard"
	softBudget      = "soft-cap"
)

// registerCaseOperations writes support.ab, support.locked, support.cached, support.capped and
// support.soft through the admin API, then the budgets capped-hard and soft-cap: a budget may name
// only operations that exist.
func registerCaseOperations(t *testing.T, srv *servertest.Server) {
	t.Helper()
	plain := `{"group":"support","type":"chat","settings":{"model":"small-1","max_tokens":512}}`
	specs := map[string]string{
		abOperation: `{"group":"support","type":"chat","settings":{"model":"small-1","max_tokens":512},"variants":[` +
			`{"name":"default","weight":50},{"name":"b","weight":50,"settings":{"max_tokens":64}},` +
			`{"name":"cand","weight":0,"settings":{"max_tokens":32}}]}`,
		lockedOperation: plain,
		cachedOperation: `{"group":"support","type":"chat","settings":{"model":"small-1","max_tokens":512,"temperature":0,"cache":{"response":true}}}`,
		cappedOperation: plain,
		softOperation:   plain,
	}
	for _, name := range []string{abOperation, lockedOperation, cachedOperation, cappedOperation, softOperation} {
		putObject(t, srv, "operation", name, specs[name])
	}
	putObject(t, srv, "budget", hardBudget, `{"match":{"operation":["`+cappedOperation+`"]},"metric":"calls","limit":1,"hard":true}`)
	putObject(t, srv, "budget", softBudget, `{"match":{"operation":["`+softOperation+`"]},"metric":"calls","limit":1}`)
}

// putObject writes one registry object through the admin API, with the reason every config write needs.
func putObject(t *testing.T, srv *servertest.Server, kind, name, spec string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+kind+"/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "sdk cases")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register %s %s: %d %s", kind, name, resp.StatusCode, body)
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
