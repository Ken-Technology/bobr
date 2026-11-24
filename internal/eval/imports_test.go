// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The pure packages import neither internal/api nor internal/eval, so handlers in internal/api can use them.
func TestPurePackagesImportNeitherAPINorEval(t *testing.T) {
	banned := map[string]bool{
		"github.com/Ken-Technology/bobr/internal/api":  true,
		"github.com/Ken-Technology/bobr/internal/eval": true,
	}
	checked := 0
	for _, pkg := range []string{"stats", "judge", "evalgate", "fromcalls", "importers", "testspend"} {
		entries, err := os.ReadDir(pkg)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(pkg, name)
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				if p, _ := strconv.Unquote(imp.Path.Value); banned[p] {
					t.Errorf("%s imports %s", path, p)
				}
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("found no file of a pure package")
	}
}
