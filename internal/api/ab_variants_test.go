// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// variantsPath is the add route of operation support.reply; variantPath is one variant's route.
const variantsPath = "/admin/v1/operations/support.reply/variants"

func variantPath(name string) string { return variantsPath + "/" + name }

// variantSlice is the slice on one fake vendor plus model small-2 on fake-a, and a change key.
func variantSlice(t *testing.T, tweaks ...func(*api.Parts)) (srv *servertest.Server, change string) {
	t.Helper()
	srv = servertest.Start(t, tweaks...)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "small-2", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-small"}]}]}`)
	change, _ = rolesNewKey(t, srv, "changer", core.RoleChange)
	return srv, change
}

// variantDo sends one request as key (rolesAs) with X-Bobr-Reason: test, then header, and returns the status and
// decoded body.
func variantDo(t *testing.T, srv *servertest.Server, key, method, path, body string, header ...string) (int, map[string]any) {
	t.Helper()
	resp, raw := srv.Do(t, method, path, body, rolesAs(key, append([]string{core.HeaderReason, "test"}, header...)...)...)
	return resp.StatusCode, decode(t, raw)
}

// variantOK runs variantDo and fails unless it answers 200; it returns the ABWriteResult.
func variantOK(t *testing.T, srv *servertest.Server, key, method, path, body string) abWrite {
	t.Helper()
	status, v := variantDo(t, srv, key, method, path, body)
	if status != http.StatusOK {
		t.Fatalf("%s %s %s: %d %v", method, path, body, status, v)
	}
	return abWriteOf(t, v)
}

// storedOp reads operation support.reply from the database.
func storedOp(t *testing.T, srv *servertest.Server) (*core.Object, core.OperationSpec) {
	t.Helper()
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	return obj, spec
}

// opChanges returns the change rows of operation support.reply, newest first.
func opChanges(t *testing.T, srv *servertest.Server) []core.Change {
	t.Helper()
	chs, err := srv.Store.ListChanges(context.Background(), "demo", core.KindOperation, "support.reply", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return chs
}

// wantOneChange checks that w holds one real change of support.reply with reason test, and that it is the newest
// of the n+1 change rows the operation now has.
func wantOneChange(t *testing.T, srv *servertest.Server, w abWrite, n int) {
	t.Helper()
	chs := opChanges(t, srv)
	if len(w.Changes) != 1 || len(w.Objects) != 1 || w.Changes[0].ID == 0 || w.Changes[0].Kind != core.KindOperation ||
		w.Changes[0].Name != "support.reply" || w.Changes[0].Reason != "test" {
		t.Fatalf("the write answered %+v, want one change of operation support.reply with reason test", w.Changes)
	}
	if len(chs) != n+1 || chs[0].ID != w.Changes[0].ID || chs[0].Reason != "test" {
		t.Fatalf("operation support.reply has %d change rows (newest %+v), want %d, the newest %d", len(chs), chs[0], n+1, w.Changes[0].ID)
	}
}

func float(f float64) *float64 { return &f }

func TestAddVariant(t *testing.T) {
	srv, change := variantSlice(t)
	n := len(opChanges(t, srv))
	w := variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise","settings":{"model":"small-2","max_tokens":256}}`)
	wantOneChange(t, srv, w, n)
	if chs := opChanges(t, srv); chs[0].Actor != "changer" {
		t.Errorf("the change's actor is %q, want changer", chs[0].Actor)
	}
	_, spec := storedOp(t, srv)
	want := []core.Variant{{Name: "default", Weight: 100}, {Name: "concise", Settings: core.Settings{Model: "small-2", MaxTokens: 256}}}
	if !reflect.DeepEqual(spec.Variants, want) {
		t.Fatalf("variants = %+v, want %+v", spec.Variants, want)
	}
	if spec.Settings.Model != "small-1" || spec.Settings.MaxTokens != 512 || spec.Group != "support" {
		t.Errorf("the rest of the operation changed: %+v", spec)
	}

	status, v := variantDo(t, srv, change, "POST", variantsPath, `{"name":"concise","settings":{"model":"small-2","max_tokens":256}}`)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "operation support.reply already has variant concise")
	if got := len(opChanges(t, srv)); got != n+1 {
		t.Errorf("the refused add wrote a change: %d rows, want %d", got, n+1)
	}
}

func TestAddVariantRefused(t *testing.T) {
	srv, change := variantSlice(t)
	last := lastChange(t, srv)
	for _, tc := range []struct {
		path, body string
		status     int
		code       string
	}{
		{variantsPath, `{"name":"Concise!"}`, http.StatusBadRequest, "invalid"},
		{variantsPath, `{"name":"concise","weight":-1}`, http.StatusBadRequest, "invalid"},
		{variantsPath, `{"name":"concise","settings":{"model":"nope"}}`, http.StatusBadRequest, "invalid"},
		{"/admin/v1/operations/nope/variants", `{"name":"concise"}`, http.StatusNotFound, "not_found"},
		{variantsPath, `{"name":"concise","colour":"red"}`, http.StatusBadRequest, "invalid"},
		{variantsPath, `{"name":"concise","settings":{"modle":"small-2"}}`, http.StatusBadRequest, "invalid"},
	} {
		status, v := variantDo(t, srv, change, "POST", tc.path, tc.body)
		if status != tc.status || at(v, "error", "code") != tc.code {
			t.Errorf("POST %s %s: %d %v, want %d %s", tc.path, tc.body, status, v, tc.status, tc.code)
		}
	}
	if got := lastChange(t, srv); got != last {
		t.Errorf("a refused add wrote change %d", got)
	}
}

func TestSetVariant(t *testing.T) {
	srv, change := variantSlice(t)
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise","settings":{"model":"small-2","max_tokens":256,"temperature":0.5}}`)
	concise := func() core.Variant {
		t.Helper()
		_, spec := storedOp(t, srv)
		for _, v := range spec.Variants {
			if v.Name == "concise" {
				return v
			}
		}
		t.Fatalf("no variant concise in %+v", spec.Variants)
		return core.Variant{}
	}

	n := len(opChanges(t, srv))
	wantOneChange(t, srv, variantOK(t, srv, change, "PATCH", variantPath("concise"), `{"weight":10}`), n)
	want := core.Variant{Name: "concise", Weight: 10, Settings: core.Settings{Model: "small-2", MaxTokens: 256, Temperature: float(0.5)}}
	if got := concise(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after weight 10: %+v, want %+v", got, want)
	}

	wantOneChange(t, srv, variantOK(t, srv, change, "PATCH", variantPath("concise"), `{"settings":{"max_tokens":128}}`), n+1)
	want.Settings.MaxTokens = 128
	if got := concise(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after max_tokens 128: %+v, want %+v", got, want)
	}

	wantOneChange(t, srv, variantOK(t, srv, change, "PATCH", variantPath("concise"), `{"settings":{"temperature":null}}`), n+2)
	want.Settings.Temperature = nil
	if got := concise(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after temperature null: %+v, want %+v", got, want)
	}

	last := lastChange(t, srv)
	status, v := variantDo(t, srv, change, "PATCH", variantPath("concise"), `{}`)
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "give weight or settings")
	status, v = variantDo(t, srv, change, "PATCH", variantPath("nope"), `{"weight":1}`)
	wantPrefix(t, status, v, http.StatusNotFound, "not_found", "operation support.reply has no variant nope")
	for _, body := range []string{`{"settings":{"modle":"x"}}`, `{"weight":-1}`, `{"settings":null}`, `{"settings":[1]}`} {
		status, v = variantDo(t, srv, change, "PATCH", variantPath("concise"), body)
		if status != http.StatusBadRequest || at(v, "error", "code") != "invalid" {
			t.Errorf("PATCH %s: %d %v, want 400 invalid", body, status, v)
		}
	}
	if got := lastChange(t, srv); got != last {
		t.Errorf("a refused set wrote change %d", got)
	}
}

func TestSetVariantNoChange(t *testing.T) {
	srv, change := variantSlice(t)
	noChange := func(name, body string) {
		t.Helper()
		last := lastChange(t, srv)
		resp, raw := srv.Do(t, "PATCH", variantPath(name), body, "Authorization", "Bearer "+change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1")
		if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"objects":[],"changes":[]}` {
			t.Fatalf("PATCH %s %s: %d %s, want 200 with no objects and no changes", name, body, resp.StatusCode, raw)
		}
		if got := lastChange(t, srv); got != last {
			t.Fatalf("PATCH %s %s wrote change %d", name, body, got)
		}
	}
	// The operation has no variants, so it runs default at 100: setting that is no change, and leaves the list empty.
	noChange("default", `{"weight":100}`)
	if _, spec := storedOp(t, srv); len(spec.Variants) != 0 {
		t.Fatalf("variants = %+v, want none", spec.Variants)
	}
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise","settings":{"model":"small-2"}}`)
	noChange("concise", `{"weight":0}`)
	noChange("concise", `{"settings":{"model":"small-2"}}`)
}

// variantStaleStore answers GetObject of operation stale.Name with stale once it is set, as if another write
// landed between the read and the write.
type variantStaleStore struct {
	core.Store
	mu    sync.Mutex
	stale *core.Object
}

func (s *variantStaleStore) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	s.mu.Lock()
	stale := s.stale
	s.mu.Unlock()
	if stale != nil && kind == core.KindOperation && name == stale.Name {
		c := *stale
		return &c, nil
	}
	return s.Store.GetObject(ctx, project, kind, name)
}

func TestSetVariantStaleVersion(t *testing.T) {
	st := &variantStaleStore{}
	srv, change := variantSlice(t, func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	spec := `{"group":"support","type":"chat","settings":{"model":"small-1","max_tokens":%d},` +
		`"variants":[{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"model":"small-2"}}]}`
	put(t, srv, "operation", "support.reply", strings.Replace(spec, "%d", "512", 1))
	read, _ := storedOp(t, srv)
	put(t, srv, "operation", "support.reply", strings.Replace(spec, "%d", "600", 1))

	st.mu.Lock()
	st.stale = read
	st.mu.Unlock()
	last := lastChange(t, srv)
	status, v := variantDo(t, srv, change, "PATCH", variantPath("concise"), `{"weight":20}`)
	if status != http.StatusConflict || at(v, "error", "code") != "conflict" {
		t.Fatalf("a write on a stale read: %d %v, want 409 conflict", status, v)
	}
	if got := lastChange(t, srv); got != last {
		t.Errorf("the stale write wrote change %d", got)
	}
	if _, now := storedOp(t, srv); now.Variants[1].Weight != 0 || now.Settings.MaxTokens != 600 {
		t.Errorf("the operation is now %+v, want concise at 0 and max_tokens 600", now)
	}
}

func TestVariantBodyFields(t *testing.T) {
	srv, change := variantSlice(t)
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise"}`)
	last := lastChange(t, srv)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", variantsPath, `{"name":"spare","weight":0,"expected_version":1}`},
		{"PATCH", variantPath("concise"), `{"weight":1,"expected_version":1}`},
	} {
		status, v := variantDo(t, srv, change, tc.method, tc.path, tc.body)
		if status != http.StatusBadRequest || at(v, "error", "code") != "invalid" {
			t.Errorf("%s %s: %d %v, want 400 invalid", tc.method, tc.body, status, v)
		}
	}
	if got := lastChange(t, srv); got != last {
		t.Errorf("a refused body wrote change %d", got)
	}
}

func TestVariantDryRun(t *testing.T) {
	srv, change := variantSlice(t)
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise","settings":{"model":"small-2"}}`)
	before, _ := storedOp(t, srv)
	last := lastChange(t, srv)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", variantsPath + "?dry_run=true", `{"name":"spare"}`},
		{"PATCH", variantPath("concise") + "?dry_run=true", `{"weight":10}`},
		{"DELETE", variantPath("concise") + "?dry_run=true", ""},
	} {
		w := variantOK(t, srv, change, tc.method, tc.path, tc.body)
		if len(w.Changes) != 1 || w.Changes[0].ID != 0 || w.Changes[0].Kind != core.KindOperation || len(w.Objects) != 1 {
			t.Errorf("%s %s: %+v, want one change with id 0", tc.method, tc.path, w)
		}
	}
	after, _ := storedOp(t, srv)
	if got := lastChange(t, srv); got != last || after.Version != before.Version || string(after.Spec) != string(before.Spec) {
		t.Errorf("a dry run wrote: change %d (was %d), version %d (was %d)", got, last, after.Version, before.Version)
	}
}

func TestVariantNeedsAdmin(t *testing.T) {
	srv, change := variantSlice(t)
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise"}`)
	last := lastChange(t, srv)
	status, v := variantDo(t, srv, change, "PATCH", variantPath("concise"), `{"settings":{"capture":true}}`)
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")
	status, v = variantDo(t, srv, change, "POST", variantsPath, `{"name":"spare","settings":{"capture":false}}`)
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")
	if got := lastChange(t, srv); got != last {
		t.Fatalf("a refused write wrote change %d", got)
	}

	variantOK(t, srv, srv.AdminKey, "PATCH", variantPath("concise"), `{"settings":{"capture":true}}`)
	if _, spec := storedOp(t, srv); spec.Variants[1].Settings.Capture == nil || !*spec.Variants[1].Settings.Capture {
		t.Fatalf("the admin's capture setting was not written: %+v", spec.Variants)
	}
	// Removing a variant that sets capture changes what may be stored too.
	status, v = variantDo(t, srv, change, "DELETE", variantPath("concise"), "")
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")
}

func TestRemoveVariant(t *testing.T) {
	srv, change := variantSlice(t)
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise"}`)
	n := len(opChanges(t, srv))
	wantOneChange(t, srv, variantOK(t, srv, change, "DELETE", variantPath("concise"), ""), n)
	if _, spec := storedOp(t, srv); !reflect.DeepEqual(spec.Variants, []core.Variant{{Name: "default", Weight: 100}}) {
		t.Fatalf("variants = %+v, want default at 100", spec.Variants)
	}

	last := lastChange(t, srv)
	status, v := variantDo(t, srv, change, "DELETE", variantPath("default"), "")
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "operation support.reply has only variant default")
	status, v = variantDo(t, srv, change, "DELETE", variantPath("nope"), "")
	wantPrefix(t, status, v, http.StatusNotFound, "not_found", "operation support.reply has no variant nope")
	if got := lastChange(t, srv); got != last {
		t.Fatalf("a refused remove wrote change %d", got)
	}

	// Removing the only variant with weight leaves weights that add up to 0, which the operation's rules refuse.
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise","weight":100}`)
	variantOK(t, srv, change, "PATCH", variantPath("default"), `{"weight":0}`)
	last = lastChange(t, srv)
	status, v = variantDo(t, srv, change, "DELETE", variantPath("concise"), "")
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "")
	if got := lastChange(t, srv); got != last {
		t.Fatalf("a refused remove wrote change %d", got)
	}
}

func TestRemoveVariantInExperiment(t *testing.T) {
	srv, change := variantSlice(t)
	put(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":90},{"name":"concise","weight":10,"settings":{"model":"small-2"}},{"name":"spare","weight":0}]}`)
	put(t, srv, "experiment", "exp1", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`)
	if status, v := abPost(t, srv, "/admin/v1/experiments/exp1/start", ""); status != http.StatusOK {
		t.Fatalf("start exp1: %d %v", status, v)
	}

	last := lastChange(t, srv)
	status, v := variantDo(t, srv, change, "DELETE", variantPath("default"), "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict",
		"in_experiment: variant default is the control of running experiment exp1; stop the experiment first")
	status, v = variantDo(t, srv, change, "DELETE", variantPath("concise"), "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict",
		"in_experiment: variant concise is an arm with weight 10 of running experiment exp1; stop the experiment first")
	if got := lastChange(t, srv); got != last {
		t.Fatalf("a refused remove wrote change %d", got)
	}
	variantOK(t, srv, change, "DELETE", variantPath("spare"), "")

	// Stop exp1 the way the stop route will: a state change of its spec.
	ctx := context.Background()
	obj, err := srv.Store.GetObject(ctx, "demo", core.KindExperiment, "exp1")
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(obj.Spec, &fields); err != nil {
		t.Fatal(err)
	}
	fields["state"], fields["ended_at"], fields["end_reason"] = core.ExperimentStopped, time.Now().UTC(), "stopped by test"
	spec, _ := json.Marshal(fields)
	if _, _, err := srv.Parts.Store.Put(ab.StateChange(ctx), core.PutObject{Project: "demo", Kind: core.KindExperiment, Name: "exp1",
		Spec: spec, Reason: "test", Actor: "test", ActorKind: "system"}); err != nil {
		t.Fatalf("stop exp1: %v", err)
	}
	variantOK(t, srv, change, "DELETE", variantPath("concise"), "")
	if _, spec := storedOp(t, srv); !reflect.DeepEqual(spec.Variants, []core.Variant{{Name: "default", Weight: 90}}) {
		t.Fatalf("variants = %+v, want default at 90", spec.Variants)
	}
}

func TestVariantRoles(t *testing.T) {
	srv, change := variantSlice(t)
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise"}`)
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	last := lastChange(t, srv)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", variantsPath, `{"name":"spare"}`},
		{"PATCH", variantPath("concise"), `{"weight":5}`},
		{"DELETE", variantPath("concise"), ""},
	} {
		status, v := variantDo(t, srv, reader, tc.method, tc.path, tc.body)
		wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")
		status, v = variantDo(t, srv, change, tc.method, tc.path, tc.body, core.HeaderReason, "")
		wantPrefix(t, status, v, http.StatusBadRequest, "invalid", core.HeaderReason+" is required")
	}
	if got := lastChange(t, srv); got != last {
		t.Fatalf("a refused write wrote change %d", got)
	}
}

func TestVariantWritesRefresh(t *testing.T) {
	srv, change := variantSlice(t)
	variantOK(t, srv, change, "POST", variantsPath, `{"name":"concise","settings":{"model":"small-2"}}`)
	variantOK(t, srv, change, "PATCH", variantPath("concise"), `{"weight":100}`)
	variantOK(t, srv, change, "PATCH", variantPath("default"), `{"weight":0}`)
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&unit=u1", "")
	if r := decode(t, body); resp.StatusCode != http.StatusOK || r["variant"] != "concise" {
		t.Fatalf("resolve right after the writes: %d %s, want variant concise", resp.StatusCode, body)
	}
}
