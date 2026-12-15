// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package presets

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	_ "github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	_ "github.com/Ken-Technology/bobr/internal/adapter/bedrock"
	_ "github.com/Ken-Technology/bobr/internal/adapter/deepgram"
	_ "github.com/Ken-Technology/bobr/internal/adapter/elevenlabs"
	_ "github.com/Ken-Technology/bobr/internal/adapter/gemini"
	_ "github.com/Ken-Technology/bobr/internal/adapter/mistral"
	_ "github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

// presetNames are the 21 presets of the first list, sorted.
var presetNames = []string{"anthropic", "azure-openai", "bedrock", "cerebras", "deepgram", "deepinfra", "deepseek",
	"elevenlabs", "fireworks", "gemini", "groq", "lmstudio", "mistral", "ollama", "openai", "openrouter", "together",
	"vertex-anthropic", "vertex-gemini", "vllm", "xai"}

func TestPresetsList(t *testing.T) {
	if got := Names(); !slices.Equal(got, presetNames) {
		t.Fatalf("Names() =\n %v\nwant\n %v", got, presetNames)
	}
	all := All()
	if len(all) != len(presetNames) {
		t.Fatalf("All() has %d presets, want %d", len(all), len(presetNames))
	}
	adapters := []string{"openai", "anthropic", "gemini", "bedrock", "deepgram", "elevenlabs", "mistral", "wire", "mapped"}
	local := []string{"ollama", "vllm", "lmstudio"}
	regional := []string{"bedrock", "vertex-anthropic", "vertex-gemini"}
	thinking := []string{"", core.DialectReasoningEffort, core.DialectReasoning, core.DialectThinkingType,
		core.DialectEnableThinking, core.DialectChatTemplateKwargs, core.DialectNone}
	streamUsage := []string{"", core.DialectIncludeUsage, core.DialectAlways, core.DialectNone}
	costField := []string{"", core.DialectOpenRouter}
	for i, p := range all {
		if p.Name != presetNames[i] {
			t.Errorf("All()[%d] is %s, want %s: not sorted by name", i, p.Name, presetNames[i])
		}
		if !slices.Contains(adapters, p.Adapter) {
			t.Errorf("%s: adapter %q", p.Name, p.Adapter)
		}
		switch {
		case slices.Contains(local, p.Name):
			if !strings.HasPrefix(p.BaseURL, "http://localhost:") {
				t.Errorf("%s: base URL %q, want http://localhost:...", p.Name, p.BaseURL)
			}
		case p.Name == "azure-openai":
			if p.BaseURL != "" {
				t.Errorf("%s: base URL %q, want empty", p.Name, p.BaseURL)
			}
		case !strings.HasPrefix(p.BaseURL, "https://"):
			t.Errorf("%s: base URL %q, want https://", p.Name, p.BaseURL)
		}
		if strings.Contains(p.BaseURL, "{region}") != slices.Contains(regional, p.Name) {
			t.Errorf("%s: base URL %q: {region} only in %v", p.Name, p.BaseURL, regional)
		}
		if len(p.Types) == 0 {
			t.Errorf("%s: no types", p.Name)
		}
		for _, typ := range p.Types {
			if !core.KnownType(typ) {
				t.Errorf("%s: unknown type %q", p.Name, typ)
			}
		}
		if !strings.HasPrefix(p.DocsURL, "https://") {
			t.Errorf("%s: docs URL %q", p.Name, p.DocsURL)
		}
		if !slices.Contains([]string{"", core.AuthHeader, core.AuthSigV4, core.AuthGoogleServiceAccount}, p.Auth) {
			t.Errorf("%s: auth %q", p.Name, p.Auth)
		}
		if d := p.Dialect; d != nil {
			if !slices.Contains(thinking, d.Thinking) || !slices.Contains(streamUsage, d.StreamUsage) || !slices.Contains(costField, d.CostField) {
				t.Errorf("%s: dialect %+v", p.Name, *d)
			}
		}
	}
}

// Each preset's types are served by its adapter on its platform, so a model write for one of them is not
// refused, and its calls are not refused one by one.
func TestPresetsTypesAreServed(t *testing.T) {
	for _, p := range All() {
		if !core.KnownAdapter(p.Adapter) {
			t.Errorf("%s: adapter %s is not registered in this test", p.Name, p.Adapter)
			continue
		}
		served := core.ServedTypes(core.VendorSpec{Adapter: p.Adapter, Platform: p.Platform})
		for _, typ := range p.Types {
			if !slices.Contains(served, typ) {
				t.Errorf("%s: type %s, which adapter %s does not serve on platform %q (it serves %v)", p.Name, typ, p.Adapter, p.Platform, served)
			}
		}
	}
}

func TestPresetsGroq(t *testing.T) {
	p, ok := Find("groq")
	if !ok {
		t.Fatal("Find(groq): not found")
	}
	if p.Adapter != "openai" || p.BaseURL != "https://api.groq.com/openai/v1" || p.Dialect == nil ||
		p.Dialect.Thinking != core.DialectReasoningEffort {
		t.Fatalf("Find(groq) = %+v", p)
	}
	if !slices.Equal(p.Types, []core.OperationType{core.TypeChat, core.TypeTranscription}) {
		t.Errorf("groq types %v", p.Types)
	}
	if _, ok := Find("nope"); ok {
		t.Fatal("Find(nope) found a preset")
	}
}

// xAI's edits read each reference image as {"url": ...}, so the xai preset sets image_inputs url.
func TestPresetsXAIImageInputs(t *testing.T) {
	p, ok := Find("xai")
	if !ok || p.Dialect == nil || p.Dialect.ImageInputs != core.DialectURL {
		t.Fatalf("Find(xai) = %+v, %v: want dialect image_inputs url", p, ok)
	}
}

func TestPresetsParseStrictly(t *testing.T) {
	const good = "- name: a\n  adapter: openai\n  base_url: https://a.example/v1\n  types: [chat]\n  docs_url: https://a.example/docs\n"
	ps, err := parse([]byte(good + strings.ReplaceAll(good, "name: a", "name: '0'")))
	if err != nil {
		t.Fatalf("parse a good file: %v", err)
	}
	if len(ps) != 2 || ps[0].Name != "0" || ps[1].Name != "a" {
		t.Fatalf("parse a good file: %+v, want 0 then a", ps)
	}
	for _, tc := range []struct {
		name, file, want string
	}{
		{"misspelled key", strings.Replace(good, "base_url", "base_ur", 1), `preset a: unknown field "base_ur"`},
		{"privacy claim", good + "  privacy:\n    zero_retention: true\n", `preset a: unknown field "privacy"`},
		{"duplicate name", good + good, "preset a is listed twice"},
		{"no types", strings.Replace(good, "[chat]", "[]", 1), "preset a has no types"},
		{"types left out", strings.Replace(good, "  types: [chat]\n", "", 1), "preset a has no types"},
		{"http docs", strings.Replace(good, "https://a.example/docs", "http://a.example/docs", 1),
			`preset a: docs_url must be an https:// URL, got "http://a.example/docs"`},
		{"no adapter", strings.Replace(good, "  adapter: openai\n", "", 1), "preset a has no adapter"},
		{"no name", strings.Replace(good, "name: a", "name: ''", 1), "preset 1 has no name"},
		{"unknown type", strings.Replace(good, "[chat]", "[chats]", 1), `preset a: unknown type "chats"`},
		{"not a list", "name: a\n", "the file must be a list of presets"},
	} {
		if _, err := parse([]byte(tc.file)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: parse = %v, want an error holding %q", tc.name, err, tc.want)
		}
	}
}

func TestPresetsAreCopies(t *testing.T) {
	before := All()
	all := All()
	for i := range all {
		all[i].Name = "changed"
		all[i].Types[0] = "changed"
		if all[i].Query == nil {
			all[i].Query = map[string]string{}
		}
		all[i].Query["changed"] = "yes"
		if all[i].Dialect != nil {
			all[i].Dialect.Thinking = "changed"
		}
	}
	p, _ := Find("openrouter")
	p.Dialect.CostField = "changed"
	p.Types = append(p.Types[:0], "changed")
	if after := All(); !reflect.DeepEqual(after, before) {
		t.Fatalf("All() changed after a caller changed an answer:\n got  %+v\n want %+v", after, before)
	}
	again, _ := Find("openrouter")
	if again.Dialect == nil || again.Dialect.CostField != core.DialectOpenRouter || again.Dialect.Thinking != core.DialectReasoning ||
		!slices.Equal(again.Types, []core.OperationType{core.TypeChat}) {
		t.Fatalf("Find(openrouter) changed after a caller changed an answer: %+v", again)
	}
	names := Names()
	names[0] = "changed"
	if Names()[0] != presetNames[0] {
		t.Fatal("Names() changed after a caller changed an answer")
	}
}
