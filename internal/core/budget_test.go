// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestBudgetSpecValid checks that a full budget decodes, and that Defaults fills every default.
func TestBudgetSpecValid(t *testing.T) {
	example := `{"match":{"group":["support"]},"exclude":{"vendor":["own-key-vendor"]},"split_by":["tenant"],"limit":300,
	 "bucket_limits":{"t-big":2000},"alert_at":[0.5,0.8],"notify":["ops-hook"],"note":"per-customer cap"}`
	decoded, err := DecodeSpec(KindBudget, json.RawMessage(example))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	spec, ok := decoded.(*BudgetSpec)
	if !ok {
		t.Fatalf("DecodeSpec(budget) returned %T", decoded)
	}
	if spec.Limit != 300 || spec.BucketLimits["t-big"] != 2000 || spec.Match.Group[0] != "support" || spec.Exclude.Vendor[0] != "own-key-vendor" {
		t.Fatalf("decoded %+v", spec)
	}
	d := spec.Defaults()
	if d.Metric != BudgetUSD || d.Window != BudgetMonth || d.Timezone != "UTC" || d.Mode != BudgetEnforce || d.Fail != BudgetFailOpen {
		t.Errorf("defaults: %+v", d)
	}
	if !reflect.DeepEqual(d.AlertAt, []float64{0.5, 0.8}) {
		t.Errorf("defaults changed a set alert_at: %v", d.AlertAt)
	}
	if spec.Metric != "" || spec.Fail != "" {
		t.Errorf("Defaults changed the spec it was called on: %+v", spec)
	}

	d = BudgetSpec{Limit: 1}.Defaults()
	want := BudgetSpec{Limit: 1, Metric: BudgetUSD, Window: BudgetMonth, Timezone: "UTC", Mode: BudgetEnforce,
		AlertAt: []float64{0.8}, Fail: BudgetFailOpen}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("soft defaults:\n got  %+v\n want %+v", d, want)
	}
	if d := (BudgetSpec{Limit: 1, Hard: true}).Defaults(); d.Fail != BudgetFailClosed {
		t.Errorf("a hard budget's fail = %q, want closed", d.Fail)
	}
	if d := (BudgetSpec{Limit: 1, Hard: true, Fail: BudgetFailOpen}).Defaults(); d.Fail != BudgetFailOpen {
		t.Errorf("a set fail was replaced: %q", d.Fail)
	}
}

// TestBudgetSpecRefused checks one row per rule of BudgetSpec.validate: each is refused, and the text
// names the field.
func TestBudgetSpecRefused(t *testing.T) {
	long := strings.Repeat("a", 129)
	keys := make([]string, 1001)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"t%d":2`, i)
	}
	tooMany := `{"limit":1,"split_by":["tenant"],"bucket_limits":{` + strings.Join(keys, ",") + `}}`
	const until = `"until":"2099-01-01T00:00:00Z"`
	entries := make([]string, 21)
	for i := range entries {
		entries[i] = fmt.Sprintf(`{"models":["m%d"],%s}`, i, until)
	}
	models := make([]string, 51)
	for i := range models {
		models[i] = fmt.Sprintf(`"m%d"`, i)
	}
	for _, c := range []struct {
		name, spec, want string
	}{
		{"limit 0", `{"limit":0}`, "limit: must be above 0"},
		{"limit below 0", `{"limit":-1}`, "limit: must be above 0"},
		{"three dimensions", `{"limit":1,"split_by":["tenant","vendor","model"]}`, "split_by:"},
		{"unknown dimension", `{"limit":1,"split_by":["color"]}`, "split_by:"},
		{"dimension twice", `{"limit":1,"split_by":["tenant","tenant"]}`, "split_by: names tenant twice"},
		{"metric", `{"limit":1,"metric":"units"}`, "metric:"},
		{"window", `{"limit":1,"window":"year"}`, "window:"},
		{"mode", `{"limit":1,"mode":"warn"}`, "mode:"},
		{"fail", `{"limit":1,"fail":"maybe"}`, "fail:"},
		{"timezone", `{"limit":1,"timezone":"Mars/Base"}`, "timezone:"},
		{"timezone Local", `{"limit":1,"timezone":"Local"}`, "timezone:"},
		{"starts_at with month", `{"limit":1,"window":"month","starts_at":"2026-11-01T00:00:00Z"}`, "starts_at: is allowed only with window total"},
		{"total without starts_at", `{"limit":1,"window":"total"}`, "starts_at: is required with window total"},
		{"alert_at not sorted", `{"limit":1,"alert_at":[0.8,0.5]}`, "alert_at:"},
		{"alert_at twice", `{"limit":1,"alert_at":[0.5,0.5]}`, "alert_at:"},
		{"alert_at above 1", `{"limit":1,"alert_at":[1.5]}`, "alert_at:"},
		{"six alert_at", `{"limit":1,"alert_at":[0.1,0.2,0.3,0.4,0.5,0.6]}`, "alert_at:"},
		{"six notify", `{"limit":1,"notify":["a","b","c","d","e","f"]}`, "notify:"},
		{"notify name", `{"limit":1,"notify":["Bad Name"]}`, "notify:"},
		{"notify twice", `{"limit":1,"notify":["ops","ops"]}`, "notify: names ops twice"},
		{"match.vendor name", `{"limit":1,"match":{"vendor":["Bad Name"]}}`, "match.vendor:"},
		{"tenant with a comma", `{"limit":1,"match":{"tenant":["a,b"]}}`, "match.tenant:"},
		{"payer", `{"limit":1,"match":{"payer":["nobody"]}}`, "match.payer:"},
		{"match and exclude", `{"limit":1,"match":{"vendor":["fake-a"]},"exclude":{"vendor":["fake-a"]}}`,
			"match.vendor and exclude.vendor both name fake-a"},
		{"bucket_limits with no split", `{"limit":1,"bucket_limits":{"t1":2}}`, "bucket_limits:"},
		{"bucket_limits with two splits", `{"limit":1,"split_by":["tenant","vendor"],"bucket_limits":{"t1":2}}`, "bucket_limits:"},
		{"bucket_limits key too long", `{"limit":1,"split_by":["tenant"],"bucket_limits":{"` + long + `":2}}`, "bucket_limits:"},
		{"1,001 bucket_limits keys", tooMany, "bucket_limits: may hold at most 1000 keys"},
		{"bucket_limits empty key", `{"limit":1,"split_by":["tenant"],"bucket_limits":{"":2}}`, `bucket_limits: key ""`},
		{"bucket_limits limit 0", `{"limit":1,"split_by":["tenant"],"bucket_limits":{"t1":0}}`, `bucket_limits: the limit of "t1" must be above 0`},
		{"bucket_limits limit below 0", `{"limit":1,"split_by":["tenant"],"bucket_limits":{"t1":-2}}`, `bucket_limits: the limit of "t1"`},
		{"hard observe", `{"limit":1,"hard":true,"mode":"observe"}`, "hard: a hard budget in observe mode can never block"},
		{"switch_to name", `{"limit":1,"switch_to":"Bad Name"}`, "switch_to:"},
		{"switch_to observe", `{"limit":1,"mode":"observe","switch_to":"small-2"}`, "switch_to: a budget in observe mode never switches"},
		{"switch_to match.vendor", `{"limit":1,"match":{"vendor":["fake-a"]},"switch_to":"small-2"}`,
			"switch_to: switch_to needs a budget on what the call is, not on a vendor or payer"},
		{"switch_to exclude.payer", `{"limit":1,"exclude":{"payer":["tenant"]},"switch_to":"small-2"}`,
			"switch_to: switch_to needs a budget on what the call is, not on a vendor or payer"},
		{"switch_to split by vendor", `{"limit":1,"split_by":["vendor"],"switch_to":"small-2"}`,
			"switch_to: switch_to needs a budget on what the call is, not on a vendor or payer"},
		{"exempt with no models", `{"limit":1,"exempt":[{"models":[],` + until + `}]}`, "exempt[0].models: must name 1 to 50 models, got 0"},
		{"exempt model name", `{"limit":1,"exempt":[{"models":["Bad Name"],` + until + `}]}`, `exempt[0].models: "Bad Name" is not a model name`},
		{"exempt model twice", `{"limit":1,"exempt":[{"models":["m1"],` + until + `},{"models":["m1","m1"],` + until + `}]}`,
			"exempt[1].models: names m1 twice"},
		{"exempt with no until", `{"limit":1,"exempt":[{"models":["m1"]}]}`, "exempt[0].until: is required"},
		{"21 exempt entries", `{"limit":1,"exempt":[` + strings.Join(entries, ",") + `]}`, "exempt: may hold at most 20 entries, got 21"},
		{"51 exempt models", `{"limit":1,"exempt":[{"models":[` + strings.Join(models, ",") + `],` + until + `}]}`,
			"exempt[0].models: must name 1 to 50 models, got 51"},
		{"exempt unknown field", `{"limit":1,"exempt":[{"models":["m1"],` + until + `,"from":"2026-01-01T00:00:00Z"}]}`, `"from"`},
		{"unknown field", `{"limits":1}`, `"limits"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeSpec(KindBudget, json.RawMessage(c.spec))
			if err == nil {
				t.Fatalf("%s was accepted", c.spec)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}

// TestBudgetModelNeedsAdmin checks that setting, changing or clearing an operation's budget_model needs admin,
// and that a change key can still write the operation's other fields.
func TestBudgetModelNeedsAdmin(t *testing.T) {
	op := func(extra string) json.RawMessage {
		return json.RawMessage(`{"group":"support","type":"chat","settings":{"max_tokens":512}` + extra + `}`)
	}
	for _, c := range []struct {
		name          string
		before, after json.RawMessage
		want          bool
	}{
		{"set on create", nil, op(`,"budget_model":"small-2"`), true},
		{"set", op(``), op(`,"budget_model":"small-2"`), true},
		{"changed", op(`,"budget_model":"small-2"`), op(`,"budget_model":"small-3"`), true},
		{"cleared", op(`,"budget_model":"small-2"`), op(``), true},
		{"deleted", op(`,"budget_model":"small-2"`), nil, true},
		{"before does not decode", json.RawMessage(`[1]`), op(``), true},
		{"max_tokens only", op(``), json.RawMessage(`{"group":"support","type":"chat","settings":{"max_tokens":256}}`), false},
		{"max_tokens with the same budget_model", op(`,"budget_model":"small-2"`),
			json.RawMessage(`{"group":"support","type":"chat","settings":{"max_tokens":256},"budget_model":"small-2"}`), false},
	} {
		if got := NeedsAdmin(KindOperation, c.before, c.after); got != c.want {
			t.Errorf("%s: NeedsAdmin = %v, want %v", c.name, got, c.want)
		}
	}

	_, err := DecodeSpec(KindOperation, op(`,"budget_model":"Bad Name"`))
	if err == nil || !strings.Contains(err.Error(), "budget_model:") {
		t.Errorf("budget_model Bad Name: %v", err)
	}
	if _, err := DecodeSpec(KindOperation, op(`,"budget_model":"small-2"`)); err != nil {
		t.Errorf("budget_model small-2: %v", err)
	}

	for spec, want := range map[string]string{``: "", `null`: "", `{}`: "", `{"budget_model":"m1","x":1}`: "m1"} {
		if got, ok := BudgetModelOf(json.RawMessage(spec)); !ok || got != want {
			t.Errorf("BudgetModelOf(%q) = %q, %v; want %q, true", spec, got, ok, want)
		}
	}
	if _, ok := BudgetModelOf(json.RawMessage(`{"budget_model":5}`)); ok {
		t.Error("BudgetModelOf reads a number as a model")
	}
}

func TestValidBucketValue(t *testing.T) {
	for v, want := range map[string]bool{
		"t1":                     true,
		"":                       true,
		strings.Repeat("é", 128): true,
		strings.Repeat("a", 129): false,
		"a,b":                    false,
		"a\nb":                   false,
		"a\x00":                  false,
		"\xff":                   false,
	} {
		if got := ValidBucketValue(v); got != want {
			t.Errorf("ValidBucketValue(%q) = %v, want %v", v, got, want)
		}
	}
}
