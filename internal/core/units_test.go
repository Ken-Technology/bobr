// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestAdaptersFacts(t *testing.T) {
	if !slices.IsSorted(FactKeys) || len(FactKeys) != 11 {
		t.Errorf("FactKeys = %v, want the 11 keys sorted", FactKeys)
	}
	for _, k := range ListFacts {
		if !slices.Contains(FactKeys, k) {
			t.Errorf("list fact %q is not in FactKeys", k)
		}
	}
	eight := map[string]string{}
	for i := range 8 {
		eight[fmt.Sprintf("k%d", i)] = "v"
	}
	nine := map[string]string{"k8": "v"}
	for k, v := range eight {
		nine[k] = v
	}
	for _, c := range []struct {
		name  string
		facts map[string]string
		want  string // "" means valid
	}{
		{"nil", nil, ""},
		{"known keys", map[string]string{FactSize: "1024x1024", FactQuality: "hd", FactBridge: "stated"}, ""},
		{"any key", map[string]string{"pages_kind": "scanned"}, ""},
		{"an empty value", map[string]string{FactLanguage: ""}, ""},
		{"8 keys", eight, ""},
		{"9 keys", nine, "facts: at most 8 keys"},
		{"an empty key", map[string]string{"": "v"}, "facts: a key must be 1 to 64 characters with no control characters"},
		{"a 64-character key", map[string]string{strings.Repeat("k", 64): "v"}, ""},
		{"a 65-character key", map[string]string{strings.Repeat("k", 65): "v"}, "facts: a key must be 1 to 64 characters with no control characters"},
		{"a control character in a key", map[string]string{"si\x00ze": "v"}, "facts: a key must be 1 to 64 characters with no control characters"},
		{"a 64-character value", map[string]string{FactVoice: strings.Repeat("v", 64)}, ""},
		{"a 65-character value", map[string]string{FactVoice: strings.Repeat("v", 65)}, "facts.voice: must be at most 64 characters with no control characters"},
		{"a control character in a value", map[string]string{FactVoice: "alto\n"}, "facts.voice: must be at most 64 characters with no control characters"},
		{"DEL in a value", map[string]string{FactVoice: "alto\x7f"}, "facts.voice: must be at most"},
		{"invalid UTF-8", map[string]string{FactVoice: "\xff"}, "facts.voice: must be at most"},
		// Characters, not bytes: 64 two-byte and three-byte characters pass, 65 do not.
		{"64 characters of 2 bytes", map[string]string{strings.Repeat("é", 64): strings.Repeat("é", 64)}, ""},
		{"64 characters of 3 bytes", map[string]string{FactLanguage: strings.Repeat("日", 64)}, ""},
		{"65 characters of 2 bytes", map[string]string{FactLanguage: strings.Repeat("é", 65)}, "facts.language: must be at most 64 characters"},
	} {
		err := ValidFacts(c.facts)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want one holding %q", c.name, err, c.want)
		}
	}
}

func TestAdaptersPriceValidate(t *testing.T) {
	rule := func(when string, perUnit float64) string {
		return fmt.Sprintf(`{"when":%s,"per_unit":%g}`, when, perUnit)
	}
	rules := func(n int) string {
		r := make([]string, n)
		for i := range r {
			r[i] = rule(`{"size":"s`+fmt.Sprint(i)+`"}`, 0.01)
		}
		return `[` + strings.Join(r, ",") + `]`
	}
	for _, c := range []struct {
		name, price, want string
	}{
		{"modality prices", `{"input":1,"output":2,"audio_input":3,"image_input":2.5,"audio_output":8,"image_output":30}`, ""},
		{"negative audio_input", `{"audio_input":-1}`, "price: prices must be >= 0"},
		{"negative image_input", `{"image_input":-1}`, "price: prices must be >= 0"},
		{"negative audio_output", `{"audio_output":-1}`, "price: prices must be >= 0"},
		{"negative image_output", `{"image_output":-1}`, "price: prices must be >= 0"},
		{"unit name", `{"per_unit":0.001,"unit_kind":"vendor_unit","unit_name":"billable_tokens"}`, ""},
		{"unit name needs vendor_unit", `{"per_unit":0.1,"unit_kind":"second","unit_name":"credits"}`, "price.unit_name: needs unit_kind vendor_unit"},
		{"unit name with no unit kind", `{"unit_name":"credits"}`, "price.unit_name: needs unit_kind vendor_unit"},
		{"bad unit name", `{"unit_kind":"vendor_unit","unit_name":"Credits"}`,
			`price.unit_name: must be 1 to 64 characters of a-z, 0-9 and '_', got "Credits"`},
		{"unit name of 65 characters", `{"unit_kind":"vendor_unit","unit_name":"` + strings.Repeat("c", 65) + `"}`, "price.unit_name: must be 1 to 64"},
		{"unit rules", `{"per_unit":0.04,"unit_kind":"image","unit_rules":[` + rule(`{"size":"1024x1024","quality":"hd"}`, 0.08) + `,` + rule(`{"bridge":"stated"}`, 0) + `]}`, ""},
		{"32 rules", `{"unit_kind":"image","unit_rules":` + rules(32) + `}`, ""},
		{"33 rules", `{"unit_kind":"image","unit_rules":` + rules(33) + `}`, "price.unit_rules: at most 32 rules"},
		{"a rule with no facts", `{"unit_rules":[` + rule(`{}`, 1) + `]}`, "price.unit_rules[0].when: needs 1 to 8 facts"},
		{"a rule key outside FactKeys", `{"unit_rules":[` + rule(`{"size":"s","color":"red"}`, 1) + `]}`,
			`price.unit_rules[0].when: "color" is not a fact; facts are agent_listen, agent_speak, agent_think, bridge, diarize, ` +
				`language, quality, realtime, resolution, size and voice`},
		{"a voice agent's facts", `{"per_unit":0.0027,"unit_kind":"second","unit_rules":[` +
			rule(`{"agent_think":"open_ai/gpt-4o-mini","realtime":"agent"}`, 0.00125) + `]}`, ""},
		{"a comma in a list fact's value", `{"unit_rules":[` + rule(`{"agent_think":"open_ai/gpt-4o-mini,open_ai/gpt-5"}`, 1) + `]}`,
			"price.unit_rules[0].when.agent_think: names one value, with no ','"},
		{"a 64-character value", `{"unit_rules":[` + rule(`{"voice":"`+strings.Repeat("v", 64)+`"}`, 1) + `]}`, ""},
		{"a 65-character value", `{"unit_rules":[` + rule(`{"voice":"`+strings.Repeat("v", 65)+`"}`, 1) + `]}`,
			"price.unit_rules[0].when.voice: must be 1 to 64 characters with no control characters"},
		{"an empty value", `{"unit_rules":[` + rule(`{"voice":""}`, 1) + `]}`, "price.unit_rules[0].when.voice: must be 1 to 64"},
		{"a control character in a value", `{"unit_rules":[` + rule(`{"voice":"a\tb"}`, 1) + `]}`, "price.unit_rules[0].when.voice: must be 1 to 64"},
		{"a negative rule price", `{"unit_rules":[` + rule(`{"size":"s"}`, 0) + `,` + rule(`{"size":"m"}`, -1) + `]}`, "price.unit_rules[1].per_unit: must be >= 0"},
		{"included", `{"included":true,"unit_kind":"vendor_unit","unit_name":"billable_tokens","source_url":"https://example.com/plan","as_of":"2026-12-01"}`, ""},
		{"included with per_unit", `{"included":true,"per_unit":0.00002}`, "price.included: an included price has no rates or unit rules"},
		{"included with a token rate", `{"included":true,"input":1}`, "price.included: an included price has no rates or unit rules"},
		{"included with a unit rule", `{"included":true,"unit_kind":"image","unit_rules":[` + rule(`{"size":"s"}`, 0) + `]}`, "price.included: an included price has no rates or unit rules"},
	} {
		spec := `{"types":["image"],"price":` + c.price + `,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`
		_, err := DecodeSpec(KindModel, json.RawMessage(spec))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want one holding %q", c.name, err, c.want)
		}
	}

	// A route vendor's price is checked the same way.
	rv := `{"types":["image"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","price":{"unit_rules":[` + rule(`{"color":"red"}`, 1) + `]}}]}]}`
	if _, err := DecodeSpec(KindModel, json.RawMessage(rv)); err == nil || !strings.Contains(err.Error(), `route[0].vendors[0].price.unit_rules[0].when: "color" is not a fact`) {
		t.Errorf("a route vendor's unit rule: %v", err)
	}
	rvIncluded := `{"types":["image"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","price":{"included":true,"output":2}}]}]}`
	if _, err := DecodeSpec(KindModel, json.RawMessage(rvIncluded)); err == nil || !strings.Contains(err.Error(), "route[0].vendors[0].price.included: an included price has no rates or unit rules") {
		t.Errorf("a route vendor's included price with a rate: %v", err)
	}

	for _, c := range []struct {
		name  string
		price Price
		zero  bool
	}{
		{"zero", Price{}, true},
		{"empty unit rules", Price{UnitRules: []UnitRule{}}, true},
		{"only unit rules", Price{UnitRules: []UnitRule{{When: map[string]string{FactSize: "s"}}}}, false},
		{"only audio_input", Price{AudioInput: 1}, false},
		{"only image_output", Price{ImageOutput: 1}, false},
		{"only unit_name", Price{UnitName: "credits"}, false},
		{"only input", Price{Input: 1}, false},
		{"only as_of", Price{AsOf: "2026-11-01"}, false},
	} {
		if got := c.price.IsZero(); got != c.zero {
			t.Errorf("%s: IsZero = %v, want %v", c.name, got, c.zero)
		}
	}
	// Each field alone makes a price non-zero, so a field added to Price later cannot be missed.
	typ := reflect.TypeOf(Price{})
	for i := range typ.NumField() {
		var pr Price
		f := reflect.ValueOf(&pr).Elem().Field(i)
		switch f.Kind() {
		case reflect.Float64:
			f.SetFloat(1)
		case reflect.Int, reflect.Int64:
			f.SetInt(1)
		case reflect.String:
			f.SetString("x")
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Slice:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		default:
			t.Fatalf("Price.%s is a %s; give it a non-zero value here", typ.Field(i).Name, f.Kind())
		}
		if pr.IsZero() {
			t.Errorf("a price with only %s set: IsZero = true, want false", typ.Field(i).Name)
		}
	}
	// ModelSpec.Price is omitzero, so IsZero decides whether it is written.
	for _, c := range []struct {
		price Price
		has   bool
	}{{Price{}, false}, {Price{UnitRules: []UnitRule{}}, false}, {Price{AudioInput: 1}, true}} {
		data, err := json.Marshal(ModelSpec{Types: []OperationType{TypeChat}, Price: c.price})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(data), `"price"`); got != c.has {
			t.Errorf("ModelSpec with price %+v: %s", c.price, data)
		}
	}
}
