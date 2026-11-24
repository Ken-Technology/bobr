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
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// An operation put on a model that does not serve its type is refused when it is written, at every level that
// can set the model: its own settings, a variant's, the group's, and an override that names the operation.
func TestOperationTypeIsCheckedAtWrite(t *testing.T) {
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
	const route = `"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"m-1"}]}]`
	must(obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))
	must(obj(core.KindModel, "small-1", `{"types":["chat"],`+route+`}`))
	must(obj(core.KindModel, "embed-1", `{"types":["embedding"],`+route+`}`))
	must(obj(core.KindGroup, "support", `{"settings":{"model":"small-1"}}`))
	must(obj(core.KindGroup, "loose", `{}`))

	for _, c := range []struct { // in order: the overrides name an operation written above them
		name string
		in   core.PutObject
		want string // "" means the write is accepted
	}{
		{"embedding on an embedding model", obj(core.KindOperation, "docs.embed", `{"group":"support","type":"embedding","settings":{"model":"embed-1"}}`), ""},
		{"embedding on the group's chat model", obj(core.KindOperation, "docs.loose", `{"group":"support","type":"embedding"}`),
			"operation docs.loose: model small-1 does not serve embedding calls"},
		{"a chat variant on an embedding model", obj(core.KindOperation, "support.ab", `{"group":"support","type":"chat","variants":[
			{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"embed-1"}}]}`),
			"operation support.ab: model embed-1 does not serve chat calls"},
		{"every variant sets the right model", obj(core.KindOperation, "docs.ab", `{"group":"support","type":"embedding","variants":[
			{"name":"a","weight":50,"settings":{"model":"embed-1"}},{"name":"b","weight":50,"settings":{"model":"embed-1"}}]}`), ""},
		{"no model anywhere", obj(core.KindOperation, "loose.embed", `{"group":"loose","type":"embedding"}`), ""},
		{"a model not registered yet", obj(core.KindOperation, "loose.later", `{"group":"loose","type":"embedding","settings":{"model":"embed-9"}}`),
			"operation loose.later names model embed-9, which does not exist"},
		{"override on the embedding operation, chat model", obj(core.KindOverride, "t1-small", `{"tenant":"t1","operation":"docs.embed","settings":{"model":"small-1"}}`),
			"operation docs.embed: model small-1 does not serve embedding calls"},
		{"override on the embedding operation, its own model", obj(core.KindOverride, "t1-tokens", `{"tenant":"t1","operation":"docs.embed","settings":{"max_tokens":10}}`), ""},
		{"override with no model on an operation with variants", obj(core.KindOverride, "t1-ab", `{"tenant":"t1","operation":"docs.ab","settings":{"max_tokens":10}}`), ""},
		{"override on a group: a group has no type", obj(core.KindOverride, "t1-group", `{"tenant":"t1","group":"support","settings":{"model":"embed-1"}}`), ""},
		{"override on an operation not registered yet", obj(core.KindOverride, "t1-later", `{"tenant":"t1","operation":"docs.later","settings":{"model":"embed-1"}}`),
			"override t1-later names operation docs.later, which does not exist"},
	} {
		_, _, err := st.Put(ctx, c.in)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (!errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want ErrInvalid with %q", c.name, err, c.want)
		}
	}
	for _, o := range []struct {
		kind core.Kind
		name string
	}{{core.KindOperation, "docs.loose"}, {core.KindOperation, "support.ab"}, {core.KindOverride, "t1-small"}} {
		if _, err := st.GetObject(ctx, "demo", o.kind, o.name); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("refused %s %s was stored: %v", o.kind, o.name, err)
		}
	}

	// A batch is checked as it will leave the registry, and a refused one writes nothing.
	_, _, err := st.PutMany(ctx, []core.PutObject{
		obj(core.KindGroup, "search", `{"settings":{"model":"small-1"}}`),
		obj(core.KindOperation, "search.embed", `{"group":"search","type":"embedding"}`),
	})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "model small-1 does not serve embedding calls") ||
		strings.Count(err.Error(), "operation search.embed:") != 1 {
		t.Fatalf("a batch that puts an embedding operation on a chat group: %v; want it to name operation search.embed once", err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "search"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a refused batch wrote its group: %v", err)
	}

	// A model write that drops a type an operation uses is not refused: its calls answer 400 at resolve.
	must(obj(core.KindModel, "embed-1", `{"types":["chat"],`+route+`}`))
}
