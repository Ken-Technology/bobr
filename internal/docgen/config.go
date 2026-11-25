// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
)

func init() {
	register(Generator{Name: "config", Run: func(in Input) ([]File, error) {
		vars, err := configVars(filepath.Join(in.Root, "internal", "config", "config.go"), nil)
		if err != nil {
			return nil, err
		}
		return []File{{Path: "reference/config.md", Content: configPage(vars)}}, nil
	}})
}

// configVar is one row of the configuration page.
type configVar struct {
	Name    string // BOBR_DATABASE_URL
	Meaning string
}

// bobrVar matches the BOBR_* name a field's comment starts with.
var bobrVar = regexp.MustCompile(`^BOBR_[A-Z0-9_]+`)

// configVars reads the fields of type Config struct in the Go file at filename, or in src when it is not nil.
// A field is one row when its doc comment starts with a BOBR_ name, else when its line comment does; its
// meaning is the rest of that comment, on one line, with a leading "," or ":" cut.
func configVars(filename string, src any) ([]configVar, error) {
	f, err := parser.ParseFile(token.NewFileSet(), filename, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var st *ast.StructType
	ast.Inspect(f, func(n ast.Node) bool {
		if ts, ok := n.(*ast.TypeSpec); ok && ts.Name.Name == "Config" {
			st, _ = ts.Type.(*ast.StructType)
			return false
		}
		return st == nil
	})
	if st == nil {
		return nil, fmt.Errorf("%s: no type Config struct", filename)
	}
	var vars []configVar
	for _, field := range st.Fields.List {
		for _, g := range []*ast.CommentGroup{field.Doc, field.Comment} {
			text := strings.TrimSpace(g.Text()) // "" for a nil group
			name := bobrVar.FindString(text)
			if name == "" {
				continue
			}
			meaning := strings.Join(strings.Fields(text[len(name):]), " ")
			vars = append(vars, configVar{Name: name, Meaning: strings.TrimLeft(meaning, ",: ")})
			break
		}
	}
	if len(vars) == 0 {
		return nil, fmt.Errorf("%s: no field of Config has a comment that starts with a BOBR_ name", filename)
	}
	return vars, nil
}

// configPage is reference/config.md.
func configPage(vars []configVar) []byte {
	var rows [][]string
	for _, v := range vars {
		rows = append(rows, []string{code(v.Name), Cell(v.Meaning)})
	}
	body := "How to set them for a deployment is on [the configuration page](../run/configuration.md).\n\n" +
		table([]string{"Variable", "Meaning"}, rows)
	return Page("Configuration variables",
		"The environment variables `bobr serve` and the CLI read, from the field comments of `internal/config/config.go`.",
		body)
}
