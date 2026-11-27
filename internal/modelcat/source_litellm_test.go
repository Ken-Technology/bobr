// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// liteLLMSample is testdata/catalog/litellm-sample.json.
func liteLLMSample(t *testing.T) []byte {
	t.Helper()
	return demoFile(t, "litellm-sample.json")
}

// llOffer is the batch's offer of provider and id; it fails the test when there is none.
func llOffer(t *testing.T, b core.SourceBatch, provider, id string) core.Offer {
	t.Helper()
	for _, o := range b.Offers {
		if o.Provider == provider && o.ProviderModel == id {
			return o
		}
	}
	t.Fatalf("no offer %s/%s in %+v", provider, id, b.Offers)
	return core.Offer{}
}

func TestLiteLLMParseOffers(t *testing.T) {
	b, err := liteLLMSource{}.Parse(liteLLMSample(t))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range b.Offers {
		got = append(got, o.Provider+"/"+o.ProviderModel)
		if o.ModelID != "" || o.LinkedBy != "" || o.Successor != "" {
			t.Errorf("offer %s/%s links %q by %q with successor %q, want no identity, no linked_by and no successor",
				o.Provider, o.ProviderModel, o.ModelID, o.LinkedBy, o.Successor)
		}
	}
	want := []string{"amazon-bedrock/acme.swift-3-v1", "azure/swift-2", "openai/ftp-source", "openai/odd-date",
		"openai/swift-1", "openai/swift-2", "openai/swift-cross"}
	if !slices.Equal(got, want) {
		t.Fatalf("offers %q, want %q", got, want)
	}
	if len(b.Models) != 0 || !b.AttachOnly {
		t.Errorf("%d identities, attach only %v: want none and true", len(b.Models), b.AttachOnly)
	}
}

func TestLiteLLMFacts(t *testing.T) {
	b, err := liteLLMSource{}.Parse(liteLLMSample(t))
	if err != nil {
		t.Fatal(err)
	}
	if o := llOffer(t, b, "openai", "swift-2"); o.RetiresAt != "2027-01-31" || o.SourceURL != "https://example.com/openai/swift-2" ||
		o.ContextWindow != 200000 || o.MaxOutput != 32000 || o.DeprecatedAt != "" || o.Status != "" {
		t.Errorf("openai/swift-2 = %+v", o)
	}
	if o := llOffer(t, b, "azure", "swift-2"); o.SourceURL != "https://example.com/azure/retire" || o.ContextWindow != 0 || o.MaxOutput != 0 {
		t.Errorf("azure/swift-2 = %+v, want deprecation_source before source and no limits", o)
	}
	if o := llOffer(t, b, "openai", "odd-date"); o.RetiresAt != "" {
		t.Errorf("openai/odd-date retires %q, want the date that is not YYYY-MM-DD dropped", o.RetiresAt)
	}
	if o := llOffer(t, b, "openai", "ftp-source"); o.SourceURL != "" {
		t.Errorf("openai/ftp-source has source URL %q, want none: only http and https", o.SourceURL)
	}

	// The first of deprecation_source and source that is an http or https URL of at most 2,048 bytes.
	long := "https://example.com/" + strings.Repeat("a", 2049-len("https://example.com/"))
	for _, c := range []struct{ row, want string }{
		{`"deprecation_source": "ftp://example.com/x", "source": "https://example.com/s"`, "https://example.com/s"},
		{`"deprecation_source": "HTTP://example.com/d"`, "HTTP://example.com/d"},
		{`"source": "` + long + `"`, ""},
		{`"source": "` + long[:2048] + `"`, long[:2048]},
		{`"source": "javascript:alert(1)"`, ""},
		{`"source": "https:///no-host"`, ""},
		{`"source": "/relative"`, ""},
	} {
		b, err := liteLLMSource{}.Parse([]byte(`{"openai/x": {"litellm_provider": "openai", ` + c.row + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		if o := llOffer(t, b, "openai", "x"); o.SourceURL != c.want {
			t.Errorf("row {%s}: source URL %q, want %q", c.row, o.SourceURL, c.want)
		}
	}
}

func TestLiteLLMProviderTable(t *testing.T) {
	cases := []struct{ litellm, key, provider, id string }{
		{"anthropic", "anthropic/claude-a", "anthropic", "claude-a"},
		{"anthropic", "claude-z", "anthropic", "claude-z"},
		{"openai", "openai/swift-a", "openai", "swift-a"},
		{"azure", "azure/swift-b", "azure", "swift-b"},
		{"gemini", "gemini/swift-c", "google", "swift-c"},
		{"vertex_ai-language-models", "vertex_ai/swift-d", "google-vertex", "swift-d"},
		{"vertex_ai-anthropic_models", "vertex_ai/y", "google-vertex-anthropic", "y"},
		{"bedrock", "bedrock/acme.e-v1", "amazon-bedrock", "acme.e-v1"},
		{"bedrock", "bedrock/converse/acme.f-v1", "amazon-bedrock", "converse/acme.f-v1"},
		{"bedrock_converse", "bedrock/converse/x", "amazon-bedrock", "x"},
		{"bedrock_converse", "bedrock/acme.g-v1", "amazon-bedrock", "acme.g-v1"},
		{"mistral", "mistral/swift-h", "mistral", "swift-h"},
		{"groq", "groq/swift-i", "groq", "swift-i"},
		{"deepseek", "deepseek/swift-j", "deepseek", "swift-j"},
		{"xai", "xai/swift-k", "xai", "swift-k"},
		{"together_ai", "together_ai/acme/swift-l", "togetherai", "acme/swift-l"},
		{"fireworks_ai", "fireworks_ai/accounts/acme/models/swift-m", "fireworks-ai", "accounts/acme/models/swift-m"},
		{"deepinfra", "deepinfra/acme/swift-n", "deepinfra", "acme/swift-n"},
		{"cerebras", "cerebras/swift-o", "cerebras", "swift-o"},
		{"cohere", "cohere/swift-p", "cohere", "swift-p"},
		{"cohere_chat", "cohere/swift-q", "cohere", "swift-q"},
		{"perplexity", "perplexity/swift-r", "perplexity", "swift-r"},
		{"openrouter", "openrouter/acme/swift-s", "openrouter", "acme/swift-s"},
		{"vercel_ai_gateway", "vercel_ai_gateway/acme/swift-t", "vercel", "acme/swift-t"},
		{"openai", "openai/openai/swift-u", "openai", "openai/swift-u"}, // one prefix is removed, once
		{"azure", "azure_ai/swift-v", "azure", "azure_ai/swift-v"},      // no prefix of its provider: the key stays whole
	}
	names := map[string]bool{}
	for _, c := range cases {
		names[c.litellm] = true
		row := fmt.Sprintf(`{%q: {"litellm_provider": %q}}`, c.key, c.litellm)
		b, skips, err := parseLiteLLM([]byte(row))
		if err != nil {
			t.Fatalf("%s: %v", row, err)
		}
		if len(b.Offers) != 1 || b.Offers[0].Provider != c.provider || b.Offers[0].ProviderModel != c.id {
			t.Errorf("%s gives %+v (skips %v), want %s/%s", row, b.Offers, skips, c.provider, c.id)
		}
	}
	// The table is exactly these providers: no other is read, and each offer provider is a valid name.
	if got := slices.Sorted(maps.Keys(llProviders)); !slices.Equal(got, slices.Sorted(maps.Keys(names))) {
		t.Errorf("the provider table names %q, want exactly %q", got, slices.Sorted(maps.Keys(names)))
	}
	for name, p := range llProviders {
		if !core.ValidName(p.Provider) {
			t.Errorf("%s maps to %q, which is not a provider name", name, p.Provider)
		}
	}
	for _, other := range []string{"azure_ai", "vertex_ai", "sagemaker", "ollama", "OpenAI", ""} {
		_, skips, err := parseLiteLLM([]byte(fmt.Sprintf(`{"x/swift": {"litellm_provider": %q}}`, other)))
		if err != nil || skips["unmapped_provider"] != 1 {
			t.Errorf("provider %q: skips %v, %v, want unmapped_provider", other, skips, err)
		}
	}
	if _, skips, _ := parseLiteLLM([]byte(`{"openai/swift": {"mode": "chat"}}`)); skips["unmapped_provider"] != 1 {
		t.Errorf("a row with no litellm_provider: skips %v, want unmapped_provider", skips)
	}
}

func TestLiteLLMSkips(t *testing.T) {
	b, skips, err := parseLiteLLM(liteLLMSample(t))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"invalid": 2, "unmapped_provider": 1, "moving_alias": 2, "duplicate": 1}
	if !reflect.DeepEqual(skips, want) {
		t.Errorf("skips %v, want %v", skips, want)
	}
	// bedrock/acme.swift-3-v1 sorts before bedrock/converse/acme.swift-3-v1: its limit is the one kept.
	if o := llOffer(t, b, "amazon-bedrock", "acme.swift-3-v1"); o.ContextWindow != 300000 {
		t.Errorf("amazon-bedrock/acme.swift-3-v1 has context window %d, want 300000 from the first key in sorted order", o.ContextWindow)
	}

	// Each row alone: the reason it is skipped, or "" when it is kept.
	long := strings.Repeat("a", 200)
	for _, c := range []struct{ name, file, reason string }{
		{"sample_spec", `{"sample_spec": {"litellm_provider": "openai"}}`, "invalid"},
		{"a string row", `{"openai/x": "swift"}`, "invalid"},
		{"a null row", `{"openai/x": null}`, "invalid"},
		{"a list row", `{"openai/x": [1]}`, "invalid"},
		{"an empty id", `{"openai/": {"litellm_provider": "openai"}}`, "invalid"},
		{"an id of 200 bytes", `{"openai/` + long + `": {"litellm_provider": "openai"}}`, ""},
		{"an id of 201 bytes", `{"openai/` + long + `b": {"litellm_provider": "openai"}}`, "invalid"},
		{"a space", `{"openai/swift x": {"litellm_provider": "openai"}}`, "invalid"},
		{"a tab", `{"openai/swift\tx": {"litellm_provider": "openai"}}`, "invalid"},
		{"a control character", `{"openai/swift\u0085x": {"litellm_provider": "openai"}}`, "invalid"},
		{"a no-break space", `{"openai/swift x": {"litellm_provider": "openai"}}`, "invalid"},
		{"a provider that is a number", `{"openai/x": {"litellm_provider": 1}}`, "invalid"},
		{"a limit that is a string", `{"openai/x": {"litellm_provider": "openai", "max_output_tokens": "8k"}}`, "invalid"},
		{"a limit that is not whole", `{"openai/x": {"litellm_provider": "openai", "max_input_tokens": 1.5}}`, "invalid"},
		{"a limit below 0", `{"openai/x": {"litellm_provider": "openai", "max_input_tokens": -1}}`, "invalid"},
		{"a limit over the column", `{"openai/x": {"litellm_provider": "openai", "max_output_tokens": 2147483648}}`, "invalid"},
		{"a limit at the column", `{"openai/x": {"litellm_provider": "openai", "max_output_tokens": 2147483647}}`, ""},
		{"a whole limit written 1e6", `{"openai/x": {"litellm_provider": "openai", "max_input_tokens": 1e6}}`, ""},
		{"a whole limit written 128000.0", `{"openai/x": {"litellm_provider": "openai", "max_output_tokens": 128000.0}}`, ""},
		{"a limit written 1.5e0", `{"openai/x": {"litellm_provider": "openai", "max_output_tokens": 1.5e0}}`, "invalid"},
		{"a limit over the column written 3e9", `{"openai/x": {"litellm_provider": "openai", "max_input_tokens": 3e9}}`, "invalid"},
		{"a cost that is a string", `{"openai/x": {"litellm_provider": "openai", "input_cost_per_token": "free"}}`, "invalid"},
		{"a cost below 0", `{"openai/x": {"litellm_provider": "openai", "output_cost_per_token": -1e-6}}`, "invalid"},
		{"a cost too large", `{"openai/x": {"litellm_provider": "openai", "cache_read_input_token_cost": 1e300}}`, "invalid"},
		{"a date that is a number", `{"openai/x": {"litellm_provider": "openai", "deprecation_date": 20270131}}`, "invalid"},
		{"a source that is a number", `{"openai/x": {"litellm_provider": "openai", "source": 5}}`, "invalid"},
		{"a deprecation source that is a list", `{"openai/x": {"litellm_provider": "openai", "deprecation_source": []}}`, "invalid"},
		{"alias_of that is a number", `{"openai/x": {"litellm_provider": "openai", "alias_of": 1}}`, "invalid"},
		{"alias_of", `{"openai/x": {"litellm_provider": "openai", "alias_of": "openai/y"}}`, "moving_alias"},
		{"-latest", `{"anthropic/claude-x-latest": {"litellm_provider": "anthropic"}}`, "moving_alias"},
		{"-LATEST", `{"swift-LATEST": {"litellm_provider": "openai"}}`, "moving_alias"},
		{"latest inside the id", `{"openai/swift-latest-1": {"litellm_provider": "openai"}}`, ""},
		{"keys this source does not read", `{"openai/x": {"litellm_provider": "openai", "mode": 7, "successor_model": 1}}`, ""},
		{"a null fact", `{"openai/x": {"litellm_provider": "openai", "max_input_tokens": null}}`, ""},
	} {
		b, skips, err := parseLiteLLM([]byte(c.file))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := ""
		for reason, n := range skips {
			if n > 0 {
				got = reason
			}
		}
		if got != c.reason || (c.reason == "") != (len(b.Offers) == 1) {
			t.Errorf("%s: skipped as %q with %d offers, want %q", c.name, got, len(b.Offers), c.reason)
		}
	}
	// A whole limit written with an exponent or a fraction part is read as that number.
	b, _, err = parseLiteLLM([]byte(`{"openai/x": {"litellm_provider": "openai", "max_input_tokens": 1e6, "max_output_tokens": 128000.0}}`))
	if err != nil || len(b.Offers) != 1 || b.Offers[0].ContextWindow != 1000000 || b.Offers[0].MaxOutput != 128000 {
		t.Errorf("limits 1e6 and 128000.0: %+v %v, want 1000000 and 128000", b.Offers, err)
	}
	// A date that is not YYYY-MM-DD, or that Postgres refuses, is dropped and the row kept.
	for _, d := range []string{"soon", "2027-02-30", "2027-1-31", "2027-01-31T00:00:00Z", "0000-01-01", ""} {
		b, _, err := parseLiteLLM([]byte(`{"openai/x": {"litellm_provider": "openai", "deprecation_date": "` + d + `"}}`))
		if err != nil || len(b.Offers) != 1 || b.Offers[0].RetiresAt != "" {
			t.Errorf("deprecation_date %q: %+v %v, want the row kept with no retire date", d, b.Offers, err)
		}
	}
}

// TestLiteLLMKeyCap: the file is read one key at a time, so key 100,001 fails the parse before the rest is read:
// a file cut short after it still gives the cap's error, not a JSON one.
func TestLiteLLMKeyCap(t *testing.T) {
	var file bytes.Buffer
	file.WriteString("{")
	for i := range maxLiteLLMKeys {
		fmt.Fprintf(&file, `"k%d":0,`, i)
	}
	atCap := append(slices.Clip(file.Bytes()[:file.Len()-1]), '}')
	if b, skips, err := parseLiteLLM(atCap); err != nil || len(b.Offers) != 0 || skips["invalid"] != maxLiteLLMKeys {
		t.Fatalf("100,000 keys: %d offers, %v, %v; want every row invalid and no error", len(b.Offers), skips, err)
	}
	file.WriteString(`"k-over":0,"k-cut":`) // key 100,001, then a file cut short
	_, _, err := parseLiteLLM(file.Bytes())
	if err == nil || !errors.Is(err, core.ErrInvalid) || err.Error() != "litellm: the file has more than 100000 keys" {
		t.Fatalf("100,001 keys, then a cut: %v, want the key cap's error", err)
	}
	// A file that is not one JSON object is still refused as not valid JSON.
	for _, bad := range []string{`{"a": 1`, `{"a": 1} {}`, `{"a": 1} x`, `{"a" 1}`, `{1: 2}`} {
		if _, _, err := parseLiteLLM([]byte(bad)); err == nil || !strings.Contains(err.Error(), "litellm: the file is not valid JSON") {
			t.Errorf("%s: %v, want not valid JSON", bad, err)
		}
	}
}

func TestLiteLLMCrossPrices(t *testing.T) {
	b, err := liteLLMSource{}.Parse(liteLLMSample(t))
	if err != nil {
		t.Fatal(err)
	}
	if p := llOffer(t, b, "openai", "swift-1").Price; !reflect.DeepEqual(p, core.Price{Input: 3}) {
		t.Errorf("openai/swift-1 price %+v, want exactly input 3", p)
	}
	if p := llOffer(t, b, "openai", "swift-2").Price; !reflect.DeepEqual(p, core.Price{Input: 2, Output: 8}) {
		t.Errorf("openai/swift-2 price %+v, want input 2 and output 8, with no source, URL or date", p)
	}
	b, err = liteLLMSource{}.Parse([]byte(`{"openai/c": {"litellm_provider": "openai", "input_cost_per_token": 1.1e-06,
		"cache_read_input_token_cost": 1.25e-07, "cache_creation_input_token_cost": 3.75e-06,
		"output_cost_per_reasoning_token": 1e-05, "output_cost_per_token": 4.4e-06, "input_cost_per_token_batches": 5e-07}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p := llOffer(t, b, "openai", "c").Price; !reflect.DeepEqual(p, core.Price{Input: 1.1, Output: 4.4, CacheRead: 0.125, CacheWrite: 3.75, Reasoning: 10}) {
		t.Errorf("openai/c price %+v", p)
	}
}

func TestLiteLLMRefusesEnterprise(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a request reached the server: %s", r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	s := fetchService(t, config.Config{})
	want := "litellm: a location under enterprise/ is refused: that part of LiteLLM is not under the MIT License"
	for _, loc := range []string{
		"https://raw.githubusercontent.com/BerriAI/litellm/main/litellm/enterprise/prices.json",
		srv.URL + "/litellm/enterprise/prices.json",
		srv.URL + "/enterprise",
		srv.URL + "/Enterprise/prices.json",
		srv.URL + "/litellm%2Fenterprise%2Fprices.json",
	} {
		_, err := liteLLMSource{s: s, name: "litellm", location: loc}.Fetch(context.Background(), core.SourceState{})
		if err == nil || err.Error() != want {
			t.Errorf("location %s: %v, want %q", loc, err, want)
		}
	}

	// A segment that only holds the word is fetched.
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(liteLLMSample(t)) }))
	t.Cleanup(ok.Close)
	b, err := liteLLMSource{s: s, name: "litellm", location: ok.URL + "/enterprise-prices.json"}.Fetch(context.Background(), core.SourceState{})
	if err != nil || len(b.Offers) != 7 {
		t.Errorf("enterprise-prices.json: %d offers, %v, want fetched", len(b.Offers), err)
	}
}

func TestLiteLLMFetch(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "Tue, 24 Nov 2026 09:00:00 GMT")
		w.Write(liteLLMSample(t))
	}))
	t.Cleanup(srv.Close)
	src := liteLLMSource{s: fetchService(t, config.Config{}), name: "litellm", location: srv.URL + "/prices.json?k=1"}
	b, err := src.Fetch(context.Background(), core.SourceState{})
	if err != nil || len(b.Offers) != 7 || !b.AttachOnly || b.ETag != `"v1"` || b.LastModified != "Tue, 24 Nov 2026 09:00:00 GMT" ||
		len(b.SHA256) != 64 || b.URL != src.location || b.NotModified {
		t.Fatalf("first fetch: %+v %v", b, err)
	}
	b, err = src.Fetch(context.Background(), core.SourceState{ETag: b.ETag, LastModified: b.LastModified})
	if err != nil || !b.NotModified || !b.AttachOnly || b.ETag != `"v1"` || b.URL != src.location || len(b.Offers) != 0 {
		t.Fatalf("second fetch: %+v %v, want not modified", b, err)
	}
	if src.Name() != "litellm" || hits.Load() != 2 {
		t.Errorf("name %q, %d requests", src.Name(), hits.Load())
	}
	if _, err := (liteLLMSource{s: fetchService(t, config.Config{CatalogOffline: true}), name: "litellm",
		location: srv.URL}).Fetch(context.Background(), core.SourceState{}); err == nil || hits.Load() != 2 {
		t.Errorf("offline: %v after %d requests, want refused with no request", err, hits.Load())
	}
	if k, ok := sourceKinds["litellm"]; !ok || !k.Public {
		t.Errorf("litellm registered %v, public %v", ok, k.Public)
	}
}

func TestLiteLLMStable(t *testing.T) {
	data := liteLLMSample(t)
	one, err := liteLLMSource{}.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	two, err := liteLLMSource{}.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(one)
	b, _ := json.Marshal(two)
	if !bytes.Equal(a, b) {
		t.Errorf("two parses differ:\n%s\n%s", a, b)
	}
	for _, bad := range []string{`[]`, `null`, `"x"`, `7`, ``, `{"openai/x": {}`, `{} {}`} {
		if _, err := (liteLLMSource{}).Parse([]byte(bad)); err == nil {
			t.Errorf("Parse(%q) = nil error, want refused", bad)
		}
	}
	if b, skips, err := parseLiteLLM([]byte(" {} ")); err != nil || len(b.Offers) != 0 || len(skips) != 4 {
		t.Errorf("an empty object: %+v %v %v", b, skips, err)
	}
	var big bytes.Buffer
	big.WriteString("{")
	for i := range 100001 {
		if i > 0 {
			big.WriteString(",")
		}
		fmt.Fprintf(&big, `"k%d":{}`, i)
	}
	big.WriteString("}")
	if _, err := (liteLLMSource{}).Parse(big.Bytes()); err == nil || err.Error() != "litellm: the file has more than 100000 keys" {
		t.Errorf("100,001 keys: %v, want refused", err)
	}
}

func TestLiteLLMAttachesOnly(t *testing.T) {
	withSteps(t) // guards and after-run steps are other tasks' behavior; this test is the attach-only write
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	seed := `version: 1
models:
  - id: acme/swift-2
    offers:
      - provider: openai
        id: swift-2
        price: {input: 1, output: 4}
`
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if rr, err := e.s.Run(ctx, "demo", "", RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("seed run: %+v %v", rr.Run, err)
	}
	before, err := e.st.OffersFor(ctx, "openai", "")
	if err != nil || len(before) != 1 || before[0].RetiresAt != "" || before[0].SourceURL != "" || before[0].ContextWindow != 0 ||
		before[0].MaxOutput != 0 || before[0].LinkedBy != "file" {
		t.Fatalf("seeded offers %+v %v", before, err)
	}
	models, offers := e.count(t, "catalog_models", ""), e.count(t, "catalog_offers", "")

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(liteLLMSample(t))
	}))
	t.Cleanup(srv.Close)
	e.put(t, "demo", "litellm", `{"kind": "litellm", "location": "`+srv.URL+`/prices.json"}`)
	rr, err := e.s.Run(ctx, "litellm", "", RunOptions{})
	if err != nil || rr.Run.Status != "ok" || hits.Load() != 1 {
		t.Fatalf("litellm run: %+v %v after %d requests", rr.Run, err, hits.Load())
	}
	if c := rr.Run.Counts; c["offers"] != 7 || c["unattached"] != 6 || c["offers_created"] != 0 || c["models_created"] != 0 || c["offers_changed"] != 1 {
		t.Errorf("counts %v, want 7 offers, 6 unattached, 1 changed and nothing created", c)
	}
	if m, o := e.count(t, "catalog_models", ""), e.count(t, "catalog_offers", ""); m != models || o != offers {
		t.Errorf("%d identities and %d offers after, %d and %d before: want the same", m, o, models, offers)
	}
	if n := e.count(t, "catalog_offers", "provider = 'amazon-bedrock' OR linked_by = 'litellm'"); n != 0 {
		t.Errorf("%d offers created or linked by litellm, want 0", n)
	}
	after, err := e.st.OffersFor(ctx, "openai", "")
	if err != nil || len(after) != 1 {
		t.Fatalf("offers after %+v %v", after, err)
	}
	if o := after[0]; o.RetiresAt != "2027-01-31" || o.ContextWindow != 200000 || o.MaxOutput != 32000 {
		t.Errorf("openai/swift-2 = %+v, want the sample's retire date and limits filled", o)
	}
	if o := after[0]; o.ModelID != "acme/swift-2" || o.LinkedBy != "file" || o.Price.Input != 1 || o.Price.Output != 4 || o.Successor != "" {
		t.Errorf("openai/swift-2 = %+v, want its link, its price 1 / 4 and no successor kept", o)
	}
}

// TestLiteLLMLiveFile parses a local copy of LiteLLM's file, named by BOBR_LITELLM_FILE. It never fetches.
func TestLiteLLMLiveFile(t *testing.T) {
	path := os.Getenv("BOBR_LITELLM_FILE")
	if path == "" {
		t.Skip("BOBR_LITELLM_FILE names no local copy of model_prices_and_context_window.json")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, skips, err := parseLiteLLM(data)
	if err != nil {
		t.Fatal(err)
	}
	// The provider table maps about 2,800 of the file's rows (2,826 of 7,171 keys on 2026-11-25), so 2,000 offers
	// means the parse kept most of them.
	if len(b.Offers) <= 2000 || len(b.Models) != 0 || !b.AttachOnly {
		t.Errorf("%d offers and %d identities, want more than 2,000 and none", len(b.Offers), len(b.Models))
	}
	if err := validateBatch(&b); err != nil {
		t.Errorf("the runner refuses the batch: %v", err)
	}
	per := map[string]int{}
	for _, o := range b.Offers {
		per[o.Provider]++
	}
	t.Logf("offers %d, per provider %v, skips %v", len(b.Offers), per, skips)
}
