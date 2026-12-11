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
// match. A model may list its own name in another case. Models are read in name order, so the later holder of a
// clash is the one named. The problem points at the object that already holds the name, which exists, so checkRefs
// refuses a write that adds one as invalid, with this text.
func modelAliasRule(objs map[objKey]json.RawMessage) []refProblem {
	r := registryOf(objs)
	holder := map[string]objKey{} // a lower-cased name or alias to the object that holds it
	for k := range objs {
		if k.Kind == core.KindModel || k.Kind == core.KindFamily {
			holder[k.Name] = k
		}
	}
	var out []refProblem
	for _, name := range slices.Sorted(maps.Keys(r.models)) {
		from := objKey{core.KindModel, name}
		for _, a := range r.models[name].Aliases {
			k := strings.ToLower(a)
			if other, taken := holder[k]; taken && other != from {
				out = append(out, refProblem{from, other, fmt.Sprintf("model %s: alias %s is already %s's name or alias", name, a, other)})
				continue
			}
			holder[k] = from
		}
	}
	return out
}
