// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest_test

import (
	"log"
	"log/slog"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// CaptureLog gets the log lines of both processes: the first logs creating project demo, the second storing a
// secret sent to it.
func TestCaptureLog(t *testing.T) {
	log := servertest.CaptureLog(t)
	srv := servertest.Start(t)
	second := srv.Second(t)
	second.MustCLI(t, "secret", "set", "hook-secret", "--value", "hook-key", "--reason", "test")
	got := log.String()
	if !strings.Contains(got, `"msg":"project created"`) || !strings.Contains(got, `"msg":"secret stored"`) {
		t.Fatalf("the captured log has no line of the first process or of the second:\n%s", got)
	}
	if strings.Contains(got, "hook-key") {
		t.Fatalf("the captured log holds the secret's value:\n%s", got)
	}
}

// CaptureLog also gets what code logs through slog.Default and the log package, and puts both back when the
// test ends.
func TestCaptureLogDefault(t *testing.T) {
	before, out := slog.Default(), log.Writer()
	var got string
	t.Run("capture", func(t *testing.T) {
		l := servertest.CaptureLog(t)
		slog.Default().Warn("through the default logger", "k", "v")
		log.Print("through the log package")
		got = l.String()
	})
	if !strings.Contains(got, `"msg":"through the default logger","k":"v"`) || !strings.Contains(got, `"msg":"through the log package"`) {
		t.Errorf("the captured log misses slog.Default's line or the log package's:\n%s", got)
	}
	if slog.Default() != before || log.Writer() != out {
		t.Errorf("after the test: slog.Default %p (was %p), log.Writer %v (was %v)", slog.Default(), before, log.Writer(), out)
	}
}
