// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command bobr is the bobr server and command line tool.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=<version>".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Main(ctx, cli.Env{Args: os.Args[1:], Getenv: os.Getenv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Version: version})
	stop()
	os.Exit(code)
}
