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
	// The first signal starts a graceful stop. Then the signals get their default action back, so a
	// second one ends the process at once instead of waiting for the calls in flight.
	go func() { <-ctx.Done(); stop() }()
	code := cli.Main(ctx, cli.Env{Args: os.Args[1:], Getenv: os.Getenv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Version: version})
	stop()
	os.Exit(code)
}
