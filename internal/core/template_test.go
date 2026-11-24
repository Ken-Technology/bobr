// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var scanCases = []struct {
	template string
	want     []TemplateToken
}{
	{"", nil},
	{"plain", []TemplateToken{{Kind: TokenText, Text: "plain"}}},
	{"Hi {{name}}!", []TemplateToken{
		{Kind: TokenText, Text: "Hi "}, {Kind: TokenVariable, Text: "{{name}}", Name: "name"}, {Kind: TokenText, Text: "!"}}},
	{"{{  name }}", []TemplateToken{{Kind: TokenVariable, Text: "{{  name }}", Name: "name"}}},
	{"{{a}}{{B_2}}", []TemplateToken{
		{Kind: TokenVariable, Text: "{{a}}", Name: "a"}, {Kind: TokenVariable, Text: "{{B_2}}", Name: "B_2"}}},
	{"{{\tname}}", []TemplateToken{{Kind: TokenText, Text: "{{\tname}}"}}},
	{"{{name\t}}", []TemplateToken{{Kind: TokenText, Text: "{{name\t}}"}}},
	{"Hi {{name", []TemplateToken{{Kind: TokenText, Text: "Hi {{name"}}},
	{"Hi {{name}", []TemplateToken{{Kind: TokenText, Text: "Hi {{name}"}}},
	{"{{first-name}}", []TemplateToken{{Kind: TokenText, Text: "{{first-name}}"}}},
	{"{{}}", []TemplateToken{{Kind: TokenText, Text: "{{}}"}}},
	{"{{a b}}", []TemplateToken{{Kind: TokenText, Text: "{{a b}}"}}},
	{"{{{name}}}", []TemplateToken{
		{Kind: TokenText, Text: "{"}, {Kind: TokenVariable, Text: "{{name}}", Name: "name"}, {Kind: TokenText, Text: "}"}}},
	{"{{{{x}}", []TemplateToken{{Kind: TokenText, Text: "{{"}, {Kind: TokenVariable, Text: "{{x}}", Name: "x"}}},
	{"{{> support/tone}}", []TemplateToken{{Kind: TokenInclude, Text: "{{> support/tone}}", Name: "support/tone"}}},
	{"{{>support/tone}}", []TemplateToken{{Kind: TokenInclude, Text: "{{>support/tone}}", Name: "support/tone"}}},
	{"{{ >  support/tone@staging }}", []TemplateToken{
		{Kind: TokenInclude, Text: "{{ >  support/tone@staging }}", Name: "support/tone", Label: "staging"}}},
	{"{{> support/tone@staging}}", []TemplateToken{
		{Kind: TokenInclude, Text: "{{> support/tone@staging}}", Name: "support/tone", Label: "staging"}}},
	{"{{> support/tone@v2}}", []TemplateToken{
		{Kind: TokenInclude, Text: "{{> support/tone@v2}}", Name: "support/tone", Version: 2}}},
	{"{{> support/tone@latest}}", []TemplateToken{
		{Kind: TokenInclude, Text: "{{> support/tone@latest}}", Name: "support/tone", Label: "latest"}}},
	{"A {{> a.b/c_d@v10}} B {{x}}", []TemplateToken{
		{Kind: TokenText, Text: "A "}, {Kind: TokenInclude, Text: "{{> a.b/c_d@v10}}", Name: "a.b/c_d", Version: 10},
		{Kind: TokenText, Text: " B "}, {Kind: TokenVariable, Text: "{{x}}", Name: "x"}}},
	{"{{> Bad/Name}}", []TemplateToken{{Kind: TokenText, Text: "{{> Bad/Name}}"}}},
	{"{{> a//b}}", []TemplateToken{{Kind: TokenText, Text: "{{> a//b}}"}}},
	{"{{> a/../b}}", []TemplateToken{{Kind: TokenText, Text: "{{> a/../b}}"}}},
	{"{{> a@v0}}", []TemplateToken{{Kind: TokenText, Text: "{{> a@v0}}"}}},
	{"{{> a@v01}}", []TemplateToken{{Kind: TokenText, Text: "{{> a@v01}}"}}},
	{"{{> a@}}", []TemplateToken{{Kind: TokenText, Text: "{{> a@}}"}}},
	{"{{> a@Prod}}", []TemplateToken{{Kind: TokenText, Text: "{{> a@Prod}}"}}},
	{"{{> a b}}", []TemplateToken{{Kind: TokenText, Text: "{{> a b}}"}}},
	{"{{>}}", []TemplateToken{{Kind: TokenText, Text: "{{>}}"}}},
	{"{{> a", []TemplateToken{{Kind: TokenText, Text: "{{> a"}}},
	{"Привет {{name}}", []TemplateToken{{Kind: TokenText, Text: "Привет "}, {Kind: TokenVariable, Text: "{{name}}", Name: "name"}}},
}

func TestScanTemplate(t *testing.T) {
	for _, tc := range scanCases {
		if got := ScanTemplate(tc.template); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ScanTemplate(%q):\n got  %+v\n want %+v", tc.template, got, tc.want)
		}
	}
}

func TestScanTemplateRoundTrip(t *testing.T) {
	templates := []string{"{{", "}}", "{", "a{{b}}c{{", "{{{{{{"}
	for _, tc := range scanCases {
		templates = append(templates, tc.template)
	}
	for _, rc := range loadRenderCases(t) {
		templates = append(templates, rc.Template)
	}
	for _, s := range templates {
		var b strings.Builder
		tokens := ScanTemplate(s)
		for i, tok := range tokens {
			b.WriteString(tok.Text)
			if tok.Text == "" {
				t.Errorf("%q: token %d is empty", s, i)
			}
			if i > 0 && tok.Kind == TokenText && tokens[i-1].Kind == TokenText {
				t.Errorf("%q: text tokens %d and %d are adjacent", s, i-1, i)
			}
		}
		if b.String() != s {
			t.Errorf("%q: the tokens join to %q", s, b.String())
		}
	}
}

func TestUsedVariables(t *testing.T) {
	text := PromptSpec{Type: "text", Text: "{{b}} and {{ a }}, then {{b}} and {{> inc/x}} and {{c}}"}
	if got := text.UsedVariables(); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Errorf("text: %q", got)
	}
	chat := PromptSpec{Type: "chat", Messages: []PromptMessage{
		{Role: RoleSystem, Content: "You help {{customer}} with {{product}}."},
		{Placeholder: "history"},
		{Role: RoleUser, Content: "{{question}} about {{product}}"},
	}}
	if got := chat.UsedVariables(); !slices.Equal(got, []string{"customer", "product", "question"}) {
		t.Errorf("chat: %q", got)
	}
	if got := (&PromptSpec{Type: "text", Text: "none"}).UsedVariables(); len(got) != 0 {
		t.Errorf("none: %q", got)
	}
}

// renderCase is one case of sdk/testcases/prompts/render.json.
type renderCase struct {
	Name      string           `json:"name"`
	Template  string           `json:"template"`
	Declared  []PromptVariable `json:"declared"`
	Variables json.RawMessage  `json:"variables"`
	Output    *string          `json:"output"`
	Error     *struct {
		Code  string   `json:"code"`
		Names []string `json:"names"`
	} `json:"error"`
}

func loadRenderCases(t *testing.T) []renderCase {
	t.Helper()
	data, err := os.ReadFile("../../sdk/testcases/prompts/render.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []renderCase `json:"cases"`
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("render.json: %v", err)
	}
	if len(file.Cases) == 0 {
		t.Fatal("render.json holds no cases")
	}
	return file.Cases
}

// errMissing is the reference fill's error for missing required variables.
type errMissing struct{ names []string }

func (e *errMissing) Error() string { return "missing " + strings.Join(e.names, ", ") }

// referenceFill renders a text prompt the way the template language says, with no includes: the values are
// read by ParseVariables, each variable token takes its value, else its default, else "" when optional, and the
// missing required variables are named in the prompt's variable order (declared order, else order of first use).
func referenceFill(spec *PromptSpec, raw json.RawMessage) (string, error) {
	values, err := ParseVariables(raw)
	if err != nil {
		return "", err
	}
	vars := spec.Variables
	if len(vars) == 0 {
		for _, name := range spec.UsedVariables() {
			vars = append(vars, PromptVariable{Name: name})
		}
	}
	byName := map[string]PromptVariable{}
	var missing []string
	for _, v := range vars {
		byName[v.Name] = v
		if _, ok := values[v.Name]; !ok && v.IsRequired() {
			missing = append(missing, v.Name)
		}
	}
	if len(missing) > 0 {
		return "", &errMissing{missing}
	}
	var b strings.Builder
	for _, tok := range ScanTemplate(spec.Text) {
		switch tok.Kind {
		case TokenVariable:
			if v, ok := values[tok.Name]; ok {
				b.WriteString(v)
			} else {
				b.WriteString(byName[tok.Name].Default)
			}
		case TokenInclude:
			return "", fmt.Errorf("the render vectors hold no includes, found %s", tok.Text)
		default:
			b.WriteString(tok.Text)
		}
	}
	return b.String(), nil
}

func TestRenderVectors(t *testing.T) {
	seen := map[string]bool{}
	for _, rc := range loadRenderCases(t) {
		t.Run(rc.Name, func(t *testing.T) {
			if seen[rc.Name] {
				t.Fatalf("case name %s is used twice", rc.Name)
			}
			seen[rc.Name] = true
			if (rc.Output == nil) == (rc.Error == nil) {
				t.Fatal("a case has exactly one of output and error")
			}
			// Every case is a valid stored text prompt.
			specJSON, err := json.Marshal(PromptSpec{Type: "text", Text: rc.Template, Variables: rc.Declared})
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := DecodeSpec(KindPrompt, specJSON)
			if err != nil {
				t.Fatalf("the case's prompt does not validate: %v", err)
			}
			spec := decoded.(*PromptSpec)

			got, err := referenceFill(spec, rc.Variables)
			if rc.Output != nil {
				if err != nil || got != *rc.Output {
					t.Fatalf("got %q, %v; want %q", got, err, *rc.Output)
				}
				return
			}
			switch rc.Error.Code {
			case "missing_variable":
				var m *errMissing
				if !errors.As(err, &m) || !slices.Equal(m.names, rc.Error.Names) {
					t.Fatalf("got %q, %v; want missing %q", got, err, rc.Error.Names)
				}
			case "bad_value":
				want := fmt.Sprintf("variables %s must be strings, numbers or booleans", strings.Join(rc.Error.Names, ", "))
				if !errors.Is(err, ErrInvalid) || err.Error() != want {
					t.Fatalf("got %q, %v; want %q", got, err, want)
				}
			default:
				t.Fatalf("unknown error code %q", rc.Error.Code)
			}
		})
	}
}
