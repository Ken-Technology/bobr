// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoWriteDropsRefreshWarnings: every handler that calls refresh after a write keeps its answer, the
// registry_reload warning, to put in its own answer; TestWritesAnswerRegistryReload drives the routes it can set
// up. Only apply drops it: it answers a bare list of changes and carries no warnings.
func TestNoWriteDropsRefreshWarnings(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "registryfile.go" {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			stmt, ok := n.(*ast.ExprStmt)
			if !ok {
				return true
			}
			if call, ok := stmt.X.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "refresh" {
					t.Errorf("%s: the warnings refresh answers are dropped; put them in the write's answer", fset.Position(stmt.Pos()))
				}
			}
			return true
		})
	}
}
