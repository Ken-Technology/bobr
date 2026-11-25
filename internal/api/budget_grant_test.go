// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bgStartSpec is the spec of both budgets the grant tests start with.
const bgStartSpec = `{"split_by":["tenant"],"limit":50}`

// bgStart writes budgets ai-allowance and other as admin, and creates the keys the grant tests act as: acme-limits
// (call, grant budget-limits:ai-allowance), agent (change, no grant) and app (call, no grant).
func bgStart(t *testing.T, tweaks ...func(*api.Parts)) (srv *servertest.Server, limits, agent, app string) {
	t.Helper()
	srv = servertest.Start(t, tweaks...)
	for _, name := range []string{"ai-allowance", "other"} {
		tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/budget/"+name, `{"spec":`+bgStartSpec+`}`, core.HeaderReason, "test")
	}
	limits = tbNewKey(t, srv, `{"name":"acme-limits","role":"call","grants":["budget-limits:ai-allowance"]}`)
	agent = tbNewKey(t, srv, `{"name":"agent","role":"change"}`)
	app = tbNewKey(t, srv, `{"name":"app","role":"call"}`)
	return srv, limits, agent, app
}

// bgPatch sends PATCH /admin/v1/objects/budget/<name> with {"patch": patch} and a reason, as key.
func bgPatch(t *testing.T, srv *servertest.Server, key, name, patch string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "PATCH", "/admin/v1/objects/budget/"+name, `{"patch":`+patch+`}`, rolesAs(key, core.HeaderReason, "plan change")...)
}

// bgObject reads budget name as admin: its version and its spec as JSON.
func bgObject(t *testing.T, srv *servertest.Server, name string) (version int64, spec json.RawMessage) {
	t.Helper()
	var obj core.Object
	if err := json.Unmarshal(tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/objects/budget/"+name, ""), &obj); err != nil {
		t.Fatal(err)
	}
	return obj.Version, obj.Spec
}

// bgUnchanged fails when budget name is no longer at version and spec.
func bgUnchanged(t *testing.T, srv *servertest.Server, name string, version int64, spec json.RawMessage) {
	t.Helper()
	if v, s := bgObject(t, srv, name); v != version || !jsonEqual(t, s, spec) {
		t.Fatalf("budget %s changed: version %d spec %s, want version %d spec %s", name, v, s, version, spec)
	}
}

// The grant lets a call key set and remove its budget's bucket_limits through PATCH, and nothing else of it.
func TestBudgetGrantWritesBucketLimits(t *testing.T) {
	srv, limits, _, _ := bgStart(t)

	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/budget/ai-allowance", `{"patch":{"bucket_limits":{"acme":80}}}`,
		rolesAs(limits, core.HeaderReason, "plan change")...)
	_, spec := bgObject(t, srv, "ai-allowance")
	if v := decode(t, spec); at(v, "bucket_limits", "acme") != 80.0 || v["limit"] != 50.0 {
		t.Fatalf("after the patch: %s", spec)
	}

	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/budget/ai-allowance", `{"patch":{"bucket_limits":{"acme":null}}}`,
		rolesAs(limits, core.HeaderReason, "back to the default")...)
	_, spec = bgObject(t, srv, "ai-allowance")
	if v := decode(t, spec); at(v, "bucket_limits", "acme") != nil || v["limit"] != 50.0 {
		t.Fatalf("after the removal: %s", spec)
	}

	// Another field set to the value it already has is no change to it.
	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/budget/ai-allowance", `{"patch":{"limit":50,"bucket_limits":{"acme":75}}}`,
		rolesAs(limits, core.HeaderReason, "plan change")...)

	version, spec := bgObject(t, srv, "ai-allowance")
	for _, patch := range []string{`{"limit":60}`, `{"bucket_limits":{"acme":90},"note":"x"}`} {
		resp, body := bgPatch(t, srv, limits, "ai-allowance", patch)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to budget ai-allowance needs the admin role")
	}
	bgUnchanged(t, srv, "ai-allowance", version, spec)
}

// The grant names one budget: another budget is refused by the route's role.
func TestBudgetGrantRefusedOnOtherBudget(t *testing.T) {
	srv, limits, _, _ := bgStart(t)
	version, spec := bgObject(t, srv, "other")
	resp, body := bgPatch(t, srv, limits, "other", `{"bucket_limits":{"acme":80}}`)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the change role; the caller has call")
	bgUnchanged(t, srv, "other", version, spec)
}

// The grant opens PATCH only: PUT, DELETE and revert stay closed, for a call key and for a change key holding it.
func TestBudgetGrantRefusedOnOtherRoutes(t *testing.T) {
	srv, limits, _, _ := bgStart(t)
	limitsAgent := tbNewKey(t, srv, `{"name":"acme-limits-agent","role":"change","grants":["budget-limits:ai-allowance"]}`)
	version, spec := bgObject(t, srv, "ai-allowance")
	put := `{"spec":{"split_by":["tenant"],"limit":50,"bucket_limits":{"acme":80}}}`

	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/admin/v1/objects/budget/ai-allowance", put},
		{"DELETE", "/admin/v1/objects/budget/ai-allowance", ""},
		{"POST", "/admin/v1/objects/budget/ai-allowance/revert", ""},
	} {
		resp, body := srv.Do(t, c.method, c.path, c.body, rolesAs(limits, core.HeaderReason, "r")...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the change role; the caller has call")
	}

	// The grant names a budget, not a name: a group of the same name, which a change key may patch, stays closed.
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/group/ai-allowance", `{"spec":{}}`, core.HeaderReason, "test")
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/group/ai-allowance", `{"patch":{"owners":["acme"]}}`,
		rolesAs(limits, core.HeaderReason, "r")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the change role; the caller has call")
	if obj := tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/objects/group/ai-allowance", ""); at(decode(t, obj), "spec", "owners") != nil {
		t.Fatalf("group ai-allowance changed: %s", obj)
	}

	// A change key with the grant reaches the handlers, and the write rule refuses all but PATCH.
	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/budget/ai-allowance", `{"patch":{"bucket_limits":{"acme":60}}}`,
		rolesAs(limitsAgent, core.HeaderReason, "plan change")...)
	version, spec = bgObject(t, srv, "ai-allowance")
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/admin/v1/objects/budget/ai-allowance", put},
		{"DELETE", "/admin/v1/objects/budget/ai-allowance", ""},
		{"POST", "/admin/v1/objects/budget/ai-allowance/revert", ""},
	} {
		resp, body := srv.Do(t, c.method, c.path, c.body, rolesAs(limitsAgent, core.HeaderReason, "r")...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to budget ai-allowance needs the admin role")
	}
	bgUnchanged(t, srv, "ai-allowance", version, spec)
}

// bgRacer is a store whose next Put, once armed, first writes budget ai-allowance with limit 10: an admin write
// that lands between checkAdmin's read and the grant's write.
type bgRacer struct {
	core.Store
	armed atomic.Bool
}

func (s *bgRacer) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	if s.armed.CompareAndSwap(true, false) {
		if _, _, err := s.Store.Put(ctx, core.PutObject{Project: in.Project, Kind: core.KindBudget, Name: "ai-allowance",
			Spec: json.RawMessage(`{"split_by":["tenant"],"limit":10}`), Reason: "race", Actor: "racer", ActorKind: "system"}); err != nil {
			return nil, nil, err
		}
	}
	return s.Store.Put(ctx, in)
}

// The grant's write lands on the version its check read, or not at all. Aimed at the next version, it would land on
// an admin write made in between and put the old limit back, so it answers 409 before it writes. With no version
// sent, it is pinned to the one it read, and the admin's write in between stands.
func TestBudgetGrantHeldToTheVersionChecked(t *testing.T) {
	racer := &bgRacer{}
	srv, limits, _, _ := bgStart(t, func(p *api.Parts) { racer.Store, p.Store = p.Store, racer })
	patchAt := func(version int64) string {
		return fmt.Sprintf(`{"patch":{"bucket_limits":{"acme":80}},"expected_version":%d}`, version)
	}

	version, spec := bgObject(t, srv, "ai-allowance")
	racer.armed.Store(true)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/budget/ai-allowance", patchAt(version+1), rolesAs(limits, core.HeaderReason, "plan change")...)
	wantError(t, resp, body, http.StatusConflict, "conflict",
		fmt.Sprintf("budget ai-allowance is at version %d; the write expected version %d", version, version+1))
	bgUnchanged(t, srv, "ai-allowance", version, spec)
	racer.armed.Store(false)

	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/budget/ai-allowance", patchAt(version), rolesAs(limits, core.HeaderReason, "plan change")...)

	racer.armed.Store(true)
	resp, body = bgPatch(t, srv, limits, "ai-allowance", `{"bucket_limits":{"acme":90}}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	if racer.armed.Load() {
		t.Fatal("the admin write never landed")
	}
	if _, spec := bgObject(t, srv, "ai-allowance"); decode(t, spec)["limit"] != 10.0 || hasKey(decode(t, spec), "bucket_limits") {
		t.Fatalf("after the race: %s, want the admin's spec", spec)
	}
}

// Without the grant, setting bucket_limits stays an admin write: a change key reaches the write rule and is
// refused there, a call key is refused by the route's role.
func TestBudgetLimitsNeedTheGrant(t *testing.T) {
	srv, _, agent, app := bgStart(t)
	version, spec := bgObject(t, srv, "ai-allowance")
	resp, body := bgPatch(t, srv, agent, "ai-allowance", `{"bucket_limits":{"acme":80}}`)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to budget ai-allowance needs the admin role")
	resp, body = bgPatch(t, srv, app, "ai-allowance", `{"bucket_limits":{"acme":80}}`)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the change role; the caller has call")
	bgUnchanged(t, srv, "ai-allowance", version, spec)
}

// A key bound to a tenant cannot use the grant: the object routes stay closed to it.
func TestBudgetGrantRefusedForBoundKey(t *testing.T) {
	srv, _, _, _ := bgStart(t)
	bound := tbNewKey(t, srv, `{"name":"acme-bound","role":"call","tenant":"acme","grants":["budget-limits:ai-allowance"]}`)
	version, spec := bgObject(t, srv, "ai-allowance")
	resp, body := bgPatch(t, srv, bound, "ai-allowance", `{"bucket_limits":{"acme":80}}`)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")
	bgUnchanged(t, srv, "ai-allowance", version, spec)
}

// bobr set budget --patch as the grant's key writes the generic change row with the key as the actor, and a patch of
// another field exits 5 forbidden.
func TestBudgetGrantAudit(t *testing.T) {
	srv, limits, _, _ := bgStart(t)
	srv.Env["BOBR_KEY"] = limits
	defer func() { srv.Env["BOBR_KEY"] = srv.AdminKey }()

	if _, stderr, code := srv.CLI(t, "set", "budget", "ai-allowance", "--patch", `{"bucket_limits":{"acme":70}}`, "--reason", "plan change"); code != 0 {
		t.Fatalf("set budget --patch: exit %d, stderr %s", code, stderr)
	}
	for _, args := range [][]string{
		{"set", "budget", "ai-allowance", "--patch", `{"limit":60}`, "--reason", "r"},
		{"set", "budget", "other", "--patch", `{"bucket_limits":{"acme":5}}`, "--reason", "r"},
		{"delete", "budget", "ai-allowance", "--reason", "r"},
	} {
		if _, stderr, code := srv.CLI(t, args...); code != 5 || !strings.Contains(stderr, "forbidden") {
			t.Errorf("%v: exit %d, stderr %s; want exit 5 forbidden", args, code, stderr)
		}
	}

	var list struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/changes?kind=budget&name=ai-allowance", ""), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Changes) != 2 {
		t.Fatalf("changes of ai-allowance: %+v", list.Changes)
	}
	ch := list.Changes[0]
	if ch.Kind != core.KindBudget || ch.Actor != "acme-limits" || ch.ActorKind != "key" || ch.Reason != "plan change" {
		t.Fatalf("newest change: %+v", ch)
	}
	after, before := decode(t, ch.After), decode(t, ch.Before)
	if at(after, "bucket_limits", "acme") != 70.0 || after["limit"] != 50.0 || before["limit"] != 50.0 || hasKey(before, "bucket_limits") {
		t.Fatalf("newest change: before %s after %s", ch.Before, ch.After)
	}
}
