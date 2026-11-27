// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestConfigCommentRules(t *testing.T) {
	src := `package config

type Other struct {
	X string // BOBR_OTHER, not Config's
}

// Config is the config.
type Config struct {
	Line string // BOBR_LINE, read from the line: one
	// BOBR_DOC: from the doc comment,
	// on two lines
	Doc int
	// Group comment that is no name, BOBR_NOT_FIRST.
	Grouped string // BOBR_GROUPED, an http URL
	None string // a field with no variable
	// Plain says nothing.
	plain bool
}
`
	vars, err := configVars("config.go", src)
	if err != nil {
		t.Fatal(err)
	}
	want := []configVar{
		{"BOBR_LINE", "read from the line: one"},
		{"BOBR_DOC", "from the doc comment, on two lines"},
		{"BOBR_GROUPED", "an http URL"},
	}
	if len(vars) != len(want) {
		t.Fatalf("rows %v, want %v", vars, want)
	}
	for i := range want {
		if vars[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, vars[i], want[i])
		}
	}
}

func TestConfigErrors(t *testing.T) {
	for name, src := range map[string]string{
		"no BOBR_ field": "package config\n\ntype Config struct {\n\tA string // not a variable\n}\n",
		"no Config":      "package config\n\ntype Other struct {\n\tA string // BOBR_A\n}\n",
		"no struct":      "package config\n\ntype Config int // BOBR_A\n",
	} {
		if _, err := configVars("config.go", src); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestConfigRealFile(t *testing.T) {
	file := filepath.Join(repoRoot, "internal", "config", "config.go")
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	vars, err := configVars(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, v := range vars {
		if _, dup := seen[v.Name]; dup {
			t.Errorf("%s is two rows", v.Name)
		}
		seen[v.Name] = v.Meaning
		if !strings.Contains(string(src), `"`+v.Name+`"`) {
			t.Errorf("%s is a row, and config.go never reads it", v.Name)
		}
	}
	for _, name := range []string{"BOBR_DATABASE_URL", "BOBR_LEDGER_SPILL", "BOBR_OIDC_ISSUER"} {
		if _, ok := seen[name]; !ok {
			t.Errorf("no row for %s", name)
		}
	}
	for _, m := range regexp.MustCompile(`"(BOBR_[A-Z0-9_]+)"`).FindAllStringSubmatch(string(src), -1) {
		if _, ok := seen[m[1]]; !ok {
			t.Errorf("config.go reads %s, and it is no row: start its field's doc comment with the name", m[1])
		}
	}
	if got := seen["BOBR_OIDC_ISSUER"]; got != "an http or https URL" {
		t.Errorf("BOBR_OIDC_ISSUER means %q, want %q", got, "an http or https URL")
	}

	files, err := runGenerator(t, "config", Input{Root: repoRoot})
	if err != nil {
		t.Fatal(err)
	}
	page := string(files[0].Content)
	if files[0].Path != "reference/config.md" || !strings.HasPrefix(page, "---\ntest: none\n---\n# Configuration variables\n") ||
		!strings.Contains(page, "(../run/configuration.md)") || !strings.Contains(page, "| `BOBR_OIDC_ISSUER` | an http or https URL |\n") {
		t.Errorf("the configuration page:\n%s", page)
	}
	if n := strings.Count(page, "\n| `BOBR_"); n != len(vars) {
		t.Errorf("%d rows on the page, want %d", n, len(vars))
	}
}
