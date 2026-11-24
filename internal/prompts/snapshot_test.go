// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	pgstore "github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// newProject creates project name with an admin key.
func newProject(t *testing.T, st *pgstore.PG, name string) {
	t.Helper()
	admin := core.APIKey{ID: core.NewID(), Project: name, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + name}
	if _, err := st.CreateProject(context.Background(), name, admin, "hash-"+name, false); err != nil {
		t.Fatal(err)
	}
}

// demoStore is a fresh store with project demo.
func demoStore(t *testing.T) *pgstore.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	return st
}

func putObj(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

// write writes each object to project demo through st, in order.
func write(t *testing.T, st core.Store, puts ...core.PutObject) {
	t.Helper()
	for _, p := range puts {
		if _, _, err := st.Put(context.Background(), p); err != nil {
			t.Fatalf("write %s %s: %v", p.Kind, p.Name, err)
		}
	}
}

func text(name, template string) core.PutObject {
	return putObj(core.KindPrompt, name, `{"type":"text","text":`+quote(template)+`}`)
}

func labels(name, spec string) core.PutObject {
	return putObj(core.KindPromptLabels, name, `{"labels":`+spec+`}`)
}

func del(kind core.Kind, name string) core.PutObject {
	p := putObj(kind, name, "")
	p.Spec, p.Delete = nil, true
	return p
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// snapshot loads project demo's snapshot through Wrap(st, log).
func snapshot(t *testing.T, st core.Store, log *slog.Logger) *core.Snapshot {
	t.Helper()
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	snap, err := Wrap(st, log).LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestSnapshotHoldsPrompts(t *testing.T) {
	st := demoStore(t)
	write(t, st, text("a", "Hi {{name}}"), text("a", "Hello {{name}}"), text("a", "Hey {{name}}"),
		labels("a", `{"production":1,"staging":2}`), text("b", "B1"), text("b", "B2"),
		putObj(core.KindSettings, "project", `{"defaults":{"prompt":{"name":"b","version":1}}}`))

	snap := snapshot(t, st, nil)
	keys := slices.Sorted(maps.Keys(snap.Prompts))
	want := []string{"a@latest", "a@production", "a@staging", "a@v1", "a@v2", "a@v3", "b@latest", "b@v1", "b@v2"}
	if !slices.Equal(keys, want) {
		t.Fatalf("Prompts keys = %q, want %q", keys, want)
	}
	if snap.Prompts["a@production"] != snap.Prompts["a@v1"] || snap.Prompts["a@staging"] != snap.Prompts["a@v2"] ||
		snap.Prompts["a@latest"] != snap.Prompts["a@v3"] || snap.Prompts["b@latest"] != snap.Prompts["b@v2"] {
		t.Fatal("a label or latest is not the same entry as its version")
	}
	if !maps.Equal(snap.PromptLatest, map[string]int64{"a": 3, "b": 2}) {
		t.Fatalf("PromptLatest = %v", snap.PromptLatest)
	}
	if len(snap.PromptLabels) != 1 || !maps.Equal(snap.PromptLabels["a"], map[string]int64{"production": 1, "staging": 2}) {
		t.Fatalf("PromptLabels = %v", snap.PromptLabels)
	}
	a2 := snap.Prompts["a@v2"]
	if a2.Name != "a" || a2.Version != 2 || a2.Label != "" || a2.Type != "text" || a2.Text != "Hello {{name}}" ||
		!reflect.DeepEqual(a2.Variables, []core.PromptVariable{{Name: "name"}}) || !a2.Variables[0].IsRequired() || !isHex16(a2.Hash) {
		t.Fatalf("a@v2 = %+v", a2)
	}
	if got := snap.Prompt(core.PromptRef{Name: "a"}); got == nil || got.Version != 1 || got.Label != core.DefaultPromptLabel {
		t.Fatalf("Prompt(a) = %+v", got)
	}

	// Nothing else in the snapshot changes.
	raw, err := st.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	rest := *snap
	rest.Prompts, rest.PromptLatest, rest.PromptLabels = nil, nil, nil
	if !reflect.DeepEqual(&rest, raw) {
		t.Fatalf("the wrapped snapshot differs from the store's beyond the prompts:\n%+v\n%+v", &rest, raw)
	}
}

func TestSnapshotVariablesAndHash(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		putObj(core.KindPrompt, "declared", `{"type":"text","text":"Hi {{name}} from {{place}}",`+
			`"variables":[{"name":"name","description":"who"},{"name":"place","required":false,"default":"home"}]}`),
		text("same-1", "Same {{v}}"), text("same-2", "Same {{v}}"), text("other", "Same {{v}}."), text("none", "No variables"),
		putObj(core.KindPrompt, "chat", `{"type":"chat","messages":[{"role":"system","content":"You are {{who}}"},{"placeholder":"history"},`+
			`{"role":"user","content":"{{question}} for {{who}}"}]}`))
	snap := snapshot(t, st, nil)

	no := false
	if got := snap.Prompts["declared@latest"].Variables; !reflect.DeepEqual(got,
		[]core.PromptVariable{{Name: "name", Description: "who"}, {Name: "place", Required: &no, Default: "home"}}) {
		t.Fatalf("declared variables = %+v", got)
	}
	if got := snap.Prompts["chat@latest"]; !reflect.DeepEqual(got.Variables, []core.PromptVariable{{Name: "who"}, {Name: "question"}}) ||
		len(got.Messages) != 3 || got.Messages[1].Placeholder != "history" {
		t.Fatalf("chat = %+v", got)
	}
	same1, same2, other := snap.Prompts["same-1@latest"].Hash, snap.Prompts["same-2@latest"].Hash, snap.Prompts["other@latest"].Hash
	if same1 != same2 || !isHex16(same1) {
		t.Fatalf("equal content, hashes %q and %q", same1, same2)
	}
	if other == same1 {
		t.Fatal("one character more, same hash")
	}
	if snap.Prompts["declared@latest"].Hash == snap.Prompts["chat@latest"].Hash {
		t.Fatal("two prompts of different content have one hash")
	}
	none := snap.Prompts["none@latest"]
	if none.Variables == nil || len(none.Variables) != 0 {
		t.Fatalf("none variables = %#v", none.Variables)
	}
	if b, _ := json.Marshal(none); !strings.Contains(string(b), `"variables":[]`) {
		t.Fatalf("none as JSON: %s", b)
	}
}

func TestSnapshotDeletedVersion(t *testing.T) {
	st := demoStore(t)
	write(t, st, text("c", "C1"), del(core.KindPrompt, "c"), text("c", "C3"))
	snap := snapshot(t, st, nil)
	if keys := slices.Sorted(maps.Keys(snap.Prompts)); !slices.Equal(keys, []string{"c@latest", "c@v3"}) {
		t.Fatalf("Prompts keys = %q", keys)
	}
	if snap.PromptLatest["c"] != 3 || snap.Prompts["c@latest"].Text != "C3" {
		t.Fatalf("PromptLatest = %v, c@latest = %+v", snap.PromptLatest, snap.Prompts["c@latest"])
	}
}

func TestSnapshotLeavesOutIncludes(t *testing.T) {
	st := demoStore(t)
	write(t, st, text("a", "Plain words"), text("d", "Start {{> a}}"))
	var buf bytes.Buffer
	snap := snapshot(t, st, slog.New(slog.NewJSONHandler(&buf, nil)))
	if keys := slices.Sorted(maps.Keys(snap.Prompts)); !slices.Equal(keys, []string{"a@latest", "a@v1"}) {
		t.Fatalf("Prompts keys = %q", keys)
	}
	if snap.PromptLatest["d"] != 1 {
		t.Fatalf("PromptLatest = %v: d is still a live prompt", snap.PromptLatest)
	}
	var errs []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["level"] == "ERROR" {
			errs = append(errs, rec)
		}
	}
	if len(errs) != 1 || errs[0]["prompt"] != "d" || errs[0]["version"] != 1.0 || errs[0]["project"] != "demo" {
		t.Fatalf("error records = %v", errs)
	}
	if strings.Contains(buf.String(), "Start") || strings.Contains(buf.String(), "Plain words") {
		t.Fatalf("the log holds prompt text: %s", buf.String())
	}
}

func TestLoad(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	write(t, st, text("a", "Hi {{name}}"), text("a", "Hello {{name}}"), text("a", "Hey {{name}}"),
		labels("a", `{"production":1,"staging":2}`), text("c", "C1"), del(core.KindPrompt, "c"), text("c", "C3"))
	load := func(ref core.PromptRef) *core.ResolvedPrompt {
		t.Helper()
		p, err := Load(ctx, st, "demo", ref)
		if err != nil {
			t.Fatalf("Load(%+v): %v", ref, err)
		}
		return p
	}

	if p := load(core.PromptRef{Name: "a", Label: "staging"}); p.Version != 2 || p.Label != "staging" || p.Text != "Hello {{name}}" {
		t.Fatalf("a@staging = %+v", p)
	}
	write(t, st, labels("a", `{"production":1,"staging":3}`))
	if _, held := snapshot(t, st, nil).Prompts["a@v2"]; held {
		t.Fatal("the snapshot still holds a@v2")
	}
	p := load(core.PromptRef{Name: "a", Version: 2})
	if p.Version != 2 || p.Label != "" || p.Text != "Hello {{name}}" || !isHex16(p.Hash) ||
		!reflect.DeepEqual(p.Variables, []core.PromptVariable{{Name: "name"}}) {
		t.Fatalf("a@v2 = %+v", p)
	}
	if p := load(core.PromptRef{Name: "a"}); p.Version != 1 || p.Label != core.DefaultPromptLabel || p.Text != "Hi {{name}}" {
		t.Fatalf("a = %+v", p)
	}
	if p := load(core.PromptRef{Name: "a", Label: core.LatestLabel}); p.Version != 3 || p.Label != core.LatestLabel || p.Text != "Hey {{name}}" {
		t.Fatalf("a@latest = %+v", p)
	}
	// The snapshot and Load serve one version alike.
	if got, want := load(core.PromptRef{Name: "a", Version: 3}), snapshot(t, st, nil).Prompt(core.PromptRef{Name: "a", Version: 3}); !reflect.DeepEqual(got, want) {
		t.Fatalf("Load a@v3 = %+v, the snapshot's = %+v", got, want)
	}

	for _, c := range []struct {
		ref  core.PromptRef
		want string
	}{
		{core.PromptRef{Name: "x"}, "prompt x does not exist"},
		{core.PromptRef{Name: "a", Label: "qa"}, "prompt a has no label qa"},
		{core.PromptRef{Name: "c", Version: 2}, "prompt c has no version 2"},
		{core.PromptRef{Name: "a", Version: 9}, "prompt a has no version 9"},
		{core.PromptRef{Name: "c"}, "prompt c has no label production"},
	} {
		if p, err := Load(ctx, st, "demo", c.ref); !errors.Is(err, core.ErrNotFound) || err.Error() != c.want {
			t.Errorf("Load(%+v) = %+v, %v; want %q", c.ref, p, err, c.want)
		}
	}
}

func TestWrapWrites(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	w := Wrap(st, slog.New(slog.DiscardHandler), DefaultChecks()...)

	obj, ch, err := w.Put(ctx, text("p", "Hi {{name}}"))
	if err != nil || obj.Version != 1 || ch == nil || ch.Version != 1 {
		t.Fatalf("put p: %+v %+v %v", obj, ch, err)
	}
	obj, ch, err = w.Put(ctx, text("p", "Hi {{name}}"))
	if !errors.Is(err, core.ErrNoChange) || obj == nil || obj.Version != 1 || ch != nil {
		t.Fatalf("put p again: %+v %+v %v", obj, ch, err)
	}
	objs, changes, err := w.PutMany(ctx, []core.PutObject{
		putObj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		putObj(core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`),
		labels("p", `{"production":1}`),
	})
	if err != nil || len(objs) != 3 || len(changes) != 3 {
		t.Fatalf("put many: %+v %+v %v", objs, changes, err)
	}
	if o, err := st.GetObject(ctx, "demo", core.KindPromptLabels, "p"); err != nil || o.Version != 1 {
		t.Fatalf("labels p: %+v %v", o, err)
	}

	vendorAndModel := []core.PutObject{{Kind: core.KindVendor}, {Kind: core.KindModel}}
	if guarded(vendorAndModel) {
		t.Fatal("a vendor and a model are guarded")
	}
	for _, kind := range guardedKinds {
		if !guarded([]core.PutObject{{Kind: kind}}) || !guarded(append(slices.Clone(vendorAndModel), core.PutObject{Kind: kind})) {
			t.Fatalf("a batch with a %s is not guarded", kind)
		}
	}
}

func TestOperationsUsing(t *testing.T) {
	st := demoStore(t)
	write(t, st, text("a", "Hi"), labels("a", `{"production":1,"staging":1}`),
		putObj(core.KindGroup, "g", `{"settings":{"prompt":{"name":"a"}}}`),
		putObj(core.KindGroup, "h", `{}`),
		putObj(core.KindOperation, "o1", `{"group":"g","type":"chat"}`),
		putObj(core.KindOperation, "o2", `{"group":"g","type":"chat","variants":[{"name":"v","weight":100,"settings":{"prompt":{"name":"a","label":"staging"}}}]}`),
		putObj(core.KindOperation, "o3", `{"group":"h","type":"chat"}`),
		putObj(core.KindOperation, "o4", `{"group":"h","type":"chat","settings":{"prompt":{"name":"a","version":1}}}`),
		putObj(core.KindOperation, "e1", `{"group":"g","type":"embedding"}`),
		putObj(core.KindOverride, "t1", `{"tenant":"t1","operation":"o3","settings":{"prompt":{"name":"a","label":"production"}}}`))
	s, err := loadState(context.Background(), st, "demo", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, label string
		want        []string
	}{
		{"a", "production", []string{"o1", "o2", "o3"}},
		{"a", "", []string{"o1", "o2", "o3"}},
		{"a", "staging", []string{"o2"}},
		{"b", "production", []string{}},
	} {
		if got := s.operationsUsing(c.name, c.label); got == nil || !slices.Equal(got, c.want) {
			t.Errorf("operationsUsing(%q, %q) = %#v, want %q", c.name, c.label, got, c.want)
		}
	}
	if len(s.bindings) != 4 {
		t.Fatalf("bindings = %+v", s.bindings)
	}
	for _, b := range s.bindings {
		if b.kind == core.KindOperation && b.name == "o2" && (b.variant != "v" || b.from != "operation o2") {
			t.Fatalf("o2's binding = %+v", b)
		}
		if b.kind == core.KindOverride && b.from != "override t1" {
			t.Fatalf("the override's binding = %+v", b)
		}
	}
}

func TestStubs(t *testing.T) {
	ctx := context.Background()
	if locked(&core.PromptSettings{Locked: []string{"a"}}, "a") || locked(nil, "a") {
		t.Error("locked answers true")
	}
	if !protected(nil, "production") || protected(nil, "staging") {
		t.Error("protected with no settings")
	}
	if !protected(&core.PromptSettings{}, "production") {
		t.Error("protected with no list")
	}
	if s := (&core.PromptSettings{ProtectedLabels: []string{"staging"}}); !protected(s, "staging") || protected(s, "production") {
		t.Error("protected with a list")
	}

	plain := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{{Role: core.RoleSystem, Content: "Hi {{name}}"}}}
	withInclude := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{{Role: core.RoleSystem, Content: "Hi {{> a/b@v2}}"}}}
	if refs := includeRefs(withInclude); refs != nil {
		t.Errorf("includeRefs = %+v", refs)
	}
	lookup := func(core.PromptRef) (core.PromptSpec, int64, error) {
		t.Error("expand looked an include up")
		return core.PromptSpec{}, 0, core.ErrNotFound
	}
	got, messages, includes, err := expand(plain, lookup)
	if err != nil || got != "" || !reflect.DeepEqual(messages, plain.Messages) || includes != nil {
		t.Errorf("expand(plain) = %q %+v %+v %v", got, messages, includes, err)
	}
	messages[0].Content = "changed"
	if plain.Messages[0].Content != "Hi {{name}}" {
		t.Error("expand returned the spec's own messages")
	}
	if got, _, _, err := expand(core.PromptSpec{Type: "text", Text: "Hi {{name}}"}, lookup); err != nil || got != "Hi {{name}}" {
		t.Errorf("expand(text) = %q %v", got, err)
	}
	for _, spec := range []core.PromptSpec{withInclude, {Type: "text", Text: "Start {{> a}}"}} {
		if _, _, _, err := expand(spec, lookup); !errors.Is(err, core.ErrInvalid) || err.Error() != "includes are not built yet" {
			t.Errorf("expand(%+v) = %v", spec, err)
		}
		if err := checkIncludes(&state{}, "p", spec); !errors.Is(err, core.ErrInvalid) || err.Error() != "includes are not built yet" {
			t.Errorf("checkIncludes(%+v) = %v", spec, err)
		}
	}
	if err := checkIncludes(&state{}, "p", plain); err != nil {
		t.Errorf("checkIncludes(plain) = %v", err)
	}
	if checks := DefaultChecks(); checks != nil {
		t.Errorf("DefaultChecks = %d checks", len(checks))
	}
	if results, err := CheckMove(ctx, nil, "demo", "a", "production", 1); results != nil || err != nil {
		t.Errorf("CheckMove = %+v %v", results, err)
	}
	puts := []core.PutObject{putObj(core.KindPrompt, "a", `{"type":"text","text":"Hi"}`)}
	if got, err := (&store{}).guard(ctx, puts); err != nil || !reflect.DeepEqual(got, puts) {
		t.Errorf("guard = %+v %v", got, err)
	}
}

func isHex16(s string) bool {
	return len(s) == 16 && strings.Trim(s, "0123456789abcdef") == ""
}
