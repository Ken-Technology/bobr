// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	// PromptsFeature is the feature a driver lists in its config answer ("features": ["prompts"]) to run the
	// cases of PromptsDir. A driver that does not list it skips them.
	PromptsFeature = "prompts"
	// renderVectorsFile holds the render vectors of the template language, not a case.
	renderVectorsFile = "render.json"
	// RenderVectorsCase is the name of the case LoadPrompts builds from renderVectorsFile.
	RenderVectorsCase = "prompt_render_vectors"
)

// RunPrompts is Run over LoadPrompts(dir): the prompt cases and the render vectors, each case skipped for a
// driver that does not list the feature prompts in its config answer.
func RunPrompts(t *testing.T, dir string, newDriver func(t *testing.T) Driver) {
	t.Helper()
	cases, err := LoadPrompts(dir)
	if err != nil {
		t.Fatal(err)
	}
	runCases(t, cases, newDriver)
}

// LoadPrompts reads every *.json file of dir but render.json with Load's rules, then appends the case
// prompt_render_vectors built from render.json. Every case it returns needs the feature prompts.
func LoadPrompts(dir string) ([]Case, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	files = slices.DeleteFunc(files, func(f string) bool { return filepath.Base(f) == renderVectorsFile })
	cases, err := loadFiles(dir, files)
	if err != nil {
		return nil, err
	}
	vectors, err := renderVectors(filepath.Join(dir, renderVectorsFile))
	if err != nil {
		return nil, err
	}
	for _, c := range cases {
		if c.Name == vectors.Name {
			return nil, fmt.Errorf("%s: case name %q is taken by the render vectors", dir, c.Name)
		}
	}
	cases = append(cases, vectors)
	for i := range cases {
		cases[i].Feature = PromptsFeature
	}
	return cases, nil
}

// renderVector is one vector of render.json: a template, its declared variables (absent: every variable the
// template uses, required), the values, and the output or the error.
type renderVector struct {
	Name      string         `json:"name"`
	Template  string         `json:"template"`
	Declared  []any          `json:"declared"`
	Variables map[string]any `json:"variables"`
	Output    *string        `json:"output"`
	Error     *struct {
		Code  string   `json:"code"`
		Names []string `json:"names"`
	} `json:"error"`
}

// renderVectors builds the case prompt_render_vectors: step i renders vector i of the file through
// prompt_render, with the template as a text prompt.
func renderVectors(path string) (Case, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Case{}, err
	}
	var file struct {
		Cases []renderVector `json:"cases"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return Case{}, fmt.Errorf("%s: %w", path, err)
	}
	if len(file.Cases) == 0 {
		return Case{}, fmt.Errorf("%s: no vectors", path)
	}
	c := Case{Name: RenderVectorsCase, Description: "Every render vector of " + renderVectorsFile + " renders as the template language says."}
	for i, v := range file.Cases {
		if v.Name == "" || (v.Output == nil) == (v.Error == nil) {
			return Case{}, fmt.Errorf("%s: vector %d needs a name and exactly one of output and error", path, i+1)
		}
		declared := v.Declared
		if declared == nil {
			declared = []any{}
			seen := map[string]bool{}
			for _, tok := range core.ScanTemplate(v.Template) {
				if tok.Kind == core.TokenVariable && !seen[tok.Name] {
					seen[tok.Name] = true
					declared = append(declared, map[string]any{"name": tok.Name})
				}
			}
		}
		values := v.Variables
		if values == nil {
			values = map[string]any{}
		}
		step := Step{SDK: map[string]any{
			"op": "prompt_render",
			"prompt": map[string]any{"name": "vectors/" + v.Name, "version": 1, "label": "", "type": "text",
				"text": v.Template, "messages": []any{}, "variables": declared, "hash": ""},
			"variables": values,
		}}
		switch {
		case v.Output != nil:
			step.Expect = map[string]any{"ok": true, "type": "text", "text": *v.Output}
		case v.Error.Code == "missing_variable": // P6 names them in this order
			step.Expect = map[string]any{"ok": false, "error": map[string]any{"code": "invalid",
				"message": "missing variables: " + strings.Join(v.Error.Names, ", ")}}
		default:
			step.Expect = map[string]any{"ok": false, "error": map[string]any{"code": "invalid", "message": AnyValue}}
		}
		c.Steps = append(c.Steps, step)
	}
	return c, nil
}
