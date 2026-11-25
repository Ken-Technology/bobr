// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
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

// The tenancy cases' fixtures (registerTenancyFixtures): model alt-1, a copy of small-1; operation support.pickable on
// small-1, whose allow-list lets a call pick alt-1; and tenant t-dead, whose own key for fake-a (sk-dead) fake-a refuses.
// The key is exclusive, so a call for t-dead never moves on to the operator's key: it ends tenant_key_rejected.
const (
	pickableOperation = "support.pickable"
	altModel          = "alt-1"
	deadTenant        = "t-dead"
)

// registerCaseOperations writes support.ab, support.locked, support.cached, support.capped and
// support.soft through the admin API, then the budgets capped-hard and soft-cap (a budget may name
// only operations that exist), then the tenancy cases' fixtures.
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
	registerTenancyFixtures(t, srv)
	registerAdapterFixtures(t, srv)
}

// putObject writes one registry object through the admin API, with the reason every config write needs.
func putObject(t *testing.T, srv *servertest.Server, kind, name, spec string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+kind+"/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "sdk cases")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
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

// registerAdapterFixtures writes the evaluation and OCR objects of the adapters cases: a wire vendor
// fake-w and a mistral vendor fake-mi on fake-a's process (the fake routes by path, so expect_vendor
// sees their requests too), their keys (fake-a's), models judge-1 and ocr-x, and operations lead.fit
// and doc.read.
func registerAdapterFixtures(t *testing.T, srv *servertest.Server) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-a", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read fake-a: %d %s", resp.StatusCode, body)
	}
	var a struct {
		Spec struct {
			BaseURL string `json:"base_url"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(body, &a); err != nil || a.Spec.BaseURL == "" {
		t.Fatalf("fake-a has no base_url: %v %s", err, body)
	}
	root := strings.TrimSuffix(a.Spec.BaseURL, "/v1")
	put := func(path, payload string) {
		resp, body := srv.Do(t, "PUT", path, payload, core.HeaderReason, "sdk cases")
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent { // a secret answers 204
			t.Fatalf("PUT %s: %d %s", path, resp.StatusCode, body)
		}
	}
	put("/admin/v1/objects/vendor/fake-w", `{"spec":{"adapter":"wire","base_url":"`+root+`/wire","key_ref":"fake-w"}}`)
	put("/admin/v1/objects/vendor/fake-mi", `{"spec":{"adapter":"mistral","base_url":"`+root+`","key_ref":"fake-mi"}}`)
	put("/admin/v1/secrets/fake-w", `{"value":"sk-fake-a"}`)
	put("/admin/v1/secrets/fake-mi", `{"value":"sk-fake-a"}`)
	put("/admin/v1/objects/model/judge-1", `{"spec":{"types":["evaluation"],"price":{"per_unit":0.00002,"unit_kind":"vendor_unit"},`+
		`"route":[{"vendors":[{"vendor":"fake-w","vendor_model":"judge-large"}]}]}}`)
	put("/admin/v1/objects/model/ocr-x", `{"spec":{"types":["ocr"],"price":{"per_unit":0.001,"unit_kind":"page"},`+
		`"route":[{"vendors":[{"vendor":"fake-mi","vendor_model":"mistral-ocr-latest"}]}]}}`)
	put("/admin/v1/objects/operation/lead.fit", `{"spec":{"group":"support","type":"evaluation","settings":{"model":"judge-1"}}}`)
	put("/admin/v1/objects/operation/doc.read", `{"spec":{"group":"support","type":"ocr","settings":{"model":"ocr-x"}}}`)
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
