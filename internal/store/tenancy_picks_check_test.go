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
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// pickWrite is a write to project demo; an empty spec deletes.
func pickWrite(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Delete: spec == "",
		Reason: "test", Actor: "admin", ActorKind: "key", ActorRole: core.RoleAdmin}
}

// pickListStore is a store with project demo holding vendor fake-a; chat models small-1, alt-1 and own-1 and
// embedding model emb-1, all on fake-a; and group support.
func pickListStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	model := func(name, typ string) core.PutObject {
		return pickWrite(core.KindModel, name, `{"types":["`+typ+`"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"`+name+`"}]}]}`)
	}
	if _, _, err := st.PutMany(context.Background(), []core.PutObject{
		pickWrite(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		model("small-1", "chat"), model("alt-1", "chat"), model("own-1", "chat"), model("emb-1", "embedding"),
		pickWrite(core.KindGroup, "support", `{}`),
	}); err != nil {
		t.Fatal(err)
	}
	return st
}

// pickOp is the spec of an operation in group support with this type and allow-list.
func pickOp(typ, picks string) string {
	return `{"group":"support","type":"` + typ + `","settings":{"picks":` + picks + `}}`
}

// putPicks writes one object and fails the test on an error.
func putPicks(t *testing.T, st *store.PG, kind core.Kind, name, spec string) {
	t.Helper()
	if _, _, err := st.Put(context.Background(), pickWrite(kind, name, spec)); err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
}

// refusedPicks checks that a write was refused with kind, its message holding every part of want, and that it
// wrote nothing: the project's last change is still before.
func refusedPicks(t *testing.T, st *store.PG, what string, before int64, err, kind error, want ...string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Errorf("%s: %v, want %v", what, err, kind)
		return
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("%s: %q does not name %q", what, err, w)
		}
	}
	last, lerr := st.LastChangeID(context.Background(), "demo")
	if lerr != nil {
		t.Fatal(lerr)
	}
	if last != before {
		t.Errorf("%s: a refused write wrote change %d (the last was %d)", what, last, before)
	}
}

func pickListLastChange(t *testing.T, st *store.PG) int64 {
	t.Helper()
	id, err := st.LastChangeID(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPickListAccepted(t *testing.T) {
	st := pickListStore(t)
	putPicks(t, st, core.KindOperation, "support.pickable", pickOp("chat", `{"models":[{"model":"alt-1"},{"model":"own-1","own_key":true}]}`))
	obj, err := st.GetObject(context.Background(), "demo", core.KindOperation, "support.pickable")
	if err == nil {
		var spec core.OperationSpec
		if err = json.Unmarshal(obj.Spec, &spec); err == nil {
			got, _ := json.Marshal(spec.Settings.Picks)
			if want := `{"models":[{"model":"alt-1"},{"model":"own-1","own_key":true}]}`; string(got) != want {
				t.Errorf("stored list %s, want %s", got, want)
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	// No models: picks are off for this scope.
	putPicks(t, st, core.KindOperation, "support.pickable", pickOp("chat", `{"models":[]}`))
}

func TestPickListUnknownModel(t *testing.T) {
	st := pickListStore(t)
	before := pickListLastChange(t, st)
	_, _, err := st.Put(context.Background(), pickWrite(core.KindOperation, "support.pickable", pickOp("chat", `{"models":[{"model":"alt-9"}]}`)))
	refusedPicks(t, st, "an unknown model", before, err, core.ErrInvalid,
		"operation support.pickable: settings.picks: model alt-9 is not registered")
	if _, err := st.GetObject(context.Background(), "demo", core.KindOperation, "support.pickable"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("the refused operation: %v, want ErrNotFound", err)
	}
}

func TestPickListWrongType(t *testing.T) {
	st := pickListStore(t)
	before := pickListLastChange(t, st)
	_, _, err := st.Put(context.Background(), pickWrite(core.KindOperation, "support.pickable", pickOp("chat", `{"models":[{"model":"emb-1"}]}`)))
	refusedPicks(t, st, "an embedding model on a chat operation", before, err, core.ErrInvalid,
		"settings.picks: model emb-1 does not serve chat calls")
	putPicks(t, st, core.KindOperation, "support.embed", pickOp("embedding", `{"models":[{"model":"emb-1"}]}`))
	// A group's type is not known when it is written: only that the model exists. The call checks the type.
	putPicks(t, st, core.KindGroup, "support", `{"settings":{"picks":{"models":[{"model":"emb-1"}]}}}`)
	// A chat model on the embedding operation is refused the same way.
	before = pickListLastChange(t, st)
	_, _, err = st.Put(context.Background(), pickWrite(core.KindOperation, "support.embed", pickOp("embedding", `{"models":[{"model":"alt-1"}]}`)))
	refusedPicks(t, st, "a chat model on an embedding operation", before, err, core.ErrInvalid,
		"model alt-1 does not serve embedding calls")
}

func TestPickListCap(t *testing.T) {
	st := pickListStore(t)
	var models []core.PutObject
	var list []string
	for i := 1; i <= core.MaxPickModels+1; i++ {
		name := fmt.Sprintf("m-%02d", i)
		models = append(models, pickWrite(core.KindModel, name, `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"m"}]}]}`))
		list = append(list, `{"model":"`+name+`"}`)
	}
	if _, _, err := st.PutMany(context.Background(), models); err != nil {
		t.Fatal(err)
	}
	before := pickListLastChange(t, st)
	over := `{"models":[` + strings.Join(list, ",") + `]}`
	_, _, err := st.Put(context.Background(), pickWrite(core.KindOperation, "support.pickable", pickOp("chat", over)))
	refusedPicks(t, st, "51 models", before, err, core.ErrConflict, "settings.picks: at most 50 models, got 51")

	// The cap comes first, beside every other problem of the write, in one error.
	_, _, err = st.PutMany(context.Background(), []core.PutObject{
		pickWrite(core.KindOperation, "support.pickable", pickOp("chat", `{"models":[{"model":"alt-9"}]}`)),
		pickWrite(core.KindOperation, "support.big", pickOp("chat", over)),
	})
	refusedPicks(t, st, "51 models and an unknown model", before, err, core.ErrConflict,
		"operation support.big: settings.picks: at most 50 models, got 51; operation support.pickable: settings.picks: model alt-9 is not registered")

	putPicks(t, st, core.KindOperation, "support.pickable", pickOp("chat", `{"models":[`+strings.Join(list[:core.MaxPickModels], ",")+`]}`))
}

func TestPickListDuplicates(t *testing.T) {
	st := pickListStore(t)
	before := pickListLastChange(t, st)
	_, _, err := st.Put(context.Background(), pickWrite(core.KindOperation, "support.pickable",
		pickOp("chat", `{"models":[{"model":"alt-1"},{"model":"own-1"},{"model":"alt-1","own_key":true}]}`)))
	refusedPicks(t, st, "alt-1 twice", before, err, core.ErrInvalid, "settings.picks: model alt-1 is listed twice")

	for _, bad := range []string{"", "Alt-1", "-alt"} {
		_, _, err := st.Put(context.Background(), pickWrite(core.KindOperation, "support.pickable",
			pickOp("chat", `{"models":[{"model":"`+bad+`"}]}`)))
		refusedPicks(t, st, fmt.Sprintf("model %q", bad), before, err, core.ErrInvalid, "settings.picks: ", "is not a valid model name")
	}
}

func TestPickListEveryScope(t *testing.T) {
	st := pickListStore(t)
	putPicks(t, st, core.KindOperation, "support.pickable", pickOp("chat", `{"models":[{"model":"alt-1"}]}`))
	before := pickListLastChange(t, st)
	for _, c := range []struct {
		kind       core.Kind
		name, spec string
		want       string
	}{
		{core.KindSettings, "project", `{"defaults":{"picks":{"models":[{"model":"alt-9"}]}}}`,
			"settings project: defaults.picks: model alt-9 is not registered"},
		{core.KindGroup, "support", `{"settings":{"picks":{"models":[{"model":"alt-9"}]}}}`,
			"group support: settings.picks: model alt-9 is not registered"},
		{core.KindOperation, "support.pickable", `{"group":"support","type":"chat","variants":[{"name":"default","weight":50},` +
			`{"name":"concise","weight":50,"settings":{"picks":{"models":[{"model":"alt-9"}]}}}]}`,
			"operation support.pickable: variants[concise].settings.picks: model alt-9 is not registered"},
		{core.KindOperation, "support.pickable", `{"group":"support","type":"chat","variants":[{"name":"default","weight":50},` +
			`{"name":"concise","weight":50,"settings":{"picks":{"models":[{"model":"emb-1"}]}}}]}`,
			"operation support.pickable: variants[concise].settings.picks: model emb-1 does not serve chat calls"},
		{core.KindOverride, "t1-pickable", `{"tenant":"t1","operation":"support.pickable","settings":{"picks":{"models":[{"model":"alt-9"}]}}}`,
			"override t1-pickable: settings.picks: model alt-9 is not registered"},
		{core.KindOverride, "t1-pickable", `{"tenant":"t1","operation":"support.pickable","settings":{"picks":{"models":[{"model":"emb-1"}]}}}`,
			"override t1-pickable: settings.picks: model emb-1 does not serve chat calls"},
		{core.KindOverride, "t1-support", `{"tenant":"t1","group":"support","settings":{"picks":{"models":[{"model":"alt-9"}]}}}`,
			"override t1-support: settings.picks: model alt-9 is not registered"},
	} {
		_, _, err := st.Put(context.Background(), pickWrite(c.kind, c.name, c.spec))
		refusedPicks(t, st, c.want, before, err, core.ErrInvalid, c.want)
	}
	// An override on a group does not know the call's type: a model that exists is written.
	putPicks(t, st, core.KindOverride, "t1-support", `{"tenant":"t1","group":"support","settings":{"picks":{"models":[{"model":"emb-1"}]}}}`)
	putPicks(t, st, core.KindSettings, "project", `{"defaults":{"picks":{"models":[{"model":"alt-1"},{"model":"emb-1"}]}}}`)
}

func TestPickListModelDelete(t *testing.T) {
	ctx := context.Background()
	st := pickListStore(t)
	list := `{"models":[{"model":"alt-1"}]}`
	putPicks(t, st, core.KindSettings, "project", `{"defaults":{"picks":`+list+`}}`)
	putPicks(t, st, core.KindGroup, "support", `{"settings":{"picks":`+list+`}}`)
	putPicks(t, st, core.KindOperation, "support.pickable", `{"group":"support","type":"chat","variants":[{"name":"default","weight":50},`+
		`{"name":"concise","weight":50,"settings":{"picks":`+list+`}}]}`)
	putPicks(t, st, core.KindOverride, "t1-pickable", `{"tenant":"t1","operation":"support.pickable","settings":{"picks":`+list+`}}`)

	// A delete would leave every list naming alt-1 stale, and each would block the next edit of the object holding it.
	before := pickListLastChange(t, st)
	_, _, err := st.Put(ctx, pickWrite(core.KindModel, "alt-1", ""))
	refusedPicks(t, st, "deleting a listed model", before, err, core.ErrConflict,
		"model alt-1 is still listed in group support: settings.picks, operation support.pickable: variants[concise].settings.picks, "+
			"override t1-pickable: settings.picks, settings project: defaults.picks")
	if _, err := st.GetObject(ctx, "demo", core.KindModel, "alt-1"); err != nil {
		t.Errorf("alt-1 after its refused delete: %v", err)
	}

	// A model no list names is deleted, and so is a listed one in the write that drops the last list naming it.
	putPicks(t, st, core.KindModel, "emb-1", "")
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		pickWrite(core.KindSettings, "project", `{"defaults":{}}`),
		pickWrite(core.KindGroup, "support", `{}`),
		pickWrite(core.KindOperation, "support.pickable", `{"group":"support","type":"chat"}`),
		pickWrite(core.KindOverride, "t1-pickable", ""),
		pickWrite(core.KindModel, "alt-1", ""),
	}); err != nil {
		t.Fatalf("deleting alt-1 with the last lists naming it: %v", err)
	}
}

func TestPickListUnrelatedWrite(t *testing.T) {
	ctx := context.Background()
	st := pickListStore(t)
	putPicks(t, st, core.KindOperation, "support.pickable", pickOp("chat", `{"models":[{"model":"alt-1"}]}`))
	if _, err := st.Pool().Exec(ctx, `DELETE FROM registry_objects WHERE project = 'demo' AND kind = 'model' AND name = 'alt-1'`); err != nil {
		t.Fatal(err)
	}
	// Only the lists a write changes are checked: a stale list elsewhere never blocks it.
	putPicks(t, st, core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`)
	putPicks(t, st, core.KindOperation, "support.other", pickOp("chat", `{"models":[{"model":"own-1"}]}`))
	// A write that sets the stale list again is checked.
	before := pickListLastChange(t, st)
	_, _, err := st.Put(ctx, pickWrite(core.KindOperation, "support.pickable", `{"group":"support","type":"chat","settings":{"max_tokens":100,"picks":{"models":[{"model":"alt-1"}]}}}`))
	refusedPicks(t, st, "the stale list written again", before, err, core.ErrInvalid, "model alt-1 is not registered")
}
