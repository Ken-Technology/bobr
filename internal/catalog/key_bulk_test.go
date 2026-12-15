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

func TestKeysBulkCLI(t *testing.T) {
	srv := servertest.Start(t)
	var ids []string
	for _, name := range []string{"bot-1", "bot-2"} {
		var created struct {
			APIKey core.APIKey `json:"api_key"`
		}
		if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", "change", "--json")), &created); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.APIKey.ID)
	}

	dry := srv.MustCLI(t, "key", "set-role", "--id", ids[0], "--id", ids[1], "--role", "read", "--dry-run")
	if dry != "dry run: would change 2 keys to read; nothing was written\n" {
		t.Fatalf("set-role dry run printed %q", dry)
	}
	out := srv.MustCLI(t, "key", "set-role", "--id", ids[0], "--id", ids[1], "--role", "read", "--reason", "read only")
	if !regexp.MustCompile(`^key bot-1: change -> read\nkey bot-2: change -> read\nchange set [1-9][0-9]*\n$`).MatchString(out) {
		t.Fatalf("set-role printed %q", out)
	}
	out = srv.MustCLI(t, "key", "set-role", "--id", ids[0], "--role", "read")
	if out != "key bot-1 is already read\n" {
		t.Fatalf("set-role again printed %q", out)
	}

	dry = srv.MustCLI(t, "key", "revoke-many", "--id", ids[0], "--id", ids[1], "--dry-run")
	if dry != "dry run: would revoke 2 keys; nothing was written\n" {
		t.Fatalf("revoke-many dry run printed %q", dry)
	}
	out = srv.MustCLI(t, "key", "revoke-many", "--id", ids[0], "--reason", "done")
	if out != "revoked key bot-1 ("+ids[0]+")\n" {
		t.Fatalf("revoke-many one key printed %q", out)
	}
	out = srv.MustCLI(t, "key", "revoke-many", "--id", ids[0], "--id", ids[1], "--reason", "done")
	if out != "key bot-1 was already revoked\nrevoked key bot-2 ("+ids[1]+")\n" {
		t.Fatalf("revoke-many printed %q", out)
	}

	// The batch is refused as a whole, and the CLI says why.
	if _, errOut, code := srv.CLI(t, "key", "set-role", "--id", ids[1], "--role", "call"); code == 0 ||
		!strings.Contains(errOut, "key bot-2 is revoked; a revoked key keeps its role") {
		t.Fatalf("set-role on a revoked key: exit %d, %q", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "key", "revoke-many", "--reason", "x"); code == 0 || !strings.Contains(errOut, "--id is required") {
		t.Fatalf("revoke-many with no id: exit %d, %q", code, errOut)
	}
}
