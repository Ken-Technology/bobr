// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest_test

import (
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
