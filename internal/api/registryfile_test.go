// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registryfile"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// registryfileSlice starts a server with acceptance step 2 registered.
func registryfileSlice(t *testing.T, tweaks ...func(*api.Parts)) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	return srv
}

// registryfileApply posts body to /admin/v1/apply with query, Content-Type contentType and a reason.
func registryfileApply(t *testing.T, srv *servertest.Server, contentType, query, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	path := "/admin/v1/apply"
	if query != "" {
		path += "?" + query
	}
	return srv.Do(t, "POST", path, body, append([]string{"Content-Type", contentType, core.HeaderReason, "test"}, header...)...)
}

// registryfileApplyOK is registryfileApply, which must answer 200; it returns the changes.
func registryfileApplyOK(t *testing.T, srv *servertest.Server, contentType, query, body string, header ...string) []core.Change {
	t.Helper()
	resp, body2 := registryfileApply(t, srv, contentType, query, body, header...)
	return registryfileChanges(t, resp, body2)
}

// registryfileChanges decodes a 200 answer of apply.
func registryfileChanges(t *testing.T, resp *http.Response, body []byte) []core.Change {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply: %d %s", resp.StatusCode, body)
	}
	var changes []core.Change
	if err := json.Unmarshal(body, &changes); err != nil || changes == nil {
		t.Fatalf("apply answered %s: %v", body, err)
	}
	return changes
}

// registryfileError checks an error answer: its status, its code and that its message holds every part.
func registryfileError(t *testing.T, resp *http.Response, body []byte, status int, code string, parts ...string) string {
	t.Helper()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if resp.StatusCode != status || json.Unmarshal(body, &e) != nil || e.Error.Code != code {
		t.Fatalf("got %d %s, want %d %s", resp.StatusCode, body, status, code)
	}
	for _, p := range parts {
		if !strings.Contains(e.Error.Message, p) {
			t.Errorf("message %q lacks %q", e.Error.Message, p)
		}
	}
	return e.Error.Message
}

// registryfileCount is the number of change rows of project demo.
func registryfileCount(t *testing.T, srv *servertest.Server) int {
	t.Helper()
	list, err := srv.Store.ListChanges(context.Background(), "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// registryfileExportYAML is GET /admin/v1/export as YAML.
func registryfileExportYAML(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/export", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/yaml" {
		t.Fatalf("export: %d %s %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	return string(body)
}

// registryfileExportJSON is GET /admin/v1/export as JSON.
func registryfileExportJSON(t *testing.T, srv *servertest.Server) []registryfile.Document {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/export", "", "Accept", "application/json")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("export: %d %s %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	var docs []registryfile.Document
	if err := json.Unmarshal(body, &docs); err != nil || docs == nil {
		t.Fatalf("export answered %s: %v", body, err)
	}
	return docs
}

// registryfileEdit returns docs as a JSON body, with the spec of kind name changed by edit
// (nil edit drops that document).
func registryfileEdit(t *testing.T, docs []registryfile.Document, kind core.Kind, name string, edit func(spec map[string]any)) string {
	t.Helper()
	var out []registryfile.Document
	found := false
	for _, d := range docs {
		if d.Kind == kind && d.Name == name {
			found = true
			if edit == nil {
				continue
			}
			var spec map[string]any
			if err := json.Unmarshal(d.Spec, &spec); err != nil {
				t.Fatal(err)
			}
			edit(spec)
			b, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			d.Spec = b
		}
		out = append(out, d)
	}
	if !found {
		t.Fatalf("no %s %s in %v", kind, name, docs)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExportRegistry(t *testing.T) {
	srv := servertest.Start(t)
	if got := registryfileExportYAML(t, srv); got != "" {
		t.Fatalf("export of an empty project = %q", got)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/export", "", "Accept", "application/json")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("JSON export of an empty project: %d %s", resp.StatusCode, body)
	}

	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	text := registryfileExportYAML(t, srv)
	order := []string{"vendor fake-a", "vendor fake-b", "model small-1", "group support", "operation support.reply"}
	last := -1
	for _, o := range order {
		kind, name, _ := strings.Cut(o, " ")
		at := strings.Index(text, "kind: "+kind+"\nname: "+name+"\nspec:")
		if at <= last {
			t.Fatalf("%s is at %d, after %d:\n%s", o, at, last, text)
		}
		last = at
	}
	if strings.Contains(text, "sk-fake-a") || strings.Contains(text, "kind: key") || strings.Contains(text, "kind: secret") {
		t.Fatalf("the export holds a key or a secret:\n%s", text)
	}
	docs := registryfileExportJSON(t, srv)
	if len(docs) != len(order) {
		t.Fatalf("JSON export has %d documents: %v", len(docs), docs)
	}
	for i, o := range order {
		if got := string(docs[i].Kind) + " " + docs[i].Name; got != o {
			t.Errorf("document %d is %s, want %s", i, got, o)
		}
	}
	back, err := registryfile.Decode([]byte(text))
	if err != nil || len(back) != len(docs) {
		t.Fatalf("the YAML export does not decode to the JSON one: %v %v", back, err)
	}
	for i := range docs {
		var x, y any
		_ = json.Unmarshal(back[i].Spec, &x)
		_ = json.Unmarshal(docs[i].Spec, &y)
		if xs, ys := registryfileJSON(t, x), registryfileJSON(t, y); xs != ys {
			t.Errorf("document %d: YAML %s, JSON %s", i, xs, ys)
		}
	}
}

// TestExportRegistryNamedKindsOrder: the export writes experiments, budgets, alerts and rate limits where
// GET /admin/v1/export's description names them, between override and catalog_source in core.AllKinds order,
// each kind's objects by name.
func TestExportRegistryNamedKindsOrder(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	routePut(t, srv, "rate_limit", "per-tenant", `{"split_by":["tenant"],"rpm":60,"at":"entry"}`)
	routePut(t, srv, "alert", "slow", `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5}}`)
	routePut(t, srv, "alert", "errors", `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.2}}`)
	routePut(t, srv, "budget", "monthly", `{"split_by":["tenant"],"limit":50}`)
	routePut(t, srv, "experiment", "concise", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`)
	var got []string
	for _, d := range registryfileExportJSON(t, srv) {
		got = append(got, string(d.Kind)+" "+d.Name)
	}
	want := []string{"vendor fake-a", "vendor fake-b", "model small-1", "group support", "operation support.reply",
		"experiment concise", "budget monthly", "alert errors", "alert slow", "rate_limit per-tenant"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("export order:\n got %v\nwant %v", got, want)
	}
}

func registryfileJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApplyRoundTripAndPrune(t *testing.T) {
	srv := registryfileSlice(t)
	model := `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},` +
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","capabilities":{"thinking_levels":["high"]},"timeout_ms":30000,"first_token_ms":3000,"first_answer_ms":6000,"idle_ms":10000,"max_input_tokens":2400}]},` +
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":`+model+`}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("put small-1: %d %s", resp.StatusCode, body)
	}
	exported := registryfileExportYAML(t, srv)
	docs, err := registryfile.Decode([]byte(exported))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if d.Kind == core.KindModel && (!strings.Contains(string(d.Spec), `"timeout_ms":30000`) ||
			!strings.Contains(string(d.Spec), `"first_token_ms":3000`) || !strings.Contains(string(d.Spec), `"first_answer_ms":6000`) ||
			!strings.Contains(string(d.Spec), `"idle_ms":10000`) || !strings.Contains(string(d.Spec), `"max_input_tokens":2400`) ||
			!strings.Contains(string(d.Spec), `"capabilities":{"thinking_levels":["high"]}`)) {
			t.Fatalf("export lacks the route vendor's timeouts or capabilities: %s\n%s", d.Spec, exported)
		}
	}

	// The export applied as it is changes nothing.
	before := registryfileCount(t, srv)
	if changes := registryfileApplyOK(t, srv, "application/yaml", "", exported); len(changes) != 0 {
		t.Fatalf("applying the export changed %+v", changes)
	}
	if got := registryfileCount(t, srv); got != before {
		t.Fatalf("applying the export wrote %d change rows", got-before)
	}

	// A JSON body.
	changes := registryfileApplyOK(t, srv, "application/json", "", `[{"kind":"group","name":"billing","spec":{}}]`)
	if len(changes) != 1 || changes[0].Kind != core.KindGroup || changes[0].Name != "billing" || changes[0].Version != 1 ||
		changes[0].Before != nil || changes[0].ID == 0 {
		t.Fatalf("JSON apply = %+v", changes)
	}

	// Without prune, billing stays.
	if changes := registryfileApplyOK(t, srv, "application/yaml", "", exported); len(changes) != 0 {
		t.Fatalf("applying the export without prune changed %+v", changes)
	}
	before = registryfileCount(t, srv)
	changes = registryfileApplyOK(t, srv, "application/yaml", "prune=true&dry_run=true", exported)
	if len(changes) != 1 || changes[0].Kind != core.KindGroup || changes[0].Name != "billing" || changes[0].After != nil ||
		changes[0].ID != 0 {
		t.Fatalf("prune dry run = %+v", changes)
	}
	if got := registryfileCount(t, srv); got != before {
		t.Fatalf("the prune dry run wrote %d change rows", got-before)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/billing", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the prune dry run deleted billing: %d", resp.StatusCode)
	}
	changes = registryfileApplyOK(t, srv, "application/yaml", "prune=true", exported)
	if len(changes) != 1 || changes[0].Name != "billing" || changes[0].After != nil || changes[0].ID == 0 {
		t.Fatalf("prune = %+v", changes)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/billing", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("billing after prune: %d", resp.StatusCode)
	}

	// A Content-Type with parameters is still JSON, and a real apply refreshes the snapshot at once,
	// well before the registry poll would.
	file := registryfileEdit(t, registryfileExportJSON(t, srv), core.KindModel, "small-1", func(spec map[string]any) {
		spec["price"].(map[string]any)["input"] = 7
	})
	if changes := registryfileApplyOK(t, srv, "application/json; charset=utf-8", "", file); len(changes) != 1 || changes[0].Name != "small-1" {
		t.Fatalf("price change = %+v", changes)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply", "")
	var res core.Resolved
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &res) != nil || res.Model.Price.Input != 7 {
		t.Fatalf("resolve right after the apply: %d %s; want input price 7", resp.StatusCode, body)
	}
}

func TestApplyCrossReferences(t *testing.T) {
	srv := registryfileSlice(t)
	before := registryfileCount(t, srv)
	file := `kind: model
name: small-1
spec:
  types: [chat]
  price: {input: 1, output: 2}
  route:
    - vendors:
        - vendor: fake-z
          vendor_model: small-1
---
kind: operation
name: billing.lost
spec: {group: nope, type: chat, settings: {model: small-1}}
---
kind: operation
name: misc.thing
spec: {group: unsorted, type: chat}
---
kind: override
name: tenant-a
spec: {tenant: t1, operation: support.reply, settings: {model: small-9}}
`
	for _, query := range []string{"dry_run=true", ""} {
		resp, body := registryfileApply(t, srv, "application/yaml", query, file)
		msg := registryfileError(t, resp, body, http.StatusBadRequest, "invalid", "this change names objects that do not exist: ",
			"operation billing.lost is in group nope, which does not exist; "+
				"override tenant-a names model small-9, which does not exist",
			"model small-1 routes to vendor fake-z, which does not exist")
		if strings.Contains(msg, "unsorted") || strings.Contains(msg, "misc.thing") {
			t.Errorf("group unsorted was refused: %s", msg)
		}
	}
	if got := registryfileCount(t, srv); got != before {
		t.Fatalf("the refused applies wrote %d change rows", got-before)
	}

	// Pruned away: vendor fake-a, while small-1 still routes to it.
	docs := registryfileExportJSON(t, srv)
	resp, body := registryfileApply(t, srv, "application/json", "prune=true", registryfileEdit(t, docs, core.KindVendor, "fake-a", nil))
	registryfileError(t, resp, body, http.StatusConflict, "conflict", "vendor fake-a is still used by model small-1")
	if got := registryfileCount(t, srv); got != before {
		t.Fatalf("the refused prune wrote %d change rows", got-before)
	}

	// A vendor order left dangling by a model the file changes.
	pinned := `{"spec":{"group":"support","type":"chat","settings":{"model":"small-1","vendors":["fake-b"]}}}`
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.pinned", pinned, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("put support.pinned: %d %s", resp.StatusCode, body)
	}
	before = registryfileCount(t, srv)
	docs = registryfileExportJSON(t, srv)
	cut := registryfileEdit(t, docs, core.KindModel, "small-1", func(spec map[string]any) {
		spec["route"] = spec["route"].([]any)[:1]
	})
	resp, body = registryfileApply(t, srv, "application/json", "", cut)
	msg := registryfileError(t, resp, body, http.StatusBadRequest, "invalid",
		"operation support.pinned: vendors names fake-b, which is not in the route of model small-1")
	if strings.Contains(msg, "do not exist") {
		t.Errorf("a vendor order is reported as a name that does not exist: %s", msg)
	}
	if got := registryfileCount(t, srv); got != before {
		t.Fatalf("a refused apply wrote %d change rows", got-before)
	}
}

func TestApplyBadBodies(t *testing.T) {
	srv := registryfileSlice(t)
	before := registryfileCount(t, srv)
	route := `"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]`
	for _, c := range []struct{ contentType, body, want string }{
		{"application/json", `[{"kind":"widget","name":"a","spec":{}}]`, `document 1: unknown kind "widget"`},
		{"application/json", `[{"kind":"group","name":"Support","spec":{}}]`, `document 1: group name "Support"`},
		{"application/json", `[{"kind":"settings","name":"main","spec":{}}]`, `not "main"`},
		{"application/json", `[{"kind":"group","name":"a","spec":{}},{"kind":"group","name":"a","spec":{}}]`, "group a appears twice"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],` + route + `,"colour":"red"}}]`, "model small-1: "},
		{"application/json", `[{"kind":"group","name":"a","spec":{},"extra":1}]`, "extra"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","timeout_ms":2000,"first_token_ms":2000}]}]}}]`,
			"route[0].vendors[0].first_token_ms: must be below timeout_ms (2000)"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":0}]}]}}]`,
			"route[0].vendors[0].max_input_tokens: must be at least 1; leave it out for no limit"},
		{"application/yaml", "kind: model\nname: small-1\nspec:\n  types: [chat]\n  route:\n    - vendors:\n        - {vendor: fake-a, vendor_model: small-1, max_input_tokens: -2400}\n",
			"route[0].vendors[0].max_input_tokens: must be at least 1; leave it out for no limit"},
		// A rate limit at entry and the route entry that names it are checked on load as on a write.
		{"application/json", `[{"kind":"rate_limit","name":"per-entry","spec":{"split_by":["tenant"],"rpm":1.5,"at":"entry"}}]`, "rpm"},
		{"application/yaml", "kind: rate_limit\nname: per-entry\nspec: {split_by: [tenant], rpm: -600, at: entry}\n", "rpm: must be above 0"},
		{"application/yaml", "kind: rate_limit\nname: per-entry\nspec: {split_by: [tenant], rpm: 600, at: entry, bucket_limits: {acme: -1}}\n",
			`bucket_limits: the limit of "acme" must be 0 (not limited) or more`},
		{"application/yaml", "kind: rate_limit\nname: per-entry\nspec: {split_by: [tenant], rpm: 600, at: entry, bucket_limits: {acme: 0.5}}\n", "bucket_limits"},
		{"application/yaml", "kind: rate_limit\nname: per-entry\nspec: {rpm: 600, at: entry, wait_ms: 1000}\n", "wait_ms: must be 0 with at entry"},
		{"application/yaml", "kind: model\nname: small-1\nspec:\n  types: [embedding]\n  route:\n    - vendors:\n        - {vendor: fake-a, vendor_model: small-1, rate_limit: per-entry}\n",
			"route[0].vendors[0].rate_limit: applies to chat and evaluation calls only, and the model's types include neither"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","rate_limit":"per-entry"}]}]}}]`,
			"route[0].vendors[0].rate_limit: applies to live calls only"},
		{"application/yaml", "kind: model\nname: small-1\nspec:\n  types: [chat]\n  route:\n    - vendors:\n        - {vendor: fake-a, vendor_model: small-1, rate_limit: per-entry}\n      pool: {}\n",
			"route[0].vendors[0].rate_limit: not supported on pool tiers"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","timeout_ms":2000,"first_answer_ms":2500}]}]}}]`,
			"route[0].vendors[0].first_answer_ms: must be below timeout_ms (2000)"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","first_token_ms":3000,"first_answer_ms":3000}]}]}}]`,
			"route[0].vendors[0].first_token_ms: must be below first_answer_ms (3000)"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","first_answer_ms":-1}]}]}}]`,
			"first_answer_ms: must be >= 0"},
		{"application/json", `[{"kind":"model","name":"small-1","spec":{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","idle_ms":0.5}]}]}}]`,
			"idle_ms"},
		{"application/json", `{"kind":"group"}`, "JSON array"},
		{"application/yaml", "kind: group\nname: a\nspec: {}\n---\nkinds: group\n", "document 2: "},
		{"application/yaml", "kind: [\n", "document 1: "},
	} {
		resp, body := registryfileApply(t, srv, c.contentType, "", c.body)
		registryfileError(t, resp, body, http.StatusBadRequest, "invalid", c.want)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/apply", "kind: group\nname: a\nspec: {}\n", "Content-Type", "application/yaml",
		core.HeaderReason, longNote)
	registryfileError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	resp, body = registryfileApply(t, srv, "application/yaml", "prune=maybe", "kind: group\nname: a\nspec: {}\n")
	registryfileError(t, resp, body, http.StatusBadRequest, "invalid", "prune must be true or false")
	resp, body = registryfileApply(t, srv, "application/yaml", "", strings.Repeat("#", 8<<20+1))
	registryfileError(t, resp, body, http.StatusBadRequest, "invalid", "the body is larger than 8 MiB")
	// No documents with prune would delete every object; a JSON null is not an array.
	objects := len(registryfileExportJSON(t, srv))
	for _, c := range []struct{ contentType, body string }{
		{"application/yaml", ""}, {"application/yaml", "# nothing here\n---\n"}, {"application/json", "[]"},
	} {
		resp, body = registryfileApply(t, srv, c.contentType, "prune=true", c.body)
		registryfileError(t, resp, body, http.StatusBadRequest, "invalid", "the file holds no documents: with prune it would delete every object")
	}
	resp, body = registryfileApply(t, srv, "application/json", "", "null")
	registryfileError(t, resp, body, http.StatusBadRequest, "invalid", "the body is not a JSON array of documents")
	if got := len(registryfileExportJSON(t, srv)); got != objects {
		t.Fatalf("%d objects after the refused applies, want %d", got, objects)
	}
	if got := registryfileCount(t, srv); got != before {
		t.Fatalf("refused applies wrote %d change rows", got-before)
	}
}

// registryfileRacer is a store whose next PutMany, once armed, first writes group support with another spec.
type registryfileRacer struct {
	core.Store
	armed atomic.Bool
}

func (s *registryfileRacer) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	if s.armed.CompareAndSwap(true, false) {
		_, _, err := s.Store.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support",
			Spec: json.RawMessage(`{"owners":["someone"]}`), Reason: "race", Actor: "racer", ActorKind: "system"})
		if err != nil {
			return nil, nil, err
		}
	}
	return s.Store.PutMany(ctx, puts)
}

func TestApplyConflict(t *testing.T) {
	racer := &registryfileRacer{}
	srv := registryfileSlice(t, func(p *api.Parts) { racer.Store, p.Store = p.Store, racer })
	docs := registryfileExportJSON(t, srv)
	file := registryfileEdit(t, docs, core.KindGroup, "support", func(spec map[string]any) { spec["owners"] = []string{"team-a"} })
	before := registryfileCount(t, srv)
	racer.armed.Store(true)
	resp, body := registryfileApply(t, srv, "application/json", "", file)
	registryfileError(t, resp, body, http.StatusConflict, "conflict", "group support")
	if got := registryfileCount(t, srv); got != before+1 {
		t.Fatalf("%d change rows after the race, want only the racer's 1", got-before)
	}
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindGroup, "support")
	if err != nil || !strings.Contains(string(obj.Spec), "someone") {
		t.Fatalf("group support after the conflict: %v %v", obj, err)
	}
}

func TestApplyNeedsAdmin(t *testing.T) {
	ctx := context.Background()
	srv := registryfileSlice(t)
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	raw := make([]byte, 40)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	for i := range raw {
		raw[i] = alphabet[int(raw[i])%len(alphabet)]
	}
	plain := "bobr_" + string(raw)
	sum := sha256.Sum256([]byte(plain))
	if _, err := srv.Store.CreateKey(ctx, core.APIKey{ID: core.NewID(), Project: "demo", Name: "changer", Role: core.RoleChange, Prefix: plain[:12]},
		hex.EncodeToString(sum[:]), core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	auth := rolesAs(plain)
	docs := registryfileExportJSON(t, srv)
	before := registryfileCount(t, srv)

	file := registryfileEdit(t, docs, core.KindVendor, "fake-a", func(spec map[string]any) { spec["base_url"] = "http://127.0.0.1:10/v1" })
	resp, body := registryfileApply(t, srv, "application/json", "", file, auth...)
	registryfileError(t, resp, body, http.StatusForbidden, "forbidden", "this change to vendor fake-a needs the admin role")
	file = registryfileEdit(t, docs, core.KindOperation, "support.reply", func(spec map[string]any) { spec["sensitive"] = true })
	resp, body = registryfileApply(t, srv, "application/json", "", file, auth...)
	registryfileError(t, resp, body, http.StatusForbidden, "forbidden", "this change to operation support.reply needs the admin role")
	if got := registryfileCount(t, srv); got != before {
		t.Fatalf("refused applies wrote %d change rows", got-before)
	}

	file = registryfileEdit(t, docs, core.KindModel, "small-1", func(spec map[string]any) { spec["price"].(map[string]any)["input"] = 3 })
	changes := registryfileApplyOK(t, srv, "application/json", "", file, auth...)
	if len(changes) != 1 || changes[0].Kind != core.KindModel || changes[0].Name != "small-1" || changes[0].Actor != "changer" {
		t.Fatalf("a change key's price change = %+v", changes)
	}
}

func TestApplyCLI(t *testing.T) {
	srv := registryfileSlice(t)
	_, errOut, code := srv.CLI(t, "apply", filepath.Join(t.TempDir(), "missing.yaml"))
	if code == 0 || !strings.Contains(errOut, "error: read ") {
		t.Fatalf("apply of a missing file: exit %d, stderr %q", code, errOut)
	}

	var out, errBuf bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{Args: []string{"apply", "-", "--dry-run"}, Getenv: func(k string) string { return srv.Env[k] },
		Stdin: strings.NewReader("kind: group\nname: billing\nspec:\n  owners: [team-a]\n"), Stdout: &out, Stderr: &errBuf, Version: "test"})
	if code != 0 || out.String() != "would create group billing\n  owners[0]: (none) -> \"team-a\"\ndry run: nothing was written\n" {
		t.Fatalf("apply - --dry-run: exit %d\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("kind: group\nname: billing\nspec: {}\n---\nkind: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errOut, code = srv.CLI(t, "apply", bad)
	if code == 0 || !strings.Contains(errOut, "document 2: yaml: ") || strings.Contains(errOut, "error: invalid") {
		t.Fatalf("apply of a bad file: exit %d, stderr %q", code, errOut)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/billing", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("billing after the refused apply: %d", resp.StatusCode)
	}

	var docs []registryfile.Document
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "export", "--json")), &docs); err != nil || len(docs) != 5 {
		t.Fatalf("export --json: %v %v", docs, err)
	}

	// --prune with --dry-run lists the delete of an object the file leaves out, and deletes nothing.
	file := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(file, []byte(srv.MustCLI(t, "export")), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "group", "add", "billing")
	if dry := srv.MustCLI(t, "apply", file, "--prune", "--dry-run"); !strings.Contains(dry, "would delete group billing\n") ||
		!strings.Contains(dry, "dry run: nothing was written") {
		t.Fatalf("apply --prune --dry-run printed:\n%s", dry)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/billing", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("billing after the prune dry run: %d", resp.StatusCode)
	}
}

// TestExportApplyEndToEnd is acceptance step 17: export, change one model in the file, dry run, apply.
func TestExportApplyEndToEnd(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	changeCount := func() int {
		t.Helper()
		list, err := srv.Store.ListChanges(ctx, "demo", "", "", 0, 500)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}

	exported := srv.MustCLI(t, "export")
	if !strings.Contains(exported, "kind: model\nname: small-1\nspec:\n") {
		t.Fatalf("export has no model small-1:\n%s", exported)
	}
	if n := strings.Count(exported, "input: 1\n"); n != 1 {
		t.Fatalf("export has %d lines \"input: 1\", want 1:\n%s", n, exported)
	}
	path := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(exported, "input: 1\n", "input: 3\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	before := changeCount()

	// The dry run prints exactly that one change, and writes nothing.
	dry := srv.MustCLI(t, "apply", path, "--dry-run")
	var would []string
	for _, line := range strings.Split(dry, "\n") {
		if strings.HasPrefix(line, "would ") {
			would = append(would, line)
		}
	}
	if len(would) != 1 || !strings.HasPrefix(would[0], "would update model small-1 to version ") {
		t.Fatalf("dry run printed:\n%s", dry)
	}
	if !strings.Contains(dry, "  price.input: 1 -> 3\n") || !strings.Contains(dry, "dry run: nothing was written") {
		t.Fatalf("dry run printed:\n%s", dry)
	}
	var planned []core.Change
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "apply", path, "--dry-run", "--json")), &planned); err != nil {
		t.Fatal(err)
	}
	if len(planned) != 1 || planned[0].ID != 0 {
		t.Fatalf("dry run --json = %+v", planned)
	}
	if got := changeCount(); got != before {
		t.Fatalf("the dry run wrote %d change rows", got-before)
	}

	// The apply writes one audit row, and the new price.
	srv.MustCLI(t, "apply", path)
	if got := changeCount(); got != before+1 {
		t.Fatalf("the apply wrote %d change rows, want 1", got-before)
	}
	newest, err := srv.Store.ListChanges(ctx, "demo", "", "", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if c := newest[0]; c.Kind != core.KindModel || c.Name != "small-1" || c.Reason != "" || c.Actor != "admin" {
		t.Fatalf("the change = %+v", c)
	}
	obj, err := srv.Store.GetObject(ctx, "demo", core.KindModel, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	var m core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &m); err != nil || m.Price.Input != 3 {
		t.Fatalf("small-1 after apply: %s %v", obj.Spec, err)
	}

	// The same file again changes nothing.
	if again := srv.MustCLI(t, "apply", path); strings.TrimSpace(again) != "no changes" {
		t.Fatalf("second apply printed %q", again)
	}
}
