// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptimport

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// textPrompt is version v of Langfuse text prompt name.
func textPrompt(name string, v int64, text string) *langfuse.Prompt {
	raw, _ := json.Marshal(text)
	return &langfuse.Prompt{Name: name, Version: v, Type: "text", Prompt: raw, Config: json.RawMessage(`{}`)}
}

// chatPrompt is version v of Langfuse chat prompt name.
func chatPrompt(name string, v int64, msgs ...langfuse.ChatMessage) *langfuse.Prompt {
	raw, _ := json.Marshal(msgs)
	return &langfuse.Prompt{Name: name, Version: v, Type: "chat", Prompt: raw, Config: json.RawMessage(`{}`)}
}

func wantErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Errorf("error %v\nwant      %s", err, want)
	}
}

func TestBobrName(t *testing.T) {
	got, err := BobrNames([]string{"Onboarding/Welcome", "Sales Emails/First Touch", "plain/name"}, nil)
	want := map[string]string{"Onboarding/Welcome": "onboarding/welcome", "Sales Emails/First Touch": "sales-emails/first-touch", "plain/name": "plain/name"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("rule: %v %v", got, err)
	}

	_, err = BobrNames([]string{"ok", "a?b"}, nil)
	wantErr(t, err, `Langfuse prompt "a?b" has no bobr name: lowercased with spaces as -, it is still not valid; add --rename "a?b"=<new name>`)

	got, err = BobrNames([]string{"a?b", "Onboarding/Welcome"}, map[string]string{"a?b": "fixed/one", "Onboarding/Welcome": "welcome"})
	if want := map[string]string{"a?b": "fixed/one", "Onboarding/Welcome": "welcome"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("renames: %v %v", got, err)
	}

	_, err = BobrNames([]string{"a-b", "A b"}, nil)
	wantErr(t, err, `Langfuse prompts "A b" and "a-b" both become a-b; add --rename for one of them`)
	if _, err = BobrNames([]string{"a-b", "A b"}, map[string]string{"A b": "a-b-2"}); err != nil {
		t.Errorf("a rename that splits a collision: %v", err)
	}
	_, err = BobrNames([]string{"x", "y"}, map[string]string{"y": "x"})
	wantErr(t, err, `Langfuse prompts "x" and "y" both become x; add --rename for one of them`)

	_, err = BobrNames([]string{"a?b"}, map[string]string{"a?b": "Bad Name"})
	wantErr(t, err, `--rename gives "Bad Name", which bobr does not accept as a prompt name`)
	_, err = BobrNames([]string{"a"}, map[string]string{"nope": "b"})
	wantErr(t, err, `--rename names "nope", which Langfuse does not have`)
}

func TestDependencies(t *testing.T) {
	deps, err := Dependencies(textPrompt("x", 1, "Hi @@@langfusePrompt:name=a/b|label=production@@@."))
	if want := []Dep{{Tag: "@@@langfusePrompt:name=a/b|label=production@@@", Dependency: langfuse.Dependency{Name: "a/b", Label: "production"}}}; err != nil || !reflect.DeepEqual(deps, want) {
		t.Errorf("label: %+v %v", deps, err)
	}
	deps, err = Dependencies(textPrompt("x", 1, "@@@langfusePrompt:name=a|version=3@@@"))
	if err != nil || len(deps) != 1 || deps[0].Version != 3 || deps[0].Name != "a" || deps[0].Label != "" {
		t.Errorf("version: %+v %v", deps, err)
	}
	deps, err = Dependencies(chatPrompt("x", 1,
		langfuse.ChatMessage{Type: "chatmessage", Role: "system", Content: "@@@langfusePrompt:name=one|label=a@@@ and @@@langfusePrompt:name=two|version=2@@@"},
		langfuse.ChatMessage{Type: "placeholder", Name: "history"},
		langfuse.ChatMessage{Role: "user", Content: "@@@langfusePrompt:name=three|label=b@@@"}))
	var names []string
	for _, d := range deps {
		names = append(names, d.Name)
	}
	if err != nil || !slices.Equal(names, []string{"one", "two", "three"}) {
		t.Errorf("three tags: %v %v", names, err)
	}
	if deps, err = Dependencies(textPrompt("x", 1, "no tag, @@@ alone")); err != nil || len(deps) != 0 {
		t.Errorf("no tag: %+v %v", deps, err)
	}

	_, err = Dependencies(textPrompt("x", 2, "A @@@langfusePrompt:label=production@@@ B"))
	wantErr(t, err, `Langfuse prompt x v2 has a dependency tag that is not well formed: "@@@langfusePrompt:label=production@@@"; a tag needs name= and one of label= and version=`)
	_, err = Dependencies(textPrompt("x", 1, "@@@langfusePrompt:name=a|label=x|version=2@@@"))
	wantErr(t, err, `Langfuse prompt x v1 has a dependency tag that is not well formed: "@@@langfusePrompt:name=a|label=x|version=2@@@"; a tag needs name= and one of label= and version=`)
	_, err = Dependencies(textPrompt("x", 1, "end @@@langfusePrompt:name=a|label=x"))
	wantErr(t, err, `Langfuse prompt x v1 has a dependency tag that is not well formed: "@@@langfusePrompt:name=a|label=x"; a tag needs name= and one of label= and version=`)
}

func TestOrder(t *testing.T) {
	tag := func(name string) string { return "@@@langfusePrompt:name=" + name + "|label=production@@@" }
	versions := map[string][]*langfuse.Prompt{
		"chat":               {chatPrompt("chat", 1, langfuse.ChatMessage{Role: "system", Content: "x " + tag("footer")})},
		"footer":             {textPrompt("footer", 1, "f")},
		"Onboarding/Welcome": {textPrompt("Onboarding/Welcome", 1, "w")},
		"b":                  {textPrompt("b", 1, "b")},
	}
	names, err := BobrNames(slices.Collect(maps.Keys(versions)), nil)
	if err != nil {
		t.Fatal(err)
	}
	order, err := Order(versions, names)
	if want := []string{"b", "footer", "chat", "Onboarding/Welcome"}; err != nil || !slices.Equal(order, want) {
		t.Errorf("order %v %v, want %v", order, err, want)
	}

	// A dependency only in an older version still counts.
	versions["b"] = append(versions["b"], textPrompt("b", 2, "b2"))
	versions["b"][0] = textPrompt("b", 1, tag("Onboarding/Welcome"))
	order, err = Order(versions, names)
	if want := []string{"footer", "chat", "Onboarding/Welcome", "b"}; err != nil || !slices.Equal(order, want) {
		t.Errorf("order %v %v, want %v", order, err, want)
	}

	cycle := map[string][]*langfuse.Prompt{
		"a": {textPrompt("a", 1, tag("b"))},
		"b": {textPrompt("b", 1, tag("a"))},
		"c": {textPrompt("c", 1, "c")},
	}
	_, err = Order(cycle, map[string]string{"a": "a", "b": "b", "c": "c"})
	wantErr(t, err, "Langfuse prompts include each other: a -> b -> a")
	self := map[string][]*langfuse.Prompt{"a": {textPrompt("a", 1, tag("a"))}}
	_, err = Order(self, map[string]string{"a": "a"})
	wantErr(t, err, "Langfuse prompts include each other: a -> a")

	missing := map[string][]*langfuse.Prompt{"chat": {chatPrompt("chat", 1, langfuse.ChatMessage{Role: "user", Content: tag("missing")})}}
	_, err = Order(missing, map[string]string{"chat": "chat"})
	wantErr(t, err, "Langfuse prompt chat v1 includes missing, which Langfuse does not have")
}

func TestToSpec(t *testing.T) {
	noInclude := func(d Dep) (string, error) { return "", fmt.Errorf("unexpected tag %s", d.Tag) }

	p := textPrompt("x", 1, "line one\r\nline two {{name}}")
	p.Tags = []string{"onboarding", "email"}
	spec, err := ToSpec(p, noInclude)
	if want := (core.PromptSpec{Type: "text", Text: "line one\nline two {{name}}", Tags: []string{"onboarding", "email"}}); err != nil || !reflect.DeepEqual(spec, want) {
		t.Errorf("text: %+v %v", spec, err)
	}

	for _, cfg := range []string{`{}`, `null`, ``, ` { } `} {
		p.Config = json.RawMessage(cfg)
		if spec, err = ToSpec(p, noInclude); err != nil || spec.Config != nil {
			t.Errorf("config %q: kept as %s (%v)", cfg, spec.Config, err)
		}
	}
	p.Config = json.RawMessage(`{"temperature":0.2}`)
	if spec, err = ToSpec(p, noInclude); err != nil || string(spec.Config) != `{"temperature":0.2}` {
		t.Errorf("config: %s %v", spec.Config, err)
	}

	chat := chatPrompt("x", 1,
		langfuse.ChatMessage{Type: "chatmessage", Role: "system", Content: "Be kind.\r\n@@@langfusePrompt:name=Shared Bits/Footer|version=2@@@ end"},
		langfuse.ChatMessage{Type: "placeholder", Name: "history"},
		langfuse.ChatMessage{Role: "user", Content: "{{question}}"},
		langfuse.ChatMessage{Type: "chatmessage", Role: "assistant", Content: "Sure."})
	var seen []Dep
	include := func(d Dep) (string, error) {
		seen = append(seen, d)
		return "{{> shared-bits/footer@v7}}", nil
	}
	spec, err = ToSpec(chat, include)
	want := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{
		{Role: core.RoleSystem, Content: "Be kind.\n{{> shared-bits/footer@v7}} end"},
		{Placeholder: "history"},
		{Role: core.RoleUser, Content: "{{question}}"},
		{Role: core.RoleAssistant, Content: "Sure."},
	}}
	if err != nil || !reflect.DeepEqual(spec, want) {
		t.Errorf("chat: %+v %v", spec, err)
	}
	if len(seen) != 1 || seen[0].Name != "Shared Bits/Footer" || seen[0].Version != 2 {
		t.Errorf("include saw %+v", seen)
	}
	raw, _ := json.Marshal(spec)
	if _, err := core.DecodeSpec(core.KindPrompt, raw); err != nil {
		t.Errorf("chat spec does not decode: %v\n%s", err, raw)
	}
	if !strings.Contains(string(raw), `{"placeholder":"history"}`) {
		t.Errorf("placeholder JSON: %s", raw)
	}

	_, err = ToSpec(chatPrompt("x", 1, langfuse.ChatMessage{Role: "tool", Content: "x"}), noInclude)
	wantErr(t, err, `Langfuse prompt x v1 has a message with role "tool"; bobr takes system, user and assistant`)

	_, err = ToSpec(chatPrompt("x", 1, langfuse.ChatMessage{Role: "user", Content: "a"}), noInclude)
	if err != nil {
		t.Errorf("plain chat: %v", err)
	}
	_, err = ToSpec(textPrompt("x", 1, "@@@langfusePrompt:name=a|label=b@@@"), func(Dep) (string, error) { return "", fmt.Errorf("refused") })
	wantErr(t, err, "refused")

	odd := textPrompt("x", 4, "a")
	odd.Type = "image"
	_, err = ToSpec(odd, noInclude)
	wantErr(t, err, `Langfuse prompt x v4 has type "image"; bobr takes text and chat`)
	bad := textPrompt("x", 1, "a")
	bad.Prompt = json.RawMessage(`[1]`)
	if _, err = ToSpec(bad, noInclude); err == nil || !strings.Contains(err.Error(), "Langfuse prompt x v1") {
		t.Errorf("a text prompt that is not a string: %v", err)
	}
}

func TestLabels(t *testing.T) {
	p := textPrompt("Onboarding/Welcome", 3, "x")
	p.Labels = []string{"Production", "my label", "latest", "v2", "a/b", "production"}
	labels, warnings := Labels(p)
	if !slices.Equal(labels, []string{"production", "my-label"}) {
		t.Errorf("labels %v", labels)
	}
	if want := []string{
		`label "v2" of Onboarding/Welcome v3 skipped: bobr does not accept it as a label`,
		`label "a/b" of Onboarding/Welcome v3 skipped: bobr does not accept it as a label`,
	}; !slices.Equal(warnings, want) {
		t.Errorf("warnings %q", warnings)
	}
}

func TestReason(t *testing.T) {
	commit := "first draft"
	if got := Reason("Onboarding/Welcome", 1, &commit, "import"); got != "langfuse import Onboarding/Welcome v1: first draft (import)" {
		t.Errorf("full: %q", got)
	}
	if got := Reason("x", 2, nil, ""); got != "langfuse import x v2" {
		t.Errorf("bare: %q", got)
	}
	empty := "  "
	if got := Reason("x", 2, &empty, "r"); got != "langfuse import x v2 (r)" {
		t.Errorf("empty commit: %q", got)
	}
	multi := "line one\nline two\ttab\x7fdel"
	if got := Reason("x", 1, &multi, ""); got != "langfuse import x v1: line one line two tab del" {
		t.Errorf("control characters: %q", got)
	}
	long := strings.Repeat("é", 600) // 1200 bytes
	got := Reason("x", 1, &long, "")
	if len(got) > 1000 || !utf8.ValidString(got) || len(got) < 999 || !strings.HasPrefix(got, Marker("x", 1)+": ") {
		t.Errorf("long: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	if Marker("x", 12) != "langfuse import x v12" {
		t.Errorf("marker %q", Marker("x", 12))
	}
}
