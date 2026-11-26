// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// evalsRefRule: a judge names a rubric and models that exist, and a suite's judge and pairwise scorers name judges
// that exist. A model name exists as an object of any kind of modelNameKinds, as settingsModelRule looks it up, and
// a missing one is a problem to each of those kinds, so deleting any of them while a judge names it is refused as
// still used. A runner judge names no model. A suite may name its operation before it exists, and a dataset is not
// a registry object: the run start checks both. A judge or suite that does not decode names nothing.
func evalsRefRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	var out []refProblem
	for k, spec := range objs {
		if k.Kind != core.KindJudge && k.Kind != core.KindSuite {
			continue
		}
		decoded, err := core.DecodeSpec(k.Kind, spec)
		if err != nil {
			continue
		}
		switch v := decoded.(type) {
		case *core.JudgeSpec:
			if !r.exists(core.KindRubric, v.Rubric) {
				out = append(out, refProblem{k, objKey{core.KindRubric, v.Rubric},
					fmt.Sprintf("%s names rubric %s, which does not exist", k, v.Rubric)})
			}
			models := v.Panel
			if v.Model != "" {
				models = append([]string{v.Model}, models...)
			}
			for _, m := range models {
				if slices.ContainsFunc(modelNameKinds, func(kind core.Kind) bool { return r.exists(kind, m) }) {
					continue
				}
				for _, kind := range modelNameKinds {
					out = append(out, refProblem{k, objKey{kind, m}, fmt.Sprintf("%s names model %s, which does not exist", k, m)})
				}
			}
		case *core.SuiteSpec:
			for _, sc := range v.Scorers {
				if (sc.Type == core.ScorerJudge || sc.Type == core.ScorerPairwise) && !r.exists(core.KindJudge, sc.Judge) {
					out = append(out, refProblem{k, objKey{core.KindJudge, sc.Judge},
						fmt.Sprintf("%s names judge %s, which does not exist", k, sc.Judge)})
				}
			}
		}
	}
	return out
}
