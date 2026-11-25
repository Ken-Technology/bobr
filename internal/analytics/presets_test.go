// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The presets are eight shared analytics views, each one catalog measure by one dimension that is not only a filter.
func TestPresetsAreValid(t *testing.T) {
	if len(Presets) != 8 {
		t.Fatalf("%d presets, want 8", len(Presets))
	}
	seen := map[string]bool{}
	for _, v := range Presets {
		if seen[v.Name] {
			t.Errorf("preset %s twice", v.Name)
		}
		seen[v.Name] = true
		if !core.ValidName(v.Name) {
			t.Errorf("preset %q is not a valid name", v.Name)
		}
		if v.Owner != "" || v.Page != "analytics" || v.UpdatedBy != "bobr" || !v.UpdatedAt.IsZero() || v.Project != "" {
			t.Errorf("preset %s: owner %q, page %q, updated by %q at %v, project %q; want a shared analytics view by bobr",
				v.Name, v.Owner, v.Page, v.UpdatedBy, v.UpdatedAt, v.Project)
		}
		q := v.Query
		if len(q.Measures) != 1 || len(q.By) != 1 {
			t.Errorf("preset %s: measures %v by %v, want one of each", v.Name, q.Measures, q.By)
			continue
		}
		if _, ok := core.MeasureByName(q.Measures[0]); !ok {
			t.Errorf("preset %s: measure %s is not in the catalog", v.Name, q.Measures[0])
		}
		if d, ok := core.DimensionByName(q.By[0]); !ok || d.FilterOnly {
			t.Errorf("preset %s: by %s is not a dimension of the catalog that may break down", v.Name, q.By[0])
		}
		rest := q
		rest.Measures, rest.By = nil, nil
		if !reflect.DeepEqual(rest, core.QuerySpec{}) {
			t.Errorf("preset %s: query sets more than a measure and a dimension: %+v", v.Name, q)
		}
	}
	if Presets[0].Name != "cost-by-operation" {
		t.Errorf("the first preset is %s, want cost-by-operation", Presets[0].Name)
	}
}

func TestPresetLookup(t *testing.T) {
	v, ok := Preset("cost-by-operation")
	if !ok || !reflect.DeepEqual(v.Query.Measures, []string{"cost_usd"}) || !reflect.DeepEqual(v.Query.By, []string{"operation"}) {
		t.Fatalf("Preset(cost-by-operation) = %+v, %v; want cost_usd by operation", v, ok)
	}
	if _, ok := Preset("nope"); ok {
		t.Fatal("Preset(nope) found one")
	}
}
