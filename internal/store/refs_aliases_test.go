// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// aliasModel is a model spec with aliases.
func aliasModel(aliases ...string) json.RawMessage {
	b, _ := json.Marshal(core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Aliases: aliases,
		Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "v1", VendorModel: "m"}}}}})
	return b
}

// An alias that is another model's name or alias, in any case, is a problem; distinct aliases are not.
func TestModelAliasRule(t *testing.T) {
	objs := map[objKey]json.RawMessage{
		{core.KindModel, "small-1"}: aliasModel("LAB/swift-3", "swift-3"),
		{core.KindModel, "swift-3"}: aliasModel("lab/Swift-3"),
		{core.KindModel, "tiny-1"}:  aliasModel("lab/tiny"),
	}
	var got []string
	for _, p := range modelAliasRule(objs) {
		got = append(got, p.Text)
	}
	want := []string{
		"model small-1: alias swift-3 is already model swift-3's name",
		"models small-1 and swift-3 both hold alias lab/swift-3 (aliases match in any case)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems\n got  %q\n want %q", got, want)
	}
}

// An alias that is a family's name is a problem; a model's own name in another case is not, and stays its name
// for a later model that lists it.
func TestModelAliasRuleFamilyAndOwnName(t *testing.T) {
	objs := map[objKey]json.RawMessage{
		{core.KindModel, "swift-3"}: aliasModel("Swift", "SWIFT-3"),
		{core.KindFamily, "swift"}:  json.RawMessage(`{"catalog_family":"lab/swift","current":"swift-3"}`),
		{core.KindModel, "zz-1"}:    aliasModel("Swift-3"),
	}
	ps := modelAliasRule(objs)
	if len(ps) != 2 || ps[0].Text != "model swift-3: alias Swift is already family swift's name" ||
		ps[0].To != (objKey{core.KindFamily, "swift"}) ||
		ps[1].Text != "model zz-1: alias Swift-3 is already model swift-3's name" || ps[1].To != (objKey{core.KindModel, "swift-3"}) {
		t.Errorf("problems %+v", ps)
	}
}
