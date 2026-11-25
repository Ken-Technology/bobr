// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// renderCase is one case of sdk/testcases/prompts/render.json.
type renderCase struct {
	Name      string                `json:"name"`
	Template  string                `json:"template"`
	Declared  []core.PromptVariable `json:"declared"`
	Variables json.RawMessage       `json:"variables"`
	Output    *string               `json:"output"`
	Error     *struct {
		Code  string   `json:"code"`
		Names []string `json:"names"`
	} `json:"error"`
}

// textPrompt is a text prompt of template as the snapshot would serve it, version 1.
func textPrompt(name, template string, declared []core.PromptVariable) *core.ResolvedPrompt {
	spec := core.PromptSpec{Type: "text", Text: template, Variables: declared}
	return buildResolved(name, 1, spec, spec.Text, nil, nil)
}

// TestRenderVectors: the Go renderer passes every case of the shared render vectors.
func TestRenderVectors(t *testing.T) {
	b, err := os.ReadFile("../../sdk/testcases/prompts/render.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []renderCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatal("render.json holds no cases")
	}
	ran := 0
	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			ran++
			p := textPrompt("test/render", c.Template, c.Declared)
			vars, err := core.ParseVariables(c.Variables)
			if c.Error != nil && c.Error.Code == "bad_value" {
				if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), strings.Join(c.Error.Names, ", ")) {
					t.Fatalf("ParseVariables = %v, want an invalid error naming %v", err, c.Error.Names)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseVariables: %v", err)
			}
			missing := Missing(p, vars)
			switch {
			case c.Error != nil && c.Error.Code == "missing_variable":
				if !slices.Equal(missing, c.Error.Names) {
					t.Fatalf("Missing = %v, want %v", missing, c.Error.Names)
				}
			case c.Error != nil:
				t.Fatalf("unknown error code %q", c.Error.Code)
			case c.Output == nil:
				t.Fatal("the case has neither output nor error")
			case len(missing) > 0:
				t.Fatalf("Missing = %v, want none", missing)
			default:
				if got := FillTemplate(p, p.Text, vars); got != *c.Output {
					t.Fatalf("FillTemplate = %q, want %q", got, *c.Output)
				}
			}
		})
	}
	if ran != len(file.Cases) {
		t.Fatalf("%d of %d cases ran", ran, len(file.Cases))
	}
}

// TestFillTemplateOnePass: a value that looks like a variable is inserted as it is, never scanned again.
func TestFillTemplateOnePass(t *testing.T) {
	p := textPrompt("test/one-pass", "Hi {{customer_name}}, about {{product}}.", nil)
	got := FillTemplate(p, p.Text, map[string]string{"customer_name": "{{product}}", "product": "Widget"})
	if want := "Hi {{product}}, about Widget."; got != want {
		t.Fatalf("FillTemplate = %q, want %q", got, want)
	}
}

// TestMissingError: the refusal names the prompt, its version or (draft), and every missing variable.
func TestMissingError(t *testing.T) {
	p := textPrompt("support/reply-system", "{{a}}{{b}}", nil)
	for _, c := range []struct {
		version int64
		missing []string
		want    string
	}{
		{1, []string{"a"}, "support/reply-system v1 needs variable a"},
		{3, []string{"a", "b"}, "support/reply-system v3 needs variables a, b"},
		{0, []string{"b"}, "support/reply-system (draft) needs variable b"},
	} {
		p.Version = c.version
		err := missingError(p, c.missing)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Fatalf("missingError(v%d, %v) = %v, want %q", c.version, c.missing, err, c.want)
		}
	}
}
