// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The promotion checks and the locks, end to end through the CLI: acceptance steps 9 and 19.

// promoKeys starts promoStart's server and makes a change key and a read key.
func promoKeys(t *testing.T) (srv *servertest.Server, change, read string) {
	t.Helper()
	srv = promoStart(t)
	change, _ = rolesNewKey(t, srv, "agent", core.RoleChange)
	read, _ = rolesNewKey(t, srv, "reader", core.RoleRead)
	return srv, change, read
}

// promoCLI runs bobr with key as BOBR_KEY and puts the admin key back after.
func promoCLI(t *testing.T, srv *servertest.Server, key string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	srv.Env["BOBR_KEY"] = key
	defer func() { srv.Env["BOBR_KEY"] = srv.AdminKey }()
	return srv.CLI(t, args...)
}

// promoWant fails unless a CLI run exited with code and its stderr holds every one of want.
func promoWant(t *testing.T, what string, stdout, stderr string, code, wantCode int, want ...string) {
	t.Helper()
	if code != wantCode {
		t.Fatalf("%s: exit %d, want %d; stdout %q, stderr %q", what, code, wantCode, stdout, stderr)
	}
	for _, w := range want {
		if !strings.Contains(stderr, w) {
			t.Fatalf("%s: stderr %q does not hold %q", what, stderr, w)
		}
	}
}

// promoLabels reads the labels of prompt name.
func promoLabels(t *testing.T, srv *servertest.Server, name string) map[string]int64 {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/prompt_labels/"+strings.ReplaceAll(name, "/", "%2F"), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get prompt_labels %s: %d %s", name, resp.StatusCode, body)
	}
	var obj struct {
		Spec core.PromptLabelsSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatal(err)
	}
	return obj.Spec.Labels
}

// promoSettings PATCHes the project settings with the admin key and reason lock, as acceptance step 19 does.
func promoSettings(t *testing.T, srv *servertest.Server, patch string) {
	t.Helper()
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":`+patch+`}`, core.HeaderReason, "lock")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH settings/project %s: %d %s", patch, resp.StatusCode, body)
	}
}

const promoStep9Message = "v3 needs variable plan, which v1 does not declare"

// TestStep9ProtectedLabel is acceptance step 9.
func TestStep9ProtectedLabel(t *testing.T) {
	srv, change, _ := promoKeys(t)
	move := []string{"prompt", "label", "set", "support/reply-system", "production", "--version", "3", "--reason", "ship"}

	out, errOut, code := promoCLI(t, srv, change, move...)
	promoWant(t, "change key moves production to v3", out, errOut, code, cli.ExitAPI, "check_failed", promoStep9Message)
	out, errOut, code = promoCLI(t, srv, change, append(move, "--force")...)
	promoWant(t, "change key forces production to v3", out, errOut, code, cli.ExitAPI, "forbidden")
	if got := promoLabels(t, srv, "support/reply-system"); got["production"] != 1 {
		t.Fatalf("the refused moves moved production: %v", got)
	}

	out, errOut, code = promoCLI(t, srv, srv.AdminKey, append(move, "--force")...)
	promoWant(t, "admin forces production to v3", out, errOut, code, cli.ExitOK)
	if got := promoLabels(t, srv, "support/reply-system"); got["production"] != 3 {
		t.Fatalf("after the admin's forced move: %v", got)
	}

	out, errOut, code = promoCLI(t, srv, change, "prompt", "label", "set", "support/reply-system", "staging", "--version", "3", "--reason", "stage")
	promoWant(t, "change key moves staging to v3", out, errOut, code, cli.ExitOK)
	if got := promoLabels(t, srv, "support/reply-system"); got["staging"] != 3 {
		t.Fatalf("after the staging move: %v", got)
	}
}

// TestGenericWriteRunsChecks: the generic object write runs the checks below admin, and an admin's skips them.
func TestGenericWriteRunsChecks(t *testing.T) {
	srv, change, _ := promoKeys(t)
	set := []string{"set", "prompt_labels", "support/reply-system", "--patch", `{"labels":{"production":3}}`, "--reason", "x"}
	out, errOut, code := promoCLI(t, srv, change, set...)
	promoWant(t, "change key sets production to v3", out, errOut, code, cli.ExitAPI, "check_failed", promoStep9Message)
	out, errOut, code = promoCLI(t, srv, srv.AdminKey, set...)
	promoWant(t, "admin sets production to v3", out, errOut, code, cli.ExitOK)
	if got := promoLabels(t, srv, "support/reply-system"); got["production"] != 3 {
		t.Fatalf("after the admin's set: %v", got)
	}
}

// TestRevertSkipsChecks: a revert restores a state that was valid before, so it runs no check.
func TestRevertSkipsChecks(t *testing.T) {
	srv, change, _ := promoKeys(t)
	srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "3", "--force", "--reason", "ship v3")
	srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "1", "--reason", "back to v1")

	out, errOut, code := promoCLI(t, srv, change, "revert", "prompt_labels", "support/reply-system", "--reason", "back")
	promoWant(t, "change key reverts production to v3", out, errOut, code, cli.ExitOK)
	if got := promoLabels(t, srv, "support/reply-system"); got["production"] != 3 {
		t.Fatalf("after the revert: %v", got)
	}
}

// TestProtectedLabelsSetting: the project's protected_labels decides which moves are checked.
func TestProtectedLabelsSetting(t *testing.T) {
	srv, change, _ := promoKeys(t)
	srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "staging", "--version", "1", "--reason", "stage v1")
	promoSettings(t, srv, `{"prompts":{"protected_labels":["production","staging"]}}`)

	out, errOut, code := promoCLI(t, srv, change, "prompt", "label", "set", "support/reply-system", "staging", "--version", "3", "--reason", "x")
	promoWant(t, "change key moves protected staging to v3", out, errOut, code, cli.ExitAPI, "check_failed", promoStep9Message)

	// With only staging listed, production is no longer protected.
	promoSettings(t, srv, `{"prompts":{"protected_labels":["staging"]}}`)
	out, errOut, code = promoCLI(t, srv, change, "prompt", "label", "set", "support/reply-system", "production", "--version", "3", "--reason", "x")
	promoWant(t, "change key moves unprotected production to v3", out, errOut, code, cli.ExitOK)
}

// TestStep19Locked is acceptance step 19.
func TestStep19Locked(t *testing.T) {
	srv, change, _ := promoKeys(t)
	srv.MustCLI(t, "prompt", "set", "support/tone", "--text", "Be warm and short.", "--reason", "tone v1")
	srv.MustCLI(t, "prompt", "label", "set", "support/tone", "production", "--version", "1", "--reason", "ship tone")
	promoSettings(t, srv, `{"prompts":{"locked":["support/tone"]}}`)

	out, errOut, code := promoCLI(t, srv, change, "prompt", "set", "support/tone", "--text", "x", "--reason", "x")
	promoWant(t, "change key sets a locked prompt", out, errOut, code, cli.ExitAPI, "forbidden",
		"prompt support/tone is locked; only an admin may change it or its labels")

	srv.MustCLI(t, "prompt", "set", "support/tone", "--text", "x", "--reason", "x")
	out, errOut, code = promoCLI(t, srv, change, "prompt", "label", "set", "support/tone", "production", "--version", "2", "--reason", "x")
	promoWant(t, "change key moves a locked prompt's label", out, errOut, code, cli.ExitAPI, "forbidden", "locked")
	out, errOut, code = promoCLI(t, srv, change, "delete", "prompt", "support/tone", "--reason", "x")
	promoWant(t, "change key deletes a locked prompt", out, errOut, code, cli.ExitAPI, "forbidden", "locked")

	out, errOut, code = promoCLI(t, srv, srv.AdminKey, "prompt", "label", "set", "support/tone", "production", "--version", "2", "--reason", "x")
	promoWant(t, "admin moves a locked prompt's label", out, errOut, code, cli.ExitOK)
	if got := promoLabels(t, srv, "support/tone"); got["production"] != 2 {
		t.Fatalf("after the admin's move: %v", got)
	}

	// The lock is by name: another prompt stays open to the change key.
	out, errOut, code = promoCLI(t, srv, change, "prompt", "set", "support/reply-system", "--text", "Reply to {{customer_name}}.", "--reason", "x")
	promoWant(t, "change key sets an unlocked prompt", out, errOut, code, cli.ExitOK)
}

// TestLockedPrefix: a lock ending in / covers every prompt under it.
func TestLockedPrefix(t *testing.T) {
	srv, change, _ := promoKeys(t)
	promoSettings(t, srv, `{"prompts":{"locked":["support/"]}}`)
	out, errOut, code := promoCLI(t, srv, change, "prompt", "set", "support/a", "--text", "Hi", "--reason", "x")
	promoWant(t, "change key sets support/a", out, errOut, code, cli.ExitAPI, "forbidden", "prompt support/a is locked")
	out, errOut, code = promoCLI(t, srv, change, "prompt", "set", "billing/a", "--text", "Hi", "--reason", "x")
	promoWant(t, "change key sets billing/a", out, errOut, code, cli.ExitOK)
}

// TestLockNeedsAdmin: only an admin may lock, unlock or change the protected labels (a settings write).
func TestLockNeedsAdmin(t *testing.T) {
	srv, change, _ := promoKeys(t)
	for _, patch := range []string{`{"prompts":{"locked":["support/tone"]}}`, `{"prompts":{"protected_labels":["canary"]}}`} {
		resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":`+patch+`}`, core.HeaderReason, "lock",
			"Authorization", "Bearer "+change)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
}

// TestPromptCheckCommand: bobr prompt check runs the checks with any key that reads, and exits 7 on a failure.
func TestPromptCheckCommand(t *testing.T) {
	srv, change, read := promoKeys(t)
	for _, key := range []string{change, read} {
		out, errOut, code := promoCLI(t, srv, key, "prompt", "check", "support/reply-system", "3")
		if code != cli.ExitCheckFailed || !strings.Contains(out, "FAIL  variables  "+promoStep9Message+"\n") ||
			!strings.HasSuffix(out, "1 of 3 checks fail\n") {
			t.Fatalf("prompt check v3: exit %d, stdout %q, stderr %q", code, out, errOut)
		}
	}
	out, errOut, code := promoCLI(t, srv, change, "prompt", "check", "support/reply-system", "3", "--label", "staging")
	if code != cli.ExitOK || !strings.HasSuffix(out, "all checks pass\n") {
		t.Fatalf("prompt check v3 --label staging: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	out, errOut, code = promoCLI(t, srv, change, "prompt", "check", "support/reply-system", "3", "--json")
	var ans struct {
		OK          bool `json:"ok"`
		FromVersion int  `json:"from_version"`
		Checks      []core.CheckResult
	}
	if code != cli.ExitCheckFailed || json.Unmarshal([]byte(out), &ans) != nil || ans.OK || ans.FromVersion != 1 || len(ans.Checks) != 3 {
		t.Fatalf("prompt check v3 --json: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	out, errOut, code = promoCLI(t, srv, change, "prompt", "check", "support/none", "1")
	promoWant(t, "prompt check of an unknown prompt", out, errOut, code, cli.ExitAPI, "not_found")
	if got := promoLabels(t, srv, "support/reply-system"); len(got) != 1 || got["production"] != 1 {
		t.Fatalf("prompt check moved a label: %v", got)
	}
}
