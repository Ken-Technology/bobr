// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command doclint lints the docs pages and the agent skills of a bobr checkout (make docs-lint). It prints
// each problem as <path>:<line>: <message>, then a count, and exits 1 when it found any, 0 when none,
// and 2 when it cannot run.
//
//	doclint [-root <repo root>] [-schema <file with the JSON of bobr schema>]
//
// Without -schema it runs <root>/bin/bobr schema.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Ken-Technology/bobr/internal/doclint"
)

func main() {
	os.Exit(run())
}

func run() int {
	root := flag.String("root", ".", "the repo root")
	schemaFile := flag.String("schema", "", "a file with the JSON of bobr schema (default: run <root>/bin/bobr schema)")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "doclint: unexpected %q\n", flag.Args())
		return 2
	}
	schema, err := readSchema(*root, *schemaFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doclint: %v\n", err)
		return 2
	}
	headers, err := os.ReadFile(filepath.Join(*root, "internal", "core", "headers.go"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "doclint: %v\n", err)
		return 2
	}
	problems, pages, skills, err := doclint.Lint(doclint.Options{Root: *root, Schema: schema, Headers: doclint.HeadersFrom(headers)})
	if err != nil {
		fmt.Fprintf(os.Stderr, "doclint: %v\n", err)
		return 2
	}
	for _, p := range problems {
		fmt.Println(p)
	}
	fmt.Printf("%d problems in %d pages and %d skills\n", len(problems), pages, skills)
	if len(problems) > 0 {
		return 1
	}
	return 0
}

// readSchema reads the schema file, or the output of <root>/bin/bobr schema.
func readSchema(root, file string) ([]byte, error) {
	if file != "" {
		return os.ReadFile(file)
	}
	bin := filepath.Join(root, "bin", "bobr")
	if _, err := os.Stat(bin); err != nil {
		return nil, fmt.Errorf("no %s: run make build first, or pass -schema", bin)
	}
	var out, errOut bytes.Buffer
	cmd := exec.Command(bin, "schema")
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s schema: %v: %s", bin, err, errOut.String())
	}
	return out.Bytes(), nil
}
