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

// ocronly is a test adapter that serves only ocr; chatonly serves chat and has no fast mode.
func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "ocronly", Types: []core.OperationType{core.TypeOCR}})
	core.RegisterAdapter(core.AdapterInfo{Name: "chatonly", Types: []core.OperationType{core.TypeChat}})
}

// A model or vendor write that leaves a route vendor unable to serve its model is refused, on every write
// path, and nothing is written.
func TestAdapterTypesCheck(t *testing.T) {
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
	refused := func(name string, err error, want string) {
		t.Helper()
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want ErrInvalid with %q", name, err, want)
		}
	}
	absent := func(kind core.Kind, name string) {
		t.Helper()
		if _, err := st.GetObject(ctx, "demo", kind, name); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s %s was written: %v", kind, name, err)
		}
	}
	model := func(name, types, rv, rest string) core.PutObject {
		return obj(core.KindModel, name, `{"types":[`+types+`],"route":[{"vendors":[`+rv+`]}]`+rest+`}`)
	}
	must(obj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))
	must(obj(core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`))
	must(obj(core.KindVendor, "ocr-1", `{"adapter":"ocronly","base_url":"http://127.0.0.1:9"}`))
	must(obj(core.KindVendor, "toggle", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","dialect":{"thinking":"enable_thinking"}}`))
	must(obj(core.KindVendor, "plain", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))

	// A type the adapter does not serve.
	_, _, err := st.Put(ctx, model("judge-bad", `"evaluation"`, `{"vendor":"fake-a","vendor_model":"j-1"}`, ""))
	if err == nil || err.Error() != "model judge-bad: vendor fake-a (adapter openai) does not serve evaluation" || !errors.Is(err, core.ErrInvalid) {
		t.Errorf("judge-bad: got %v", err)
	}
	absent(core.KindModel, "judge-bad")

	for _, c := range []struct {
		name string
		in   core.PutObject
		want string // "" means the write is accepted
	}{
		{"via chat with json_schema", model("judge-ok", `"evaluation"`, `{"vendor":"fake-a","vendor_model":"j-1","via":"chat"}`,
			`,"capabilities":{"json_schema":true}`), ""},
		{"via chat, json_schema on the route vendor", model("judge-rv", `"evaluation","chat"`,
			`{"vendor":"fake-a","vendor_model":"j-1","via":"chat","capabilities":{"json_schema":true}}`, ""), ""},
		{"via chat without json_schema", model("judge-nojs", `"evaluation"`, `{"vendor":"fake-a","vendor_model":"j-1","via":"chat"}`, ""),
			"model judge-nojs: vendor fake-a: via chat needs json_schema in the capabilities"},
		{"via chat, the route vendor's capabilities win", model("judge-rvoff", `"evaluation"`,
			`{"vendor":"fake-a","vendor_model":"j-1","via":"chat","capabilities":{"json_schema":false}}`, `,"capabilities":{"json_schema":true}`),
			"model judge-rvoff: vendor fake-a: via chat needs json_schema in the capabilities"},
		{"via chat on an adapter with no chat", model("ocr-via", `"ocr"`, `{"vendor":"ocr-1","vendor_model":"o-1","via":"chat"}`,
			`,"capabilities":{"json_schema":true}`), "model ocr-via: vendor ocr-1 (adapter ocronly) does not serve chat, which via chat needs"},
		{"via chat for a type the bridge does not serve", model("emb-via", `"embedding"`, `{"vendor":"fake-a","vendor_model":"e-1","via":"chat"}`,
			`,"capabilities":{"json_schema":true}`),
			"model emb-via: vendor fake-a cannot serve embedding through chat; via chat serves chat, evaluation and ocr"},
		{"a dialect on an adapter that takes none", model("claude-d", `"chat"`,
			`{"vendor":"fake-b","vendor_model":"c-1","dialect":{"thinking":"reasoning_effort"}}`, ""),
			"model claude-d: vendor fake-b (adapter anthropic) takes no dialect"},
		{"body fields on an adapter that sends them", model("body-ok", `"chat"`,
			`{"vendor":"fake-a","vendor_model":"c-1","body":{"provider":{"ignore":["p1"]}}}`, ""), ""},
		{"body fields on an adapter that sends none", model("body-ocr", `"ocr"`,
			`{"vendor":"ocr-1","vendor_model":"o-1","body":{"provider":{"ignore":["p1"]}}}`, ""),
			"model body-ocr: vendor ocr-1 (adapter ocronly) sends no body fields of a route entry"},
		{"a toggle with none and one level", model("think-1", `"chat"`, `{"vendor":"toggle","vendor_model":"t-1"}`,
			`,"capabilities":{"thinking_levels":["none","low"]}`), ""},
		{"a toggle with two levels", model("think-3", `"chat"`, `{"vendor":"toggle","vendor_model":"t-1"}`,
			`,"capabilities":{"thinking_levels":["none","low","high"]}`),
			"model think-3: vendor toggle sends thinking as an on and off toggle (enable_thinking), so the model declares at most none and one other level"},
		{"the route vendor's dialect sends levels", model("think-re", `"chat"`,
			`{"vendor":"toggle","vendor_model":"t-1","dialect":{"thinking":"reasoning_effort"}}`, `,"capabilities":{"thinking_levels":["low","high"]}`), ""},
		{"an embedding model", model("emb", `"embedding"`, `{"vendor":"fake-a","vendor_model":"e-1"}`, ""), ""},
		{"two levels on a plain vendor", model("think-2", `"chat"`, `{"vendor":"plain","vendor_model":"p-1"}`,
			`,"capabilities":{"thinking_levels":["low","high"]}`), ""},
		{"a vendor that does not exist", model("ghost-m", `"evaluation"`, `{"vendor":"ghost","vendor_model":"g-1"}`, ""),
			"model ghost-m routes to vendor ghost, which does not exist"},
	} {
		_, _, err := st.Put(ctx, c.in)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "":
			refused(c.name, err, c.want)
			absent(core.KindModel, c.in.Name)
		}
	}

	// A vendor write is checked against every model that routes to it.
	_, _, err = st.Put(ctx, obj(core.KindVendor, "fake-a", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`))
	refused("fake-a to anthropic", err, "model emb: vendor fake-a (adapter anthropic) does not serve embedding")
	_, _, err = st.Put(ctx, obj(core.KindVendor, "plain", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","dialect":{"thinking":"thinking_type"}}`))
	refused("plain gets a toggle", err, "model think-2: vendor plain sends thinking as an on and off toggle (thinking_type)")
	for _, name := range []string{"fake-a", "plain"} {
		o, err := st.GetObject(ctx, "demo", core.KindVendor, name)
		if err != nil || o.Version != 1 {
			t.Errorf("vendor %s: version %v, %v; want the first version kept", name, o, err)
		}
	}
	// A change that keeps every route servable is accepted.
	must(obj(core.KindVendor, "plain", `{"adapter":"openai","base_url":"http://127.0.0.1:8/v1"}`))

	// A batch is checked as it will leave the registry: a vendor and the model that routes to it may come together.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		obj(core.KindVendor, "ocr-2", `{"adapter":"ocronly","base_url":"http://127.0.0.1:9"}`),
		model("ocr-m", `"ocr"`, `{"vendor":"ocr-2","vendor_model":"o-2"}`, ""),
	}); err != nil {
		t.Errorf("an ocr vendor and its model in one batch: %v", err)
	}
	for _, dry := range []bool{false, true} {
		batch := []core.PutObject{
			obj(core.KindVendor, "ocr-3", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
			model("ocr-m3", `"ocr"`, `{"vendor":"ocr-3","vendor_model":"o-3"}`, ""),
		}
		for i := range batch {
			batch[i].DryRun = dry
		}
		_, _, err := st.PutMany(ctx, batch)
		refused("an ocr model on an openai vendor in one batch", err, "model ocr-m3: vendor ocr-3 (adapter openai) does not serve ocr")
		absent(core.KindVendor, "ocr-3")
		absent(core.KindModel, "ocr-m3")
	}
	// The batch's own model writes and deletes count for a vendor write: emb leaves fake-a, so fake-a may move
	// to an adapter with no embedding.
	for _, c := range []struct {
		name string
		emb  core.PutObject
		dry  bool
	}{
		{"emb deleted", core.PutObject{Project: "demo", Kind: core.KindModel, Name: "emb", Delete: true, Reason: "test", Actor: "admin",
			ActorKind: "key"}, true},
		{"emb moved", model("emb", `"embedding"`, `{"vendor":"plain","vendor_model":"e-1"}`, ""), false},
	} {
		batch := []core.PutObject{obj(core.KindVendor, "fake-a", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`), c.emb}
		for i := range batch {
			batch[i].DryRun = c.dry
		}
		if _, _, err := st.PutMany(ctx, batch); err != nil && !errors.Is(err, core.ErrNoChange) {
			t.Errorf("fake-a to anthropic, %s: %v", c.name, err)
		}
	}
	if o, err := st.GetObject(ctx, "demo", core.KindVendor, "fake-a"); err != nil || o.Version != 2 {
		t.Errorf("vendor fake-a: %v, %v; want version 2", o, err)
	}
}

// A fast entry goes only on a vendor that sends its speed: anthropic on Anthropic's own API, not on vertex and not on
// another host that speaks the Messages API, such as a gateway's; openai where the merged dialect says how the host
// takes it; an adapter with no FastMode never. A model write and a vendor write are both checked.
func TestAdapterTypesFastMode(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	model := func(name, rv string) core.PutObject {
		return obj(core.KindModel, name, `{"types":["chat"],"price":{"input":4,"output":20},"route":[{"vendors":[`+rv+`]}]}`)
	}
	fast := func(vendor, extra string) string {
		return `{"vendor":"` + vendor + `","vendor_model":"large-1","speed":"fast","price":{"input":8,"output":40}` + extra + `}`
	}
	for _, v := range []core.PutObject{
		obj(core.KindVendor, "plain", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		obj(core.KindVendor, "gateway", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","dialect":{"speed":"provider_options"}}`),
		obj(core.KindVendor, "claude", `{"adapter":"anthropic","base_url":"https://api.anthropic.com"}`),
		obj(core.KindVendor, "claude-gw", `{"adapter":"anthropic","base_url":"https://gateway.example.com/v1"}`),
		obj(core.KindVendor, "claude-gcp", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9","platform":"vertex","region":"us-east5"}`),
		obj(core.KindVendor, "other", `{"adapter":"chatonly","base_url":"http://127.0.0.1:9"}`),
	} {
		if _, _, err := st.Put(ctx, v); err != nil {
			t.Fatalf("put vendor %s: %v", v.Name, err)
		}
	}
	for _, c := range []struct {
		name string
		in   core.PutObject
		want string // "" means the write is accepted
	}{
		{"anthropic", model("fast-claude", fast("claude", "")), ""},
		{"a gateway whose dialect has a speed", model("fast-gw", fast("gateway", "")), ""},
		{"the route vendor's dialect gives the speed", model("fast-rv", fast("plain", `,"dialect":{"speed":"provider_options"}`)), ""},
		{"openai with no speed in its dialect", model("fast-plain", fast("plain", "")),
			"model fast-plain: vendor plain (adapter openai) cannot send speed fast; a host that has a fast mode says how it takes it in its dialect's speed"},
		{"an adapter with no fast mode", model("fast-other", fast("other", "")), "model fast-other: vendor other (adapter chatonly) cannot send speed fast"},
		{"anthropic on vertex", model("fast-gcp", fast("claude-gcp", "")),
			"model fast-gcp: vendor claude-gcp (adapter anthropic) cannot send speed fast; platform vertex has no fast mode"},
		{"anthropic on another host", model("fast-msgs", fast("claude-gw", "")),
			"model fast-msgs: vendor claude-gw (adapter anthropic) cannot send speed fast; only Anthropic's own API, https://api.anthropic.com, takes its speed"},
		{"a standard entry anywhere", model("std-other", `{"vendor":"other","vendor_model":"large-1"}`), ""},
	} {
		_, _, err := st.Put(ctx, c.in)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (!errors.Is(err, core.ErrInvalid) || err.Error() != c.want):
			t.Errorf("%s: got %v, want ErrInvalid %q", c.name, err, c.want)
		}
	}

	// A vendor that drops the speed from its dialect would leave fast-gw unable to send it: refused, first version kept.
	_, _, err := st.Put(ctx, obj(core.KindVendor, "gateway", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))
	if want := "model fast-gw: vendor gateway (adapter openai) cannot send speed fast"; !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("gateway drops its speed: got %v, want ErrInvalid %q", err, want)
	}
	if o, err := st.GetObject(ctx, "demo", core.KindVendor, "gateway"); err != nil || o.Version != 1 {
		t.Errorf("vendor gateway: %v, %v; want the first version kept", o, err)
	}
	// So does a vendor that moves to a platform with no fast mode, or to another host.
	_, _, err = st.Put(ctx, obj(core.KindVendor, "claude", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9","platform":"vertex","region":"us-east5"}`))
	if want := "model fast-claude: vendor claude (adapter anthropic) cannot send speed fast; platform vertex has no fast mode"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Errorf("claude moves to vertex: got %v, want ErrInvalid %q", err, want)
	}
	_, _, err = st.Put(ctx, obj(core.KindVendor, "claude", `{"adapter":"anthropic","base_url":"https://gateway.example.com/v1"}`))
	if want := "model fast-claude: vendor claude (adapter anthropic) cannot send speed fast; only Anthropic's own API"; !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("claude moves to another host: got %v, want ErrInvalid %q", err, want)
	}
}
