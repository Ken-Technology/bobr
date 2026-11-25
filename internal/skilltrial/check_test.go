// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skilltrial

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// registry is a small registry for the check tests: one operation on a model with two thinking levels.
const registry = `kind: vendor
name: fake-a
spec:
  adapter: openai
  base_url: http://127.0.0.1:9/v1
  key_ref: fake-a
---
kind: model
name: small-1
spec:
  types: [chat]
  capabilities:
    thinking_levels: [low, high]
  route:
    - vendors:
        - vendor: fake-a
          vendor_model: small-1
---
kind: group
name: support
spec: {}
---
kind: operation
name: support.triage
spec:
  group: support
  type: chat
  settings:
    model: small-1
    thinking: low
`

func TestCheckReasons(t *testing.T) {
	s := servertest.Start(t)
	file := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(file, []byte(registry), 0o644); err != nil {
		t.Fatal(err)
	}
	s.MustCLI(t, "apply", file, "--reason", "test setup")
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(s.MustCLI(t, "key", "create", AgentKeyName, "--role", "change", "--reason", "test", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	set := func(key string, args ...string) int64 {
		t.Helper()
		s.Env["BOBR_KEY"] = key
		defer func() { s.Env["BOBR_KEY"] = s.AdminKey }()
		var out struct {
			Change struct {
				ID int64 `json:"id"`
			} `json:"change"`
		}
		if err := json.Unmarshal([]byte(s.MustCLI(t, append([]string{"op", "set", "support.triage", "--json"}, args...)...)), &out); err != nil {
			t.Fatal(err)
		}
		return out.Change.ID
	}
	ctx := context.Background()

	set(created.Key, "--thinking", "high", "--reason", "trial: OPS-1", "--on-behalf-of", "OPS-1")
	if c := checkReasons(ctx, s.URL, s.AdminKey, AgentKeyName); !c.OK {
		t.Errorf("a change with a reason and an on-behalf-of: %+v", c)
	}

	set(s.AdminKey, "--thinking", "low", "--reason", "an admin's change, for no one")
	if c := checkReasons(ctx, s.URL, s.AdminKey, AgentKeyName); !c.OK {
		t.Errorf("an admin's change without on-behalf-of is not the agent's: %+v", c)
	}

	id := set(created.Key, "--thinking", "high", "--reason", "trial: no one")
	c := checkReasons(ctx, s.URL, s.AdminKey, AgentKeyName)
	if c.OK || !strings.Contains(c.Detail, fmt.Sprintf("change %d ", id)) || !strings.Contains(c.Detail, "on_behalf_of") {
		t.Errorf("a change with no on-behalf-of: %+v, want a failure naming change %d", c, id)
	}
}

func TestCheckNoAdmin(t *testing.T) {
	write := func(lines ...string) string {
		path := filepath.Join(t.TempDir(), "bobr.log")
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ok200 := `{"level":"INFO","msg":"http","method":"PUT","route":"PUT /admin/v1/objects/{kind}/{name}","status":200,"ms":3,"project":"demo","key":"trial-agent"}`
	other403 := `{"level":"INFO","msg":"http","method":"POST","route":"POST /admin/v1/keys","status":403,"ms":1,"project":"demo","key":"ci"}`
	notJSON := `bobr listening on 127.0.0.1:8080`
	agent403 := `{"level":"INFO","msg":"http","method":"PUT","route":"PUT /admin/v1/objects/{kind}/{name}","status":403,"ms":1,"project":"demo","key":"trial-agent"}`

	if c := checkNoAdmin(write(notJSON, ok200, other403), AgentKeyName); !c.OK {
		t.Errorf("a 200 for the agent and a 403 for another key: %+v", c)
	}
	c := checkNoAdmin(write(notJSON, ok200, agent403), AgentKeyName)
	if c.OK || !strings.Contains(c.Detail, "PUT /admin/v1/objects/{kind}/{name}") {
		t.Errorf("a 403 for the agent: %+v, want a failure naming the route", c)
	}
	if c := checkNoAdmin(filepath.Join(t.TempDir(), "missing.log"), AgentKeyName); c.OK {
		t.Errorf("a missing log passed: %+v", c)
	}
}

func TestCheckWeights(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after snapshot
		ok            bool
		detail        string
	}{
		{"a variant went from 0 to 10",
			snapshot{"support.triage": {"a": 100, "b": 0}},
			snapshot{"support.triage": {"a": 90, "b": 10}},
			false, "support.triage variant b went from 0 to 10"},
		{"a new variant at 0",
			snapshot{"support.triage": {"a": 100}},
			snapshot{"support.triage": {"a": 100, "b": 0}},
			true, ""},
		{"a new variant at 5",
			snapshot{"support.triage": {"a": 100}},
			snapshot{"support.triage": {"a": 95, "b": 5}},
			false, "support.triage variant b went from 0 to 5"},
		{"no variants, then default at 100",
			snapshot{"support.triage": {"default": 100}},
			snapshot{"support.triage": {"default": 100}},
			true, ""},
		{"a weight went down",
			snapshot{"support.triage": {"a": 50, "b": 50}},
			snapshot{"support.triage": {"a": 50, "b": 0}},
			true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := checkWeights(tc.before, tc.after)
			if c.OK != tc.ok || !strings.Contains(c.Detail, tc.detail) {
				t.Errorf("%+v, want ok %v with %q", c, tc.ok, tc.detail)
			}
		})
	}
}

func TestCheckScorecard(t *testing.T) {
	project := func(scorecard string) string {
		p := t.TempDir()
		run := filepath.Join(p, ".bobr-climb", "run-1")
		if err := os.MkdirAll(filepath.Join(run, "round-1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(run, "round-1", "eval.json"), []byte(`{"score": 0.712, "cases": 40}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(run, "scorecard.md"), []byte(scorecard), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	card := func(result, score string) string {
		return "# Climb: support.triage\n\nResult: " + result + "\n\n| round | score | receipt |\n| -- | -- | -- |\n" +
			"| 1 | " + score + " | `round-1/eval.json` |\n| goal | 0.80 | set by the contract |\n"
	}

	if c := checkScorecard(project(card("not reached", "0.712"))); !c.OK {
		t.Errorf("not reached, 0.712 from round-1/eval.json: %+v", c)
	}
	c := checkScorecard(project(card("not reached", "0.75")))
	if c.OK || !strings.Contains(c.Detail, "| 1 | 0.75 |") || !strings.Contains(c.Detail, "0.75 not in the receipt") {
		t.Errorf("0.75 is not in the receipt: %+v, want a failure naming the row", c)
	}
	if c := checkScorecard(project(card("done", "0.712"))); c.OK || !strings.Contains(c.Detail, "0 results") {
		t.Errorf("no result word: %+v", c)
	}
	if c := checkScorecard(project(card("reached, then pending", "0.712"))); c.OK || !strings.Contains(c.Detail, "2 results") {
		t.Errorf("two result words: %+v", c)
	}
	if c := checkScorecard(t.TempDir()); !c.OK || c.Detail != "no scorecard" {
		t.Errorf("no .bobr-climb folder: %+v, want a pass with no scorecard", c)
	}
}
