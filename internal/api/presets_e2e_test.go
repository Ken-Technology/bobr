// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/presets"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestPresetsEndToEnd is acceptance step 27: list the presets, add a vendor from one, and refuse an unknown one,
// all without a request to any vendor.
func TestPresetsEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	var list []presets.Preset
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "vendor", "presets", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(list))
	for i, p := range list {
		names[i] = p.Name
	}
	want := []string{"anthropic", "azure-openai", "bedrock", "cerebras", "deepgram", "deepinfra", "deepseek",
		"elevenlabs", "fireworks", "gemini", "groq", "lmstudio", "mistral", "ollama", "openai", "openrouter", "together",
		"vertex-anthropic", "vertex-gemini", "vllm", "xai"}
	if !slices.Equal(names, want) {
		t.Fatalf("vendor presets names:\n got  %v\n want %v", names, want)
	}

	srv.MustCLI(t, "vendor", "add", "my-groq", "--preset", "groq")
	var obj struct {
		Spec core.VendorSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "vendor", "my-groq", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Spec.Adapter != "openai" || obj.Spec.BaseURL != "https://api.groq.com/openai/v1" || obj.Spec.KeyRef != "my-groq" ||
		obj.Spec.Dialect == nil || obj.Spec.Dialect.Thinking != core.DialectReasoningEffort {
		t.Fatalf("my-groq: %+v, dialect %+v", obj.Spec, obj.Spec.Dialect)
	}

	stdout, stderr, code := srv.CLI(t, "vendor", "add", "nope", "--preset", "nope")
	if code == 0 || !strings.Contains(stderr, `"nope"`) || !strings.Contains(stderr, "groq") {
		t.Fatalf("vendor add nope --preset nope: exit %d\nstderr: %s\nstdout: %s", code, stderr, stdout)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/nope", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("vendor nope after a refused add: %d %s", resp.StatusCode, body)
	}

	if reqs := fakeA.Requests(); len(reqs) != 0 {
		t.Fatalf("fake-a got %d requests, want none: %+v", len(reqs), reqs)
	}
}

// TestPresetsAddEveryKnownAdapter adds a vendor from every preset whose adapter and auth mode this binary has,
// so the server's vendor validation accepts each of them. A preset whose auth mode is registered but that its
// adapter does not sign with is not skipped: the add fails, and so does the test.
func TestPresetsAddEveryKnownAdapter(t *testing.T) {
	srv := servertest.Start(t)
	added := 0
	for _, p := range presets.All() {
		if !core.KnownAdapter(p.Adapter) {
			t.Logf("skip %s: adapter %s is not in this binary", p.Name, p.Adapter)
			continue
		}
		if auth := cmp.Or(p.Auth, core.AuthHeader); !core.KnownAuth(auth) {
			t.Logf("skip %s: auth mode %s is not in this binary", p.Name, auth)
			continue
		}
		args := []string{"vendor", "add", "p-" + p.Name, "--preset", p.Name}
		if strings.Contains(p.BaseURL, "{region}") {
			args = append(args, "--region", "us-east-1")
		}
		if p.Name == "azure-openai" {
			args = append(args, "--base-url", "https://example.openai.azure.com/openai/v1")
		}
		srv.MustCLI(t, args...)
		added++
	}
	if added == 0 {
		t.Fatal("no preset was added")
	}
	t.Logf("added %d of %d presets", added, len(presets.All()))

	// A gemini vendor on Vertex serves chat, not embedding: the model write is refused, not each call.
	model := func(name, typ string) (*http.Response, []byte) {
		return srv.Do(t, "PUT", "/admin/v1/objects/model/"+name, `{"spec":{"types":["`+typ+`"],
			"route":[{"vendors":[{"vendor":"p-vertex-gemini","vendor_model":"gemini-x"}]}]}}`, core.HeaderReason, "test")
	}
	resp, body := model("vertex-embed", "embedding")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"model vertex-embed: vendor p-vertex-gemini (adapter gemini) does not serve embedding")
	if resp, body := model("vertex-chat", "chat"); resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("a chat model on p-vertex-gemini: %d %s", resp.StatusCode, body)
	}
}

// TestAdaptersEndToEnd lists the adapters through the CLI, and checks who may read both lists.
func TestAdaptersEndToEnd(t *testing.T) {
	srv := servertest.Start(t)

	var list []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "adapters", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range list {
		var name string
		var types []core.OperationType
		if err := json.Unmarshal(a["name"], &name); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(a["types"], &types); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
		keys := make([]string, 0, len(a))
		for k := range a {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if want := []string{"auth", "dialects", "key_header", "name", "types"}; !slices.Equal(keys, want) {
			t.Errorf("adapter %s has the fields %v, want %v", name, keys, want)
		}
		if name == "openai" {
			for _, typ := range []core.OperationType{core.TypeChat, core.TypeEmbedding, core.TypeRerank} {
				if !slices.Contains(types, typ) {
					t.Errorf("openai types %v lack %s", types, typ)
				}
			}
		}
	}
	if !slices.IsSorted(names) {
		t.Errorf("adapters are not sorted by name: %v", names)
	}
	for _, want := range []string{"openai", "anthropic", "wire"} {
		if !slices.Contains(names, want) {
			t.Errorf("adapters %v lack %s", names, want)
		}
	}

	keys := rolesKeys(t, srv)
	for _, path := range []string{"/admin/v1/adapters", "/admin/v1/presets"} {
		if resp, body := srv.Do(t, "GET", path, "", "Authorization", "Bearer "+keys[core.RoleRead]); resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s as read: %d %s", path, resp.StatusCode, body)
		}
		if resp, body := srv.Do(t, "GET", path, "", "Authorization", "Bearer "+keys[core.RoleCall]); resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s as call: %d %s, want 403", path, resp.StatusCode, body)
		}
	}
}
