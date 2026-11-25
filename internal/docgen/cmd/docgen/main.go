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
	"os"
	"path/filepath"

	"github.com/Ken-Technology/bobr/internal/docgen"

	// The MCP tools page lists the tools of catalog.All(): link every package the bobr binary links, so the
	// catalog here is the one bin/bobr schema printed.
	_ "github.com/Ken-Technology/bobr/internal/cli"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "docgen: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	root := flag.String("root", ".", "the repo root")
	schemaFile := flag.String("schema", "", "a file with the output of bin/bobr schema (required)")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected %q", flag.Args())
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
	if full > docgen.LLMsFullLimit {
		fmt.Fprintf(os.Stderr, "docgen: warning: llms-full.txt is %d KB, over %d KB\n", kb(full), kb(docgen.LLMsFullLimit))
	}
	fmt.Printf("docs: %d files, llms-full.txt %d KB\n", len(files), kb(full))
	return nil
}

// kb is n bytes in KB, rounded up.
func kb(n int) int { return (n + 1023) / 1024 }
