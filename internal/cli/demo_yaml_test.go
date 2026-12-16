// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// evals: TestCLIContract's sample values for bobr dataset add, whose --file is not a required flag
// (a later task adds a second source of cases): the example file of cases.
func init() {
	contractArgs["dataset add"] = []string{"sample-1", "--file", "../../examples/evals/support-gold.jsonl"}
}

// TestDemoYAMLApplies applies the evals demo file on the foundation's acceptance setup (steps 1 and 2).
func TestDemoYAMLApplies(t *testing.T) {
	srv := servertest.StartEmpty(t)
	srv.MustCLI(t, "init", "--project", "demo", "--json")
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9901/v1"},
		{"vendor", "add", "fake-b", "--adapter", "anthropic", "--base-url", "http://127.0.0.1:9902"},
		{"model", "add", "small-1", "--tier", "fake-a", "--tier", "fake-b", "--price-input", "1", "--price-output", "2",
			"--thinking-levels", "low,medium,high"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1", "--thinking", "low", "--max-tokens", "512"},
	} {
		srv.MustCLI(t, args...)
	}

	srv.MustCLI(t, "apply", "../../examples/evals/demo.yaml", "--reason", "eval demo")

	var suites []struct {
		Name string `json:"name"`
	}
	mustJSON(t, srv.MustCLI(t, "list", "suite", "--json"), &suites)
	var names []string
	for _, s := range suites {
		names = append(names, s.Name)
	}
	slices.Sort(names)
	if strings.Join(names, " ") != "support-pairwise support-quality support-smoke" {
		t.Fatalf("list suite: %q", names)
	}
}
