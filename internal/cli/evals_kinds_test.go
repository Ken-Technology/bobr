// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The three documents TestGenericCommandsOnEvalKinds applies, each before what it names.
const evalsKindsFile = `kind: suite
name: support-polite
spec:
  operation: support.reply
  dataset: support-gold
  scorers:
    - {name: non-empty, type: regex, pattern: '\S'}
    - {name: polite, type: judge, judge: polite}
---
kind: judge
name: polite
spec: {rubric: polite, kind: classify, model: small-1, temperature: 0}
---
kind: rubric
name: polite
spec:
  criteria:
    - name: polite
      question: Is the reply polite?
      choices: [{key: "yes", score: 1}, {key: "no", score: 0}]
`

// TestGenericCommandsOnEvalKinds: the generic set, get, list, apply and delete work on rubrics, judges and suites,
// and refuse a malformed spec, a name that does not exist and a delete of what a judge still names.
func TestGenericCommandsOnEvalKinds(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	const rubric = `{"criteria":[{"name":"helpful","question":"Does it help?","choices":[{"key":"yes","score":1},{"key":"no","score":0}]}]}`
	srv.MustCLI(t, "set", "rubric", "helpful", "--spec", rubric, "--reason", "t")
	srv.MustCLI(t, "set", "judge", "helpful", "--spec", `{"rubric":"helpful","kind":"classify","model":"small-1"}`, "--reason", "t")

	var got struct {
		Name    string `json:"name"`
		Version int64  `json:"version"`
	}
	mustJSON(t, srv.MustCLI(t, "get", "judge", "helpful", "--json"), &got)
	if got.Name != "helpful" || got.Version != 1 {
		t.Fatalf("get judge helpful: %+v, want version 1", got)
	}
	judges := func() []string {
		var list []struct {
			Name string `json:"name"`
		}
		mustJSON(t, srv.MustCLI(t, "list", "judge", "--json"), &list)
		var names []string
		for _, o := range list {
			names = append(names, o.Name)
		}
		slices.Sort(names)
		return names
	}
	if names := judges(); !slices.Equal(names, []string{"helpful"}) {
		t.Fatalf("list judge: %q, want helpful", names)
	}

	// A judge on a missing rubric, and a malformed judge, are refused and write nothing.
	for _, c := range []struct{ spec, want string }{
		{`{"rubric":"missing","kind":"classify","model":"small-1"}`, "judge stray names rubric missing, which does not exist"},
		{`{"rubric":"helpful","kind":"classify","model":"ghost"}`, "judge stray names model ghost, which does not exist"},
		{`{"rubric":"helpful","kind":"grade","model":"small-1"}`, "kind: must be classify or pairwise"},
	} {
		if _, stderr, code := srv.CLI(t, "set", "judge", "stray", "--spec", c.spec, "--reason", "t"); code != 5 || !strings.Contains(stderr, c.want) {
			t.Errorf("set judge stray %s: exit %d, stderr %q, want 5 naming %q", c.spec, code, stderr, c.want)
		}
	}
	if names := judges(); !slices.Equal(names, []string{"helpful"}) {
		t.Fatalf("list judge after the refused writes: %q, want helpful", names)
	}

	// apply writes a file in one transaction: the order of its documents does not matter.
	file := filepath.Join(t.TempDir(), "evals.yaml")
	if err := os.WriteFile(file, []byte(evalsKindsFile), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "apply", file, "--reason", "t")
	if names := judges(); !slices.Equal(names, []string{"helpful", "polite"}) {
		t.Fatalf("list judge after apply: %q, want helpful and polite", names)
	}
	// A new version of a judge applies too.
	if err := os.WriteFile(file, []byte(strings.Replace(evalsKindsFile, "temperature: 0", "temperature: 0.5", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "apply", file, "--reason", "t")
	mustJSON(t, srv.MustCLI(t, "get", "judge", "polite", "--json"), &got)
	if got.Version != 2 {
		t.Fatalf("judge polite after the second apply: version %d, want 2", got.Version)
	}

	// Deleting what a judge or a suite names is refused.
	for _, c := range [][]string{{"rubric", "helpful", "rubric helpful is still used by judge helpful"},
		{"judge", "polite", "judge polite is still used by suite support-polite"}} {
		if _, stderr, code := srv.CLI(t, "delete", c[0], c[1], "--reason", "t"); code != 5 || !strings.Contains(stderr, c[2]) {
			t.Errorf("delete %s %s: exit %d, stderr %q, want 5 with %q", c[0], c[1], code, stderr, c[2])
		}
	}
}
