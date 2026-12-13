// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// A vendor order (settings.vendors) is checked when the object is written: every name must be in the route
// of the model the settings resolve to, at every level that can set one.
func TestVendorOrderIsCheckedAtWrite(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	must := func(in core.PutObject) {
		t.Helper()
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", in.Kind, in.Name, err)
		}
	}
	const route = `"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"b-1"}]}]`
	must(obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))
	must(obj(core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))
	must(obj(core.KindVendor, "fake-c", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))
	must(obj(core.KindModel, "small-1", `{"types":["chat"],`+route+`}`))
	must(obj(core.KindModel, "small-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-c","vendor_model":"c-1"}]}]}`))
	must(obj(core.KindGroup, "support", `{"settings":{"model":"small-1"}}`))
	must(obj(core.KindGroup, "loose", `{}`))

	const stray = "vendors names fake-c, which is not in the route of model small-1"
	for _, c := range []struct { // in order: the overrides name an operation written above them
		name string
		in   core.PutObject
		want string // "" means the write is accepted
	}{
		{"own model", obj(core.KindOperation, "a.own", `{"group":"support","type":"chat","settings":{"model":"small-1","vendors":["fake-b","fake-a"]}}`), ""},
		{"own model, stray", obj(core.KindOperation, "a.stray", `{"group":"support","type":"chat","settings":{"model":"small-1","vendors":["fake-c"]}}`), stray},
		{"group's model", obj(core.KindOperation, "a.group", `{"group":"support","type":"chat","settings":{"vendors":["fake-b"]}}`), ""},
		{"group's model, stray", obj(core.KindOperation, "a.gstray", `{"group":"support","type":"chat","settings":{"vendors":["fake-a","fake-c"]}}`), stray},
		{"own model beats group's", obj(core.KindOperation, "a.other", `{"group":"support","type":"chat","settings":{"model":"small-2","vendors":["fake-c"]}}`), ""},
		{"variant, stray", obj(core.KindOperation, "a.variant", `{"group":"support","type":"chat","variants":[
			{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"vendors":["fake-c"]}}]}`), stray},
		{"variant with its own model", obj(core.KindOperation, "a.vmodel", `{"group":"support","type":"chat","variants":[
			{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-2","vendors":["fake-c"]}}]}`), ""},
		{"group, stray", obj(core.KindGroup, "sales", `{"settings":{"model":"small-1","vendors":["fake-c"]}}`), stray},
		{"project defaults, stray", obj(core.KindSettings, "project", `{"defaults":{"model":"small-1","vendors":["fake-c"]}}`), stray},
		{"no model anywhere", obj(core.KindOperation, "b.loose", `{"group":"loose","type":"chat","settings":{"vendors":["fake-c"]}}`), ""},
		{"a model not registered yet", obj(core.KindOperation, "b.later", `{"group":"loose","type":"chat","settings":{"model":"small-9","vendors":["fake-c"]}}`),
			"operation b.later names model small-9, which does not exist"},
		{"override on an operation", obj(core.KindOverride, "o1", `{"operation":"a.own","tenant":"t1","settings":{"vendors":["fake-a"]}}`), ""},
		{"override, stray", obj(core.KindOverride, "o2", `{"operation":"a.own","tenant":"t1","settings":{"vendors":["fake-c"]}}`), stray},
		{"override on a group, stray", obj(core.KindOverride, "o3", `{"group":"support","tenant":"t1","settings":{"vendors":["fake-c"]}}`), stray},
	} {
		_, _, err := st.Put(ctx, c.in)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (!errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want ErrInvalid with %q", c.name, err, c.want)
		}
	}
	if _, err := st.GetObject(ctx, "demo", core.KindOperation, "a.stray"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a refused operation was stored: %v", err)
	}

	// A batch is checked against what it will leave: a model and the operation that orders its vendors may come together.
	_, _, err := st.PutMany(ctx, []core.PutObject{
		obj(core.KindOperation, "c.new", `{"group":"support","type":"chat","settings":{"model":"small-3","vendors":["fake-c","fake-a"]}}`),
		obj(core.KindModel, "small-3", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-3"},{"vendor":"fake-c","vendor_model":"c-3"}]}]}`),
	})
	if err != nil {
		t.Fatalf("a model and its operation in one batch: %v", err)
	}
	_, _, err = st.PutMany(ctx, []core.PutObject{
		obj(core.KindGroup, "support", `{"settings":{"model":"small-2"}}`),
		obj(core.KindOperation, "c.moved", `{"group":"support","type":"chat","settings":{"vendors":["fake-a"]}}`),
	})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "vendors names fake-a, which is not in the route of model small-2") {
		t.Fatalf("a batch that moves the group to another model: %v", err)
	}

	// A vendor order names sync entries only. A model with no sync entry is a resolve error, not a write
	// error: an operation on it that sets no vendor order is accepted.
	must(obj(core.KindModel, "lanes-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"},
		{"vendor":"fake-b","vendor_model":"b-1","lane":"batch"}]}]}`))
	must(obj(core.KindModel, "batch-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1","lane":"batch"}]}]}`))
	must(obj(core.KindOperation, "d.batch", `{"group":"support","type":"chat","settings":{"model":"batch-1"}}`))
	_, _, err = st.Put(ctx, obj(core.KindOperation, "d.lanes", `{"group":"support","type":"chat","settings":{"model":"lanes-1","vendors":["fake-b"]}}`))
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "vendors names fake-b, which is not in the sync route of model lanes-1") {
		t.Fatalf("a vendor order that names a batch entry: %v", err)
	}
}

// bobr itself may write: the actor kind "system" is accepted beside key and user.
func TestSystemActorKind(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	in := core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{}`),
		Reason: "scheduled price update", Actor: "bobr", ActorKind: "system"}
	_, ch, err := st.Put(ctx, in)
	if err != nil || ch.ActorKind != "system" {
		t.Fatalf("system write: %+v %v", ch, err)
	}
	in.Name, in.ActorKind = "sales", "robot"
	if _, _, err := st.Put(ctx, in); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "key, user or system") {
		t.Fatalf("unknown actor kind: %v", err)
	}
}

// The snapshot carries what a call needs beside the registry: the sealed secrets and the live keys by hash.
func TestSnapshotHoldsSecretsAndLiveKeys(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	if _, err := st.PutSecret(ctx, "demo", "fake-a", []byte("sealed-bytes"), audit); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutSecret(ctx, "other", "fake-z", []byte("not-demo's"), audit); err != nil {
		t.Fatal(err)
	}
	k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "ci", Role: core.RoleCall, Prefix: "bobr_ciprefx"}
	if _, err := st.CreateKey(ctx, k, "ci-hash", audit); err != nil {
		t.Fatal(err)
	}
	gone := core.APIKey{ID: core.NewID(), Project: "demo", Name: "old", Role: core.RoleCall, Prefix: "bobr_oldprfx"}
	if _, err := st.CreateKey(ctx, gone, "old-hash", audit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RevokeKey(ctx, "demo", gone.ID, audit); err != nil {
		t.Fatal(err)
	}

	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Secrets) != 1 || string(snap.Secrets["fake-a"]) != "sealed-bytes" {
		t.Fatalf("secrets = %q", snap.Secrets)
	}
	if got := snap.Keys["ci-hash"]; len(snap.Keys) != 2 || got.ID != k.ID || got.Role != core.RoleCall || got.Project != "demo" || got.RevokedAt != nil {
		t.Fatalf("keys = %+v", snap.Keys)
	}
	if _, ok := snap.Keys["hash-demo"]; !ok {
		t.Fatalf("the project's admin key is missing: %+v", snap.Keys)
	}
	if _, ok := snap.Keys["old-hash"]; ok {
		t.Fatal("a revoked key is in the snapshot")
	}
}

// TestTimeoutMSUpperBound: a model write, alone or in a batch, refuses a route vendor's timeout_ms above an hour,
// and a model stored with more before the bound still loads.
func TestTimeoutMSUpperBound(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	model := func(ms int) core.PutObject {
		return obj(core.KindModel, "small-1", fmt.Sprintf(
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1","timeout_ms":%d}]}]}`, ms))
	}
	if _, _, err := st.Put(ctx, obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, model(core.MaxTimeoutMS)); err != nil {
		t.Fatalf("timeout_ms of one hour: %v", err)
	}
	const want = "route[0].vendors[0].timeout_ms: must be <= 3600000 (one hour), got 3600001"
	if _, _, err := st.Put(ctx, model(core.MaxTimeoutMS+1)); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), want) {
		t.Fatalf("put: got %v, want ErrInvalid with %q", err, want)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{model(core.MaxTimeoutMS + 1)}); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), want) {
		t.Fatalf("put many: got %v, want ErrInvalid with %q", err, want)
	}

	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{route,0,vendors,0,timeout_ms}', '7200000')
		WHERE project = 'demo' AND kind = 'model' AND name = 'small-1'`); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := snap.Models["small-1"]; !ok || len(snap.Skipped) > 0 || m.Route[0].Vendors[0].TimeoutMS != 7200000 {
		t.Fatalf("a model stored with two hours: loaded %v, skipped %v, model %+v", ok, snap.Skipped, m)
	}
}

// TestStreamBoundsWriteCheck: a model write, alone or in a batch, refuses a route vendor's first_token_ms or idle_ms
// above an hour, and a first_token_ms at or above its timeout_ms; a model whose stored timeout_ms was later lowered
// under its first_token_ms still loads, with both values, and takes a write that carries them unchanged, such as a
// catalog price update, while a write that changes either to another such pair is still refused.
func TestStreamBoundsWriteCheck(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	model := func(entry string) core.PutObject {
		return obj(core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"`+entry+`}]}]}`)
	}
	if _, _, err := st.Put(ctx, obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{`,"first_token_ms":3600000,"idle_ms":3600000`, `,"timeout_ms":3001,"first_token_ms":3000`} {
		if _, _, err := st.Put(ctx, model(entry)); err != nil {
			t.Fatalf("%s: %v", entry, err)
		}
	}
	for _, c := range []struct{ entry, want string }{
		{`,"first_token_ms":3600001`, "route[0].vendors[0].first_token_ms: must be <= 3600000 (one hour), got 3600001"},
		{`,"idle_ms":3600001`, "route[0].vendors[0].idle_ms: must be <= 3600000 (one hour), got 3600001"},
		{`,"timeout_ms":3000,"first_token_ms":3000`, "route[0].vendors[0].first_token_ms: must be below timeout_ms (3000), which bounds the same wait, got 3000"},
		{`,"timeout_ms":2000,"first_token_ms":5000`, "route[0].vendors[0].first_token_ms: must be below timeout_ms (2000), which bounds the same wait, got 5000"},
	} {
		if _, _, err := st.Put(ctx, model(c.entry)); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("put %s: got %v, want ErrInvalid with %q", c.entry, err, c.want)
		}
		if _, _, err := st.PutMany(ctx, []core.PutObject{model(c.entry)}); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("put many %s: got %v, want ErrInvalid with %q", c.entry, err, c.want)
		}
	}

	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{route,0,vendors,0,timeout_ms}', '1000')
		WHERE project = 'demo' AND kind = 'model' AND name = 'small-1'`); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := snap.Models["small-1"]; !ok || len(snap.Skipped) > 0 || m.Route[0].Vendors[0].TimeoutMS != 1000 || m.Route[0].Vendors[0].FirstTokenMS != 3000 {
		t.Fatalf("a model stored with timeout_ms under first_token_ms: loaded %v, skipped %v, model %+v", ok, snap.Skipped, m)
	}

	priced := func(input int, entry string) core.PutObject {
		p := obj(core.KindModel, "small-1", fmt.Sprintf(`{"types":["chat"],"price":{"input":%d},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"%s}]}]}`, input, entry))
		p.ActorKind = "system"
		return p
	}
	if _, _, err := st.Put(ctx, priced(3, `,"timeout_ms":1000,"first_token_ms":3000`)); err != nil {
		t.Fatalf("a system write that changes only the price: %v", err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{priced(4, `,"timeout_ms":1000,"first_token_ms":3000`)}); err != nil {
		t.Fatalf("a batch that changes only the price: %v", err)
	}
	for _, c := range []struct{ entry, want string }{
		{`,"timeout_ms":1000,"first_token_ms":2000`, "first_token_ms: must be below timeout_ms (1000), which bounds the same wait, got 2000"},
		{`,"timeout_ms":2000,"first_token_ms":3000`, "first_token_ms: must be below timeout_ms (2000), which bounds the same wait, got 3000"},
	} {
		if _, _, err := st.Put(ctx, priced(5, c.entry)); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("stored timeout_ms 1000 and first_token_ms 3000, a write of %s: got %v, want ErrInvalid with %q", c.entry, err, c.want)
		}
	}
}

// TestFirstAnswerMSWriteCheck: a model write, alone or in a batch, refuses a route vendor's first_answer_ms above an
// hour, at or above its timeout_ms, or at or under its first_token_ms. A model stored with either pair out of order
// still loads, with its values, and takes a write that carries the pair unchanged, such as a catalog price update,
// while a write that changes the pair to another out of order is still refused.
func TestFirstAnswerMSWriteCheck(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	model := func(name string, input int, entry string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: core.KindModel, Name: name, Reason: "test", Actor: "admin", ActorKind: "key",
			Spec: json.RawMessage(fmt.Sprintf(`{"types":["chat"],"price":{"input":%d},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"%s}]}]}`, input, entry))}
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-a", Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{
		`,"first_answer_ms":3600000`,
		`,"timeout_ms":3001,"first_answer_ms":3000`,
		`,"first_token_ms":2999,"first_answer_ms":3000`,
		`,"timeout_ms":60000,"first_token_ms":1000,"first_answer_ms":3000,"idle_ms":15000`,
	} {
		if _, _, err := st.Put(ctx, model("small-1", 1, entry)); err != nil {
			t.Fatalf("%s: %v", entry, err)
		}
	}
	for _, c := range []struct{ entry, want string }{
		{`,"first_answer_ms":3600001`, "route[0].vendors[0].first_answer_ms: must be <= 3600000 (one hour), got 3600001"},
		{`,"timeout_ms":3000,"first_answer_ms":3000`, "route[0].vendors[0].first_answer_ms: must be below timeout_ms (3000), which bounds the same wait, got 3000"},
		{`,"timeout_ms":2000,"first_answer_ms":5000`, "route[0].vendors[0].first_answer_ms: must be below timeout_ms (2000), which bounds the same wait, got 5000"},
		{`,"first_token_ms":3000,"first_answer_ms":3000`, "route[0].vendors[0].first_token_ms: must be below first_answer_ms (3000), which ends the wait first, got 3000"},
		{`,"first_token_ms":5000,"first_answer_ms":2000`, "route[0].vendors[0].first_token_ms: must be below first_answer_ms (2000), which ends the wait first, got 5000"},
	} {
		if _, _, err := st.Put(ctx, model("small-1", 1, c.entry)); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("put %s: got %v, want ErrInvalid with %q", c.entry, err, c.want)
		}
		if _, _, err := st.PutMany(ctx, []core.PutObject{model("small-1", 1, c.entry)}); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("put many %s: got %v, want ErrInvalid with %q", c.entry, err, c.want)
		}
	}

	// small-1's timeout_ms lowered under its first_answer_ms, small-2's first_answer_ms under its first_token_ms.
	for _, c := range []struct{ name, entry, field, value string }{
		{"small-1", `,"timeout_ms":5000,"first_answer_ms":3000`, "timeout_ms", "1000"},
		{"small-2", `,"first_token_ms":1000,"first_answer_ms":3000`, "first_answer_ms", "500"},
	} {
		if _, _, err := st.Put(ctx, model(c.name, 1, c.entry)); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, ARRAY['route','0','vendors','0',$1::text], $2::jsonb)
			WHERE project = 'demo' AND kind = 'model' AND name = $3`, c.field, c.value, c.name); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := snap.Models["small-1"]; !ok || len(snap.Skipped) > 0 || m.Route[0].Vendors[0].TimeoutMS != 1000 || m.Route[0].Vendors[0].FirstAnswerMS != 3000 {
		t.Fatalf("a model stored with timeout_ms under first_answer_ms: loaded %v, skipped %v, model %+v", ok, snap.Skipped, m)
	}
	if m, ok := snap.Models["small-2"]; !ok || m.Route[0].Vendors[0].FirstTokenMS != 1000 || m.Route[0].Vendors[0].FirstAnswerMS != 500 {
		t.Fatalf("a model stored with first_answer_ms under first_token_ms: loaded %v, model %+v", ok, m)
	}

	kept := []core.PutObject{model("small-1", 3, `,"timeout_ms":1000,"first_answer_ms":3000`), model("small-2", 3, `,"first_token_ms":1000,"first_answer_ms":500`)}
	for _, p := range kept {
		p.ActorKind = "system"
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatalf("a system write of %s that changes only the price: %v", p.Name, err)
		}
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{model("small-1", 4, `,"timeout_ms":1000,"first_answer_ms":3000`),
		model("small-2", 4, `,"first_token_ms":1000,"first_answer_ms":500`)}); err != nil {
		t.Fatalf("a batch that changes only the prices: %v", err)
	}
	for _, c := range []struct{ name, entry, want string }{
		{"small-1", `,"timeout_ms":1000,"first_answer_ms":2000`, "first_answer_ms: must be below timeout_ms (1000), which bounds the same wait, got 2000"},
		{"small-1", `,"timeout_ms":2000,"first_answer_ms":3000`, "first_answer_ms: must be below timeout_ms (2000), which bounds the same wait, got 3000"},
		{"small-2", `,"first_token_ms":800,"first_answer_ms":500`, "first_token_ms: must be below first_answer_ms (500), which ends the wait first, got 800"},
		{"small-2", `,"first_token_ms":1000,"first_answer_ms":600`, "first_token_ms: must be below first_answer_ms (600), which ends the wait first, got 1000"},
	} {
		if _, _, err := st.Put(ctx, model(c.name, 5, c.entry)); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s stored out of order, a write of %s: got %v, want ErrInvalid with %q", c.name, c.entry, err, c.want)
		}
	}
}

// TestRetryMSUpperBound: a model write, alone or in a batch, refuses a route vendor's retry_ms above four minutes,
// so a call with no deadline ends its retries before a proxy's 300-second timeout, and a model stored with more before
// the bound still loads, with its value.
func TestRetryMSUpperBound(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	model := func(ms int) core.PutObject {
		return obj(core.KindModel, "small-1", fmt.Sprintf(
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1","on":{"server_error":"retry"},"retry_ms":%d}]}]}`, ms))
	}
	if _, _, err := st.Put(ctx, obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, model(core.MaxRetryMS)); err != nil {
		t.Fatalf("retry_ms of four minutes: %v", err)
	}
	const want = "route[0].vendors[0].retry_ms: must be <= 240000 (four minutes, under a proxy's 300-second timeout), got 240001"
	if _, _, err := st.Put(ctx, model(core.MaxRetryMS+1)); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), want) {
		t.Fatalf("put: got %v, want ErrInvalid with %q", err, want)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{model(3_600_000)}); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "retry_ms: must be <= 240000") {
		t.Fatalf("put many: got %v, want ErrInvalid for retry_ms", err)
	}

	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{route,0,vendors,0,retry_ms}', '3600000')
		WHERE project = 'demo' AND kind = 'model' AND name = 'small-1'`); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := snap.Models["small-1"]; !ok || len(snap.Skipped) > 0 || m.Route[0].Vendors[0].RetryMS != 3_600_000 {
		t.Fatalf("a model stored with one hour: loaded %v, skipped %v, model %+v", ok, snap.Skipped, m)
	}
}

// TestRetryMSBoundsOnlyAChange: the write bounds on retry_ms, above four minutes and from 1 to 5000 (a budget that
// makes no retry), refuse a value only where the write changes it: a new entry, or another value than the one stored
// for the entry. A model stored out of bounds before them takes any write that carries the stored value unchanged,
// alone or in a batch, whoever makes it.
func TestRetryMSBoundsOnlyAChange(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	model := func(ms, weight int, vendorModel, actorKind string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: core.KindModel, Name: "small-1", Spec: json.RawMessage(fmt.Sprintf(
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":%q,"weight":%d,"on":{"server_error":"retry"},"retry_ms":%d}]}]}`,
			vendorModel, weight, ms)), Reason: "test", Actor: "admin", ActorKind: actorKind}
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-a",
		Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	const low = "route[0].vendors[0].retry_ms: must be 0 or above 5000 (no retry starts with 5 s or less of it left), got "
	const high = "route[0].vendors[0].retry_ms: must be <= 240000 (four minutes, under a proxy's 300-second timeout), got "
	for _, c := range []struct {
		ms   int
		want string
	}{{1, low + "1"}, {3_000, low + "3000"}, {5_000, low + "5000"}, {240_001, high + "240001"}} {
		if _, _, err := st.Put(ctx, model(c.ms, 2, "a-1", "key")); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("a new model with retry_ms %d: got %v, want ErrInvalid with %q", c.ms, err, c.want)
		}
	}
	if _, _, err := st.Put(ctx, model(5_001, 2, "a-1", "key")); err != nil {
		t.Fatalf("retry_ms 5001: %v", err)
	}

	for _, stored := range []int{3_000, 300_000} {
		if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{route,0,vendors,0,retry_ms}', $1::jsonb)
			WHERE project = 'demo' AND kind = 'model' AND name = 'small-1'`, fmt.Sprint(stored)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.Put(ctx, model(stored, 3, "a-1", "system")); err != nil {
			t.Fatalf("stored %d, a system write that carries it: %v", stored, err)
		}
		if _, _, err := st.PutMany(ctx, []core.PutObject{model(stored, 4, "a-1", "key")}); err != nil {
			t.Fatalf("stored %d, a batch that carries it: %v", stored, err)
		}
		if _, _, err := st.Put(ctx, model(stored+1_000, 5, "a-1", "system")); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "retry_ms: must be") {
			t.Fatalf("stored %d, a write that changes it to %d: got %v, want ErrInvalid", stored, stored+1_000, err)
		}
		if _, _, err := st.Put(ctx, model(stored, 5, "a-2", "key")); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "retry_ms: must be") {
			t.Fatalf("stored %d, a write that sets it on another entry: got %v, want ErrInvalid", stored, err)
		}
	}
}
