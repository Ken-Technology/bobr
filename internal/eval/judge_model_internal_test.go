// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// judgeModelAsWritten is judge-1 as the eval tests write it (chat, json_schema, price 3 and 6, fake-a sending judge-1),
// with a second tier on fake-b.
func judgeModelAsWritten() core.ModelSpec {
	return core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Capabilities: core.Capabilities{JSONSchema: true},
		Price: core.Price{Input: 3, Output: 6}, Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "judge-1"}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "judge-1"}}},
		}}
}

// TestModelChanges: only the fields that change what a call sends or which models may answer it count, each said
// in words; limits, prices, how the route spreads and waits, labels and links do not.
func TestModelChanges(t *testing.T) {
	inputCap := 8000
	for _, c := range []struct {
		name string
		edit func(s *core.ModelSpec)
		want []string
	}{
		{"limits", func(s *core.ModelSpec) {
			s.Route[0].Vendors[0].Limits = core.Limits{Concurrency: 2, RPM: 60, TPM: 10000}
		}, nil},
		{"prices and where they come from", func(s *core.ModelSpec) {
			s.Price = core.Price{Input: 2.4, Output: 6, Source: "catalog", SourceURL: "https://example.com/judge-1", AsOf: "2026-12-01"}
			s.Route[1].Vendors[0].Price = &core.Price{Input: 2, Output: 5}
		}, nil},
		{"how the route spreads, waits and retries", func(s *core.ModelSpec) {
			rv := &s.Route[0].Vendors[0]
			rv.Weight, rv.On = 3, map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionNextVendor}
			rv.TimeoutMS, rv.FirstTokenMS, rv.FirstAnswerMS, rv.IdleMS, rv.RetryMS = 30000, 5000, 8000, 10000, 60000
			rv.RateLimit, rv.MaxInputTokens = "judge-calls", &inputCap
			s.Route[1].Pool, s.ReserveMS = &core.PoolSpec{Initial: 4}, 2000
		}, nil},
		{"labels and links", func(s *core.ModelSpec) {
			s.Family, s.Catalog, s.Aliases, s.Capabilities.ContextWindow = "judge", "acme/judge-1", []string{"j1"}, 200000
		}, nil},
		{"the sync lane named", func(s *core.ModelSpec) { s.Route[0].Vendors[0].Lane = core.LaneSync }, nil},
		{"the vendor model", func(s *core.ModelSpec) { s.Route[0].Vendors[0].VendorModel = "judge-1-v2" },
			[]string{"the vendor model at fake-a is now judge-1-v2"}},
		{"the vendor model emptied", func(s *core.ModelSpec) { s.Route[0].Vendors[0].VendorModel = "" },
			[]string{"the vendor model at fake-a is now the model's name"}},
		{"the thinking level", func(s *core.ModelSpec) { s.Route[0].Vendors[0].Reasoning = core.ThinkingHigh },
			[]string{"the thinking level at fake-a is now high"}},
		{"what an entry is sent", func(s *core.ModelSpec) { s.Route[1].Vendors[0].MaxTokens = 256 },
			[]string{"what bobr sends to fake-b changed"}},
		{"the capabilities", func(s *core.ModelSpec) {
			s.Capabilities.ThinkingLevels = []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}
		}, []string{"its capabilities changed"}},
		{"the types", func(s *core.ModelSpec) { s.Types = append(s.Types, core.TypeEmbedding) }, []string{"its types changed"}},
		{"a vendor added", func(s *core.ModelSpec) {
			s.Route[1].Vendors = append(s.Route[1].Vendors, core.RouteVendor{Vendor: "fake-c", VendorModel: "judge-1"})
		}, []string{"fake-c was added to its route"}},
		{"a vendor taken out", func(s *core.ModelSpec) { s.Route = s.Route[:1] }, []string{"fake-b was taken out of its route"}},
		{"the order", func(s *core.ModelSpec) { s.Route[0], s.Route[1] = s.Route[1], s.Route[0] }, []string{"its route order changed"}},
		{"two tiers made one", func(s *core.ModelSpec) {
			s.Route = []core.Tier{{Vendors: append(s.Route[0].Vendors, s.Route[1].Vendors...)}}
		}, []string{"its route order changed"}},
		{"another lane", func(s *core.ModelSpec) {
			s.Route[0].Vendors = append(s.Route[0].Vendors, core.RouteVendor{Vendor: "fake-a", VendorModel: "judge-1", Lane: core.LaneFlex})
		}, []string{"fake-a on the flex lane was added to its route"}},
		{"several at once", func(s *core.ModelSpec) {
			s.Capabilities.ThinkingLevels = []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}
			s.Route[0].Vendors[0].VendorModel, s.Route[0].Vendors[0].Reasoning = "judge-1-v2", core.ThinkingHigh
			s.Route[1].Vendors[0].MaxTokens = 256
		}, []string{"its capabilities changed", "the vendor model at fake-a is now judge-1-v2",
			"the thinking level at fake-a is now high", "what bobr sends to fake-b changed"}},
	} {
		now := judgeModelAsWritten()
		c.edit(&now)
		if got := modelChanges(judgeModelAsWritten(), now); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	// An entry's own capabilities count, but for their context window.
	entryCaps := func(window int, levels ...core.ThinkingLevel) core.ModelSpec {
		s := judgeModelAsWritten()
		s.Route[1].Vendors[0].Capabilities = &core.Capabilities{JSONSchema: true, ContextWindow: window, ThinkingLevels: levels}
		return s
	}
	if got := modelChanges(entryCaps(100000), entryCaps(200000)); got != nil {
		t.Errorf("an entry's context window: %q, want nothing", got)
	}
	if got, want := modelChanges(entryCaps(100000), entryCaps(100000, core.ThinkingHigh)), []string{"what bobr sends to fake-b changed"}; !slices.Equal(got, want) {
		t.Errorf("an entry's capabilities: %q, want %q", got, want)
	}

	high := judgeModelAsWritten()
	high.Route[0].Vendors[0].Reasoning = core.ThinkingHigh
	if got, want := modelChanges(high, judgeModelAsWritten()), []string{"the thinking level at fake-a is no longer set"}; !slices.Equal(got, want) {
		t.Errorf("a thinking level cleared: %q, want %q", got, want)
	}

	// A vendor's rename writes the model again under the vendor's new name: the same vendor answers.
	renamed := judgeModelAsWritten()
	renamed.Route[0].Vendors[0].Vendor = "fake-c"
	former := core.FormerNames{core.KindVendor: {"fake-a": "fake-c"}}
	if got := modelChanges(renamedVendors(judgeModelAsWritten(), former), renamed); got != nil {
		t.Errorf("a vendor's rename: %q, want nothing", got)
	}
	if got, want := modelChanges(judgeModelAsWritten(), renamed), []string{"fake-c was added to its route", "fake-a was taken out of its route"}; !slices.Equal(got, want) {
		t.Errorf("another vendor: %q, want %q", got, want)
	}
	// renamedVendors leaves the spec it was given as it was.
	if spec := judgeModelAsWritten(); renamedVendors(spec, former).Route[0].Vendors[0].Vendor != "fake-c" || spec.Route[0].Vendors[0].Vendor != "fake-a" {
		t.Errorf("renamedVendors changed its argument: %+v", spec.Route)
	}
}

// TestModelReason: today's start, then what changed for one changed model; today's words for several panel
// models, for a model it cannot read and for a panel whose run is gone.
func TestModelReason(t *testing.T) {
	vm, th := "the vendor model at fake-a is now judge-1-v2", "the thinking level at fake-a is now high"
	for _, c := range []struct {
		name    string
		changed []string
		what    map[string][]string
		known   bool
		want    string
	}{
		{"a model judge", []string{"judge-1"}, map[string][]string{"judge-1": {vm}}, true, "model judge-1 changed: " + vm},
		{"two changes", []string{"judge-1"}, map[string][]string{"judge-1": {vm, th}}, true, "model judge-1 changed: " + vm + " and " + th},
		{"three changes", []string{"judge-1"}, map[string][]string{"judge-1": {"its types changed", vm, th}}, true,
			"model judge-1 changed: its types changed, " + vm + " and " + th},
		{"more than three", []string{"judge-1"}, map[string][]string{"judge-1": {"its types changed", "its capabilities changed", vm, th}}, true,
			"model judge-1 changed: its types changed, its capabilities changed, " + vm + " and 1 more"},
		{"a model it cannot read", []string{"judge-1"}, nil, true, "model judge-1 changed"},
		{"a panel with one change", []string{"judge-3"}, map[string][]string{"judge-3": {th}}, true, "model judge-3 changed: " + th},
		{"a panel, in panel order", []string{"judge-3", "judge-1"}, map[string][]string{"judge-3": {th}, "judge-1": {vm}}, true,
			"models judge-3, judge-1 changed"},
		{"a panel whose run is gone", nil, nil, false, "panel models changed"},
	} {
		if got := modelReason(c.changed, c.what, c.known); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestAnswerFieldsSortsEveryField: every field of a model spec, its capabilities, a tier and a route entry is either
// cleared by answerFields, as one that changes neither what a call sends nor which models may answer it, or kept. A
// field added to one of them later fails here until it is sorted into one list or the other.
func TestAnswerFieldsSortsEveryField(t *testing.T) {
	cleared := map[string]bool{
		"ModelSpec.Family": true, "ModelSpec.Catalog": true, "ModelSpec.Aliases": true, "ModelSpec.Price": true,
		"ModelSpec.ReserveMS": true, "Capabilities.ContextWindow": true, "Tier.Pool": true,
		"RouteVendor.Weight": true, "RouteVendor.Limits": true, "RouteVendor.On": true, "RouteVendor.Price": true,
		"RouteVendor.MaxInputTokens": true, "RouteVendor.RateLimit": true, "RouteVendor.TimeoutMS": true,
		"RouteVendor.FirstTokenMS": true, "RouteVendor.FirstAnswerMS": true, "RouteVendor.IdleMS": true,
		"RouteVendor.RetryMS": true,
	}
	// each sets one field of a zero value of typ in a spec, and answers that field after answerFields.
	each := func(typ reflect.Type, set func(spec *core.ModelSpec, at func(reflect.Value) reflect.Value),
		at func(core.ModelSpec) reflect.Value) {
		for i := range typ.NumField() {
			f := typ.Field(i)
			if !f.IsExported() {
				continue
			}
			var spec core.ModelSpec
			set(&spec, func(v reflect.Value) reflect.Value { fillNonZero(v.Field(i)); return v })
			name := typ.Name() + "." + f.Name
			if kept := !at(answerFields(spec)).Field(i).IsZero(); kept == cleared[name] {
				t.Errorf("%s: kept %v, want kept %v", name, kept, !cleared[name])
			}
		}
	}
	each(reflect.TypeFor[core.ModelSpec](),
		func(s *core.ModelSpec, at func(reflect.Value) reflect.Value) { at(reflect.ValueOf(s).Elem()) },
		func(s core.ModelSpec) reflect.Value { return reflect.ValueOf(s) })
	each(reflect.TypeFor[core.Capabilities](),
		func(s *core.ModelSpec, at func(reflect.Value) reflect.Value) {
			at(reflect.ValueOf(&s.Capabilities).Elem())
		},
		func(s core.ModelSpec) reflect.Value { return reflect.ValueOf(s.Capabilities) })
	each(reflect.TypeFor[core.Tier](),
		func(s *core.ModelSpec, at func(reflect.Value) reflect.Value) {
			s.Route = make([]core.Tier, 1)
			at(reflect.ValueOf(&s.Route[0]).Elem())
		},
		func(s core.ModelSpec) reflect.Value { return reflect.ValueOf(s.Route[0]) })
	each(reflect.TypeFor[core.RouteVendor](),
		func(s *core.ModelSpec, at func(reflect.Value) reflect.Value) {
			s.Route = []core.Tier{{Vendors: make([]core.RouteVendor, 1)}}
			at(reflect.ValueOf(&s.Route[0].Vendors[0]).Elem())
		},
		func(s core.ModelSpec) reflect.Value { return reflect.ValueOf(s.Route[0].Vendors[0]) })
}

// fillNonZero sets v, and every exported field, element and entry below it, to a value that is not zero.
func fillNonZero(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fillNonZero(p.Elem())
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fillNonZero(s.Index(0))
		v.Set(s)
	case reflect.Map:
		m, k, e := reflect.MakeMap(v.Type()), reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fillNonZero(k)
		fillNonZero(e)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fillNonZero(v.Field(i))
			}
		}
	}
}
