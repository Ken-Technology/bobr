// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelops_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelops"
)

// TestReplaceFactsBatchOnlyEntryIsNotCompared: an entry on the batch lane bills no sync call, so its price is not
// compared and its vendor is in no tier, while vendors still lists every vendor of the route, as it did before.
func TestReplaceFactsBatchOnlyEntryIsNotCompared(t *testing.T) {
	objs := fixture()
	objs[core.KindModel]["mid-1"] = json.RawMessage(`{"types":["chat"],"price":{"input":0.5,"output":1},"route":[` +
		`{"vendors":[{"vendor":"fake-a","vendor_model":"mid-1"}]},` +
		`{"vendors":[{"vendor":"fake-b","vendor_model":"mid-1-b","lane":"batch","price":{"input":0.1,"output":0.2}}]}]}`)
	to := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "mid-1", Refs: []string{}}).Compare.To
	if !reflect.DeepEqual(to.Prices, []core.Price{{Input: 0.5, Output: 1}}) || to.PriceInput != 0.5 || to.PriceOutput != 1 ||
		!reflect.DeepEqual(to.Tiers, [][]string{{"fake-a"}}) || !reflect.DeepEqual(to.Vendors, []string{"fake-a", "fake-b"}) {
		t.Fatalf("mid-1's facts: %+v", to)
	}
}

// TestReplaceFactsNothingBilled: a price that bills nothing is left out, so a model with none answers no prices and
// rates of 0, as empty lists in JSON rather than null; an included price is compared, at rates of 0.
func TestReplaceFactsNothingBilled(t *testing.T) {
	objs := fixture()
	objs[core.KindModel]["mid-1"] = json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"mid-1"}]},` +
		`{"vendors":[{"vendor":"fake-b","vendor_model":"mid-1","price":{"included":true}}]}]}`)
	objs[core.KindModel]["mid-2"] = json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"mid-2"}]}]}`)
	mid1 := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "mid-1", Refs: []string{}}).Compare.To
	if !reflect.DeepEqual(mid1.Prices, []core.Price{{Included: true}}) || mid1.PriceInput != 0 || mid1.PriceOutput != 0 {
		t.Fatalf("mid-1's facts: %+v", mid1)
	}
	mid2 := plan(t, objs, modelops.ReplaceRequest{From: []string{"small-1"}, To: "mid-2", Refs: []string{}}).Compare.To
	raw, err := json.Marshal(mid2)
	if err != nil {
		t.Fatal(err)
	}
	if len(mid2.Prices) != 0 || mid2.PriceInput != 0 || !strings.Contains(string(raw), `"prices":[]`) ||
		!strings.Contains(string(raw), `"tiers":[["fake-a"]]`) {
		t.Fatalf("mid-2's facts: %s", raw)
	}
}
