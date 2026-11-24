// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registryfile_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registryfile"
)

func registryfileSame(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

func TestRegistryFile(t *testing.T) {
	docs := []registryfile.Document{
		{Kind: core.KindSettings, Name: "project", Spec: json.RawMessage(`{"defaults":{"max_tokens":1000000,"temperature":0.5},"change_webhook_url":"https://hooks.example.com/x/token-1"}`)},
		{Kind: core.KindVendor, Name: "fake-a", Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","headers":{"X-Flag":"true","X-Count":"1"}}`)},
		{Kind: core.KindModel, Name: "small-1", Spec: json.RawMessage(`{"types":["chat"],"price":{"input":1,"output":2.5},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","timeout_ms":30000,"capabilities":{"thinking_levels":["low","high"]}}]}]}`)},
		{Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{}`)},
	}
	out, err := registryfile.Encode(docs)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"kind: settings\nname: project\nspec:\n", "max_tokens: 1000000\n", "\n---\nkind: vendor\n",
		`X-Flag: "true"`, `X-Count: "1"`, "spec: {}\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("encoded file lacks %q:\n%s", want, text)
		}
	}
	back, err := registryfile.Decode(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != len(docs) {
		t.Fatalf("decoded %d documents, want %d", len(back), len(docs))
	}
	for i := range docs {
		if back[i].Kind != docs[i].Kind || back[i].Name != docs[i].Name || !registryfileSame(t, back[i].Spec, docs[i].Spec) {
			t.Fatalf("document %d: %s %s %s, want %s", i, back[i].Kind, back[i].Name, back[i].Spec, docs[i].Spec)
		}
	}
	// An integer stays an integer, so an int field decodes.
	var s core.SettingsSpec
	if err := json.Unmarshal(back[0].Spec, &s); err != nil || s.Defaults.MaxTokens != 1000000 {
		t.Fatalf("max_tokens after a round trip: %v %d", err, s.Defaults.MaxTokens)
	}

	// Empty documents are skipped; nothing at all is no documents.
	if d, err := registryfile.Decode([]byte("---\nkind: group\nname: a\nspec: {}\n---\n")); err != nil || len(d) != 1 {
		t.Fatalf("stray separators: %v %v", d, err)
	}
	if d, err := registryfile.Decode(nil); err != nil || len(d) != 0 {
		t.Fatalf("empty input: %v %v", d, err)
	}

	// Errors name the document.
	for _, c := range []struct{ in, want string }{
		{"kind: group\nname: a\nspec: {}\n---\nkinds: group\n", "document 2"},
		{"kind: model\nname: small-1\nspec: [1, 2]\n", "document 1 (model small-1)"},
		{"kind: group\nname: a\nspec: {1: x}\n", "document 1 (group a)"},
		{"kind: [\n", "document 1"},
	} {
		if _, err := registryfile.Decode([]byte(c.in)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Decode(%q) = %v, want an error naming %q", c.in, err, c.want)
		}
	}
	// A document that is a list or a plain word is not a mapping; the message names no Go type.
	for _, in := range []string{"- a\n", "kind: group\nname: a\nspec: {}\n---\nword\n"} {
		want := "document 1: a document must be a mapping of kind, name and spec"
		if strings.Contains(in, "---") {
			want = "document 2: a document must be a mapping of kind, name and spec"
		}
		if _, err := registryfile.Decode([]byte(in)); err == nil || err.Error() != want {
			t.Errorf("Decode(%q) = %v, want %q", in, err, want)
		}
	}

	// An unquoted date is read as a time and comes back as the text it was written as.
	dated, err := registryfile.Decode([]byte("kind: vendor\nname: fake-b\nspec:\n  adapter: anthropic\n  headers:\n    anthropic-version: 2023-06-01\n"))
	if err != nil || len(dated) != 1 || !registryfileSame(t, dated[0].Spec, json.RawMessage(`{"adapter":"anthropic","headers":{"anthropic-version":"2023-06-01"}}`)) {
		t.Fatalf("an unquoted date: %v %v", dated, err)
	}
	again, err := registryfile.Encode(dated)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := registryfile.Decode(again); err != nil || len(back) != 1 || !registryfileSame(t, back[0].Spec, dated[0].Spec) {
		t.Fatalf("an unquoted date after a round trip: %v %v\n%s", back, err, again)
	}

	// Diff.
	got := registryfile.Diff(
		json.RawMessage(`{"price":{"input":1,"output":2},"settings":{"thinking":"low"},"route":[{"vendors":[{"vendor":"fake-a"}]}]}`),
		json.RawMessage(`{"price":{"input":3,"output":2},"settings":{"model":"small-2"},"route":[{"vendors":[{"vendor":"fake-b"}]}]}`))
	want := []string{
		`price.input: 1 -> 3`,
		`route[0].vendors[0].vendor: "fake-a" -> "fake-b"`,
		`settings.model: (none) -> "small-2"`,
		`settings.thinking: "low" -> (none)`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if d := registryfile.Diff(nil, json.RawMessage(`{"a":1}`)); !slices.Equal(d, []string{"a: (none) -> 1"}) {
		t.Fatalf("Diff from nothing = %v", d)
	}
}
