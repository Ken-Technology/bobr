// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// admStepOneFile is the prompt file of acceptance step 1.
const admStepOneFile = `---
name: support/reply-system
variables:
  - name: customer_name
  - name: product
examples:
  - name: basic
    variables: {customer_name: Ana, product: Widget}
---
You answer for {{product}}. The customer is {{customer_name}}.
`

// admFile writes data to a file named name in a new temporary folder and returns its path.
func admFile(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// admLine wants out to be exactly one line, want.
func admLine(t *testing.T, what, out, want string) {
	t.Helper()
	if out != want+"\n" {
		t.Fatalf("%s printed %q, want %q", what, out, want)
	}
}

// admJSON runs a CLI command with --json and decodes its stdout as one JSON object.
func admJSON(t *testing.T, srv *servertest.Server, args ...string) (map[string]any, int) {
	t.Helper()
	out, errOut, code := srv.CLI(t, append(args, "--json")...)
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("bobr %s --json: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, out, errOut)
	}
	return v, code
}

// admReplySystemV2 sets support/reply-system v1 and v2 from the file of step 1 and its edit, through the CLI.
func admReplySystemV2(t *testing.T, srv *servertest.Server) {
	t.Helper()
	srv.MustCLI(t, "prompt", "set", "support/reply-system", "--file", admFile(t, "reply-system.prompt.md", admStepOneFile), "--reason", "first")
	edited := strings.Replace(admStepOneFile, "answer", "reply", 1)
	out := srv.MustCLI(t, "prompt", "set", "support/reply-system", "--file", admFile(t, "reply-system.prompt.md", edited), "--reason", "second")
	admLine(t, "the second prompt set", out, "support/reply-system is now v2")
}

// admLabels reads the live prompt_labels object of support/reply-system: its labels, or nil when it does not exist.
func admLabels(t *testing.T, srv *servertest.Server) map[string]any {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/prompt_labels/support%2Freply-system", "")
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get prompt_labels: %d %s", resp.StatusCode, body)
	}
	labels, _ := at(decode(t, body), "spec", "labels").(map[string]any)
	return labels
}

// TestPromptSetFromFile is acceptance step 1: prompt set from a .prompt.md file, show, and set again as no change.
func TestPromptSetFromFile(t *testing.T) {
	srv := servertest.Start(t)
	path := admFile(t, "reply-system.prompt.md", admStepOneFile)

	out, errOut, code := srv.CLI(t, "prompt", "set", "support/reply-system", "--file", path, "--reason", "first")
	if code != cli.ExitOK {
		t.Fatalf("prompt set: exit %d, stderr %s", code, errOut)
	}
	admLine(t, "prompt set", out, "created support/reply-system v1")

	show, _ := admJSON(t, srv, "prompt", "show", "support/reply-system")
	vars, _ := at(show, "spec", "variables").([]any)
	if at(show, "version") != 1.0 || at(show, "spec", "type") != "text" || len(vars) != 2 {
		t.Fatalf("prompt show: %v", show)
	}
	for i, want := range []string{"customer_name", "product"} {
		v, _ := vars[i].(map[string]any)
		if _, has := v["required"]; v["name"] != want || has {
			t.Errorf("variable %d = %v, want %s, required", i, v, want)
		}
	}
	if !sameJSON(t, at(show, "spec", "examples"), `[{"name":"basic","variables":{"customer_name":"Ana","product":"Widget"}}]`) ||
		at(show, "spec", "text") != "You answer for {{product}}. The customer is {{customer_name}}.\n" {
		t.Fatalf("prompt show spec: %v", at(show, "spec"))
	}

	out = srv.MustCLI(t, "prompt", "set", "support/reply-system", "--file", path, "--reason", "first")
	admLine(t, "the same prompt set", out, "support/reply-system is unchanged (v1)")

	out = srv.MustCLI(t, "prompt", "set", "support/reply-system", "--text", "Hello {{customer_name}}", "--dry-run")
	admLine(t, "prompt set --dry-run", out, "dry run: prompt support/reply-system would be version 2; nothing was written")
	if show, _ = admJSON(t, srv, "prompt", "show", "support/reply-system"); at(show, "newest_version") != 1.0 {
		t.Fatalf("after the dry run: %v", show)
	}

	if _, _, code := srv.CLI(t, "prompt", "set", "support/reply-system", "--text", "Hi", "--file", path); code != cli.ExitUsage {
		t.Errorf("--text with --file: exit %d, want %d", code, cli.ExitUsage)
	}
	if _, _, code := srv.CLI(t, "prompt", "set", "support/reply-system"); code != cli.ExitUsage {
		t.Errorf("neither --text nor --file: exit %d, want %d", code, cli.ExitUsage)
	}
	other := admFile(t, "other.prompt.md", strings.Replace(admStepOneFile, "support/reply-system", "support/other", 1))
	if _, errOut, code := srv.CLI(t, "prompt", "set", "support/reply-system", "--file", other); code != cli.ExitUsage ||
		!strings.Contains(errOut, "the file names prompt support/other, not support/reply-system") {
		t.Errorf("a file naming another prompt: exit %d, stderr %s", code, errOut)
	}

	admLine(t, "prompt set --text", srv.MustCLI(t, "prompt", "set", "support/x", "--text", "Hi {{name}}"), "created support/x v1")
	admLine(t, "prompt set --text again", srv.MustCLI(t, "prompt", "set", "support/x", "--text", "Hello {{name}}"), "support/x is now v2")

	// A plain text file is a text prompt, byte for byte. The CLI hands over the content, not the path, so the first
	// line decides: one that is not --- is plain text.
	txt := admFile(t, "plain.txt", "Plain {{name}}\n\n---\nmore\n")
	admLine(t, "prompt set of a .txt file", srv.MustCLI(t, "prompt", "set", "support/plain", "--file", txt), "created support/plain v1")
	if show, _ = admJSON(t, srv, "prompt", "show", "support/plain"); at(show, "spec", "text") != "Plain {{name}}\n\n---\nmore\n" {
		t.Fatalf("the .txt prompt: %v", show)
	}
}

// TestPromptVersionsAndLabels is acceptance step 2 without history: a second version, a label, and show by label
// and version.
func TestPromptVersionsAndLabels(t *testing.T) {
	srv := servertest.Start(t)
	admReplySystemV2(t, srv)

	out, errOut, code := srv.CLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "1", "--reason", "ship v1")
	if code != cli.ExitOK || !strings.HasPrefix(out, "support/reply-system: production now names v1 (change ") {
		t.Fatalf("prompt label set: exit %d, stdout %q, stderr %s", code, out, errOut)
	}
	out = srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "1", "--reason", "ship v1")
	admLine(t, "the same label set", out, "support/reply-system: production already names v1")
	out = srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "staging", "--version", "2", "--dry-run")
	admLine(t, "label set --dry-run", out, "dry run: staging of support/reply-system would name v2; nothing was written")

	show, _ := admJSON(t, srv, "prompt", "show", "support/reply-system", "--label", "production")
	if at(show, "version") != 1.0 || !sameJSON(t, at(show, "labels"), `["production"]`) || at(show, "reason") != "first" ||
		at(show, "newest_version") != 2.0 || at(show, "actor_kind") == "" || at(show, "change_id") == nil {
		t.Fatalf("show --label production: %v", show)
	}
	if show, _ = admJSON(t, srv, "prompt", "show", "support/reply-system", "--version", "2"); at(show, "version") != 2.0 ||
		!sameJSON(t, at(show, "labels"), `[]`) || !strings.Contains(at(show, "spec", "text").(string), "You reply") {
		t.Fatalf("show --version 2: %v", show)
	}
	if show, _ = admJSON(t, srv, "prompt", "show", "support/reply-system", "--label", "latest"); at(show, "version") != 2.0 {
		t.Fatalf("show --label latest: %v", show)
	}
	if show, code = admJSON(t, srv, "prompt", "show", "support/reply-system", "--label", "staging"); code != cli.ExitAPI ||
		at(show, "error", "code") != "not_found" {
		t.Fatalf("show --label staging: exit %d, %v", code, show)
	}
	if show, code = admJSON(t, srv, "prompt", "show", "support/reply-system", "--version", "9"); code != cli.ExitAPI ||
		at(show, "error", "code") != "not_found" {
		t.Fatalf("show --version 9: exit %d, %v", code, show)
	}
	if show, code = admJSON(t, srv, "prompt", "show", "support/nope"); code != cli.ExitAPI || at(show, "error", "code") != "not_found" {
		t.Fatalf("show of a missing prompt: exit %d, %v", code, show)
	}
	if _, _, code = srv.CLI(t, "prompt", "show", "support/reply-system", "--version", "1", "--label", "production"); code != cli.ExitUsage {
		t.Fatalf("show --version --label: exit %d, want %d", code, cli.ExitUsage)
	}
	if show, _ = admJSON(t, srv, "prompt", "show", "support/reply-system", "--resolve"); at(show, "resolved", "hash") == "" ||
		at(show, "resolved", "hash") == nil || at(show, "resolved", "version") != 2.0 {
		t.Fatalf("show --resolve: %v", show)
	}

	out = srv.MustCLI(t, "prompt", "show", "support/reply-system", "--label", "production")
	lines := strings.Split(out, "\n")
	if len(lines) < 5 || lines[0] != "support/reply-system v1 (text), newest v2, labels: production" ||
		!strings.HasPrefix(lines[1], "written by ") || !strings.HasSuffix(lines[1], ": first") ||
		lines[2] != "variables: customer_name, product" || lines[3] != "" ||
		lines[4] != "You answer for {{product}}. The customer is {{customer_name}}." {
		t.Fatalf("prompt show printed:\n%s", out)
	}

	// The route answers the same as the CLI shows.
	resp, body := srv.Do(t, "GET", "/admin/v1/prompts/support%2Freply-system?version=1&label=production", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "give version or label, not both")
	resp, body = srv.Do(t, "GET", "/admin/v1/prompts/support%2Freply-system?version=0", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/prompts/support%2Freply-system?resolve=maybe", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
}

// TestPromptLabelRoute checks the label routes' answers with the admin key and a change key.
func TestPromptLabelRoute(t *testing.T) {
	srv := servertest.Start(t)
	admReplySystemV2(t, srv)
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	put := func(label, body string, header ...string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/"+label, body,
			append([]string{core.HeaderReason, "label test"}, header...)...)
	}

	resp, body := put("production", `{"version":1}`)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "object", "kind") != "prompt_labels" ||
		at(decode(t, body), "change", "reason") != "label test" || at(decode(t, body), "warnings") != nil {
		t.Fatalf("move production: %d %s", resp.StatusCode, body)
	}
	resp, body = put("production", `{"version":9}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = put("staging", `{"version":9}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	for _, label := range []string{"latest", "v2", "Prod"} {
		resp, body = put(label, `{"version":1}`)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}
	for _, b := range []string{`{}`, `{"version":0}`, `{"version":1,"extra":true}`} {
		resp, body = put("staging", b)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/staging?dry_run=true", `{"version":2}`,
		core.HeaderReason, "dry")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "change", "id") != 0.0 {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	if labels := admLabels(t, srv); !sameJSON(t, labels, `{"production":1}`) {
		t.Fatalf("after the dry run, labels = %v", labels)
	}

	resp, body = put("production", `{"version":1}`)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "changed") != false || at(decode(t, body), "error", "code") != "no_change" ||
		at(decode(t, body), "error", "message") != "production already names v1" {
		t.Fatalf("the same move again: %d %s", resp.StatusCode, body)
	}

	resp, body = put("production", `{"version":2,"force":true}`, rolesAs(changeKey)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "force needs the admin role")
	if labels := admLabels(t, srv); !sameJSON(t, labels, `{"production":1}`) {
		t.Fatalf("after the refused force, labels = %v", labels)
	}

	if resp, body = put("staging", `{"version":2}`, rolesAs(changeKey)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("change key moves staging: %d %s", resp.StatusCode, body)
	}
	del := func(label string, header ...string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "DELETE", "/admin/v1/prompts/support%2Freply-system/labels/"+label, "",
			append([]string{core.HeaderReason, "label test"}, header...)...)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/prompts/support%2Freply-system/labels/staging?dry_run=true", "", core.HeaderReason, "dry")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "change", "id") != 0.0 {
		t.Fatalf("delete dry run: %d %s", resp.StatusCode, body)
	}
	if resp, body = del("staging", rolesAs(changeKey)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete staging: %d %s", resp.StatusCode, body)
	}
	if labels := admLabels(t, srv); !sameJSON(t, labels, `{"production":1}`) {
		t.Fatalf("after deleting staging, labels = %v", labels)
	}
	resp, body = del("staging")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "prompt support/reply-system has no label staging")
	if resp, body = del("production"); resp.StatusCode != http.StatusOK || at(decode(t, body), "object", "deleted") != true {
		t.Fatalf("delete the last label: %d %s", resp.StatusCode, body)
	}
	if resp, body = srv.Do(t, "GET", "/admin/v1/objects/prompt_labels/support%2Freply-system", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("after deleting the last label: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/production", `{"version":1}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	resp, body = srv.Do(t, "DELETE", "/admin/v1/prompts/support%2Freply-system/labels/production", "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	resp, body = put("production", `{"version":1}`, "Authorization", "Bearer "+rolesReadKey(t, srv))
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// TestPromptLabelRouteLocked: below admin, the label route refuses a locked prompt with 403 before it runs the
// checks, as the generic write does, so a move to a failing version answers forbidden, not check_failed, and lists
// no checks. An admin still gets the checks.
func TestPromptLabelRouteLocked(t *testing.T) {
	srv, change, _ := promoKeys(t)
	promoSettings(t, srv, `{"prompts":{"locked":["support/reply-system"]}}`)
	put := func(label, body string, header ...string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/"+label, body,
			append([]string{core.HeaderReason, "locked test", core.HeaderOnBehalf, "OPS-1"}, header...)...)
	}

	for _, label := range []string{"production", "staging"} {
		resp, body := put(label, `{"version":3}`, "Authorization", "Bearer "+change)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "prompt support/reply-system is locked; only an admin may change it or its labels")
		if at(decode(t, body), "error", "checks") != nil {
			t.Fatalf("the lock refusal of %s lists checks: %s", label, body)
		}
	}
	if got := promoLabels(t, srv, "support/reply-system"); len(got) != 1 || got["production"] != 1 {
		t.Fatalf("the refused moves wrote labels %v", got)
	}

	resp, body := put("production", `{"version":3}`)
	wantError(t, resp, body, http.StatusConflict, "check_failed", "")
	resp, body = put("production", `{"version":3,"force":true}`)
	if resp.StatusCode != http.StatusOK || promoLabels(t, srv, "support/reply-system")["production"] != 3 {
		t.Fatalf("admin forces production to v3: %d %s", resp.StatusCode, body)
	}
}

// rolesReadKey creates a read key and returns it.
func rolesReadKey(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	key, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	return key
}

// admCheckServer starts a server whose guard holds one check, which answers result and counts its runs.
func admCheckServer(t *testing.T, result core.CheckResult) (*servertest.Server, *atomic.Int64) {
	t.Helper()
	runs := &atomic.Int64{}
	check := func(context.Context, prompts.MoveInput) core.CheckResult {
		runs.Add(1)
		return result
	}
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = prompts.Wrap(p.Store, slog.New(slog.DiscardHandler), check) })
	admReplySystemV2(t, srv)
	return srv, runs
}

// TestPromptLabelRouteRunsChecks checks that the label route runs the checks on a protected label for every caller,
// refuses a failed check unless an admin forces it, and answers a failed advisory check in warnings.
func TestPromptLabelRouteRunsChecks(t *testing.T) {
	failed := core.CheckResult{Name: "always", OK: false, Message: "always fails"}
	srv, runs := admCheckServer(t, failed)
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)

	resp, body := srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/production", `{"version":1}`,
		core.HeaderReason, "ship")
	wantError(t, resp, body, http.StatusConflict, "check_failed", "")
	// The server's own checks (wire.go) run first, in the guard inside this one.
	if !sameJSON(t, at(decode(t, body), "error", "checks"), `[{"name":"render","ok":true,"message":"1 example renders"},`+
		`{"name":"variables","ok":true,"message":"new label"},{"name":"includes","ok":true,"message":"no includes"},`+
		promoEvalGateOff+`,{"name":"always","ok":false,"message":"always fails"}]`) {
		t.Fatalf("the refusal's checks: %s", body)
	}
	if labels := admLabels(t, srv); labels != nil {
		t.Fatalf("the refused move wrote labels %v", labels)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/production", `{"version":1,"force":true}`,
		core.HeaderReason, "ship anyway")
	if resp.StatusCode != http.StatusOK || !sameJSON(t, admLabels(t, srv), `{"production":1}`) {
		t.Fatalf("forced move: %d %s", resp.StatusCode, body)
	}

	before := runs.Load()
	resp, body = srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/staging", `{"version":2}`,
		core.HeaderReason, "stage", core.HeaderOnBehalf, "OPS-1", "Authorization", "Bearer "+changeKey)
	if resp.StatusCode != http.StatusOK || runs.Load() != before {
		t.Fatalf("change key moves staging: %d %s; the check ran %d times", resp.StatusCode, body, runs.Load()-before)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/production", `{"version":2}`,
		core.HeaderReason, "ship", core.HeaderOnBehalf, "OPS-1", "Authorization", "Bearer "+changeKey)
	wantError(t, resp, body, http.StatusConflict, "check_failed", "")
	if out, _, code := srv.CLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "2", "--json"); code != cli.ExitAPI ||
		!strings.Contains(out, "check_failed") {
		t.Fatalf("prompt label set on a failed check: exit %d, %s", code, out)
	}

	advisory := core.CheckResult{Name: "evals", OK: false, Message: "score fell", Advisory: true}
	srv, _ = admCheckServer(t, advisory)
	changeKey, _ = rolesNewKey(t, srv, "agent", core.RoleChange)
	resp, body = srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/production", `{"version":1}`,
		core.HeaderReason, "ship", core.HeaderOnBehalf, "OPS-1", "Authorization", "Bearer "+changeKey)
	if resp.StatusCode != http.StatusOK || !sameJSON(t, admLabels(t, srv), `{"production":1}`) ||
		!sameJSON(t, at(decode(t, body), "warnings"), `[{"name":"evals","ok":false,"message":"score fell","advisory":true}]`) {
		t.Fatalf("change key moves production past an advisory check: %d %s", resp.StatusCode, body)
	}
	srv.Env["BOBR_KEY"] = changeKey
	out := srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "2", "--reason", "ship v2", "--on-behalf-of", "OPS-1")
	if !strings.HasPrefix(out, "support/reply-system: production now names v2 (change ") || !strings.HasSuffix(out, "\nwarn: evals: score fell\n") {
		t.Fatalf("prompt label set with a warning printed %q", out)
	}
}

// TestPromptBind is acceptance step 3: binding a prompt shows in resolve and changes the config hash.
func TestPromptBind(t *testing.T) {
	srv := promptsSlice(t)
	srv.MustCLI(t, "prompt", "set", "support/reply-system", "--file", admFile(t, "reply-system.prompt.md", admStepOneFile), "--reason", "first")
	srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "1", "--reason", "ship v1")
	before := cliResolve(t, srv)

	out, errOut, code := srv.CLI(t, "prompt", "bind", "support.reply", "support/reply-system@production", "--reason", "use it")
	if code != cli.ExitOK || !strings.HasPrefix(out, "operation support.reply now binds support/reply-system@production (change ") {
		t.Fatalf("prompt bind: exit %d, stdout %q, stderr %s", code, out, errOut)
	}
	after := cliResolve(t, srv)
	if after.Prompt == nil || after.Prompt.Name != "support/reply-system" || after.Prompt.Version != 1 || after.ConfigHash == before.ConfigHash {
		t.Fatalf("resolve after the bind: %+v (before: %s)", after, before.ConfigHash)
	}

	out = srv.MustCLI(t, "prompt", "unbind", "support.reply")
	if !strings.HasPrefix(out, "operation support.reply binds no prompt (change ") {
		t.Fatalf("prompt unbind printed %q", out)
	}
	if res := cliResolve(t, srv); res.Prompt != nil || res.ConfigHash != before.ConfigHash {
		t.Fatalf("resolve after the unbind: %+v", res)
	}
	out = srv.MustCLI(t, "prompt", "unbind", "support.reply")
	if !strings.HasPrefix(out, "operation support.reply is unchanged (v") {
		t.Fatalf("the second unbind printed %q", out)
	}

	edited := strings.Replace(admStepOneFile, "answer", "reply", 1)
	srv.MustCLI(t, "prompt", "set", "support/reply-system", "--file", admFile(t, "reply-system.prompt.md", edited))
	out = srv.MustCLI(t, "prompt", "bind", "support.reply", "support/reply-system@v2")
	if !strings.HasPrefix(out, "operation support.reply now binds support/reply-system@v2 (change ") {
		t.Fatalf("bind @v2 printed %q", out)
	}
	if res := cliResolve(t, srv); res.Prompt == nil || res.Prompt.Version != 2 {
		t.Fatalf("resolve after the bind to v2: %+v", res)
	}
	out = srv.MustCLI(t, "prompt", "bind", "support.reply", "support/reply-system@v2", "--dry-run")
	if !strings.HasPrefix(out, "operation support.reply is unchanged (v") {
		t.Fatalf("the same bind printed %q", out)
	}

	for _, ref := range []string{"support/nope", "support/reply-system@staging", "support/reply-system@v9"} {
		if v, code := admJSON(t, srv, "prompt", "bind", "support.reply", ref); code != cli.ExitAPI || at(v, "error", "code") != "invalid" {
			t.Errorf("bind %s: exit %d, %v; want 5 and invalid", ref, code, v)
		}
	}
	for _, ref := range []string{"Support/Nope", "support/a@", "support/a@v0", "support/a@Prod"} {
		if _, _, code := srv.CLI(t, "prompt", "bind", "support.reply", ref); code != cli.ExitUsage {
			t.Errorf("bind %s: exit %d, want %d", ref, code, cli.ExitUsage)
		}
	}
	if v, code := admJSON(t, srv, "prompt", "bind", "support.nope", "support/reply-system"); code != cli.ExitAPI || at(v, "error", "code") != "not_found" {
		t.Errorf("bind on a missing operation: exit %d, %v", code, v)
	}
}

// TestPromptBindVariantAndType checks a variant's binding, a missing variant, a non-chat operation and the version
// check of the bind route.
func TestPromptBindVariantAndType(t *testing.T) {
	srv := promptsSlice(t)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Fa", `{"spec":{"type":"text","text":"Hi {{name}}"}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Fa", `{"spec":{"labels":{"production":1}}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/operation/support.ab",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[{"name":"a","weight":50},{"name":"b","weight":50}]}}`)

	out := srv.MustCLI(t, "prompt", "bind", "support.ab", "support/a", "--variant", "b")
	if !strings.HasPrefix(out, "operation support.ab now binds support/a@production (variant b) (change ") {
		t.Fatalf("bind --variant b printed %q", out)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/operation/support.ab", "")
	if resp.StatusCode != http.StatusOK || !sameJSON(t, at(decode(t, body), "spec", "variants"),
		`[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"prompt":{"name":"support/a"}}}]`) ||
		at(decode(t, body), "spec", "settings", "prompt") != nil {
		t.Fatalf("support.ab after the bind: %d %s", resp.StatusCode, body)
	}
	if v, code := admJSON(t, srv, "prompt", "bind", "support.ab", "support/a", "--variant", "c"); code != cli.ExitAPI ||
		!strings.Contains(at(v, "error", "message").(string), "has no variant c") {
		t.Errorf("bind --variant c: exit %d, %v", code, v)
	}
	out = srv.MustCLI(t, "prompt", "unbind", "support.ab", "--variant", "b")
	if !strings.HasPrefix(out, "operation support.ab binds no prompt (variant b) (change ") {
		t.Fatalf("unbind --variant b printed %q", out)
	}

	srv.MustCLI(t, "model", "add", "embed-1", "--tier", "fake-a", "--type", "embedding", "--price-input", "0.1")
	srv.MustCLI(t, "op", "add", "support.embed", "--group", "support", "--type", "embedding", "--model", "embed-1")
	if v, code := admJSON(t, srv, "prompt", "bind", "support.embed", "support/a"); code != cli.ExitAPI ||
		!strings.Contains(at(v, "error", "message").(string), "only a chat operation takes a prompt") {
		t.Errorf("bind on an embedding operation: exit %d, %v", code, v)
	}
	if _, errOut, code := srv.CLI(t, "prompt", "unbind", "support.embed"); code != cli.ExitOK {
		t.Errorf("unbind on an embedding operation: exit %d, %s", code, errOut)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/operations/support.reply/prompt",
		`{"prompt":{"name":"support/a"},"expected_version":99}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	for _, b := range []string{`{}`, `{"prompt":{"name":"support/a","extra":1}}`, `{"prompt":"support/a"}`} {
		resp, body = srv.Do(t, "PUT", "/admin/v1/operations/support.reply/prompt", b, core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/operations/support.reply/prompt", `{"prompt":null}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	// A change key binds through the guard, with its role on the write.
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	resp, body = srv.Do(t, "PUT", "/admin/v1/operations/support.reply/prompt", `{"prompt":{"name":"support/a"}}`,
		core.HeaderReason, "bind", core.HeaderOnBehalf, "OPS-1", "Authorization", "Bearer "+changeKey)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "change", "actor") != "agent" {
		t.Fatalf("change key binds: %d %s", resp.StatusCode, body)
	}
}

// TestPromptList checks the list route's summaries, filters and full form, and bobr prompt list.
func TestPromptList(t *testing.T) {
	srv := promptsSlice(t)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Fa", `{"spec":{"type":"text","text":"Hi {{name}}","tags":["x"],"description":"The Alpha prompt"}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Fa", `{"spec":{"type":"text","text":"Hello {{name}}","tags":["x"],"description":"The Alpha prompt"}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Fa", `{"spec":{"labels":{"production":1}}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/other%2Fb", `{"spec":{"type":"text","text":"Bye"}}`)
	srv.MustCLI(t, "prompt", "bind", "support.reply", "support/a")

	list := func(query string) []any {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/prompts"+query, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("list %s: %d %s", query, resp.StatusCode, body)
		}
		ps, ok := at(decode(t, body), "prompts").([]any)
		if !ok {
			t.Fatalf("list %s: %s", query, body)
		}
		return ps
	}
	names := func(ps []any) []string {
		var out []string
		for _, p := range ps {
			out = append(out, at(p, "name").(string))
		}
		return out
	}

	all := list("")
	if got := names(all); len(got) != 2 || got[0] != "other/b" || got[1] != "support/a" {
		t.Fatalf("list: %v", got)
	}
	a := all[1]
	if at(a, "newest_version") != 2.0 || at(a, "type") != "text" || !sameJSON(t, at(a, "labels"), `{"production":1}`) ||
		!sameJSON(t, at(a, "bindings"), `[{"kind":"operation","name":"support.reply"}]`) || !sameJSON(t, at(a, "tags"), `["x"]`) ||
		at(a, "description") != "The Alpha prompt" || at(a, "updated_by") == nil || at(a, "updated_at") == nil ||
		at(a, "spec") != nil || at(a, "version") != nil {
		t.Fatalf("support/a's summary: %v", a)
	}
	if b := all[0]; !sameJSON(t, at(b, "labels"), `{}`) || !sameJSON(t, at(b, "bindings"), `[]`) {
		t.Fatalf("other/b's summary: %v", b)
	}
	for _, q := range []string{"?prefix=support/", "?label=production", "?tag=x", "?q=A", "?q=ALPHA"} {
		if got := names(list(q)); len(got) != 1 || got[0] != "support/a" {
			t.Errorf("list %s: %v, want support/a", q, got)
		}
	}
	if got := list("?prefix=none/"); len(got) != 0 {
		t.Errorf("list ?prefix=none/: %v", got)
	}

	full := list("?full=true")
	if at(full[1], "version") != 2.0 || at(full[1], "spec", "text") != "Hello {{name}}" || at(full[0], "spec", "text") != "Bye" {
		t.Fatalf("list ?full=true: %v", full)
	}
	labeled := list("?full=true&label=production")
	if len(labeled) != 1 || at(labeled[0], "version") != 1.0 || at(labeled[0], "spec", "text") != "Hi {{name}}" {
		t.Fatalf("list ?full=true&label=production: %v", labeled)
	}
	// latest keeps every prompt, and with full=true gives each one's newest version.
	if got := names(list("?label=latest")); len(got) != 2 {
		t.Errorf("list ?label=latest: %v, want both prompts", got)
	}
	latest := list("?full=true&label=latest")
	if len(latest) != 2 || at(latest[1], "version") != 2.0 || at(latest[1], "spec", "text") != "Hello {{name}}" ||
		at(latest[0], "version") != 1.0 || at(latest[0], "spec", "text") != "Bye" {
		t.Fatalf("list ?full=true&label=latest: %v", latest)
	}

	out := srv.MustCLI(t, "prompt", "list")
	if !strings.Contains(out, "other/b") || !strings.Contains(out, "support/a") || !strings.Contains(out, "production=1") ||
		!strings.Contains(out, "operation support.reply") || !strings.HasPrefix(out, "NAME") {
		t.Fatalf("prompt list printed:\n%s", out)
	}
	if out = srv.MustCLI(t, "prompt", "list", "--prefix", "none/"); out != "no prompts\n" {
		t.Fatalf("prompt list --prefix none/ printed %q", out)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/prompts?full=maybe", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "full must be true or false")

	// Prompt text is configuration every read key reads.
	srv.Env["BOBR_KEY"] = rolesReadKey(t, srv)
	if out = srv.MustCLI(t, "prompt", "list"); !strings.Contains(out, "support/a") {
		t.Fatalf("prompt list with a read key printed:\n%s", out)
	}
	if out = srv.MustCLI(t, "prompt", "show", "support/a"); !strings.Contains(out, "Hello {{name}}") {
		t.Fatalf("prompt show with a read key printed:\n%s", out)
	}
}
