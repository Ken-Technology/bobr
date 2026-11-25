// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// pickServer is bobr with acceptance step 2 registered, then: vendor fake-z, which claims zero data retention on
// the account; models alt-1 and byok-1 on fake-a, own-1 on fake-b, private-1 on fake-a then fake-z; operation
// support.pickable on small-1, whose callers may pick alt-1, and own-1 on their own key; and operation
// support.private on private-1, with no list.
func pickServer(t *testing.T) *servertest.Server {
	t.Helper()
	s := servertest.Start(t)
	s.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := s.Do(t, "PUT", "/admin/v1/objects/vendor/fake-z", `{"spec":{"adapter":"openai","base_url":"http://127.0.0.1:9/v1",`+
		`"privacy":{"zdr":"account","evidence":"assumed for this test, not proven"}}}`, "X-Bobr-Reason", "a vendor with a zdr claim")
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("put vendor fake-z: %d %s", resp.StatusCode, body)
	}
	s.MustCLI(t, "model", "add", "alt-1", "--tier", "fake-a")
	s.MustCLI(t, "model", "add", "byok-1", "--tier", "fake-a")
	s.MustCLI(t, "model", "add", "own-1", "--tier", "fake-b")
	s.MustCLI(t, "model", "add", "private-1", "--tier", "fake-a", "--tier", "fake-z")
	s.MustCLI(t, "op", "add", "support.pickable", "--group", "support", "--model", "small-1", "--pick", "alt-1", "--pick", "own-1=own-key")
	s.MustCLI(t, "op", "add", "support.private", "--group", "support", "--model", "private-1")
	return s
}

// resolvePick resolves a chat call to op for tenant with this pick through the server's full resolver chain, on
// the project's snapshot as it is now.
func resolvePick(t *testing.T, s *servertest.Server, op, tenant, pick string) (*core.Resolved, error) {
	t.Helper()
	ctx := context.Background()
	if err := s.Parts.Registry.Refresh(ctx, s.Project); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Parts.Registry.Snapshot(s.Project)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Parts.Resolver.Resolve(ctx, snap, core.ResolveInput{Project: s.Project, Operation: op, Type: core.TypeChat,
		Tenant: tenant, UnitKey: "u1", Pick: pick})
	if err != nil && res != nil {
		t.Errorf("%s pick %q: an error with an answer: %+v", op, pick, res)
	}
	return res, err
}

// wantPickRefusal checks that err is a 400 refusal of kind bad_request with this code and message.
func wantPickRefusal(t *testing.T, what string, err error, code, msg string) {
	t.Helper()
	var r *core.Refusal
	if !errors.As(err, &r) {
		t.Errorf("%s: %v, want a refusal", what, err)
		return
	}
	if r.Status != http.StatusBadRequest || r.Code != code || r.Kind != core.ErrBadRequest || r.Message != msg {
		t.Errorf("%s: %+v, want 400 %s %q", what, *r, code, msg)
	}
}

func TestAcceptanceStep8Resolver(t *testing.T) {
	s := pickServer(t)
	res, err := resolvePick(t, s, "support.pickable", "t1", "alt-1")
	if err != nil {
		t.Fatal(err)
	}
	if res.ModelName != "alt-1" || res.Picked != "alt-1" || res.Settings.Model != "alt-1" ||
		len(res.Model.Route) != 1 || res.Model.Route[0].Vendors[0].Vendor != "fake-a" {
		t.Errorf("pick alt-1: model %s picked %q settings model %s route %+v", res.ModelName, res.Picked, res.Settings.Model, res.Model.Route)
	}

	_, err = resolvePick(t, s, "support.pickable", "t1", "byok-1")
	wantPickRefusal(t, "pick byok-1", err, core.CodePickNotAllowed,
		"model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1")

	_, err = resolvePick(t, s, "support.private", "t1", "alt-1")
	wantPickRefusal(t, "pick alt-1 on support.private", err, core.CodePickNotAllowed, "operation support.private allows no picks")

	// With no pick, the operation's own model serves and nothing is picked.
	if res, err := resolvePick(t, s, "support.pickable", "t1", ""); err != nil || res.ModelName != "small-1" || res.Picked != "" {
		t.Errorf("no pick: %v, %+v", err, res)
	}

	// GET /admin/v1/resolve answers as a call would.
	for _, c := range []struct {
		query  string
		status int
		want   string
	}{
		{"operation=support.pickable&tenant=t1&pick=alt-1", http.StatusOK, `"picked":"alt-1"`},
		{"operation=support.pickable&tenant=t1&pick=byok-1", http.StatusBadRequest,
			`{"error":{"code":"pick_not_allowed","message":"model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1"}}`},
		{"operation=support.private&tenant=t1&pick=alt-1", http.StatusBadRequest,
			`{"error":{"code":"pick_not_allowed","message":"operation support.private allows no picks"}}`},
	} {
		resp, body := s.Do(t, "GET", "/admin/v1/resolve?"+c.query, "")
		if resp.StatusCode != c.status || !strings.Contains(string(body), c.want) {
			t.Errorf("resolve %s: %d %s, want %d with %s", c.query, resp.StatusCode, body, c.status, c.want)
		}
	}
}

func TestPickOverrideForcesModel(t *testing.T) {
	s := pickServer(t)
	s.MustCLI(t, "override", "add", "t9-pickable", "--tenant", "t9", "--op", "support.pickable", "--model", "alt-1", "--no-picks")

	_, err := resolvePick(t, s, "support.pickable", "t9", "small-1")
	wantPickRefusal(t, "pick small-1 for t9", err, core.CodePickNotAllowed, "operation support.pickable allows no picks")
	_, err = resolvePick(t, s, "support.pickable", "t9", "own-1")
	wantPickRefusal(t, "pick own-1 for t9", err, core.CodePickNotAllowed, "operation support.pickable allows no picks")

	res, err := resolvePick(t, s, "support.pickable", "t9", "")
	if err != nil || res.ModelName != "alt-1" || res.Picked != "" {
		t.Errorf("no pick for t9: %v, %+v", err, res)
	}
	// alt-1 is the own model there, so its pick is allowed and changes nothing.
	if res, err := resolvePick(t, s, "support.pickable", "t9", "alt-1"); err != nil || res.ModelName != "alt-1" || res.Picked != "alt-1" {
		t.Errorf("pick alt-1 for t9: %v, %+v", err, res)
	}
	// Another tenant keeps the operation's list.
	if res, err := resolvePick(t, s, "support.pickable", "t1", "alt-1"); err != nil || res.Picked != "alt-1" {
		t.Errorf("pick alt-1 for t1: %v, %+v", err, res)
	}
}

func TestPickNeverWeakensPrivacy(t *testing.T) {
	s := pickServer(t)
	s.MustCLI(t, "op", "add", "support.zdr", "--group", "support", "--model", "private-1", "--privacy", "zdr", "--pick", "alt-1")

	// With no pick, private-1 serves on fake-z, the vendor that meets the requirement.
	res, err := resolvePick(t, s, "support.zdr", "t1", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.ModelName != "private-1" || len(res.Model.Route) != 1 || res.Model.Route[0].Vendors[0].Vendor != "fake-z" {
		t.Fatalf("no pick: model %s route %+v", res.ModelName, res.Model.Route)
	}

	// alt-1's only vendor claims nothing: the call is refused, never moved back to private-1.
	res, err = resolvePick(t, s, "support.zdr", "t1", "alt-1")
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
		t.Fatalf("pick alt-1 under zdr: %v (%+v), want a vendor error of kind privacy", err, res)
	}
}

func TestPickOwnKeyFailsClosedUntilKeysBuilt(t *testing.T) {
	s := pickServer(t)
	_, err := resolvePick(t, s, "support.pickable", "acme", "own-1")
	wantPickRefusal(t, "own-1 before acme has a key", err, core.CodeTenantKeyRequired,
		"model own-1 runs only on the tenant's own key, and the tenant has none for fake-b")

	if _, err := s.Store.Pool().Exec(context.Background(), `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint,
		verified, mode, created_by) VALUES ('tk_01jbobrtestpickownkey00000', $1, 'acme', 'fake-b', $2, 'wxyz', 'ok', 'fallback', 'test')`,
		s.Project, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	// Refused by the key step while tenant keys are not built, or served on acme's key once they are: never on the
	// operator's key.
	res, err := resolvePick(t, s, "support.pickable", "acme", "own-1")
	if err == nil {
		if res.ModelName != "own-1" {
			t.Errorf("pick own-1 for acme: model %s", res.ModelName)
		}
		for _, tier := range res.Model.Route {
			for _, rv := range tier.Vendors {
				if rv.Credential == "" {
					t.Errorf("pick own-1 for acme runs on the operator's key: %+v", res.Model.Route)
				}
			}
		}
	}
	// Another tenant still has no key.
	_, err = resolvePick(t, s, "support.pickable", "t1", "own-1")
	wantPickRefusal(t, "own-1 for t1", err, core.CodeTenantKeyRequired,
		"model own-1 runs only on the tenant's own key, and the tenant has none for fake-b")
}

func TestPickListRefusedOnWrite(t *testing.T) {
	s := pickServer(t)
	_, stderr, code := s.CLI(t, "op", "set", "support.pickable", "--pick", "alt-9", "--reason", "pick a model that does not exist")
	if code == 0 || !strings.Contains(stderr, "settings.picks: model alt-9 is not registered") {
		t.Errorf("op set --pick alt-9: exit %d, %q", code, stderr)
	}
	resp, body := s.Do(t, "PUT", "/admin/v1/objects/operation/support.pickable",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1","picks":{"models":[{"model":"alt-1"},{"model":"alt-1"}]}}}}`,
		"X-Bobr-Reason", "a list with a model twice")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"code":"invalid"`) ||
		!strings.Contains(string(body), "model alt-1 is listed twice") {
		t.Errorf("a list with alt-1 twice: %d %s", resp.StatusCode, body)
	}
	// The operation keeps its list: picks of alt-1 still serve.
	if res, err := resolvePick(t, s, "support.pickable", "t1", "alt-1"); err != nil || res.Picked != "alt-1" {
		t.Errorf("pick alt-1 after the refused writes: %v, %+v", err, res)
	}
}
