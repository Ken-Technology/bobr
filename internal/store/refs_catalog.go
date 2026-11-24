// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// familyCurrentRule: a family's current names a model that exists, so a model a family runs cannot be deleted.
func familyCurrentRule(objs map[objKey]json.RawMessage) []refProblem {
	var out []refProblem
	for k, spec := range objs {
		if k.Kind != core.KindFamily {
			continue
		}
		decoded, err := core.DecodeSpec(k.Kind, spec)
		if err != nil {
			continue
		}
		to := objKey{core.KindModel, decoded.(*core.FamilySpec).Current}
		if _, ok := objs[to]; !ok {
			out = append(out, refProblem{k, to, fmt.Sprintf("%s names model %s, which does not exist", k, to.Name)})
		}
	}
	return out
}
