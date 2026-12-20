// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestRenameCommand(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	dry := srv.MustCLI(t, "rename", "operation", "support.reply", "support.answer", "--dry-run")
	if !strings.Contains(dry, "would rename operation support.reply to support.answer at version") ||
		!strings.Contains(dry, "dry run: renaming operation support.reply to support.answer would write 1 change; nothing was written") {
		t.Fatalf("dry run printed %q", dry)
	}
	// Nothing else names support.reply: one change, no set.
	out := srv.MustCLI(t, "rename", "operation", "support.reply", "support.answer", "--note", "clearer name")
	if !strings.Contains(out, "renamed operation support.reply to support.answer (change ") ||
		!strings.Contains(out, "renamed operation support.reply to support.answer at version") {
		t.Fatalf("rename printed %q", out)
	}
	// A rename that rewrites another object is one change set.
	srv.MustCLI(t, "set", "budget", "answer-month", "--spec", `{"match":{"operation":["support.answer"]},"limit":100}`, "--note", "test")
	out = srv.MustCLI(t, "rename", "operation", "support.answer", "support.help", "--note", "clearer name")
	if !strings.Contains(out, "renamed operation support.answer to support.help (change set ") || !strings.Contains(out, ", 2 changes)") ||
		!strings.Contains(out, "updated budget answer-month to version 2") {
		t.Fatalf("rename with a set printed %q", out)
	}
	// A kind the route does not take is refused with the API's message.
	if _, errOut, code := srv.CLI(t, "rename", "override", "acme-reply", "acme-help"); code == 0 || !strings.Contains(errOut, "an override cannot be renamed yet") {
		t.Fatalf("rename of an override: %d %q", code, errOut)
	}
	// A prompt name holds a slash, which the path escapes.
	srv.MustCLI(t, "set", "prompt", "support/greeting", "--spec", `{"type":"text","text":"Hello."}`, "--note", "test")
	if out := srv.MustCLI(t, "rename", "prompt", "support/greeting", "support/welcome"); !strings.Contains(out, "renamed prompt support/greeting to support/welcome") {
		t.Fatalf("rename of a prompt printed %q", out)
	}
}
