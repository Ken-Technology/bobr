// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// privTestAdapter is an adapter registered for these tests that never declares it sends a request claim's fields.
// The real adapters, openai and anthropic, both declare it, so a request claim the store must refuse needs one.
const privTestAdapter = "x-privacy-test"

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: privTestAdapter, Types: []core.OperationType{core.TypeChat}})
}

// privStore is a store with project demo and the registry of the privacy acceptance steps: vendors fake-a (no
// claims), fake-z (zdr and no-training on the account, eu-west-1) and fake-r (zdr and no-training on request, us);
// models private-1 (fake-a, fake-z), mixed-1 (fake-a, fake-r) and alt-1 (fake-a); operations support.private
// (private-1, requires zdr) and support.mixed (mixed-1) in group support.
func privStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for _, p := range []core.PutObject{
		privPut(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		privPut(core.KindVendor, "fake-z", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1",`+
			`"privacy":{"zdr":"account","no_training":"account","regions":["eu-west-1"],"evidence":"test DPA"}}`),
		privPut(core.KindVendor, "fake-r", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1",`+
			`"privacy":{"zdr":"request","no_training":"request","regions":["us"],"request":{"body":{"zdr":true}}}}`),
		privPut(core.KindModel, "private-1", privModel("fake-a", "fake-z")),
		privPut(core.KindModel, "mixed-1", privModel("fake-a", "fake-r")),
		privPut(core.KindModel, "alt-1", privModel("fake-a")),
		privPut(core.KindGroup, "support", `{}`),
		privPut(core.KindOperation, "support.private", `{"group":"support","type":"chat","settings":{"model":"private-1","privacy":{"zdr":true}}}`),
		privPut(core.KindOperation, "support.mixed", `{"group":"support","type":"chat","settings":{"model":"mixed-1"}}`),
	} {
		if _, _, err := st.Put(context.Background(), p); err != nil {
			t.Fatalf("put %s %s: %v", p.Kind, p.Name, err)
		}
	}
	return st
}

func privPut(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

// privModel is a chat model with one tier per vendor.
func privModel(vendors ...string) string {
	var tiers []string
	for _, v := range vendors {
		tiers = append(tiers, `{"vendors":[{"vendor":"`+v+`","vendor_model":"`+v+`-m"}]}`)
	}
	return `{"types":["chat"],"route":[` + strings.Join(tiers, ",") + `]}`
}

// changeCount is the number of change rows of project demo.
func changeCount(t *testing.T, st *store.PG) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM registry_changes WHERE project = 'demo'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// wantRefused checks err is ErrInvalid with message want, and that the write changed nothing: no change row,
// and the object still at its version.
func wantRefused(t *testing.T, st *store.PG, err error, want string, changes int, kind core.Kind, name string, version int64) {
	t.Helper()
	if !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("got %v\nwant invalid %q", err, want)
	}
	if n := changeCount(t, st); n != changes {
		t.Errorf("the refused write left %d change rows, want %d", n, changes)
	}
	obj, err := st.GetObject(context.Background(), "demo", kind, name)
	switch {
	case version == 0 && !errors.Is(err, core.ErrNotFound):
		t.Errorf("%s %s exists after a refused write: %v", kind, name, err)
	case version > 0 && (err != nil || obj.Version != version):
		t.Errorf("%s %s after a refused write: %+v %v, want version %d", kind, name, obj, err, version)
	}
}

func TestPrivacyWriteRefusesUnmetModel(t *testing.T) {
	ctx := context.Background()
	st := privStore(t)
	before, changes := int64(1), changeCount(t, st)
	_, _, err := st.Put(ctx, privPut(core.KindOperation, "support.private",
		`{"group":"support","type":"chat","settings":{"model":"alt-1","privacy":{"zdr":true}}}`))
	wantRefused(t, st, err, "operation support.private requires zdr; model alt-1 has no vendor that meets it: fake-a (zdr: not declared)",
		changes, core.KindOperation, "support.private", before)

	// A dry run is refused the same way.
	p := privPut(core.KindOperation, "support.private", `{"group":"support","type":"chat","settings":{"model":"alt-1","privacy":{"zdr":true}}}`)
	p.DryRun = true
	if _, _, err := st.Put(ctx, p); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a dry run: %v", err)
	}
	// A variant's own requirement names the variant; reasons list each route entry.
	_, _, err = st.Put(ctx, privPut(core.KindOperation, "support.mixed",
		`{"group":"support","type":"chat","settings":{"model":"mixed-1"},"variants":[{"name":"a","weight":1},{"name":"b","weight":1,"settings":{"privacy":{"regions":["eu"]}}}]}`))
	wantRefused(t, st, err, "variant support.mixed/b requires region=eu; model mixed-1 has no vendor that meets it: "+
		"fake-a (region: none declared), fake-r (region: us is not in eu)", changes, core.KindOperation, "support.mixed", 1)

	// Tightening where a vendor still meets it is fine: fake-r meets no-training on request.
	if _, _, err := st.Put(ctx, privPut(core.KindOperation, "support.mixed",
		`{"group":"support","type":"chat","settings":{"model":"mixed-1","privacy":{"no_training":true}}}`)); err != nil {
		t.Fatalf("no-training on mixed-1: %v", err)
	}
	// An override is not checked here: it fails closed per call.
	if _, _, err := st.Put(ctx, privPut(core.KindOverride, "eu-tenant", `{"tenant":"t-eu","settings":{"privacy":{"regions":["eu"]}}}`)); err != nil {
		t.Fatalf("a project-wide override no vendor of support.mixed meets: %v", err)
	}
}

func TestPrivacyWriteRefusesVendorChange(t *testing.T) {
	ctx := context.Background()
	st := privStore(t)
	changes := changeCount(t, st)
	_, _, err := st.Put(ctx, privPut(core.KindVendor, "fake-z",
		`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","privacy":{"no_training":"account","regions":["eu-west-1"],"evidence":"test DPA"}}`))
	wantRefused(t, st, err, "operation support.private requires zdr; model private-1 has no vendor that meets it: "+
		"fake-a (zdr: not declared), fake-z (zdr: not declared)", changes, core.KindVendor, "fake-z", 1)

	// The same through the model: a route entry's own claims replace its vendor's.
	_, _, err = st.Put(ctx, privPut(core.KindModel, "private-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a"}]},`+
		`{"vendors":[{"vendor":"fake-z","vendor_model":"z","privacy":{"no_training":"account","evidence":"x"}}]}]}`))
	wantRefused(t, st, err, "operation support.private requires zdr; model private-1 has no vendor that meets it: "+
		"fake-a (zdr: not declared), fake-z (zdr: not declared)", changes, core.KindModel, "private-1", 1)

	// A vendor order that leaves out the only vendor that meets it.
	_, _, err = st.Put(ctx, privPut(core.KindOperation, "support.private",
		`{"group":"support","type":"chat","settings":{"model":"private-1","vendors":["fake-a"],"privacy":{"zdr":true}}}`))
	wantRefused(t, st, err, "operation support.private requires zdr; model private-1 has no vendor that meets it: fake-a (zdr: not declared)",
		changes, core.KindOperation, "support.private", 1)
}

func TestPrivacyWriteAllowsUnrelated(t *testing.T) {
	ctx := context.Background()
	st := privStore(t)
	// An operation already unmet, written before the check existed.
	if _, err := st.Pool().Exec(ctx, `INSERT INTO registry_objects (project, kind, name, version, spec, updated_by)
		VALUES ('demo', 'operation', 'support.old', 1, '{"group":"support","type":"chat","settings":{"model":"alt-1","privacy":{"zdr":true}}}', 'test')`); err != nil {
		t.Fatal(err)
	}
	for _, p := range []core.PutObject{
		privPut(core.KindOperation, "support.mixed", `{"group":"support","type":"chat","settings":{"model":"mixed-1","max_tokens":5}}`),
		privPut(core.KindGroup, "support", `{"settings":{"max_tokens":9}}`),
		privPut(core.KindModel, "alt-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-2"}]}]}`),
		// Its own write, when it changes nothing about the problem, passes too.
		privPut(core.KindOperation, "support.old", `{"group":"support","type":"chat","settings":{"model":"alt-1","max_tokens":5,"privacy":{"zdr":true}}}`),
	} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Errorf("put %s %s with support.old unmet: %v", p.Kind, p.Name, err)
		}
	}
	// A new requirement on it is a new problem.
	_, _, err := st.Put(ctx, privPut(core.KindOperation, "support.old",
		`{"group":"support","type":"chat","settings":{"model":"alt-1","privacy":{"zdr":true,"no_training":true}}}`))
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "operation support.old requires zdr, no-training") {
		t.Errorf("a new requirement on support.old: %v", err)
	}
}

func TestPrivacyWriteRefusesRequestClaimOnUndeclaredAdapter(t *testing.T) {
	ctx := context.Background()
	st := privStore(t)
	changes := changeCount(t, st)
	// A vendor on the test adapter: a request claim on it is refused, an account claim is not.
	_, _, err := st.Put(ctx, privPut(core.KindVendor, "fake-x", `{"adapter":"`+privTestAdapter+`","base_url":"http://127.0.0.1:9/v1",`+
		`"privacy":{"zdr":"request","request":{"headers":{"X-Retention":"none"}}}}`))
	wantRefused(t, st, err, "vendor fake-x: a request claim needs adapter "+privTestAdapter+" to send request fields, and it does not declare that",
		changes, core.KindVendor, "fake-x", 0)
	if _, _, err := st.Put(ctx, privPut(core.KindVendor, "fake-x", `{"adapter":"`+privTestAdapter+`","base_url":"http://127.0.0.1:9/v1",`+
		`"privacy":{"zdr":"account","evidence":"test DPA"}}`)); err != nil {
		t.Fatalf("an account claim on the test adapter: %v", err)
	}
	// A route entry's own request claim on that vendor is refused with its model.
	changes = changeCount(t, st)
	_, _, err = st.Put(ctx, privPut(core.KindModel, "x-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-x","vendor_model":"x",`+
		`"privacy":{"no_training":"request","request":{"body":{"store":false}}}}]}]}`))
	wantRefused(t, st, err, "model x-1, vendor fake-x: a request claim needs adapter "+privTestAdapter+" to send request fields, and it does not declare that",
		changes, core.KindModel, "x-1", 0)
	// Moving a vendor that holds a request claim to the test adapter is refused too.
	_, _, err = st.Put(ctx, privPut(core.KindVendor, "fake-r", `{"adapter":"`+privTestAdapter+`","base_url":"http://127.0.0.1:9/v1",`+
		`"privacy":{"zdr":"request","no_training":"request","regions":["us"],"request":{"body":{"zdr":true}}}}`))
	wantRefused(t, st, err, "vendor fake-r: a request claim needs adapter "+privTestAdapter+" to send request fields, and it does not declare that",
		changes, core.KindVendor, "fake-r", 1)
}

func TestPrivacyWriteGroupAndSettings(t *testing.T) {
	ctx := context.Background()
	st := privStore(t)
	changes := changeCount(t, st)
	_, _, err := st.Put(ctx, privPut(core.KindGroup, "support", `{"settings":{"privacy":{"regions":["eu"]}}}`))
	wantRefused(t, st, err, "operation support.mixed requires region=eu; model mixed-1 has no vendor that meets it: "+
		"fake-a (region: none declared), fake-r (region: us is not in eu)", changes, core.KindGroup, "support", 1)

	_, _, err = st.Put(ctx, privPut(core.KindSettings, "project", `{"defaults":{"privacy":{"regions":["eu"]}}}`))
	if want := "operation support.mixed requires region=eu; model mixed-1 has no vendor that meets it: " +
		"fake-a (region: none declared), fake-r (region: us is not in eu)"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("a project requirement:\n got %v\nwant invalid %q", err, want)
	}
	if n := changeCount(t, st); n != changes {
		t.Errorf("the refused settings write left %d change rows, want %d", n, changes)
	}

	// One batch that fixes the route and adds the requirement passes: fake-z is in eu-west-1.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		privPut(core.KindModel, "mixed-1", privModel("fake-z", "fake-r")),
		privPut(core.KindGroup, "support", `{"settings":{"privacy":{"regions":["eu"]}}}`),
	}); err != nil {
		t.Fatalf("a batch that fixes the route and adds the requirement: %v", err)
	}
	// The same requirement alone, on a route that cannot meet it, is refused in a batch too, and writes nothing.
	changes = changeCount(t, st)
	_, _, err = st.PutMany(ctx, []core.PutObject{
		privPut(core.KindOperation, "support.mixed", `{"group":"support","type":"chat","settings":{"model":"alt-1"}}`),
		privPut(core.KindModel, "alt-2", privModel("fake-a")),
	})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "operation support.mixed requires region=eu; model alt-1") {
		t.Fatalf("a batch that moves support.mixed off eu: %v", err)
	}
	if n := changeCount(t, st); n != changes {
		t.Errorf("the refused batch left %d change rows, want %d", n, changes)
	}
}

// TestPrivacyWriteLoosenNeedsAdmin: a write by a caller below admin that moves an operation out of a group that
// requires zdr, or deletes it, is ErrForbidden and writes nothing. The admin's and bobr's own writes go through.
func TestPrivacyWriteLoosenNeedsAdmin(t *testing.T) {
	ctx := context.Background()
	st := privStore(t)
	for _, p := range []core.PutObject{
		privPut(core.KindGroup, "support", `{"settings":{"privacy":{"zdr":true}}}`),
		privPut(core.KindGroup, "misc", `{}`),
	} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatalf("put %s %s: %v", p.Kind, p.Name, err)
		}
	}
	as := func(role core.Role4Key, p core.PutObject) core.PutObject {
		p.ActorRole = role
		return p
	}
	move := privPut(core.KindOperation, "support.mixed", `{"group":"misc","type":"chat","settings":{"model":"mixed-1"}}`)
	del := privPut(core.KindOperation, "support.mixed", ``)
	del.Delete = true

	changes := changeCount(t, st)
	const want = "this change to operation support.mixed needs the admin role"
	for _, p := range []core.PutObject{as(core.RoleChange, move), as(core.RoleChange, del)} {
		_, _, err := st.Put(ctx, p)
		if !errors.Is(err, core.ErrForbidden) || err.Error() != want {
			t.Errorf("a change key's write (delete %v): %v, want forbidden %q", p.Delete, err, want)
		}
		if _, _, err := st.PutMany(ctx, []core.PutObject{p}); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("a change key's batch (delete %v): %v, want forbidden", p.Delete, err)
		}
	}
	if n := changeCount(t, st); n != changes {
		t.Errorf("the refused writes left %d change rows, want %d", n, changes)
	}
	if obj, err := st.GetObject(ctx, "demo", core.KindOperation, "support.mixed"); err != nil || obj.Version != 1 {
		t.Fatalf("support.mixed after the refusals: %+v %v", obj, err)
	}

	// The admin may move it, and bobr's own write (no role) may move it back.
	if _, _, err := st.Put(ctx, as(core.RoleAdmin, move)); err != nil {
		t.Fatalf("the admin moves support.mixed: %v", err)
	}
	back := privPut(core.KindOperation, "support.mixed", `{"group":"support","type":"chat","settings":{"model":"mixed-1"}}`)
	if _, _, err := st.Put(ctx, back); err != nil {
		t.Fatalf("a write with no role moves support.mixed back: %v", err)
	}
	// A change key may tighten; the admin may delete.
	if _, _, err := st.Put(ctx, as(core.RoleChange, privPut(core.KindOperation, "support.mixed",
		`{"group":"support","type":"chat","settings":{"model":"mixed-1","privacy":{"no_training":true}}}`))); err != nil {
		t.Fatalf("a change key tightens support.mixed: %v", err)
	}
	if _, _, err := st.Put(ctx, as(core.RoleAdmin, del)); err != nil {
		t.Fatalf("the admin deletes support.mixed: %v", err)
	}
}
