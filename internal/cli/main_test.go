// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"os"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// TestMain lets check.sh run this test binary as the bobr CLI: with BOBR_TEST_RUN_CLI=1 it runs
// cli.Main on its arguments instead of the tests.
func TestMain(m *testing.M) {
	if os.Getenv("BOBR_TEST_RUN_CLI") == "1" {
		os.Exit(cli.Main(context.Background(), cli.Env{Args: os.Args[1:], Getenv: os.Getenv,
			Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Version: "test"}))
	}
	os.Exit(m.Run())
}
