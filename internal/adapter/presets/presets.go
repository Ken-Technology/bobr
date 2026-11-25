// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package presets holds the vendor presets bobr ships, embedded from presets.yaml: where a vendor's API is and
// how bobr talks to it. bobr vendor add --preset starts a vendor from one.
package presets

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Preset is where a vendor's API is and how bobr talks to it. It holds no model, price, key or privacy claim.
type Preset struct {
	Name      string               `json:"name"`
	Adapter   string               `json:"adapter"`
	BaseURL   string               `json:"base_url"`             // may hold {region}; "" when the user gives one
	Auth      string               `json:"auth,omitempty"`       // "" is header
	KeyHeader string               `json:"key_header,omitempty"` // "" is the adapter's default
	Platform  string               `json:"platform,omitempty"`   // gemini and anthropic: "vertex"
	Dialect   *core.Dialect        `json:"dialect,omitempty"`
	Query     map[string]string    `json:"query,omitempty"` // static query parameters
	Types     []core.OperationType `json:"types"`
	DocsURL   string               `json:"docs_url"`
}

//go:embed presets.yaml
var file []byte

// loaded is the embedded file, parsed once. A bad file panics: it ships in the binary, and the tests read it.
var loaded = sync.OnceValue(func() []Preset {
	ps, err := parse(file)
	if err != nil {
		panic("presets: presets.yaml: " + err.Error())
	}
	return ps
})

// All returns every preset, sorted by name, as copies.
func All() []Preset {
	ps := loaded()
	out := make([]Preset, len(ps))
	for i, p := range ps {
		out[i] = p.clone()
	}
	return out
}

// Find returns a copy of the named preset.
func Find(name string) (Preset, bool) {
	for _, p := range loaded() {
		if p.Name == name {
			return p.clone(), true
		}
	}
	return Preset{}, false
}

// Names returns the preset names, sorted.
func Names() []string {
	ps := loaded()
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name
	}
	return out
}

// clone is p with its own slice, map and dialect, so a caller that changes one never changes the next answer.
func (p Preset) clone() Preset {
	p.Types = slices.Clone(p.Types)
	p.Query = maps.Clone(p.Query)
	if p.Dialect != nil {
		d := *p.Dialect
		p.Dialect = &d
	}
	return p
}

// parse reads a presets file: a YAML list of presets. yaml.v3 reads struct fields by yaml tags, so the file is
// decoded into any, marshaled to JSON and decoded by the json tags, refusing an unknown key. A preset needs a
// unique name, an adapter, known types and an https docs URL. The answer is sorted by name. Every error names
// the preset, by its name or, without one, its 1-based position.
func parse(data []byte) ([]Preset, error) {
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, errors.New("the file must be a list of presets")
	}
	out := make([]Preset, 0, len(list))
	seen := map[string]bool{}
	for i, entry := range list {
		label := fmt.Sprintf("preset %d", i+1)
		if m, ok := entry.(map[string]any); ok {
			if name, ok := m["name"].(string); ok && name != "" {
				label = "preset " + name
			}
		}
		js, err := json.Marshal(entry)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", label, err)
		}
		dec := json.NewDecoder(bytes.NewReader(js))
		dec.DisallowUnknownFields()
		var p Preset
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("%s: %s", label, strings.TrimPrefix(err.Error(), "json: "))
		}
		switch {
		case p.Name == "":
			return nil, fmt.Errorf("%s has no name", label)
		case seen[p.Name]:
			return nil, fmt.Errorf("%s is listed twice", label)
		case p.Adapter == "":
			return nil, fmt.Errorf("%s has no adapter", label)
		case len(p.Types) == 0:
			return nil, fmt.Errorf("%s has no types", label)
		case !strings.HasPrefix(p.DocsURL, "https://"):
			return nil, fmt.Errorf("%s: docs_url must be an https:// URL, got %q", label, p.DocsURL)
		}
		for _, t := range p.Types {
			if !core.KnownType(t) {
				return nil, fmt.Errorf("%s: unknown type %q", label, t)
			}
		}
		seen[p.Name] = true
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Preset) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}
