// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/sdk/testcases/runner"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		name, want, got string
		diff            string // "" means they match; else the one line Match must return
	}{
		{"extra key in got", `{"a": 1}`, `{"a": 1, "b": 2}`, ""},
		{"missing key", `{"a": 1, "b": 2}`, `{"a": 1}`, "$.b: want 2, got nothing"},
		{"any string", `{"a": "<any>"}`, `{"a": "x"}`, ""},
		{"any number", `{"a": "<any>"}`, `{"a": 0}`, ""},
		{"any object", `{"a": "<any>"}`, `{"a": {"b": 1}}`, ""},
		{"any missing", `{"a": "<any>"}`, `{}`, "$.a: want a value, got none"},
		{"any null", `{"a": "<any>"}`, `{"a": null}`, "$.a: want a value, got none"},
		{"absent missing", `{"a": "<absent>"}`, `{}`, ""},
		{"absent null", `{"a": "<absent>"}`, `{"a": null}`, ""},
		{"absent empty string", `{"a": "<absent>"}`, `{"a": ""}`, `$.a: want no value, got ""`},
		{"positive", `{"a": "<positive>"}`, `{"a": 3000}`, ""},
		{"positive zero", `{"a": "<positive>"}`, `{"a": 0}`, "$.a: want a number greater than zero, got 0"},
		{"positive negative", `{"a": "<positive>"}`, `{"a": -1}`, "$.a: want a number greater than zero, got -1"},
		{"positive string", `{"a": "<positive>"}`, `{"a": "5"}`, `$.a: want a number greater than zero, got "5"`},
		{"positive missing", `{"a": "<positive>"}`, `{}`, "$.a: want a number greater than zero, got nothing"},
		{"number exponent", `{"a": 0.000022}`, `{"a": 2.2e-5}`, ""},
		{"number close", `{"a": 0.000022}`, `{"a": 0.0000220000001}`, ""},
		{"number far", `{"a": 0.000022}`, `{"a": 0.000023}`, "$.a: want 0.000022, got 0.000023"},
		{"number against string", `{"a": 1}`, `{"a": "1"}`, `$.a: want 1, got "1"`},
		{"array length", `{"a": [1, 2]}`, `{"a": [1]}`, "$.a: want [1,2], got [1]"},
		{"array element", `{"a": [{"b": 1}, {"b": 2}]}`, `{"a": [{"b": 1}, {"b": 3}]}`, "$.a[1].b: want 2, got 3"},
		{"nested", `{"result": {"usage": {"input_tokens": 12}}}`, `{"result": {"usage": {"input_tokens": 11}}}`,
			"$.result.usage.input_tokens: want 12, got 11"},
		{"object against string", `{"a": {"b": 1}}`, `{"a": "x"}`, `$.a: want an object, got "x"`},
		{"bool", `{"ok": true}`, `{"ok": false}`, "$.ok: want true, got false"},
		{"string", `{"s": "x"}`, `{"s": "y"}`, `$.s: want "x", got "y"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var want, got any
			if err := json.Unmarshal([]byte(c.want), &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(c.got), &got); err != nil {
				t.Fatal(err)
			}
			diff := strings.Join(runner.Match(want, got), "\n")
			if diff != c.diff {
				t.Fatalf("Match(%s, %s) = %q, want %q", c.want, c.got, diff, c.diff)
			}
		})
	}
}

// TestLoadCases checks the shipped cases: 47, each with a unique name.
func TestLoadCases(t *testing.T) {
	cases, err := runner.Load(runner.CasesDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 48 {
		t.Fatalf("got %d cases, want 48", len(cases))
	}
	names := map[string]bool{}
	for _, c := range cases {
		if names[c.Name] {
			t.Fatalf("case name %q twice", c.Name)
		}
		names[c.Name] = true
	}
	// vendor_keys {} must stay an empty map, not nil: it means the app holds no key.
	for _, c := range cases {
		if c.Name == "fallback_no_key" && (c.VendorKeys == nil || len(c.VendorKeys) != 0) {
			t.Fatalf("fallback_no_key vendor_keys = %#v, want an empty map", c.VendorKeys)
		}
	}
}

// TestLoadBatchFields checks that the fields batch cases use load: needs batch, an sdk_key step (its own kind) and
// save beside sdk.
func TestLoadBatchFields(t *testing.T) {
	dir := t.TempDir()
	body := `{"name": "x", "description": "d", "needs": ["batch"], "steps": [
	  {"sdk_key": "call"},
	  {"sdk": {"op": "batch_show", "job_id": "j"}, "expect": {"ok": true}, "save": {"job": "job_id"}},
	  {"sdk_key": "admin"}]}`
	if err := os.WriteFile(filepath.Join(dir, "01-x.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cases, err := runner.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := cases[0]
	if len(c.Needs) != 1 || c.Needs[0] != "batch" {
		t.Fatalf("needs = %v, want [batch]", c.Needs)
	}
	if kind, n := c.Steps[0].Kind(); kind != "sdk_key" || n != 1 || c.Steps[0].SDKKey != "call" {
		t.Fatalf("step 1 = %q, %d kinds, sdk_key %q; want sdk_key, 1 kind, call", kind, n, c.Steps[0].SDKKey)
	}
	if kind, n := c.Steps[1].Kind(); kind != "sdk" || n != 1 || c.Steps[1].Save["job"] != "job_id" {
		t.Fatalf("step 2 = %q, %d kinds, save %v; want sdk, 1 kind, job: job_id", kind, n, c.Steps[1].Save)
	}
}

// TestLoadRefuses checks that a bad case file is an error that names the file.
func TestLoadRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"two kinds":           `{"name": "x", "description": "d", "steps": [{"gateway": "stop", "sdk": {"op": "flush"}}]}`,
		"unknown field":       `{"name": "x", "description": "d", "colour": 1, "steps": [{"gateway": "stop"}]}`,
		"no kind":             `{"name": "x", "description": "d", "steps": [{}]}`,
		"bad name":            `{"name": "X-1", "description": "d", "steps": [{"gateway": "stop"}]}`,
		"lone expect":         `{"name": "x", "description": "d", "steps": [{"gateway": "stop", "expect": {"ok": true}}]}`,
		"unknown need":        `{"name": "x", "description": "d", "needs": ["batches"], "steps": [{"gateway": "stop"}]}`,
		"sdk_key beside sdk":  `{"name": "x", "description": "d", "steps": [{"sdk_key": "call", "sdk": {"op": "flush"}}]}`,
		"sdk_key role":        `{"name": "x", "description": "d", "steps": [{"sdk_key": "owner"}]}`,
		"lone save":           `{"name": "x", "description": "d", "steps": [{"save": {"job": "job_id"}}]}`,
		"save beside gateway": `{"name": "x", "description": "d", "steps": [{"gateway": "stop", "save": {"job": "job_id"}}]}`,
		"save bad name":       `{"name": "x", "description": "d", "steps": [{"sdk": {"op": "flush"}, "save": {"Job": "job_id"}}]}`,
		"save no field":       `{"name": "x", "description": "d", "steps": [{"sdk": {"op": "flush"}, "save": {"job": ""}}]}`,
		"scores, no call":     `{"name": "x", "description": "d", "steps": [{"expect_scores": {"count": 1}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "01-bad.json")
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := runner.Load(dir)
			if err == nil || !strings.Contains(err.Error(), "01-bad.json") {
				t.Fatalf("Load = %v, want an error naming 01-bad.json", err)
			}
		})
	}

	dir := t.TempDir()
	one := `{"name": "same", "description": "d", "steps": [{"gateway": "stop"}]}`
	for _, f := range []string{"01-a.json", "02-b.json"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(one), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runner.Load(dir); err == nil || !strings.Contains(err.Error(), "02-b.json") {
		t.Fatalf("Load with a duplicate name = %v, want an error naming 02-b.json", err)
	}
}
