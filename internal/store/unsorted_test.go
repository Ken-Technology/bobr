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

// An operation still in group unsorted runs the model a call names over the group's and the project defaults',
// so a chat model set only there does not refuse an embedding operation; a model the operation or an override
// sets is still checked, and so is the project defaults' model for an operation in any other group.
func TestUnsortedOperationTypeIgnoresWiderModels(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	const route = `"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"m-1"}]}]`
	for _, in := range []core.PutObject{
		obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		obj(core.KindModel, "small-1", `{"types":["chat"],`+route+`}`),
		obj(core.KindModel, "embed-1", `{"types":["embedding"],`+route+`}`),
		obj(core.KindSettings, "project", `{"defaults":{"model":"small-1"}}`),
		obj(core.KindGroup, core.UnsortedGroup, `{"settings":{"model":"small-1"}}`),
	} {
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", in.Kind, in.Name, err)
		}
	}

	for _, c := range []struct { // in order: the overrides name an operation written above them
		name string
		in   core.PutObject
		want string // "" means the write is accepted
	}{
		{"unsorted embedding, chat model on the group and defaults", obj(core.KindOperation, "embed.new", `{"group":"unsorted","type":"embedding"}`), ""},
		{"override with no model on it", obj(core.KindOverride, "t1-tokens", `{"tenant":"t1","operation":"embed.new","settings":{"max_tokens":10}}`), ""},
		{"override with a chat model on it", obj(core.KindOverride, "t1-small", `{"tenant":"t1","operation":"embed.new","settings":{"model":"small-1"}}`),
			"operation embed.new: model small-1 does not serve embedding calls"},
		{"unsorted embedding, its own chat model", obj(core.KindOperation, "embed.own", `{"group":"unsorted","type":"embedding","settings":{"model":"small-1"}}`),
			"operation embed.own: model small-1 does not serve embedding calls"},
		{"unsorted embedding, a chat variant", obj(core.KindOperation, "embed.ab", `{"group":"unsorted","type":"embedding","variants":[
			{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-1"}}]}`),
			"operation embed.ab: model small-1 does not serve embedding calls"},
		{"another group, chat model on the defaults", obj(core.KindOperation, "docs.embed", `{"group":"docs","type":"embedding"}`),
			"operation docs.embed: model small-1 does not serve embedding calls"},
	} {
		_, _, err := st.Put(ctx, c.in)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (!errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want ErrInvalid with %q", c.name, err, c.want)
		}
	}
}

// An unsorted operation's vendor order, under a model set only on its group or the project defaults, applies to the
// model a call names, so it is not checked against the defaults' model. One under a model the operation or an
// override sets is still checked, and so is one on an operation in any other group.
func TestUnsortedOperationVendorOrderIgnoresWiderModels(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	for _, in := range []core.PutObject{
		obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		obj(core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		obj(core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`),
		obj(core.KindModel, "small-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"b-2"}]}]}`),
		obj(core.KindSettings, "project", `{"defaults":{"model":"small-1"}}`),
		obj(core.KindGroup, "support", `{}`),
	} {
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", in.Kind, in.Name, err)
		}
	}

	const stray = "vendors names fake-b, which is not in the route of model small-1"
	for _, c := range []struct { // in order: the overrides name an operation written above them
		name string
		in   core.PutObject
		want string // "" means the write is accepted
	}{
		{"unsorted, the defaults' model", obj(core.KindOperation, "brand.new", `{"group":"unsorted","type":"chat","settings":{"vendors":["fake-b"]}}`), ""},
		{"override with no model on it", obj(core.KindOverride, "t1-b", `{"tenant":"t1","operation":"brand.new","settings":{"vendors":["fake-b"]}}`), ""},
		{"override with its own model", obj(core.KindOverride, "t1-small", `{"tenant":"t1","operation":"brand.new","settings":{"model":"small-1","vendors":["fake-b"]}}`), stray},
		{"unsorted, its own model", obj(core.KindOperation, "brand.own", `{"group":"unsorted","type":"chat","settings":{"model":"small-1","vendors":["fake-b"]}}`), stray},
		{"another group, the defaults' model", obj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"vendors":["fake-b"]}}`), stray},
	} {
		_, _, err := st.Put(ctx, c.in)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (!errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want ErrInvalid with %q", c.name, err, c.want)
		}
	}
}
