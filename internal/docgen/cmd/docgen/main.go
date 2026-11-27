// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command docgen writes the generated docs of a bobr checkout (make docs): docs/reference/, docs/llms.txt
// and docs/llms-full.txt. It prints one line with what it wrote, and exits 1 on an error.
//
//	docgen [-root <repo root>] -schema <file with the output of bin/bobr schema>
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Ken-Technology/bobr/internal/docgen"

	// The MCP tools page lists the tools of catalog.All(): link every package the bobr binary links, so the
	// catalog here is the one bin/bobr schema printed.
	_ "github.com/Ken-Technology/bobr/internal/cli"
)

func main() {
	os.Exit(docgenMain(os.Args[1:], os.Stdout, os.Stderr))
}

// docgenMain runs the command with args and returns its exit code: 1 after it prints an error to stderr.
func docgenMain(args []string, stdout, stderr io.Writer) int {
	if err := run(args, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "docgen: %v\n", err)
		return 1
	}
	return 0
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("docgen", flag.ExitOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "the repo root")
	schemaFile := flags.String("schema", "", "a file with the output of bin/bobr schema (required)")
	_ = flags.Parse(args) // ExitOnError: a bad flag exits 2
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected %q", flags.Args())
	}
	if *schemaFile == "" {
		return errors.New("-schema is required: a file with the output of bin/bobr schema")
	}
	data, err := os.ReadFile(*schemaFile)
	if err != nil {
		return err
	}
	var schema docgen.Schema
	if err := json.Unmarshal(data, &schema); err != nil {
		return fmt.Errorf("%s is not the JSON of bin/bobr schema: %w", *schemaFile, err)
	}
	files, err := docgen.Generate(docgen.Input{Root: *root, Schema: schema})
	if err != nil {
		return err
	}
	if err := docgen.Write(filepath.Join(*root, "docs"), files); err != nil {
		return err
	}
	full := 0
	for _, f := range files {
		if f.Path == "llms-full.txt" {
			full = len(f.Content)
		}
	}
	fmt.Fprintf(stdout, "docs: %d files, llms-full.txt %d KB\n", len(files), docgen.KB(full))
	return nil
}
