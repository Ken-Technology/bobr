// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command bobr is the bobr server and command line tool.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=<version>".
var version = "dev"

const usage = `Usage: bobr <command>

Commands:
  version    print the bobr version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintf(stdout, "bobr %s\n", version)
		return 0
	}
	fmt.Fprint(stderr, usage)
	return 2
}
