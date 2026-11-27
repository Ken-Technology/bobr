// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// familyObj is one write of project demo.
func familyObj(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

// familyStore is project demo with vendors fake-a and fake-b, model swift-2 (chat) routed to fake-a only, family
// swift on swift-2, and group support.
func familyStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for _, in := range []core.PutObject{
		familyObj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		familyObj(core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		familyObj(core.KindModel, "swift-2", `{"catalog":"acme/swift-2","types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-2"}]}]}`),
		familyObj(core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"swift-2","follow":"latest"}`),
		familyObj(core.KindGroup, "support", `{}`),
	} {
		familyPut(t, st, in)
	}
	return st
}

func familyPut(t *testing.T, st *store.PG, in core.PutObject) {
	t.Helper()
	if _, _, err := st.Put(context.Background(), in); err != nil {
		t.Fatalf("put %s %s: %v", in.Kind, in.Name, err)
	}
}

// wantFamilyError checks that err wraps kind and has the text want.
func wantFamilyError(t *testing.T, what string, err, kind error, want string) {
	t.Helper()
	if !errors.Is(err, kind) || err.Error() != want {
		t.Fatalf("%s: got %v, want %v %q", what, err, kind, want)
	}
}

func TestFamilyNameExists(t *testing.T) {
	st := familyStore(t)
	familyPut(t, st, familyObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"swift"}}`))
	del := familyObj(core.KindFamily, "swift", "")
	del.Delete = true
	_, _, err := st.Put(context.Background(), del)
	wantFamilyError(t, "delete a family a setting names", err, core.ErrConflict, "family swift is still used by operation support.reply")
}

func TestFamilyFollowsCurrentModel(t *testing.T) {
	st := familyStore(t)
	_, _, err := st.Put(context.Background(),
		familyObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"swift","vendors":["fake-b"]}}`))
	wantFamilyError(t, "a vendor order the current model lacks", err, core.ErrInvalid,
		"vendors names fake-b, which is not in the route of model swift-2 (family swift)")
	familyPut(t, st, familyObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"swift","vendors":["fake-a"]}}`))
	_, _, err = st.Put(context.Background(), familyObj(core.KindOperation, "support.rank", `{"group":"support","type":"rerank","settings":{"model":"swift"}}`))
	wantFamilyError(t, "a type the current model lacks", err, core.ErrInvalid,
		"operation support.rank: model swift-2 (family swift) does not serve rerank calls")
}

// TestVendorOrderFollowsAFamily: an operation that names a family and orders a vendor keeps it after any write:
// moving the family to a model without that vendor, and dropping the vendor from the family's current model, are
// both refused, as for an operation that names the model.
func TestVendorOrderFollowsAFamily(t *testing.T) {
	ctx := context.Background()
	st := familyStore(t)
	familyPut(t, st, familyObj(core.KindModel, "swift-3", `{"catalog":"acme/swift-3","types":["chat"],"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"swift-3"}]}]}`))
	familyPut(t, st, familyObj(core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"swift-3","follow":"latest"}`))
	familyPut(t, st, familyObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"swift","vendors":["fake-b"]}}`))

	_, _, err := st.Put(ctx, familyObj(core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"swift-2","follow":"latest"}`))
	wantFamilyError(t, "move the family to a model without the vendor", err, core.ErrInvalid,
		"operation support.reply: vendors names fake-b, which is not in the route of model swift-2 (family swift)")
	_, _, err = st.Put(ctx, familyObj(core.KindModel, "swift-3", `{"catalog":"acme/swift-3","types":["chat"],"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3"}]}]}`))
	wantFamilyError(t, "drop the vendor from the current model", err, core.ErrInvalid,
		"operation support.reply: vendors names fake-b, which is not in the route of model swift-3 (family swift)")

	// Once the operation orders a vendor both models have, the family moves.
	familyPut(t, st, familyObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"swift","vendors":["fake-a"]}}`))
	familyPut(t, st, familyObj(core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"swift-2","follow":"latest"}`))
}

func TestFamilyEmbeddingRefused(t *testing.T) {
	st := familyStore(t)
	const refused = "operation docs.embed: embedding operations name a model, not a family"
	for _, c := range []struct{ what, spec string }{
		{"its settings", `{"group":"support","type":"embedding","settings":{"model":"swift"}}`},
		{"a variant", `{"group":"support","type":"embedding","variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"swift"}}]}`},
	} {
		_, _, err := st.Put(context.Background(), familyObj(core.KindOperation, "docs.embed", c.spec))
		wantFamilyError(t, c.what, err, core.ErrInvalid, refused)
	}
	// Naming the model passes the family check and meets the type check.
	_, _, err := st.Put(context.Background(), familyObj(core.KindOperation, "docs.embed", `{"group":"support","type":"embedding","settings":{"model":"swift-2"}}`))
	wantFamilyError(t, "the model", err, core.ErrInvalid, "operation docs.embed: model swift-2 does not serve embedding calls")

	familyPut(t, st, familyObj(core.KindOperation, "docs.embed", `{"group":"support","type":"embedding"}`))
	_, _, err = st.Put(context.Background(), familyObj(core.KindOverride, "docs-swift", `{"tenant":"t-1","operation":"docs.embed","settings":{"model":"swift"}}`))
	wantFamilyError(t, "an override", err, core.ErrInvalid, refused)
	// A batch is refused the same way, named once.
	_, _, err = st.PutMany(context.Background(), []core.PutObject{
		familyObj(core.KindOverride, "docs-swift", `{"tenant":"t-1","operation":"docs.embed","settings":{"model":"swift"}}`)})
	wantFamilyError(t, "an override in a batch", err, core.ErrInvalid, "override docs-swift: "+refused)
}

func TestModelFamilyNameClash(t *testing.T) {
	ctx := context.Background()
	st := familyStore(t)
	_, _, err := st.Put(ctx, familyObj(core.KindModel, "swift", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift"}]}]}`))
	wantFamilyError(t, "a model named for a family", err, core.ErrConflict,
		"model swift: a family named swift exists; a model and a family cannot share a name")
	_, _, err = st.Put(ctx, familyObj(core.KindFamily, "swift-2", `{"catalog_family":"acme/swift","current":"swift-2"}`))
	wantFamilyError(t, "a family named for a model", err, core.ErrConflict,
		"family swift-2: a model named swift-2 exists; a model and a family cannot share a name")

	// One batch may delete model m and create family m.
	familyPut(t, st, familyObj(core.KindModel, "m", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"m"}]}]}`))
	delM := familyObj(core.KindModel, "m", "")
	delM.Delete = true
	if _, _, err := st.PutMany(ctx, []core.PutObject{delM, familyObj(core.KindFamily, "m", `{"catalog_family":"acme/swift","current":"swift-2"}`)}); err != nil {
		t.Fatalf("delete model m, create family m: %v", err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindFamily, "m"); err != nil {
		t.Fatalf("family m: %v", err)
	}

	// Creating model n and family n in one batch writes neither.
	_, _, err = st.PutMany(ctx, []core.PutObject{
		familyObj(core.KindModel, "n", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"n"}]}]}`),
		familyObj(core.KindFamily, "n", `{"catalog_family":"acme/swift","current":"swift-2"}`),
	})
	wantFamilyError(t, "model n and family n", err, core.ErrConflict,
		"model n: a family named n exists; a model and a family cannot share a name")
	for _, kind := range []core.Kind{core.KindModel, core.KindFamily} {
		if _, err := st.GetObject(ctx, "demo", kind, "n"); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("%s n after a refused batch: %v", kind, err)
		}
	}
}
