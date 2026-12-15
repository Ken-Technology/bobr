// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// VariablesFilter picks the prompts Variables reads, as GET /admin/v1/prompts filters them. Label reads each prompt
// that has it at its version and leaves out the others; "" and "latest" read each prompt's newest version.
type VariablesFilter struct {
	Prefix string // only prompts whose name starts with this
	Label  string
	Tag    string // only prompts whose newest version has this tag
}

// VariableIn is one prompt version's use of a variable, as a call to that version checks it.
type VariableIn struct {
	Prompt      string `json:"prompt"`
	Version     int64  `json:"version"`
	Required    bool   `json:"required"`
	Default     string `json:"default,omitempty"`
	Description string `json:"description,omitempty"`
}

// VariableUse is a variable name and each prompt that uses it, by prompt name.
type VariableUse struct {
	Name    string       `json:"name"`
	Prompts []VariableIn `json:"prompts"`
}

// VariablesError is a prompt version whose variables do not merge, so a call to it is refused.
type VariablesError struct {
	Prompt  string `json:"prompt"`
	Version int64  `json:"version"`
	Message string `json:"message"`
}

// Variables lists every template variable of the project's prompts that f picks, by name in byte order, each with
// the prompts that use it: their own and their includes' variables, merged as the call path merges them. A prompt
// whose variables do not merge is an error of the answer, not of the call. Both lists are never nil. It lists the
// prompts once and reads only the versions it needs.
func Variables(ctx context.Context, st core.Store, project string, f VariablesFilter) ([]VariableUse, []VariablesError, error) {
	s, err := listState(ctx, st, project, []core.Kind{core.KindPrompt, core.KindPromptLabels}, nil)
	if err != nil {
		return nil, nil, err
	}
	var refs []core.PromptVersionRef
	for _, name := range sortedKeys(s.prompts) {
		p := s.prompts[name]
		if !strings.HasPrefix(name, f.Prefix) || (f.Tag != "" && !slices.Contains(p.specs[p.newest].Tags, f.Tag)) {
			continue
		}
		v := p.newest
		if f.Label != "" && f.Label != core.LatestLabel {
			at, ok := p.labels[f.Label]
			if !ok {
				continue
			}
			v = at
		}
		refs = append(refs, core.PromptVersionRef{Name: name, Version: v})
	}
	if err := s.read(ctx, refs); err != nil {
		return nil, nil, err
	}
	// Refs are in name order, so each variable's prompts come out by prompt name.
	uses := map[string][]VariableIn{}
	errs := []VariablesError{}
	for _, ref := range refs {
		spec, _, err := s.lookup(core.PromptRef{Name: ref.Name, Version: ref.Version})
		var vars []core.PromptVariable
		if err == nil {
			vars, err = mergedVariables(versionName(ref.Name, ref.Version), spec, s.lookup)
		}
		if err != nil {
			errs = append(errs, VariablesError{Prompt: ref.Name, Version: ref.Version, Message: err.Error()})
			continue
		}
		for _, pv := range vars {
			uses[pv.Name] = append(uses[pv.Name], VariableIn{Prompt: ref.Name, Version: ref.Version, Required: pv.IsRequired(),
				Default: pv.Default, Description: pv.Description})
		}
	}
	out := make([]VariableUse, 0, len(uses))
	for _, name := range sortedKeys(uses) {
		out = append(out, VariableUse{Name: name, Prompts: uses[name]})
	}
	return out, errs, nil
}
