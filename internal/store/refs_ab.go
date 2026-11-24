// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// experimentRefs: a draft or running experiment names an operation that exists, and a control variant that
// operation has; an operation with no variants has only core.DefaultVariant. A stopped or concluded experiment is
// history and names nothing: its report then says no control. An experiment that does not decode names nothing (the
// per-object check refused it), and neither does an operation that does not decode.
func experimentRefs(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	var out []refProblem
	for k, spec := range objs {
		if k.Kind != core.KindExperiment {
			continue
		}
		decoded, err := core.DecodeSpec(k.Kind, spec)
		if err != nil {
			continue
		}
		e := decoded.(*core.ExperimentSpec)
		if st := e.WithDefaults().State; st != core.ExperimentDraft && st != core.ExperimentRunning {
			continue
		}
		from, op := objKey{core.KindExperiment, k.Name}, objKey{core.KindOperation, e.Operation}
		if !r.exists(core.KindOperation, e.Operation) {
			out = append(out, refProblem{from, op,
				fmt.Sprintf("experiment %s names operation %s, which does not exist", k.Name, e.Operation)})
			continue
		}
		spec := r.ops[e.Operation]
		if spec == nil {
			continue
		}
		control := e.WithDefaults().Control
		has := control == core.DefaultVariant
		if len(spec.Variants) > 0 {
			has = slices.ContainsFunc(spec.Variants, func(v core.Variant) bool { return v.Name == control })
		}
		if !has {
			out = append(out, refProblem{from, op,
				fmt.Sprintf("experiment %s names control %s, which operation %s does not have", k.Name, control, e.Operation)})
		}
	}
	return out
}
