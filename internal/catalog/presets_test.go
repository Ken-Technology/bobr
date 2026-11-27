// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// presetsAddSpec prepares vendor add with v and returns the request's spec, after checking the request is the
// create of the vendor v names.
func presetsAddSpec(t *testing.T, v Values) core.VendorSpec {
	t.Helper()
	req, err := mustFind(t, "vendor", "add").Prepare(v)
	if err != nil {
		t.Fatalf("vendor add %v: %v", v, err)
	}
	body, ok := req.Body.(map[string]any)
	if req.Method != "PUT" || req.Path != "/admin/v1/objects/vendor/"+v.String("name") || !ok || body["expected_version"] != 0 {
		t.Fatalf("vendor add %v: request %+v", v, req)
	}
	spec, ok := body["spec"].(core.VendorSpec)
	if !ok {
		t.Fatalf("vendor add %v: spec %T", v, body["spec"])
	}
	return spec
}

// presetsAddError prepares vendor add with v and returns its error text, failing the test when there is none.
func presetsAddError(t *testing.T, v Values) string {
	t.Helper()
	_, err := mustFind(t, "vendor", "add").Prepare(v)
	if err == nil {
		t.Fatalf("vendor add %v: no error", v)
	}
	return err.Error()
}

func TestPresetsVendorAddFill(t *testing.T) {
	got := presetsAddSpec(t, Values{"name": "my-groq", "preset": "groq"})
	want := core.VendorSpec{Adapter: "openai", BaseURL: "https://api.groq.com/openai/v1", KeyRef: "my-groq",
		Dialect: &core.Dialect{Thinking: core.DialectReasoningEffort}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("spec:\ngot  %+v\nwant %+v", got, want)
	}
}

func TestPresetsVendorAddOverrides(t *testing.T) {
	// A flag replaces its field; --dialect merges key by key over the preset's dialect.
	got := presetsAddSpec(t, Values{"name": "my-groq", "preset": "groq", "base-url": "https://proxy.example/v1",
		"dialect": []string{"stream_usage=none"}})
	want := core.VendorSpec{Adapter: "openai", BaseURL: "https://proxy.example/v1", KeyRef: "my-groq",
		Dialect: &core.Dialect{Thinking: core.DialectReasoningEffort, StreamUsage: core.DialectNone}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("groq with --base-url and --dialect:\ngot  %+v\nwant %+v", got, want)
	}
	// The flags that replace a field.
	got = presetsAddSpec(t, Values{"name": "g", "preset": "groq", "adapter": "anthropic", "key-header": "x-key",
		"max-tokens-field": "max_completion_tokens", "auth": "header", "platform": "vertex", "region": "r1", "service": "s1",
		"project": "p1", "dialect": []string{"thinking=none"}})
	want = core.VendorSpec{Adapter: "anthropic", BaseURL: "https://api.groq.com/openai/v1", KeyRef: "g", KeyHeader: "x-key",
		MaxTokensField: "max_completion_tokens", Auth: "header", Platform: "vertex", Region: "r1", Service: "s1", Project: "p1",
		Dialect: &core.Dialect{Thinking: core.DialectNone}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("groq with every replacing flag:\ngot  %+v\nwant %+v", got, want)
	}

	// {region} is filled from --region.
	got = presetsAddSpec(t, Values{"name": "my-bedrock", "preset": "bedrock", "region": "eu-west-1"})
	want = core.VendorSpec{Adapter: "bedrock", BaseURL: "https://bedrock-runtime.eu-west-1.amazonaws.com", KeyRef: "my-bedrock",
		Auth: core.AuthSigV4, Region: "eu-west-1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bedrock with --region:\ngot  %+v\nwant %+v", got, want)
	}
	// A vertex preset keeps its platform and auth.
	got = presetsAddSpec(t, Values{"name": "my-vertex", "preset": "vertex-gemini", "region": "europe-west4"})
	want = core.VendorSpec{Adapter: "gemini", BaseURL: "https://europe-west4-aiplatform.googleapis.com", KeyRef: "my-vertex",
		Auth: core.AuthGoogleServiceAccount, Platform: "vertex", Region: "europe-west4"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("vertex-gemini with --region:\ngot  %+v\nwant %+v", got, want)
	}
	if msg := presetsAddError(t, Values{"name": "my-bedrock", "preset": "bedrock"}); msg !=
		"preset bedrock needs --region: its base URL is https://bedrock-runtime.{region}.amazonaws.com" {
		t.Fatalf("bedrock without --region: %s", msg)
	}
	// A --base-url without {region} is kept as given, and --region still sets the region: the Vertex `global`
	// location, as the preset note gives it. The region goes into the Vertex path, and a Vertex vendor needs one.
	got = presetsAddSpec(t, Values{"name": "my-vertex", "preset": "vertex-anthropic", "region": "global",
		"base-url": "https://aiplatform.googleapis.com"})
	if got.BaseURL != "https://aiplatform.googleapis.com" || got.Region != "global" || got.Platform != "vertex" {
		t.Fatalf("vertex-anthropic with --region global --base-url: %+v", got)
	}

	// azure-openai has no base URL: --base-url is required, and the preset's key header stays.
	if msg := presetsAddError(t, Values{"name": "my-azure", "preset": "azure-openai"}); msg !=
		"preset azure-openai has no base URL: pass --base-url (see https://learn.microsoft.com/azure/ai-foundry/openai/reference)" {
		t.Fatalf("azure-openai without --base-url: %s", msg)
	}
	got = presetsAddSpec(t, Values{"name": "my-azure", "preset": "azure-openai", "base-url": "https://example.openai.azure.com/openai/v1"})
	want = core.VendorSpec{Adapter: "openai", BaseURL: "https://example.openai.azure.com/openai/v1", KeyRef: "my-azure", KeyHeader: "api-key"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("azure-openai with --base-url:\ngot  %+v\nwant %+v", got, want)
	}

	// --header and --query merge key by key; the preset itself is not changed by a fill.
	got = presetsAddSpec(t, Values{"name": "my-or", "preset": "openrouter", "header": []string{"X-Title=bobr"},
		"query": []string{"a=1", "b=2"}, "dialect": []string{"cost_field=openrouter", "thinking=none"}})
	want = core.VendorSpec{Adapter: "openai", BaseURL: "https://openrouter.ai/api/v1", KeyRef: "my-or",
		Headers: map[string]string{"X-Title": "bobr"}, Query: map[string]string{"a": "1", "b": "2"},
		Dialect: &core.Dialect{Thinking: core.DialectNone, CostField: core.DialectOpenRouter}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openrouter with --header, --query and --dialect:\ngot  %+v\nwant %+v", got, want)
	}
	got = presetsAddSpec(t, Values{"name": "my-or", "preset": "openrouter"})
	if got.Dialect == nil || got.Dialect.Thinking != core.DialectReasoning || got.Query != nil || got.Headers != nil {
		t.Fatalf("openrouter after a fill with flags: %+v, dialect %+v", got, got.Dialect)
	}
}

// A preset's static query merges with --query key by key.
func TestPresetsVendorAddQueryMerge(t *testing.T) {
	spec, err := vendorFlags(core.VendorSpec{Adapter: "openai", BaseURL: "https://q.example/v1",
		Query: map[string]string{"api-version": "1", "keep": "k"}}, Values{"query": []string{"api-version=2", "x=y"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"api-version": "2", "keep": "k", "x": "y"}; !reflect.DeepEqual(spec.Query, want) {
		t.Fatalf("query %v, want %v", spec.Query, want)
	}
}

func TestPresetsVendorAddErrors(t *testing.T) {
	msg := presetsAddError(t, Values{"name": "nope", "preset": "nope"})
	for _, want := range []string{`"nope"`, "groq", "openai", "vertex-gemini"} {
		if !strings.Contains(msg, want) {
			t.Errorf("unknown preset: %q does not hold %s", msg, want)
		}
	}
	if msg := presetsAddError(t, Values{"name": "x"}); msg != "--adapter is required" {
		t.Errorf("no preset, no adapter: %q", msg)
	}
	if msg := presetsAddError(t, Values{"name": "x", "adapter": "openai"}); msg != "--base-url is required" {
		t.Errorf("no preset, no base URL: %q", msg)
	}
	// Without a preset, the spec is the one vendor add made before presets.
	got := presetsAddSpec(t, Values{"name": "fake-a", "adapter": "openai", "base-url": "http://127.0.0.1:9901/v1",
		"key-header": "api-key", "max-tokens-field": "max_completion_tokens", "header": []string{"X-A=1"}})
	want := core.VendorSpec{Adapter: "openai", BaseURL: "http://127.0.0.1:9901/v1", KeyRef: "fake-a", KeyHeader: "api-key",
		MaxTokensField: "max_completion_tokens", Headers: map[string]string{"X-A": "1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("no preset:\ngot  %+v\nwant %+v", got, want)
	}
	// An empty --base-url without a preset is left to the server, as before.
	if got := presetsAddSpec(t, Values{"name": "e", "adapter": "openai", "base-url": ""}); got.BaseURL != "" {
		t.Fatalf("empty --base-url: %+v", got)
	}
}

func TestAdaptersAndPresetsCommands(t *testing.T) {
	for _, tc := range []struct {
		words      []string
		path, tool string
	}{
		{[]string{"adapters"}, "/admin/v1/adapters", "adapters"},
		{[]string{"vendor", "presets"}, "/admin/v1/presets", "vendor_presets"},
	} {
		c := mustFind(t, tc.words...)
		if c.Write || c.Mutates || c.CLIOnly || c.Print == nil {
			t.Errorf("%v: write %v, mutates %v, CLI only %v, print %v", tc.words, c.Write, c.Mutates, c.CLIOnly, c.Print != nil)
		}
		req, err := c.Prepare(Values{})
		if err != nil || req.Method != "GET" || req.Path != tc.path || req.Query != nil || req.Body != nil || req.Header != nil {
			t.Errorf("%v: request %+v, %v", tc.words, req, err)
		}
		if got := ToolName(c); got != tc.tool {
			t.Errorf("%v: tool name %s, want %s", tc.words, got, tc.tool)
		}
	}
	// vendor add takes --preset.
	if !slices.ContainsFunc(mustFind(t, "vendor", "add").Args, func(a Arg) bool { return a.Name == "preset" && a.Kind == ArgString }) {
		t.Error("vendor add has no --preset")
	}
}

func TestAdaptersPrint(t *testing.T) {
	var out bytes.Buffer
	body := `[{"name":"anthropic","types":["chat"],"auth":["header","google_service_account"],"key_header":"x-api-key","dialects":false},
		{"name":"mapped","types":[],"auth":["header"],"key_header":"","dialects":false},
		{"name":"openai","types":["chat","embedding","rerank"],"auth":["header"],"key_header":"","dialects":true}]`
	if err := printAdapters(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"NAME", "TYPES", "AUTH", "KEY", "HEADER"},
		{"anthropic", "chat", "header,google_service_account", "x-api-key"},
		{"mapped", "(per", "vendor)", "header", "Authorization", "(Bearer)"},
		{"openai", "chat,embedding,rerank", "header", "Authorization", "(Bearer)"},
	}
	if got := spendLines(out.String()); !reflect.DeepEqual(got, want) {
		t.Fatalf("printed:\n%s", out.String())
	}
}

func TestPresetsPrint(t *testing.T) {
	var out bytes.Buffer
	body := `[{"name":"azure-openai","adapter":"openai","base_url":"","key_header":"api-key","types":["chat","embedding"],"docs_url":"https://d"},
		{"name":"groq","adapter":"openai","base_url":"https://api.groq.com/openai/v1","dialect":{"thinking":"reasoning_effort"},
		"types":["chat","transcription"],"docs_url":"https://d"}]`
	if err := printPresets(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"NAME", "ADAPTER", "BASE", "URL", "TYPES"},
		{"azure-openai", "openai", "(--base-url)", "chat,embedding"},
		{"groq", "openai", "https://api.groq.com/openai/v1", "chat,transcription"},
	}
	if got := spendLines(out.String()); !reflect.DeepEqual(got, want) {
		t.Fatalf("printed:\n%s", out.String())
	}
}
