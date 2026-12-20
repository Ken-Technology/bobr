// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestKeyRenameCommand(t *testing.T) {
	srv := servertest.Start(t)
	var created struct {
		APIKey core.APIKey `json:"api_key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "ci-bot", "--role", "call", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	id := created.APIKey.ID

	dry := srv.MustCLI(t, "key", "rename", id, "ci-runner", "--dry-run")
	if dry != "dry run: renaming key ci-bot to ci-runner would write 1 change; nothing was written\n" {
		t.Fatalf("dry run printed %q", dry)
	}
	out := srv.MustCLI(t, "key", "rename", id, "ci-runner", "--reason", "clearer name")
	if !regexp.MustCompile(`^renamed key ci-bot to ci-runner \(change [1-9][0-9]*\)\n$`).MatchString(out) {
		t.Fatalf("rename printed %q", out)
	}

	// With a budget on the key, the rename and the budget's rewrite share a change set.
	srv.MustCLI(t, "quota", "set", "--caller", "ci-runner", "--limit-usd", "5", "--window", "month", "--at-limit", "alert", "--reason", "cap the bot")
	dry = srv.MustCLI(t, "key", "rename", id, "ci-main", "--dry-run")
	if dry != "dry run: renaming key ci-runner to ci-main would write 3 changes; nothing was written\n" {
		t.Fatalf("dry run with a quota printed %q", dry)
	}
	out = srv.MustCLI(t, "key", "rename", id, "ci-main", "--reason", "one name per pipeline")
	if !regexp.MustCompile(`^renamed key ci-runner to ci-main \(change set [1-9][0-9]*, 3 changes\)\n$`).MatchString(out) {
		t.Fatalf("rename with a quota printed %q", out)
	}
	if list := srv.MustCLI(t, "quota", "list"); !strings.Contains(list, "quota.caller.ci-main") || strings.Contains(list, "quota.caller.ci-runner") {
		t.Fatalf("quota list after the rename:\n%s", list)
	}

	// The old name is taken: by the same key it is a rename back, by a new key a refusal.
	if _, errOut, code := srv.CLI(t, "key", "create", "ci-bot", "--role", "call"); code == 0 ||
		!strings.Contains(errOut, "key ci-bot is a former name of key ci-main, and its calls count there; pick another name") {
		t.Fatalf("create under a former name: exit %d, %q", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "key", "rename", id, "ci-main"); code == 0 || !strings.Contains(errOut, "key ci-main is already named ci-main") {
		t.Fatalf("rename to its own name: exit %d, %q", code, errOut)
	}
}
