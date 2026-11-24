// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestValidPromptName(t *testing.T) {
	long := strings.Repeat("a", 127) + "/" + strings.Repeat("b", 128) // 256 bytes
	for _, s := range []string{"a", "support/reply-system", "a.b/c_d/e-f", "1/2", long} {
		if !ValidPromptName(s) {
			t.Errorf("ValidPromptName(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "/a", "a/", "a//b", "A/b", "a/.b", "a..b", "a/../b", "a/b c", "a\\b", long + "c", strings.Repeat("a", 129)} {
		if ValidPromptName(s) {
			t.Errorf("ValidPromptName(%q) = true, want false", s)
		}
	}
	if len(long) != MaxPromptNameLen {
		t.Fatalf("the long name is %d bytes", len(long))
	}
}

func TestValidPromptLabelAndVariableName(t *testing.T) {
	for _, s := range []string{"production", "staging-2", "v", "v2a", "a_b", strings.Repeat("a", 64)} {
		if !ValidPromptLabel(s) {
			t.Errorf("ValidPromptLabel(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "latest", "v3", "v0", "v01", "Prod", "a.b", "a/b", strings.Repeat("a", 65)} {
		if ValidPromptLabel(s) {
			t.Errorf("ValidPromptLabel(%q) = true, want false", s)
		}
	}
	for _, s := range []string{"customer_name", "B2", "_", strings.Repeat("x", 64)} {
		if !ValidVariableName(s) {
			t.Errorf("ValidVariableName(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"first-name", "", "a b", "a.b", "é", strings.Repeat("x", 65)} {
		if ValidVariableName(s) {
			t.Errorf("ValidVariableName(%q) = true, want false", s)
		}
	}
}

func TestValidObjectName(t *testing.T) {
	for _, k := range []Kind{KindPrompt, KindPromptLabels} {
		if !ValidObjectName(k, "support/a") {
			t.Errorf("%s: support/a is refused", k)
		}
		if ValidObjectName(k, "Support/A") {
			t.Errorf("%s: Support/A is accepted", k)
		}
	}
	if ValidObjectName(KindOperation, "support/a") {
		t.Error("operation: support/a is accepted")
	}
	if !ValidObjectName(KindOperation, "support.a") {
		t.Error("operation: support.a is refused")
	}
}

func TestPromptKey(t *testing.T) {
	for _, c := range []struct {
		ref  PromptRef
		want string
	}{
		{PromptRef{Name: "a"}, "a@production"},
		{PromptRef{Name: "a", Label: "staging"}, "a@staging"},
		{PromptRef{Name: "a", Label: "latest"}, "a@latest"},
		{PromptRef{Name: "a", Version: 3}, "a@v3"},
		{PromptRef{Name: "s/a", Label: "staging", Version: 3}, "s/a@v3"},
	} {
		if got := PromptKey(c.ref); got != c.want {
			t.Errorf("PromptKey(%+v) = %q, want %q", c.ref, got, c.want)
		}
	}
}

func TestParseVariables(t *testing.T) {
	got, err := ParseVariables(json.RawMessage(`{"s":"Ana {{x}}","e":"","n":3,"f":1.5,"neg":-2,"z":-0,"big":1e21,` +
		`"small":0.0000001,"t":true,"no":false,"int":12345678901234567890}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"s": "Ana {{x}}", "e": "", "n": "3", "f": "1.5", "neg": "-2", "z": "0", "big": "1e+21",
		"small": "1e-7", "t": "true", "no": "false", "int": "12345678901234567000"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v\nwant %v", got, want)
	}

	_, err = ParseVariables(json.RawMessage(`{"z":null,"a":[1],"m":{"x":1},"ok":"fine"}`))
	if !errors.Is(err, ErrInvalid) || err.Error() != "variables a, m, z must be strings, numbers or booleans" {
		t.Errorf("bad values: %v", err)
	}
	for _, raw := range []string{`[1]`, `"x"`, `3`, `{"a":1} x`, `{`} {
		_, err := ParseVariables(json.RawMessage(raw))
		if !errors.Is(err, ErrInvalid) || err.Error() != "variables must be a JSON object of names and values" {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{``, `null`, ` null `} {
		if got, err := ParseVariables(json.RawMessage(raw)); got != nil || err != nil {
			t.Errorf("%q: %v, %v", raw, got, err)
		}
	}
}

func TestDecodePromptSpec(t *testing.T) {
	big := strings.Repeat("x", MaxPromptTemplateBytes+1)
	many := func(n int, item string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf(item, i)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	for _, c := range []struct {
		name, spec, wantErr string
	}{
		{"text", `{"type":"text","text":"Hi {{name}}"}`, ""},
		{"chat", `{"type":"chat","messages":[{"role":"system","content":"Be {{tone}}."},{"placeholder":"history"},{"role":"user","content":"{{q}}"}]}`, ""},
		{"declared", `{"type":"text","text":"{{a}} {{b}}","variables":[{"name":"a"},{"name":"b","required":false,"default":"x"},{"name":"unused"}]}`, ""},
		{"examples", `{"type":"text","text":"{{a}}","examples":[{"name":"one","variables":{"a":"x"}}],"description":"d","tags":["t"],"config":{"k":1}}`, ""},
		{"bad type", `{"type":"html","text":"x"}`, "type: must be text or chat"},
		{"no type", `{"text":"x"}`, "type: must be text or chat"},
		{"text missing", `{"type":"text"}`, "text: is required for a text prompt"},
		{"text with messages", `{"type":"text","text":"x","messages":[{"role":"user","content":"y"}]}`, "messages: only a chat prompt has messages"},
		{"chat with text", `{"type":"chat","text":"x","messages":[{"role":"user","content":"y"}]}`, "text: a chat prompt has messages, not text"},
		{"chat no messages", `{"type":"chat"}`, "messages: must hold 1 to 100 messages"},
		{"chat too many", `{"type":"chat","messages":` + many(101, `{"role":"user","content":"m%d"}`) + `}`, "messages: must hold 1 to 100 messages"},
		{"bad role", `{"type":"chat","messages":[{"role":"tool","content":"x"}]}`, "messages[0].role: must be system, user or assistant"},
		{"no role", `{"type":"chat","messages":[{"content":"x"}]}`, "messages[0].role: must be system, user or assistant"},
		{"placeholder with role", `{"type":"chat","messages":[{"role":"user","placeholder":"h"}]}`, "messages[0]: a placeholder has no role or content"},
		{"placeholder with content", `{"type":"chat","messages":[{"content":"x","placeholder":"h"}]}`, "messages[0]: a placeholder has no role or content"},
		{"placeholder bad name", `{"type":"chat","messages":[{"placeholder":"chat-history"}]}`, `messages[0].placeholder: "chat-history" is not a variable name`},
		{"placeholder twice", `{"type":"chat","messages":[{"placeholder":"h"},{"role":"user","content":"x"},{"placeholder":"h"}]}`, "messages[2].placeholder: h appears twice"},
		{"template too big", `{"type":"text","text":"` + big + `"}`, "template: is 262145 bytes, more than 262144"},
		{"chat template too big", `{"type":"chat","messages":[{"role":"user","content":"` + big[:MaxPromptTemplateBytes] + `"},{"role":"user","content":"y"}]}`, "template: is 262145 bytes, more than 262144"},
		{"too many variables", `{"type":"text","text":"x","variables":` + many(65, `{"name":"v%d"}`) + `}`, "variables: holds 65 variables, more than 64"},
		{"bad variable name", `{"type":"text","text":"x","variables":[{"name":"first-name"}]}`, `variables[0].name: "first-name" is not a variable name: 1-64 characters of A-Z, a-z, 0-9 and _`},
		{"variable twice", `{"type":"text","text":"{{a}}","variables":[{"name":"a"},{"name":"a","required":false}]}`, "variables[1].name: a appears twice"},
		{"required with default", `{"type":"text","text":"{{a}}","variables":[{"name":"a","default":"x"}]}`, "variables[0].default: a required variable takes no default; set required to false"},
		{"explicit required with default", `{"type":"text","text":"{{a}}","variables":[{"name":"a","required":true,"default":"x"}]}`, "variables[0].default: a required variable takes no default"},
		{"undeclared", `{"type":"text","text":"{{a}} {{b}} {{c}}","variables":[{"name":"b"}]}`, "variables: the template uses a, c, which variables does not declare"},
		{"too many examples", `{"type":"text","text":"x","examples":` + many(21, `{"name":"e%d","variables":{}}`) + `}`, "examples: holds 21 examples, more than 20"},
		{"example no name", `{"type":"text","text":"x","examples":[{"variables":{}}]}`, "examples[0].name: is required"},
		{"example twice", `{"type":"text","text":"x","examples":[{"name":"e","variables":{}},{"name":"e","variables":{}}]}`, "examples[1].name: e appears twice"},
		{"example bad variable", `{"type":"text","text":"x","examples":[{"name":"e","variables":{"a-b":"x"}}]}`, `examples[0].variables: "a-b" is not a variable name`},
		{"config too big", `{"type":"text","text":"x","config":{"k":"` + strings.Repeat("c", MaxPromptConfigBytes) + `"}}`, "config: is 16392 bytes, more than 16384"},
		{"unknown field", `{"type":"text","text":"x","label":"production"}`, `unknown field "label"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeSpec(KindPrompt, json.RawMessage(c.spec))
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("error %v, want one holding %q", err, c.wantErr)
			}
		})
	}

	// \r\n is stored as \n, in the text and in every message's content.
	roundTrip := func(spec string) string {
		t.Helper()
		v, err := DecodeSpec(KindPrompt, json.RawMessage(spec))
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if got, want := roundTrip(`{"type":"text","text":"a\r\nb\r\n\rc"}`), `{"type":"text","text":"a\nb\n\rc"}`; got != want {
		t.Errorf("text line endings: %s, want %s", got, want)
	}
	if got, want := roundTrip(`{"type":"chat","messages":[{"role":"user","content":"a\r\nb"}]}`),
		`{"type":"chat","messages":[{"role":"user","content":"a\nb"}]}`; got != want {
		t.Errorf("message line endings: %s, want %s", got, want)
	}
	// A template of exactly the limit once \r\n is \n passes.
	edge := strings.Repeat("x", MaxPromptTemplateBytes-1) + `\r\n`
	if _, err := DecodeSpec(KindPrompt, json.RawMessage(`{"type":"text","text":"`+edge+`"}`)); err != nil {
		t.Errorf("a template at the limit after \\r\\n is \\n: %v", err)
	}
	if got, want := roundTrip(`{"type":"text","text":"x","config":null}`), `{"type":"text","text":"x"}`; got != want {
		t.Errorf("config null: %s, want %s", got, want)
	}
	if got, want := roundTrip(`{"type":"text","text":"x","config":{"temperature":0.2}}`), `{"type":"text","text":"x","config":{"temperature":0.2}}`; got != want {
		t.Errorf("config: %s, want %s", got, want)
	}
	// required: true means what an absent required means, so both store the same JSON and a second write is no_change.
	if got, want := roundTrip(`{"type":"text","text":"Hi {{name}}","variables":[{"name":"name","required":true}]}`),
		`{"type":"text","text":"Hi {{name}}","variables":[{"name":"name"}]}`; got != want {
		t.Errorf("required true: %s, want %s", got, want)
	}
	if got, want := roundTrip(`{"type":"text","text":"Hi {{name}}","variables":[{"name":"name","required":false}]}`),
		`{"type":"text","text":"Hi {{name}}","variables":[{"name":"name","required":false}]}`; got != want {
		t.Errorf("required false: %s, want %s", got, want)
	}
}

func TestDecodePromptLabels(t *testing.T) {
	for _, spec := range []string{`{"labels":{"production":3,"staging":4,"v":1}}`, `{"labels":{}}`, `{}`} {
		if _, err := DecodeSpec(KindPromptLabels, json.RawMessage(spec)); err != nil {
			t.Errorf("%s: %v", spec, err)
		}
	}
	for _, c := range []struct{ spec, wantErr string }{
		{`{"labels":{"latest":1}}`, `labels: "latest" is not a label name: 1-64 characters of a-z, 0-9, _ and -, not latest and not v and digits`},
		{`{"labels":{"v3":1}}`, `labels: "v3" is not a label name`},
		{`{"labels":{"Prod":1}}`, `labels: "Prod" is not a label name`},
		{`{"labels":{"production":0}}`, "labels.production: must be a version, 1 or more"},
		{`{"labels":{"production":-1}}`, "labels.production: must be a version, 1 or more"},
	} {
		_, err := DecodeSpec(KindPromptLabels, json.RawMessage(c.spec))
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: %v, want %q", c.spec, err, c.wantErr)
		}
	}
}

func TestPromptRefRules(t *testing.T) {
	op := func(prompt string) json.RawMessage {
		return json.RawMessage(`{"group":"g1","type":"chat","settings":{"prompt":` + prompt + `}}`)
	}
	for _, prompt := range []string{
		`{"name":"support/reply"}`, `{"name":"a","label":"staging"}`, `{"name":"a","label":"latest"}`, `{"name":"a","version":4}`,
	} {
		if _, err := DecodeSpec(KindOperation, op(prompt)); err != nil {
			t.Errorf("%s: %v", prompt, err)
		}
	}
	for _, c := range []struct{ prompt, wantErr string }{
		{`{"name":""}`, "settings.prompt.name: is required"},
		{`{"name":"Support/Reply"}`, `settings.prompt.name: "Support/Reply" is not a prompt name`},
		{`{"name":"a//b"}`, `settings.prompt.name: "a//b" is not a prompt name`},
		{`{"name":"a","label":"v3"}`, `settings.prompt.label: "v3" is not a label name`},
		{`{"name":"a","label":"Prod"}`, `settings.prompt.label: "Prod" is not a label name`},
		{`{"name":"a","label":"staging","version":2}`, "settings.prompt: set label or version, not both"},
		{`{"name":"a","version":-1}`, "settings.prompt.version: must be 1 or more"},
	} {
		_, err := DecodeSpec(KindOperation, op(c.prompt))
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: %v, want %q", c.prompt, err, c.wantErr)
		}
	}
	// A variant's binding is checked too, under its own field.
	_, err := DecodeSpec(KindOperation, json.RawMessage(`{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"prompt":{"name":"a","label":"v2"}}}]}`))
	if err == nil || !strings.Contains(err.Error(), `variants[0].settings.prompt.label: "v2" is not a label name`) {
		t.Errorf("variant: %v", err)
	}
}

func TestPromptSettingsRules(t *testing.T) {
	ok, err := DecodeSpec(KindSettings, json.RawMessage(`{"prompts":{"protected_labels":["production","staging"],"locked":["support/","billing/x"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p := ok.(*SettingsSpec).Prompts; p == nil || len(p.Locked) != 2 || len(p.ProtectedLabels) != 2 {
		t.Errorf("decoded %+v", p)
	}
	for _, c := range []struct{ spec, wantErr string }{
		{`{"prompts":{"protected_labels":["latest"]}}`, `prompts.protected_labels: "latest" is not a label name`},
		{`{"prompts":{"protected_labels":["Prod"]}}`, `prompts.protected_labels: "Prod" is not a label name`},
		{`{"prompts":{"locked":["Support/"]}}`, `prompts.locked: "Support/" is not a prompt name or a prefix ending in /`},
		{`{"prompts":{"locked":["a//"]}}`, `prompts.locked: "a//" is not a prompt name or a prefix ending in /`},
		{`{"prompts":{"locked":["/"]}}`, `prompts.locked: "/" is not a prompt name or a prefix ending in /`},
	} {
		_, err := DecodeSpec(KindSettings, json.RawMessage(c.spec))
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: %v, want %q", c.spec, err, c.wantErr)
		}
	}
	// An empty prompts block is not stored.
	empty, err := DecodeSpec(KindSettings, json.RawMessage(`{"prompts":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(empty); string(out) != `{}` {
		t.Errorf("empty prompts block stored as %s", out)
	}
}

func TestPromptKindsChangeRole(t *testing.T) {
	for _, c := range []struct {
		kind   Kind
		before string
		after  string
	}{
		{KindPrompt, ``, `{"type":"text","text":"Hi"}`},
		{KindPrompt, `{"type":"text","text":"Hi"}`, `{"type":"text","text":"Hello"}`},
		{KindPrompt, `{"type":"text","text":"Hi"}`, ``},
		{KindPromptLabels, ``, `{"labels":{"production":1}}`},
		{KindPromptLabels, `{"labels":{"production":1}}`, `{"labels":{"production":2}}`},
	} {
		if NeedsAdmin(c.kind, json.RawMessage(c.before), json.RawMessage(c.after)) {
			t.Errorf("NeedsAdmin(%s, %s, %s) = true; a change key may write prompts", c.kind, c.before, c.after)
		}
	}
	// Prompt settings live in the settings object, which needs admin.
	if !NeedsAdmin(KindSettings, nil, json.RawMessage(`{"prompts":{"locked":["support/"]}}`)) {
		t.Error("a settings write does not need admin")
	}
}

func TestSnapshotPrompt(t *testing.T) {
	no := false
	v2 := &ResolvedPrompt{Name: "a", Version: 2, Type: "text", Text: "Hi {{name}}",
		Variables: []PromptVariable{{Name: "name", Required: &no}}, Includes: []PromptVersionRef{{Name: "inc", Version: 1}}, Hash: "0123456789abcdef"}
	snap := &Snapshot{
		Prompts:      map[string]*ResolvedPrompt{"a@v2": v2, "a@production": v2, "a@latest": v2},
		PromptLatest: map[string]int64{"a": 2},
		PromptLabels: map[string]map[string]int64{"a": {"production": 2}},
	}
	got := snap.Prompt(PromptRef{Name: "a"})
	if got == nil || got.Label != "production" || got.Version != 2 || got.Text != v2.Text || got == v2 {
		t.Fatalf("label: %+v", got)
	}
	if got := snap.Prompt(PromptRef{Name: "a", Label: "latest"}); got == nil || got.Label != "latest" || got.Version != 2 {
		t.Fatalf("latest: %+v", got)
	}
	pinned := snap.Prompt(PromptRef{Name: "a", Version: 2})
	if pinned == nil || pinned.Label != "" || pinned.Version != 2 {
		t.Fatalf("pinned: %+v", pinned)
	}
	for _, ref := range []PromptRef{{Name: "b"}, {Name: "a", Label: "staging"}, {Name: "a", Version: 1}} {
		if got := snap.Prompt(ref); got != nil {
			t.Errorf("%+v: %+v, want nil", ref, got)
		}
	}
	if got := (&Snapshot{}).Prompt(PromptRef{Name: "a"}); got != nil {
		t.Errorf("a snapshot with no prompts: %+v", got)
	}
	// The copy shares nothing a caller may write to.
	got.Variables[0].Name = "changed"
	*got.Variables[0].Required = true
	got.Includes[0].Version = 9
	got.Label = "x"
	if v2.Variables[0].Name != "name" || *v2.Variables[0].Required || v2.Includes[0].Version != 1 || v2.Label != "" {
		t.Errorf("changing the copy changed the snapshot: %+v", v2)
	}
}

func TestCheckError(t *testing.T) {
	err := error(&CheckError{Checks: []CheckResult{
		{Name: "variables", OK: false, Message: "the new version needs plan"},
		{Name: "render", OK: true},
		{Name: "examples", OK: false, Message: "example one fails", Advisory: true},
	}})
	if !errors.Is(err, ErrCheckFailed) {
		t.Error("CheckError does not wrap ErrCheckFailed")
	}
	if want := "checks failed: variables: the new version needs plan; examples: example one fails"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err, want)
	}
	var ce *CheckError
	if !errors.As(fmt.Errorf("label production: %w", err), &ce) || len(ce.Checks) != 3 {
		t.Error("a wrapped CheckError is not found")
	}
}
