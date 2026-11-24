// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// CLI runs cli.Main in-process with s.Env as the environment and an empty stdin.
func (s *Server) CLI(t testing.TB, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	s.Settle(t)
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{
		Args:    args,
		Getenv:  func(k string) string { return s.Env[k] },
		Stdin:   strings.NewReader(""),
		Stdout:  &out,
		Stderr:  &errOut,
		Version: "test",
	})
	return out.String(), errOut.String(), code
}

// MustCLI is CLI that fails the test, showing stderr, unless the exit code is 0. It returns stdout.
func (s *Server) MustCLI(t testing.TB, args ...string) string {
	t.Helper()
	out, errOut, code := s.CLI(t, args...)
	if code != 0 {
		t.Fatalf("bobr %s: exit %d\nstderr: %s\nstdout: %s", strings.Join(args, " "), code, errOut, out)
	}
	return out
}
