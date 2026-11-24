// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The prompts workstream replaces this file with a rule that the bound prompt exists.

// kindPrompt is the kind a prompt binding points at. No prompt is ever stored yet.
const kindPrompt core.Kind = "prompt"

// promptBindingRule refuses every prompt binding of a settings block. Calls refuse a prompt binding while bobr has
// no prompt store, so a write refuses it too.
func promptBindingRule(objs map[objKey]json.RawMessage) []refProblem {
	var out []refProblem
	registryOf(objs).eachBlock(func(from objKey, s core.Settings, _ []core.Settings) {
		if s.Prompt != nil {
			out = append(out, refProblem{from, objKey{kindPrompt, s.Prompt.Name},
				fmt.Sprintf("%s binds prompt %s, and this server has no prompt store", from, s.Prompt.Name)})
		}
	})
	return out
}
