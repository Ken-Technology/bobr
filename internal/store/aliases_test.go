// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestWriteRefusesAliasClash: a write that gives two models one alias, or an alias that is a model's or a family's
// name, is refused invalid; a clash already stored does not block an unrelated write; the snapshot indexes aliases.
func TestWriteRefusesAliasClash(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	model := func(name, aliases string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: core.KindModel, Name: name, Reason: "test", Actor: "admin", ActorKind: "key",
			Spec: json.RawMessage(`{"types":["chat"],"aliases":` + aliases + `,"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)}
	}
	refused := func(what string, err error, want string) {
		t.Helper()
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: got %v, want invalid naming %q", what, err, want)
		}
	}

	if _, _, err := st.Put(ctx, model("swift-3", `["lab/Swift-3","SWIFT-3"]`)); err != nil {
		t.Fatalf("aliases, one the model's own name in another case: %v", err)
	}
	// Of two models that list one alias, the later by name is the one named.
	_, _, err := st.Put(ctx, model("small-2", `["LAB/swift-3"]`))
	refused("another model's alias", err, "model swift-3: alias lab/Swift-3 is already model small-2's name or alias")
	_, _, err = st.Put(ctx, model("zz-2", `["LAB/swift-3"]`))
	refused("another model's alias, the later model", err, "model zz-2: alias LAB/swift-3 is already model swift-3's name or alias")
	_, _, err = st.Put(ctx, model("small-2", `["Small-1"]`))
	refused("another model's name", err, "model small-2: alias Small-1 is already model small-1's name or alias")
	_, _, err = st.Put(ctx, model("zz-1", `["swift-3"]`))
	refused("another model's name, the later model", err, "model zz-1: alias swift-3 is already model swift-3's name or alias")
	fam := core.PutObject{Project: "demo", Kind: core.KindFamily, Name: "swift", Reason: "test", Actor: "admin", ActorKind: "key",
		Spec: json.RawMessage(`{"catalog_family":"lab/swift","current":"swift-3"}`)}
	if _, _, err := st.Put(ctx, fam); err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Put(ctx, model("small-2", `["Swift"]`))
	refused("a family's name", err, "model small-2: alias Swift is already family swift's name or alias")
	fam.Name = "lab-x"
	if _, _, err := st.Put(ctx, model("small-2", `["lab-x"]`)); err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Put(ctx, fam)
	refused("a family named as an alias", err, "model small-2: alias lab-x is already family lab-x's name or alias")

	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"lab/swift-3": "swift-3", "swift-3": "swift-3", "lab-x": "small-2"}
	if !maps.Equal(snap.ModelAliases, want) {
		t.Fatalf("aliases %v, want %v", snap.ModelAliases, want)
	}

	// A clash already stored does not block an unrelated write.
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{aliases}', '["lab/swift-3"]')
		WHERE project = 'demo' AND kind = 'model' AND name = 'small-2'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: "small-1", Reason: "test", Actor: "admin", ActorKind: "key",
		Spec: json.RawMessage(`{"types":["chat"],"price":{"input":3},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)}); err != nil {
		t.Fatalf("a price edit beside a stored clash: %v", err)
	}
}
