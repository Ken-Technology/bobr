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
)

// TestPromptBindingRule: a settings block binds a prompt that exists and, when it names a label, a label that
// prompt's labels object holds. Each problem names the block's object.
func TestPromptBindingRule(t *testing.T) {
	key := func(kind core.Kind, name string) store.ObjKey { return store.ObjKey{Kind: kind, Name: name} }
	prompt := `{"type":"text","text":"Hi {{name}}"}`
	labels := `{"labels":{"production":1}}`
	bindOp := func(ref string) string {
		return `{"group":"support","type":"chat","settings":{"model":"small-1","prompt":` + ref + `}}`
	}
	op := key(core.KindOperation, "support.reply")
	for _, c := range []struct {
		name     string
		objs     map[store.ObjKey]string // added to refsClean, replacing an object of the same key
		want     string                  // "" means no problem
		from, to store.ObjKey
	}{
		{"an existing prompt with no label", map[store.ObjKey]string{key(core.KindPrompt, "p1"): prompt, op: bindOp(`{"name":"p1"}`)},
			"", store.ObjKey{}, store.ObjKey{}},
		{"a label the labels object holds", map[store.ObjKey]string{key(core.KindPrompt, "p1"): prompt, key(core.KindPromptLabels, "p1"): labels,
			op: bindOp(`{"name":"p1","label":"production"}`)}, "", store.ObjKey{}, store.ObjKey{}},
		{"label latest", map[store.ObjKey]string{key(core.KindPrompt, "p1"): prompt, op: bindOp(`{"name":"p1","label":"latest"}`)},
			"", store.ObjKey{}, store.ObjKey{}},
		{"a pinned version", map[store.ObjKey]string{key(core.KindPrompt, "p1"): prompt, op: bindOp(`{"name":"p1","version":9}`)},
			"", store.ObjKey{}, store.ObjKey{}},
		{"a label the labels object lacks", map[store.ObjKey]string{key(core.KindPrompt, "p1"): prompt, key(core.KindPromptLabels, "p1"): labels,
			op: bindOp(`{"name":"p1","label":"staging"}`)},
			"operation support.reply binds prompt p1@staging, and p1 has no label staging", op, key(core.KindPromptLabels, "p1")},
		{"a label with no labels object", map[store.ObjKey]string{key(core.KindPrompt, "p1"): prompt, op: bindOp(`{"name":"p1","label":"staging"}`)},
			"operation support.reply binds prompt p1@staging, and p1 has no label staging", op, key(core.KindPromptLabels, "p1")},
		{"a label with a labels object that does not decode", map[store.ObjKey]string{key(core.KindPrompt, "p1"): prompt,
			key(core.KindPromptLabels, "p1"): `{"labels":{"production":1},"unknown":true}`, op: bindOp(`{"name":"p1","label":"production"}`)},
			"operation support.reply binds prompt p1@production, and p1 has no label production", op, key(core.KindPromptLabels, "p1")},
		{"a prompt that does not decode still exists", map[store.ObjKey]string{key(core.KindPrompt, "p1"): `{"type":"text","text":"Hi","unknown":1}`,
			op: bindOp(`{"name":"p1"}`)}, "", store.ObjKey{}, store.ObjKey{}},
		{"a missing prompt", map[store.ObjKey]string{op: bindOp(`{"name":"p1","label":"production"}`)},
			"operation support.reply binds prompt p1, which does not exist", op, key(core.KindPrompt, "p1")},
		{"a variant's binding names the operation", map[store.ObjKey]string{op: `{"group":"support","type":"chat","settings":{"model":"small-1"},` +
			`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"prompt":{"name":"p2"}}}]}`},
			"operation support.reply binds prompt p2, which does not exist", op, key(core.KindPrompt, "p2")},
		{"the project defaults", map[store.ObjKey]string{key(core.KindSettings, "project"): `{"defaults":{"model":"small-1","prompt":{"name":"p2"}}}`},
			"settings project binds prompt p2, which does not exist", key(core.KindSettings, "project"), key(core.KindPrompt, "p2")},
		{"a group", map[store.ObjKey]string{key(core.KindGroup, "support"): `{"settings":{"model":"small-1","prompt":{"name":"p2"}}}`},
			"group support binds prompt p2, which does not exist", key(core.KindGroup, "support"), key(core.KindPrompt, "p2")},
		{"an override", map[store.ObjKey]string{key(core.KindOverride, "t0"): `{"tenant":"t0","operation":"support.reply","settings":{"prompt":{"name":"p2"}}}`},
			"override t0 binds prompt p2, which does not exist", key(core.KindOverride, "t0"), key(core.KindPrompt, "p2")},
	} {
		objs := map[store.ObjKey]json.RawMessage{}
		for k, spec := range refsClean {
			objs[k] = json.RawMessage(spec)
		}
		for k, spec := range c.objs {
			objs[k] = json.RawMessage(spec)
		}
		got := store.RefProblems(objs)
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: got %+v, want no problem", c.name, got)
		case c.want != "" && (len(got) != 1 || got[0].Text != c.want || got[0].From != c.from || got[0].To != c.to):
			t.Errorf("%s: got %+v, want one problem %q from %v to %v", c.name, got, c.want, c.from, c.to)
		}
	}
}

// TestPromptBindingWrites: the store refuses a binding to a prompt or label that does not exist, and the delete of
// a bound prompt or of the labels object a binding's label is in; the refused writes write nothing.
func TestPromptBindingWrites(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	write := func(kind core.Kind, name, spec string, del bool) error {
		_, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Delete: del,
			Reason: "test", Actor: "admin", ActorKind: "key"})
		return err
	}
	refused := func(what string, err error, kind error, want string) {
		t.Helper()
		if !errors.Is(err, kind) || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: got %v, want %v naming %q", what, err, kind, want)
		}
	}
	for _, w := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindPrompt, "p1", `{"type":"text","text":"Hi {{name}}"}`},
		{core.KindPromptLabels, "p1", `{"labels":{"production":1}}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","prompt":{"name":"p1","label":"production"}}}`},
	} {
		if err := write(w.kind, w.name, w.spec, false); err != nil {
			t.Fatalf("write %s %s: %v", w.kind, w.name, err)
		}
	}
	before, err := st.LastChangeID(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}

	refused("delete the bound prompt", write(core.KindPrompt, "p1", "", true), core.ErrConflict,
		"prompt p1 is still used by operation support.reply")
	err = write(core.KindPromptLabels, "p1", `{"labels":{}}`, false)
	refused("drop the bound label", err, core.ErrInvalid,
		"operation support.reply binds prompt p1@production, and p1 has no label production")
	if strings.Contains(err.Error(), "do not exist") {
		t.Fatalf("drop the bound label: %v names objects that do not exist; the labels object exists", err)
	}
	refused("delete the labels object", write(core.KindPromptLabels, "p1", "", true), core.ErrConflict,
		"prompt_labels p1 is still used by operation support.reply")
	err = write(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","prompt":{"name":"p2"}}}`, false)
	refused("bind a missing prompt", err, core.ErrInvalid,
		"this change names objects that do not exist: operation support.reply binds prompt p2, which does not exist")

	if got, err := st.LastChangeID(ctx, "demo"); err != nil || got != before {
		t.Fatalf("refused writes moved the last change from %d to %d (%v)", before, got, err)
	}
	for _, k := range []core.Kind{core.KindPrompt, core.KindPromptLabels} {
		if o, err := st.GetObject(ctx, "demo", k, "p1"); err != nil || o.Version != 1 {
			t.Fatalf("%s p1 after the refused writes: %+v %v", k, o, err)
		}
	}
}
