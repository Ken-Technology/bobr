// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// modelAliasRule: a model alias is no other model's or family's name and no other alias, in any case, as calls
// match. A model may list its own name in another case. An alias that is another object's name names the model
// that lists it; one that two models list names both, lower-cased, since either may be the one to change. Models
// are read in name order, so the problem goes from the later model to the object that already holds the name,
// which exists, so checkRefs refuses a write that adds one as invalid, with this text.
func modelAliasRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	type held struct {
		by    objKey
		alias bool // held as a model's alias, not as an object's name
	}
	holder := map[string]held{} // a lower-cased name or alias to the object that holds it
	for k := range objs {
		if k.Kind == core.KindModel || k.Kind == core.KindFamily {
			holder[k.Name] = held{by: k}
		}
	}
	var out []refProblem
	for _, name := range slices.Sorted(maps.Keys(r.models)) {
		from := objKey{core.KindModel, name}
		for _, a := range r.models[name].Aliases {
			k := strings.ToLower(a)
			h, taken := holder[k]
			switch {
			case taken && h.by == from: // the model's own name in another case
			case taken && h.alias:
				out = append(out, refProblem{from, h.by, fmt.Sprintf("models %s and %s both hold alias %s (aliases match in any case)", h.by.Name, name, k)})
			case taken:
				out = append(out, refProblem{from, h.by, fmt.Sprintf("model %s: alias %s is already %s's name", name, a, h.by)})
			default:
				holder[k] = held{by: from, alias: true}
			}
		}
	}
	return out
}
