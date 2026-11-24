// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Includes are not built yet: prompts task 07 replaces this file. The signatures stay. Until then a template with
// an include is left out of the snapshot, and refused where it would be stored.

// includeRefs returns the prompts spec's template includes, first use first, each once. Stub: nil.
func includeRefs(spec core.PromptSpec) []core.PromptRef {
	return nil
}

// expand returns spec's template with every include replaced, and every version that went in. Stub: an error
// wrapping core.ErrInvalid for a template with an include; the text, or a copy of the messages, as they are
// otherwise.
func expand(spec core.PromptSpec, lookup lookupFunc) (text string, messages []core.PromptMessage, includes []core.PromptVersionRef, err error) {
	if hasInclude(spec) {
		return "", nil, nil, errNoIncludes()
	}
	return spec.Text, slices.Clone(spec.Messages), nil, nil
}

// checkIncludes decides whether spec, written as a version of prompt name, may be stored against st, the state
// after the batch. Stub: the same error as expand for a spec with an include, nil otherwise.
func checkIncludes(st *state, name string, spec core.PromptSpec) error {
	if hasInclude(spec) {
		return errNoIncludes()
	}
	return nil
}

// hasInclude reports whether spec's text or any message's content holds an include token.
func hasInclude(spec core.PromptSpec) bool {
	templates := []string{spec.Text}
	for _, m := range spec.Messages {
		templates = append(templates, m.Content)
	}
	for _, t := range templates {
		for _, tok := range core.ScanTemplate(t) {
			if tok.Kind == core.TokenInclude {
				return true
			}
		}
	}
	return false
}

func errNoIncludes() error {
	return core.Errorf(core.ErrInvalid, "includes are not built yet")
}
