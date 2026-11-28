// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// modelsDevSample is testdata/catalog/modelsdev-sample.json.
func modelsDevSample(t *testing.T) []byte {
	t.Helper()
	return demoFile(t, "modelsdev-sample.json")
}

// parseSample parses the sample, failing the test on an error.
func parseSample(t *testing.T) core.SourceBatch {
	t.Helper()
	b, err := modelsDevSource{}.Parse(modelsDevSample(t))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// mdModelOf is the batch's identity id; it fails the test when there is none.
func mdModelOf(t *testing.T, b core.SourceBatch, id string) core.CatalogModel {
	t.Helper()
	for _, m := range b.Models {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("no identity %s in %+v", id, b.Models)
	return core.CatalogModel{}
}

// mdFactsOf decodes an identity's facts.
func mdFactsOf(t *testing.T, m core.CatalogModel) map[string]any {
	t.Helper()
	facts := map[string]any{}
	if len(m.Facts) > 0 {
		if err := json.Unmarshal(m.Facts, &facts); err != nil {
			t.Fatalf("%s facts %s: %v", m.ID, m.Facts, err)
		}
	}
	return facts
}

// mdOne parses a file of one entry, key under provider acme, and answers the batch and the one skip reason
// ("" when none).
func mdOne(t *testing.T, key, entry string) (core.SourceBatch, string) {
	t.Helper()
	file := fmt.Sprintf(`{"acme": {"models": {%q: %s}}}`, key, entry)
	b, skips, err := parseModelsDev([]byte(file))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	reason := ""
	for k, n := range skips {
		if n > 0 && k != mdZeroPrice {
			reason = k
		}
	}
	return b, reason
}

func TestModelsDevIdentities(t *testing.T) {
	b := parseSample(t)
	var got []string
	for _, m := range b.Models {
		got = append(got, m.ID)
		if m.Source != "modelsdev" {
			t.Errorf("%s has source %q, want modelsdev", m.ID, m.Source)
		}
	}
	want := []string{"acme/swift-1", "acme/swift-2", "acme/swift-3", "acme/swift-4-preview", "nimbus/orbit-1"}
	if !slices.Equal(got, want) {
		t.Fatalf("identities %q, want %q", got, want)
	}
	if b.AttachOnly || b.NotModified {
		t.Errorf("attach only %v, not modified %v: want both false", b.AttachOnly, b.NotModified)
	}
}

func TestModelsDevOffers(t *testing.T) {
	b := parseSample(t)
	got := map[string]string{}
	var order []string
	for _, o := range b.Offers {
		key := o.Provider + "/" + o.ProviderModel
		got[key] = o.ModelID
		order = append(order, key)
		if o.LinkedBy != "modelsdev" {
			t.Errorf("offer %s linked by %q, want modelsdev", key, o.LinkedBy)
		}
	}
	want := map[string]string{
		"acme/swift-1":              "acme/swift-1",
		"acme/swift-2":              "acme/swift-2",
		"acme/swift-3":              "acme/swift-3", // the lab entry with no canonical_model_id
		"acme/swift-4-preview":      "acme/swift-4-preview",
		"demo-host/acme.swift-3-v1": "acme/swift-3",
		"demo-host/acme/swift-2":    "acme/swift-2",
		"demo-host/nimbus-orbit-1":  "nimbus/orbit-1",
		"edge-host/nimbus/orbit-1":  "nimbus/orbit-1",
		"edge-host/swift-2":         "acme/swift-2",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("offers %v, want %v", got, want)
	}
	if !slices.IsSorted(order) {
		t.Errorf("offers in order %q, want by provider then provider model", order)
	}
	for _, alias := range []string{"acme/swift-latest", "demo-host/~acme/swift-latest"} {
		if _, ok := got[alias]; ok {
			t.Errorf("the moving alias %s is an offer", alias)
		}
	}
}

func TestModelsDevLabEntryWins(t *testing.T) {
	b := parseSample(t)
	m := mdModelOf(t, b, "acme/swift-2")
	if m.Lab != "acme" || m.Name != "swift-2" || m.Status != "ga" || m.ContextWindow != 200000 || m.MaxInput != 180000 ||
		m.MaxOutput != 32000 || m.ReleaseDate != "2026-06-01" || m.Family != "acme/swift" {
		t.Errorf("acme/swift-2 = %+v, want the lab entry's facts", m)
	}
	facts := mdFactsOf(t, m)
	if facts["display_name"] != "Swift 2" || facts["last_updated"] != "2026-06-09" || facts["tools"] != true || facts["json_schema"] != true {
		t.Errorf("acme/swift-2 facts %v, want the lab entry's", facts)
	}
	if levels, _ := facts["thinking_levels"].([]any); !reflect.DeepEqual(levels, []any{"low", "medium", "high", "max"}) {
		t.Errorf("acme/swift-2 thinking levels %v", facts["thinking_levels"])
	}
	if !slices.Equal(m.InputModalities, []string{"text", "image"}) || !slices.Equal(m.OutputModalities, []string{"text"}) {
		t.Errorf("acme/swift-2 modalities %q and %q", m.InputModalities, m.OutputModalities)
	}
	o := llOffer(t, b, "demo-host", "acme/swift-2")
	if o.Status != "preview" || o.ContextWindow != 100000 || o.MaxOutput != 16000 || o.Price.Input != 2.2 || o.Price.Output != 8.8 {
		t.Errorf("demo-host/acme/swift-2 = %+v, want its own entry: preview from beta, context 100000, price 2.2 / 8.8", o)
	}
	if o := llOffer(t, b, "acme", "swift-2"); o.Status != "ga" || o.ContextWindow != 200000 || o.MaxOutput != 32000 {
		t.Errorf("acme/swift-2 offer = %+v", o)
	}
	if facts := mdFactsOf(t, mdModelOf(t, b, "acme/swift-1")); facts["thinking_levels"] != nil || facts["json_schema"] != nil {
		t.Errorf("acme/swift-1 facts %v, want no thinking levels (reasoning false) and no json_schema", facts)
	}
	// The lab entry wins over a host whose id sorts first, with a canonical_model_id or without one.
	for _, lab := range []string{`{"name": "Lab", "release_date": "2026-02-02", "canonical_model_id": "zeta/z-2"}`,
		`{"name": "Lab", "release_date": "2026-02-02"}`} {
		file := `{"alpha-host": {"models": {"z-2": {"name": "Host", "release_date": "2026-03-03", "status": "beta",
			"canonical_model_id": "zeta/z-2"}}}, "zeta": {"models": {"z-2": ` + lab + `}}}`
		b, err := modelsDevSource{}.Parse([]byte(file))
		if err != nil {
			t.Fatal(err)
		}
		m := mdModelOf(t, b, "zeta/z-2")
		if f := mdFactsOf(t, m); f["display_name"] != "Lab" || m.ReleaseDate != "2026-02-02" || m.Status != "ga" || len(b.Offers) != 2 {
			t.Errorf("lab %s: %+v, facts %v, %d offers: want the lab entry's facts and two offers", lab, m, f, len(b.Offers))
		}
	}
}

func TestModelsDevFirstHostWhenNoLabEntry(t *testing.T) {
	b := parseSample(t)
	m := mdModelOf(t, b, "nimbus/orbit-1")
	facts := mdFactsOf(t, m)
	if facts["display_name"] != "Orbit 1 on demo-host" || m.ReleaseDate != "2026-05-05" || m.Family != "nimbus/orbit" ||
		m.Status != "ga" || m.Lab != "nimbus" || m.Name != "orbit-1" {
		t.Errorf("nimbus/orbit-1 = %+v, facts %v: want demo-host's entry, which sorts before edge-host", m, facts)
	}
	if _, ok := facts["price_extras"]; ok {
		t.Errorf("nimbus/orbit-1 has price_extras %v, want none: they come from a lab entry only", facts["price_extras"])
	}
	o := llOffer(t, b, "edge-host", "nimbus/orbit-1")
	if o.Status != "deprecated" || !slices.Equal(o.Capabilities.ThinkingLevels,
		[]core.ThinkingLevel{core.ThinkingNone, core.ThinkingMinimal, core.ThinkingLow, core.ThinkingMax}) {
		t.Errorf("edge-host/nimbus/orbit-1 = %+v, want deprecated with its own levels", o)
	}
	// A host whose id sorts first gives the facts, whatever the order in the file.
	// Price extras come from a lab entry only, never from a host's.
	file := `{"zed-host": {"models": {"m-1": {"name": "Z", "canonical_model_id": "nimbus/m-1"}}},
		"a-host": {"models": {"z-1": {"name": "A", "cost": {"input": 1, "output": 2, "tiers": [{"input": 3}]},
			"canonical_model_id": "nimbus/m-1"}}}}`
	b, err := modelsDevSource{}.Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if facts := mdFactsOf(t, mdModelOf(t, b, "nimbus/m-1")); facts["display_name"] != "A" || facts["price_extras"] != nil {
		t.Errorf("facts %v, want a-host's display name and no price extras", facts)
	}
}

func TestModelsDevSkips(t *testing.T) {
	_, skips, err := parseModelsDev(modelsDevSample(t))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"moving_alias": 2, "no_identity": 2, "invalid": 1, "zero_price": 1}
	if !reflect.DeepEqual(skips, want) {
		t.Errorf("skips %v, want %v", skips, want)
	}

	long := strings.Repeat("a", 200)
	for _, c := range []struct{ name, key, entry, reason string }{
		{"a valid entry", "x-1", `{"canonical_model_id": "acme/x-1"}`, ""},
		{"-latest", "x-latest", `{"canonical_model_id": "acme/x-1"}`, "moving_alias"},
		{"-LATEST", "x-LATEST", `{"canonical_model_id": "acme/x-1"}`, "moving_alias"},
		{"~", "~acme/x", `{"canonical_model_id": "acme/x-1"}`, "moving_alias"},
		{"latest inside the id", "x-latest-1", `{"canonical_model_id": "acme/x-1"}`, ""},
		{"no canonical", "x-1", `{"name": "X"}`, "no_identity"},
		{"an empty key", "", `{"canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a key of 200 bytes", long, `{"canonical_model_id": "acme/x-1"}`, ""},
		{"a key of 201 bytes", long + "b", `{"canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a space", "x 1", `{"canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a tab", "x\t1", `{"canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a control character", "x\u00851", `{"canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a no-break space", "x 1", `{"canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a string entry", "x-1", `"x"`, "invalid"},
		{"a null entry", "x-1", `null`, "invalid"},
		{"a list entry", "x-1", `[1]`, "invalid"},
		{"a canonical that is no identity", "x-1", `{"canonical_model_id": "acme"}`, "invalid"},
		{"a canonical with a space", "x-1", `{"canonical_model_id": "acme/x 1"}`, "invalid"},
		{"a canonical that is a number", "x-1", `{"canonical_model_id": 1}`, "invalid"},
		{"a name that is a number", "x-1", `{"name": 1, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"reasoning that is a string", "x-1", `{"reasoning": "yes", "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"an effort value that is a number", "x-1", `{"reasoning_options": [{"type": "effort", "values": [1]}], "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"modalities that are a list", "x-1", `{"modalities": ["text"], "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a limit that is a string", "x-1", `{"limit": {"output": "8k"}, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a limit that is not whole", "x-1", `{"limit": {"context": 1.5}, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a limit below 0", "x-1", `{"limit": {"context": -1}, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a limit over the column", "x-1", `{"limit": {"context": 2147483648}, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a cost that is a string", "x-1", `{"cost": {"input": "free"}, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a cost below 0", "x-1", `{"cost": {"input": 1, "output": -1}, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a reasoning cost below 0", "x-1", `{"cost": {"input": 1, "output": 1, "reasoning": -0.5}, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"open_weights that is a string", "x-1", `{"open_weights": "no", "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"a status that is a bool", "x-1", `{"status": true, "canonical_model_id": "acme/x-1"}`, "invalid"},
		{"keys this source does not read", "x-1", `{"attachment": 7, "experimental": {"a": 1}, "provider": [], "canonical_model_id": "acme/x-1"}`, ""},
		{"cost keys this source does not read", "x-1", `{"cost": {"input": 1, "output": 2, "batch": "x"}, "canonical_model_id": "acme/x-1"}`, ""},
		{"a null fact", "x-1", `{"limit": null, "name": null, "canonical_model_id": "acme/x-1"}`, ""},
		{"a date that does not parse", "x-1", `{"release_date": "soon", "knowledge": "2026-13", "canonical_model_id": "acme/x-1"}`, ""},
	} {
		b, reason := mdOne(t, c.key, c.entry)
		if reason != c.reason || (c.reason == "") != (len(b.Offers) == 1) {
			t.Errorf("%s: skipped as %q with %d offers, want %q", c.name, reason, len(b.Offers), c.reason)
		}
	}
	// A provider id that is not a provider name makes each of its entries invalid.
	_, skips, err = parseModelsDev([]byte(`{"Bad Host": {"models": {"x-1": {"canonical_model_id": "acme/x-1"}}}}`))
	if err != nil || skips["invalid"] != 1 {
		t.Errorf("a provider that is not a name: skips %v, %v, want one invalid", skips, err)
	}
	// An invalid entry names no identity, and an invalid lab entry gives no facts.
	b, skips, err := parseModelsDev([]byte(`{"acme": {"models": {"x-1": {"name": "Lab", "limit": {"context": "big"}}}},
		"host": {"models": {"acme-x-1": {"name": "Host", "canonical_model_id": "acme/x-1"}, "y": {"limit": {"output": "big"}, "canonical_model_id": "acme/y"}}}}`))
	if err != nil || len(b.Models) != 1 || mdFactsOf(t, b.Models[0])["display_name"] != "Host" || skips["invalid"] != 2 || len(b.Offers) != 1 {
		t.Errorf("invalid entries: %+v %v %v", b, skips, err)
	}
}

func TestModelsDevStatus(t *testing.T) {
	s := func(v string) *string { return &v }
	for _, c := range []struct {
		status *string
		id     string
		want   string
	}{
		{nil, "swift-2", "ga"},
		{s("alpha"), "swift-2", "preview"},
		{s("beta"), "swift-2", "preview"},
		{s("deprecated"), "swift-2", "deprecated"},
		{s("sunset"), "swift-2", "preview"},
		{s(""), "swift-2", "preview"},
		{s("deprecated"), "swift-4-preview", "deprecated"},
		{nil, "swift-4-preview", "preview"},
		{nil, "swift-exp-2", "preview"},
		{nil, "swift-experimental", "preview"},
		{nil, "preview", "preview"},
		{nil, "exp_swift", "preview"},
		{nil, "swift.exp", "preview"},
		{nil, "acme/exp/swift", "preview"},
		{nil, "swift-4-Preview", "preview"},
		{nil, "expert-1", "ga"},
		{nil, "swift-previewed", "ga"},
		{nil, "swiftexp", "ga"},
	} {
		if got := mdStatus(c.status, c.id); got != c.want {
			st := "absent"
			if c.status != nil {
				st = *c.status
			}
			t.Errorf("status %s, id %s: %q, want %q", st, c.id, got, c.want)
		}
	}
}

func TestModelsDevThinkingLevels(t *testing.T) {
	for _, c := range []struct {
		entry string
		want  []core.ThinkingLevel
	}{
		{`{"reasoning": true, "reasoning_options": [{"type": "effort", "values": ["low", "medium", "high", "xhigh"]}]}`,
			[]core.ThinkingLevel{"low", "medium", "high", "max"}},
		{`{"reasoning": true, "reasoning_options": [{"type": "effort", "values": ["xhigh", "max"]}]}`, []core.ThinkingLevel{"max"}},
		{`{"reasoning": true, "reasoning_options": [{"type": "effort", "values": ["none", "minimal", "low", "max"]}]}`,
			[]core.ThinkingLevel{"none", "minimal", "low", "max"}},
		{`{"reasoning": true, "reasoning_options": [{"type": "effort", "values": ["high", "low", "high"]}]}`, []core.ThinkingLevel{"low", "high"}},
		{`{"reasoning": true, "reasoning_options": [{"type": "toggle"}]}`, []core.ThinkingLevel{"none", "medium"}},
		{`{"reasoning_options": [{"type": "toggle"}, {"type": "effort", "values": ["high"]}]}`, []core.ThinkingLevel{"none", "medium", "high"}},
		{`{"reasoning": false, "reasoning_options": [{"type": "effort", "values": ["low"]}]}`, nil},
		{`{"reasoning": true}`, nil},
		{`{"reasoning": true, "reasoning_options": []}`, nil},
		{`{"reasoning": true, "reasoning_options": [{"type": "effort", "values": ["low", "turbo", "LOW"]}]}`, []core.ThinkingLevel{"low"}},
		{`{"reasoning": true, "reasoning_options": [{"type": "budget", "values": ["low"]}]}`, nil},
	} {
		var e mdEntry
		if err := json.Unmarshal([]byte(c.entry), &e); err != nil {
			t.Fatal(err)
		}
		if got := mdThinking(e); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.entry, got, c.want)
		}
	}
	b := parseSample(t)
	if got := llOffer(t, b, "acme", "swift-3").Capabilities.ThinkingLevels; !slices.Equal(got, []core.ThinkingLevel{"none", "medium"}) {
		t.Errorf("acme/swift-3 levels %q, want none and medium from its toggle", got)
	}
}

// TestModelsDevTemperature: temperature false marks the offer as taking no temperature; true or a missing key
// leaves it taking one.
func TestModelsDevTemperature(t *testing.T) {
	for _, c := range []struct {
		entry string
		want  bool
	}{
		{`{"reasoning": true, "temperature": false, "canonical_model_id": "acme/r-1"}`, true},
		{`{"temperature": true, "canonical_model_id": "acme/r-1"}`, false},
		{`{"canonical_model_id": "acme/r-1"}`, false},
		{`{"temperature": null, "canonical_model_id": "acme/r-1"}`, false},
	} {
		b, reason := mdOne(t, "r-1", c.entry)
		if reason != "" {
			t.Fatalf("%s: skipped as %s", c.entry, reason)
		}
		if got := llOffer(t, b, "acme", "r-1").Capabilities.NoTemperature; got != c.want {
			t.Errorf("%s: no temperature %v, want %v", c.entry, got, c.want)
		}
	}
}

func TestModelsDevPricesAndFacts(t *testing.T) {
	b := parseSample(t)
	o := llOffer(t, b, "acme", "swift-2")
	if !reflect.DeepEqual(o.Price, core.Price{Input: 2, Output: 8, CacheRead: 0.2, CacheWrite: 2.5}) {
		t.Errorf("acme/swift-2 price %+v, want 2 / 8 / 0.2 / 2.5 with no source, URL or date", o.Price)
	}
	want := core.Capabilities{ThinkingLevels: []core.ThinkingLevel{"low", "medium", "high", "max"}, Tools: true, JSONSchema: true,
		PromptCache: true, MaxOutputTokens: 32000, ContextWindow: 200000}
	if !reflect.DeepEqual(o.Capabilities, want) {
		t.Errorf("acme/swift-2 capabilities %+v, want %+v", o.Capabilities, want)
	}
	if c := llOffer(t, b, "acme", "swift-1").Capabilities; c.PromptCache || c.Streaming || !c.Tools || c.JSONSchema || len(c.ThinkingLevels) != 0 {
		t.Errorf("acme/swift-1 capabilities %+v", c)
	}
	facts := mdFactsOf(t, mdModelOf(t, b, "acme/swift-2"))
	extras, _ := facts["price_extras"].(map[string]any)
	if !reflect.DeepEqual(extras, map[string]any{"context_over_200k": map[string]any{"input": 4.0, "output": 16.0}}) {
		t.Errorf("acme/swift-2 price_extras %v", facts["price_extras"])
	}
	if o := llOffer(t, b, "demo-host", "nimbus-orbit-1"); !o.Price.IsZero() {
		t.Errorf("demo-host/nimbus-orbit-1 price %+v, want none for a cost of 0 / 0", o.Price)
	}
	if p := llOffer(t, b, "acme", "swift-3").Price; p.Input != 3 || p.Output != 12 {
		t.Errorf("acme/swift-3 price %+v", p)
	}

	// Each flat price, a price with output only, and the extras of a lab entry and of a host entry.
	file := `{"acme": {"models": {
		"x-1": {"cost": {"input": 1.25, "output": 10, "cache_read": 0.125, "cache_write": 1.5, "reasoning": 12,
			"tiers": [{"input": 2}], "input_audio": 3, "output_audio": null}, "canonical_model_id": "acme/x-1"},
		"x-2": {"cost": {"output": 5}, "canonical_model_id": "acme/x-2"},
		"x-3": {"cost": {"cache_read": 0.5}, "canonical_model_id": "acme/x-3"}}},
		"host": {"models": {"x-1": {"cost": {"input": 1, "output": 2, "tiers": [{"input": 9}]}, "canonical_model_id": "acme/x-1"}}}}`
	b, skips, err := parseModelsDev([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if p := llOffer(t, b, "acme", "x-1").Price; !reflect.DeepEqual(p, core.Price{Input: 1.25, Output: 10, CacheRead: 0.125, CacheWrite: 1.5, Reasoning: 12}) {
		t.Errorf("acme/x-1 price %+v", p)
	}
	if p := llOffer(t, b, "acme", "x-2").Price; !reflect.DeepEqual(p, core.Price{Output: 5}) {
		t.Errorf("acme/x-2 price %+v, want output 5", p)
	}
	if o := llOffer(t, b, "acme", "x-3"); !o.Price.IsZero() || !o.Capabilities.PromptCache || skips["zero_price"] != 1 {
		t.Errorf("acme/x-3 = %+v, skips %v: want no price, prompt cache, and one zero_price", o, skips)
	}
	extras, _ = mdFactsOf(t, mdModelOf(t, b, "acme/x-1"))["price_extras"].(map[string]any)
	if !reflect.DeepEqual(extras, map[string]any{"tiers": []any{map[string]any{"input": 2.0}}, "input_audio": 3.0}) {
		t.Errorf("acme/x-1 price_extras %v, want the lab entry's tiers and input_audio", extras)
	}
	if _, ok := mdFactsOf(t, mdModelOf(t, b, "acme/x-2"))["price_extras"]; ok {
		t.Errorf("acme/x-2 has price_extras, want none")
	}
}

func TestModelsDevDatesAndFamily(t *testing.T) {
	b := parseSample(t)
	if m := mdModelOf(t, b, "acme/swift-3"); m.ReleaseDate != "2026-11-01" || m.Family != "acme/swift" || !m.OpenWeights {
		t.Errorf("acme/swift-3 = %+v, want released 2026-11-01, family acme/swift and open weights", m)
	}
	if m := mdModelOf(t, b, "acme/swift-2"); m.KnowledgeCutoff != "2026-03" || m.ReleaseDate != "2026-06-01" {
		t.Errorf("acme/swift-2 = %+v, want knowledge cutoff 2026-03 as written", m)
	}
	if m := mdModelOf(t, b, "acme/swift-4-preview"); m.Status != "preview" || m.Family != "" {
		t.Errorf("acme/swift-4-preview = %+v, want preview by its name and no family", m)
	}

	s := func(v string) *string { return &v }
	for _, c := range []struct{ in, want string }{
		{"2026-11-24", "2026-11-24"}, {"2026-11", "2026-11-01"}, {"2026-02-30", ""}, {"2026-13", ""}, {"2026-1-05", ""},
		{"2026", ""}, {"soon", ""}, {"0000-01-01", ""}, {"0000-01", ""}, {"2026-11-24T00:00:00Z", ""}, {"", ""},
	} {
		if got := mdDate(s(c.in)); got != c.want {
			t.Errorf("mdDate(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for _, c := range []struct{ in, want string }{
		{"2026-03", "2026-03"}, {"2026-03-15", "2026-03-15"}, {"2026-3", ""}, {"March 2026", ""}, {"2026-03-15x", ""},
	} {
		if got := mdCutoff(s(c.in)); got != c.want {
			t.Errorf("mdCutoff(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if mdDate(nil) != "" || mdCutoff(nil) != "" {
		t.Errorf("an absent date gives a date")
	}
	for _, c := range []struct{ in, want string }{
		{"swift", "acme/swift"}, {"swift-2.5_x", "acme/swift-2.5_x"}, {"swift line", ""}, {"Swift", ""}, {"-swift", ""},
		{"", ""}, {strings.Repeat("a", 128), "acme/" + strings.Repeat("a", 128)}, {strings.Repeat("a", 129), ""},
	} {
		if got := mdFamily("acme", s(c.in)); got != c.want {
			t.Errorf("mdFamily(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := mdFamily(strings.Repeat("l", 128), s(strings.Repeat("a", 128))); got != "" {
		t.Errorf("a family of 257 bytes: %q, want none", got)
	}
	if mdFamily("acme", nil) != "" {
		t.Errorf("an absent family gives one")
	}
}

func TestModelsDevLimits(t *testing.T) {
	long := strings.Repeat("a", 201)
	if _, reason := mdOne(t, long, `{"canonical_model_id": "acme/x-1"}`); reason != "invalid" {
		t.Errorf("an id of 201 bytes: %q, want invalid", reason)
	}

	name := strings.Repeat("€", 100) // 300 bytes, 3 to a character
	b, _ := mdOne(t, "x-1", `{"name": "`+name+`", "canonical_model_id": "acme/x-1"}`)
	got, _ := mdFactsOf(t, b.Models[0])["display_name"].(string)
	if len(got) > 256 || len(got) < 254 || !utf8.ValidString(got) || !strings.HasPrefix(name, got) {
		t.Errorf("a display name of 300 bytes gives %d bytes, valid %v: want at most 256, cut on a character", len(got), utf8.ValidString(got))
	}

	var mods []string
	for i := range 17 {
		mods = append(mods, fmt.Sprintf(`"m%d"`, i))
	}
	b, _ = mdOne(t, "x-1", `{"modalities": {"input": [`+strings.Join(mods, ",")+`], "output": ["text", "Text", "a b", "", "`+
		strings.Repeat("t", 33)+`", "audio_2"]}, "canonical_model_id": "acme/x-1"}`)
	if m := b.Models[0]; len(m.InputModalities) != 16 || m.InputModalities[15] != "m15" || !slices.Equal(m.OutputModalities, []string{"text", "audio_2"}) {
		t.Errorf("modalities %q and %q, want the first 16 and only short lowercase words", m.InputModalities, m.OutputModalities)
	}

	// A limit at the column's top is kept, and a type outside [a-z0-9_-]{1,32} is left out.
	b, _ = mdOne(t, "x-1", `{"type": "Chat Model", "limit": {"context": 2147483647}, "canonical_model_id": "acme/x-1"}`)
	if m := b.Models[0]; m.ContextWindow != 2147483647 || mdFactsOf(t, m)["type"] != nil {
		t.Errorf("%+v, want the limit kept and no type", m)
	}
	// A type of [a-z0-9_-]{1,32} is kept as the type fact.
	b, _ = mdOne(t, "x-1", `{"type": "chat", "canonical_model_id": "acme/x-1"}`)
	if got := mdFactsOf(t, b.Models[0])["type"]; got != "chat" {
		t.Errorf("type chat gives the type fact %v, want chat", got)
	}
	// Extras holding a number Postgres does not store are left out, so the run does not fail on them; the entry
	// and its flat price stay. Ordinary numbers are kept as written.
	for _, n := range []string{"1e999999", "1e-999999", "-1e400", "1E+10000"} {
		b, reason := mdOne(t, "x-1", `{"cost": {"input": 1, "output": 2, "tiers": [{"input": `+n+`}]}, "canonical_model_id": "acme/x-1"}`)
		if reason != "" || len(b.Models) != 1 || len(b.Offers) != 1 || b.Offers[0].Price.Output != 2 {
			t.Errorf("tiers input %s: skipped %q, %+v: want the entry kept", n, reason, b)
			continue
		}
		if bytes.Contains(b.Models[0].Facts, []byte("price_extras")) {
			t.Errorf("tiers input %s: facts %s, want no price_extras", n, b.Models[0].Facts)
		}
	}
	b, _ = mdOne(t, "x-1", `{"cost": {"input": 1, "output": 2, "tiers": [{"input": 0.000003, "output": 2.5e+3, "cache_read": 1e-7, "n": -4}]}, "canonical_model_id": "acme/x-1"}`)
	if f := string(b.Models[0].Facts); !strings.Contains(f, `"price_extras":{"tiers":[{"input":0.000003,"output":2.5e+3,"cache_read":1e-7,"n":-4}]}`) {
		t.Errorf("ordinary numbers in extras: facts %s, want them kept as written", f)
	}
	// Postgres jsonb takes no NUL: it is dropped from a display name, and extras holding one are left out.
	b, _ = mdOne(t, "x-1", `{"name": "Swift\u0000 X", "cost": {"input": 1, "output": 1, "tiers": ["\u0000"]}, "canonical_model_id": "acme/x-1"}`)
	if f := mdFactsOf(t, b.Models[0]); f["display_name"] != "Swift X" || f["price_extras"] != nil {
		t.Errorf("facts %v, want the NUL dropped and no price_extras", f)
	}
	// Extras over 16 KB are left out.
	b, _ = mdOne(t, "x-1", `{"cost": {"input": 1, "output": 1, "tiers": ["`+strings.Repeat("x", 16<<10)+`"]}, "canonical_model_id": "acme/x-1"}`)
	if f := mdFactsOf(t, b.Models[0]); f["price_extras"] != nil {
		t.Errorf("extras of more than 16 KB are kept")
	}
	if b, _ := mdOne(t, "x-1", `{"canonical_model_id": "acme/x-1"}`); b.Models[0].Facts != nil {
		t.Errorf("an entry with no facts gives facts %s, want none", b.Models[0].Facts)
	}
}

func TestModelsDevStable(t *testing.T) {
	data := modelsDevSample(t)
	one, err := modelsDevSource{}.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	two, err := modelsDevSource{}.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(one)
	b, _ := json.Marshal(two)
	if !bytes.Equal(a, b) {
		t.Errorf("two parses differ:\n%s\n%s", a, b)
	}
	if err := validateBatch(&one); err != nil {
		t.Errorf("the runner refuses the sample's batch: %v", err)
	}
}

func TestModelsDevBadTopLevel(t *testing.T) {
	var big bytes.Buffer
	big.WriteString(`{"a": {"models": {`)
	for i := range 60000 {
		if i > 0 {
			big.WriteString(",")
		}
		fmt.Fprintf(&big, `"k%d":{}`, i)
	}
	big.WriteString(`}}, "b": {"models": {`)
	for i := range 40001 {
		if i > 0 {
			big.WriteString(",")
		}
		fmt.Fprintf(&big, `"k%d":{}`, i)
	}
	big.WriteString(`}}}`)
	for _, c := range []struct{ name, file, want string }{
		{"a list", `[]`, "not a JSON object"},
		{"null", `null`, "not a JSON object"},
		{"empty", ``, "not a JSON object"},
		{"not JSON", `{"acme": `, "not valid JSON"},
		{"two values", `{} {}`, "not valid JSON"},
		{"models a list", `{"acme": {"models": []}}`, `the models of provider "acme" are not an object`},
		{"models a string", `{"acme": {"models": "x"}}`, `the models of provider "acme" are not an object`},
		{"a provider that is a list", `{"acme": []}`, `provider "acme" is not an object`},
		{"a provider that is null", `{"acme": null}`, `provider "acme" is not an object`},
		{"100,001 entries", big.String(), "models.dev: more than 100000 entries"},
	} {
		b, skips, err := parseModelsDev([]byte(c.file))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "models.dev: ") {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
		if len(b.Models) != 0 || len(b.Offers) != 0 || skips != nil {
			t.Errorf("%s: a batch of %d identities and %d offers, skips %v, want none", c.name, len(b.Models), len(b.Offers), skips)
		}
		if _, err := (modelsDevSource{}).Parse([]byte(c.file)); err == nil {
			t.Errorf("%s: Parse gives no error", c.name)
		}
	}
	// No provider, a provider with no models and one with null models are files with no entries.
	for _, file := range []string{` {} `, `{"acme": {"name": "Acme"}}`, `{"acme": {"models": null}}`, `{"acme": {"models": {}}}`} {
		b, skips, err := parseModelsDev([]byte(file))
		if err != nil || len(b.Models) != 0 || len(b.Offers) != 0 || len(skips) != 4 {
			t.Errorf("%s: %+v %v %v, want an empty batch", file, b, skips, err)
		}
	}
}

func TestModelsDevFetchStampsPrices(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "Tue, 24 Nov 2026 09:00:00 GMT")
		w.Write(modelsDevSample(t))
	}))
	t.Cleanup(srv.Close)
	s := fetchService(t, config.Config{})
	// 01:30 on the 21st three hours east of UTC is 22:30 on the 20th in UTC.
	s.clock = fakeClock{time.Date(2026, 11, 21, 1, 30, 0, 0, time.FixedZone("east", 3*3600))}
	src := modelsDevSource{s: s, name: "modelsdev", location: srv.URL + "/api.json"}
	b, err := src.Fetch(context.Background(), core.SourceState{})
	if err != nil || len(b.Models) != 5 || len(b.Offers) != 9 || b.AttachOnly || b.NotModified || b.ETag != `"v1"` ||
		b.LastModified != "Tue, 24 Nov 2026 09:00:00 GMT" || len(b.SHA256) != 64 || b.URL != src.location {
		t.Fatalf("first fetch: %+v %v", b, err)
	}
	priced := 0
	for _, o := range b.Offers {
		key := o.Provider + "/" + o.ProviderModel
		if key == "demo-host/nimbus-orbit-1" {
			if !o.Price.IsZero() {
				t.Errorf("%s has price %+v, want none", key, o.Price)
			}
			continue
		}
		priced++
		if o.Price.SourceURL != srv.URL+"/api.json" || o.Price.AsOf != "2026-11-20" || o.Price.Source != "" {
			t.Errorf("%s price %+v, want source_url the served URL, as_of 2026-11-20 and no source", key, o.Price)
		}
	}
	if priced != 8 {
		t.Errorf("%d priced offers, want 8", priced)
	}
	b, err = src.Fetch(context.Background(), core.SourceState{ETag: b.ETag, LastModified: b.LastModified})
	if err != nil || !b.NotModified || b.AttachOnly || b.ETag != `"v1"` || b.URL != src.location || len(b.Offers) != 0 || len(b.Models) != 0 {
		t.Fatalf("second fetch: %+v %v, want not modified", b, err)
	}
	if src.Name() != "modelsdev" || hits.Load() != 2 {
		t.Errorf("name %q, %d requests", src.Name(), hits.Load())
	}

	// A mirror's query, where it may keep a token, stays out of the prices every project reads.
	mirror := modelsDevSource{s: s, name: "modelsdev", location: srv.URL + "/api.json?token=secret"}
	b, err = mirror.Fetch(context.Background(), core.SourceState{})
	if err != nil || b.URL != mirror.location {
		t.Fatalf("mirror fetch: %+v %v", b, err)
	}
	if p := llOffer(t, b, "acme", "swift-2").Price; p.SourceURL != srv.URL+"/api.json" {
		t.Errorf("mirror price source_url %q, want it without the query", p.SourceURL)
	}
	if _, err := (modelsDevSource{s: fetchService(t, config.Config{CatalogOffline: true}), name: "modelsdev",
		location: srv.URL}).Fetch(context.Background(), core.SourceState{}); err == nil || hits.Load() != 3 {
		t.Errorf("offline: %v after %d requests, want refused with no request", err, hits.Load())
	}
	if k, ok := sourceKinds["modelsdev"]; !ok || !k.Public {
		t.Errorf("modelsdev registered %v, public %v", ok, k.Public)
	}
	r, err := sourceKinds["modelsdev"].New(s, "modelsdev", core.CatalogSourceSpec{Kind: "modelsdev", Location: "https://example.com/api.json"}, "")
	if want := (modelsDevSource{s: s, name: "modelsdev", location: "https://example.com/api.json"}); err != nil || r != want {
		t.Errorf("New gives %+v %v, want %+v", r, err, want)
	}
}

func TestModelsDevRun(t *testing.T) {
	withSteps(t) // guards and after-run steps are other tasks' behavior; this test is the write
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(modelsDevSample(t))
	}))
	t.Cleanup(srv.Close)
	e.put(t, "demo", "modelsdev", `{"kind": "modelsdev", "location": "`+srv.URL+`/api.json"}`)
	rr, err := e.s.Run(ctx, "modelsdev", "", RunOptions{})
	if err != nil || rr.Run.Status != "ok" || hits.Load() != 1 {
		t.Fatalf("modelsdev run: %+v %v after %d requests", rr.Run, err, hits.Load())
	}
	if c := rr.Run.Counts; c["models"] != 5 || c["offers"] != 9 || c["models_created"] != 5 || c["offers_created"] != 9 {
		t.Errorf("counts %v, want 5 identities and 9 offers created", c)
	}
	if n := e.count(t, "catalog_models", "source = 'modelsdev'"); n != 5 {
		t.Errorf("%d identities stored, want 5", n)
	}
	members, err := e.st.FamilyMembers(ctx, "acme/swift")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range members {
		ids = append(ids, m.ID+"@"+m.ReleaseDate)
	}
	if want := []string{"acme/swift-1@2026-01-10", "acme/swift-2@2026-06-01", "acme/swift-3@2026-11-01"}; !slices.Equal(ids, want) {
		t.Errorf("family acme/swift holds %q, want %q", ids, want)
	}
	stored := map[string]core.Offer{}
	for _, p := range []string{"acme", "demo-host", "edge-host"} {
		offers, err := e.st.OffersFor(ctx, p, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range offers {
			stored[o.Provider+"/"+o.ProviderModel] = o
			if o.LinkedBy != "modelsdev" {
				t.Errorf("offer %s/%s linked by %q", o.Provider, o.ProviderModel, o.LinkedBy)
			}
		}
	}
	if keys := slices.Sorted(maps.Keys(stored)); len(keys) != 9 {
		t.Errorf("stored offers %q, want 9", keys)
	}
	if o := stored["demo-host/acme/swift-2"]; o.ModelID != "acme/swift-2" || o.Price.Input != 2.2 || o.Price.SourceURL != srv.URL+"/api.json" ||
		o.Price.AsOf != now.Format(time.DateOnly) || o.Status != "preview" {
		t.Errorf("demo-host/acme/swift-2 = %+v", o)
	}
	m, err := e.st.GetCatalogModel(ctx, "acme/swift-2")
	if err != nil {
		t.Fatal(err)
	}
	if f := mdFactsOf(t, m); f["display_name"] != "Swift 2" || f["price_extras"] == nil || m.KnowledgeCutoff != "2026-03" {
		t.Errorf("stored acme/swift-2 = %+v, facts %v", m, f)
	}

	// The same file again changes nothing.
	rr, err = e.s.Run(ctx, "modelsdev", "", RunOptions{})
	if err != nil || rr.Run.Status != "ok" || rr.Run.Counts["models_changed"] != 0 || rr.Run.Counts["offers_changed"] != 0 ||
		rr.Run.Counts["models_created"] != 0 || rr.Run.Counts["offers_created"] != 0 {
		t.Errorf("second run: %+v %v, want ok with nothing changed", rr.Run, err)
	}
}

// TestModelsDevLiveFile parses a local copy of models.dev's api.json, named by BOBR_MODELSDEV_FILE. It never
// fetches.
func TestModelsDevLiveFile(t *testing.T) {
	path := os.Getenv("BOBR_MODELSDEV_FILE")
	if path == "" {
		t.Skip("BOBR_MODELSDEV_FILE names no local copy of api.json")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, skips, err := parseModelsDev(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Models) <= 500 || len(b.Offers) <= 5000 {
		t.Errorf("%d identities and %d offers, want more than 500 and 5,000", len(b.Models), len(b.Offers))
	}
	ids := map[string]bool{}
	for _, m := range b.Models {
		ids[m.ID] = true
	}
	offered := map[string]bool{}
	for _, o := range b.Offers {
		if !ids[o.ModelID] {
			t.Errorf("offer %s/%s links %q, which is not in the batch", o.Provider, o.ProviderModel, o.ModelID)
		}
		offered[o.ModelID] = true
	}
	for id := range ids {
		if !offered[id] {
			t.Errorf("identity %s has no offer", id)
		}
	}
	if err := validateBatch(&b); err != nil {
		t.Errorf("the runner refuses the batch: %v", err)
	}
	families, labs, priced := map[string]bool{}, map[string]bool{}, 0
	for _, m := range b.Models {
		labs[m.Lab] = true
		if m.Family != "" {
			families[m.Family] = true
		}
	}
	for _, o := range b.Offers {
		if !o.Price.IsZero() {
			priced++
		}
	}
	t.Logf("identities %d from %d labs, families %d, offers %d (%d priced), skips %v", len(b.Models), len(labs), len(families),
		len(b.Offers), priced, skips)
}
