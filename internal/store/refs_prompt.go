// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// promptBindingRule: a settings block (the project defaults, a group's, an operation's, each variant's, an
// override's) binds a prompt that exists as a live prompt object and, when the binding names a label other than
// latest, a label that prompt's prompt_labels object holds. An empty label and a pinned version pass here: the
// guard in internal/prompts checks versions, the empty label read as production, includes, locks and checks.
func promptBindingRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	labels := map[string]map[string]int64{} // the decoded labels of each prompt a binding names; nil when none decode
	labelsOf := func(name string) map[string]int64 {
		if l, ok := labels[name]; ok {
			return l
		}
		var l map[string]int64
		if spec, ok := objs[objKey{core.KindPromptLabels, name}]; ok {
			if v, err := core.DecodeSpec(core.KindPromptLabels, spec); err == nil {
				l = v.(*core.PromptLabelsSpec).Labels
			}
		}
		labels[name] = l
		return l
	}
	var out []refProblem
	r.eachBlock(func(from objKey, s core.Settings, _ []core.Settings) {
		ref := s.Prompt
		if ref == nil {
			return
		}
		if !r.exists(core.KindPrompt, ref.Name) {
			out = append(out, refProblem{from, objKey{core.KindPrompt, ref.Name},
				fmt.Sprintf("%s binds prompt %s, which does not exist", from, ref.Name)})
			return
		}
		if ref.Label == "" || ref.Label == core.LatestLabel {
			return
		}
		if _, ok := labelsOf(ref.Name)[ref.Label]; !ok {
			out = append(out, refProblem{from, objKey{core.KindPromptLabels, ref.Name},
				fmt.Sprintf("%s binds prompt %s@%s, and %s has no label %s", from, ref.Name, ref.Label, ref.Name, ref.Label)})
		}
	})
	return out
}
