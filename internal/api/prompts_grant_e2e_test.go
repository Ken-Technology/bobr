// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The grant prompts:<entry>: a key below admin writes the prompts the entry covers, locked ones included, through
// the push, the prompt write and the label move, and nothing else.

// grantStart starts promoStart's server (support/reply-system v1 to v3, production on v1), locks support/ and legal/,
// and makes three keys: sync (call, prompts:support/), agent (change, prompts:support/) and plain (change, no grant).
func grantStart(t *testing.T) (srv *servertest.Server, sync, agent, plain string) {
	t.Helper()
	srv = promoStart(t)
	promoSettings(t, srv, `{"prompts":{"locked":["support/","legal/"]}}`)
	sync = tbNewKey(t, srv, `{"name":"support-sync","role":"call","grants":["prompts:support/"]}`)
	agent = tbNewKey(t, srv, `{"name":"support-agent","role":"change","grants":["prompts:support/"]}`)
	plain = tbNewKey(t, srv, `{"name":"plain-agent","role":"change"}`)
	return srv, sync, agent, plain
}

// grantFiles writes files (a path under the folder to its text) into a new folder and returns the folder.
func grantFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, text := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// grantVersion returns the live version of prompt name, 0 when it does not exist.
func grantVersion(t *testing.T, srv *servertest.Server, name string) float64 {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/prompt/"+strings.ReplaceAll(name, "/", "%2F"), "")
	switch resp.StatusCode {
	case http.StatusNotFound:
		return 0
	case http.StatusOK:
		v, _ := decode(t, body)["version"].(float64)
		return v
	}
	t.Fatalf("get prompt %s: %d %s", name, resp.StatusCode, body)
	return 0
}

// A call key with prompts:support/ pushes, sets and labels locked prompts under support/; the grant on a change key
// covers them too; a change key without it is still refused.
func TestPromptsGrantWritesLocked(t *testing.T) {
	srv, sync, agent, plain := grantStart(t)
	dir := grantFiles(t, map[string]string{"tone.txt": "Be warm and short.\n"})

	out, errOut, code := cliAs(t, srv, sync, "prompt", "push", "--dir", dir, "--prefix", "support/", "--reason", "deploy 1")
	promoWant(t, "grant key pushes a locked prompt", out, errOut, code, cli.ExitOK)
	if !strings.Contains(out, "created support/tone v1") {
		t.Fatalf("first push: %q", out)
	}
	out, errOut, code = cliAs(t, srv, sync, "prompt", "push", "--dir", dir, "--prefix", "support/", "--reason", "deploy 2")
	promoWant(t, "grant key pushes it again", out, errOut, code, cli.ExitOK)
	if !strings.Contains(out, "unchanged support/tone v1") {
		t.Fatalf("second push: %q", out)
	}

	out, errOut, code = cliAs(t, srv, sync, "prompt", "set", "support/tone", "--text", "Be warm.", "--reason", "tone v2")
	promoWant(t, "grant key sets a locked prompt", out, errOut, code, cli.ExitOK)
	out, errOut, code = cliAs(t, srv, sync, "prompt", "label", "set", "support/reply-system", "staging", "--version", "2", "--reason", "stage v2")
	promoWant(t, "grant key moves a locked prompt's label", out, errOut, code, cli.ExitOK)
	if got := promoLabels(t, srv, "support/reply-system"); got["staging"] != 2 || got["production"] != 1 {
		t.Fatalf("labels after the move: %v", got)
	}

	out, errOut, code = cliAs(t, srv, agent, "prompt", "set", "support/tone", "--text", "Be kind.", "--reason", "tone v3")
	promoWant(t, "change key with the grant sets a locked prompt", out, errOut, code, cli.ExitOK)
	if v := grantVersion(t, srv, "support/tone"); v != 3 {
		t.Fatalf("support/tone at v%v, want v3", v)
	}

	out, errOut, code = cliAs(t, srv, plain, "prompt", "push", "--dir", dir, "--prefix", "support/", "--reason", "x")
	promoWant(t, "change key without the grant pushes a locked prompt", out, errOut, code, cli.ExitAPI, "forbidden",
		"prompt support/tone is locked; only an admin may change it or its labels")
}

// A push holding one prompt the grant does not cover writes nothing. On a change key the grant adds only what it
// covers: a locked prompt outside it is refused, and the whole push with it.
func TestPromptsGrantPushOutside(t *testing.T) {
	srv, sync, agent, _ := grantStart(t)
	dir := grantFiles(t, map[string]string{"support/a.txt": "In.\n", "billing/a.txt": "Out.\n"})
	out, errOut, code := cliAs(t, srv, sync, "prompt", "push", "--dir", dir, "--reason", "x")
	promoWant(t, "grant key pushes one prompt outside", out, errOut, code, cli.ExitAPI, "forbidden",
		"prompt billing/a is outside this key's prompts grants; writing it needs the change role")
	if grantVersion(t, srv, "support/a") != 0 || grantVersion(t, srv, "billing/a") != 0 {
		t.Fatal("a refused push wrote a prompt")
	}

	dir = grantFiles(t, map[string]string{"support/b.txt": "In.\n", "legal/b.txt": "Locked elsewhere.\n"})
	out, errOut, code = cliAs(t, srv, agent, "prompt", "push", "--dir", dir, "--reason", "x")
	promoWant(t, "change key with the grant pushes a locked prompt outside it", out, errOut, code, cli.ExitAPI, "forbidden",
		"prompt legal/b is locked; only an admin may change it or its labels")
	if grantVersion(t, srv, "support/b") != 0 {
		t.Fatal("a refused push wrote support/b")
	}
}

// A delete, a revert, a prune, a forced push, another prompt and a settings write stay as the key's role allows.
func TestPromptsGrantLimits(t *testing.T) {
	srv, sync, agent, _ := grantStart(t)
	dir := grantFiles(t, map[string]string{"tone.txt": "Be warm.\n"})
	out, errOut, code := cliAs(t, srv, sync, "prompt", "push", "--dir", dir, "--prefix", "support/", "--reason", "v1")
	promoWant(t, "grant key pushes", out, errOut, code, cli.ExitOK)
	srv.MustCLI(t, "prompt", "set", "support/tone", "--text", "Be warm and short.", "--reason", "admin v2")

	push := func(extra ...string) []string {
		return append([]string{"prompt", "push", "--dir", dir, "--prefix", "support/", "--reason", "x"}, extra...)
	}
	for _, c := range []struct {
		what, key string
		args      []string
		want      string
	}{
		{"call key deletes", sync, []string{"delete", "prompt", "support/tone", "--reason", "x"}, "needs the change role; the caller has call"},
		{"change key deletes", agent, []string{"delete", "prompt", "support/tone", "--reason", "x"}, "prompt support/tone is locked"},
		{"call key reverts", sync, []string{"revert", "prompt", "support/tone", "--reason", "x"}, "needs the change role; the caller has call"},
		{"change key reverts", agent, []string{"revert", "prompt", "support/tone", "--reason", "x"}, "prompt support/tone is locked"},
		{"call key prunes", sync, push("--prune"), "a prompts grant does not cover a prune: deleting prompts needs the change role"},
		{"change key prunes", agent, push("--prune"), "prompt support/reply-system is locked"},
		{"call key forces", sync, push("--force"), "force needs an admin key"},
		{"call key sets another prompt", sync, []string{"prompt", "set", "billing/a", "--text", "x", "--reason", "x"}, "needs the change role; the caller has call"},
		{"call key writes settings", sync, []string{"set", "settings", "project", "--patch", `{"prompts":{"locked":["legal/"]}}`, "--reason", "x"}, "needs the change role; the caller has call"},
	} {
		out, errOut, code := cliAs(t, srv, c.key, c.args...)
		promoWant(t, c.what, out, errOut, code, cli.ExitAPI, "forbidden", c.want)
	}
	for _, c := range []struct{ key, want string }{
		{sync, "needs the change role; the caller has call"},
		{agent, "prompt support/reply-system is locked; only an admin may change it or its labels"},
	} {
		resp, got := srv.Do(t, "DELETE", "/admin/v1/prompts/support%2Freply-system/labels/production", "",
			"Authorization", "Bearer "+c.key, core.HeaderReason, "x", core.HeaderOnBehalf, "OPS-1")
		wantError(t, resp, got, http.StatusForbidden, "forbidden", c.want)
	}
	if v := grantVersion(t, srv, "support/tone"); v != 2 {
		t.Fatalf("support/tone at v%v after the refusals, want v2", v)
	}
	if v := grantVersion(t, srv, "support/reply-system"); v != 3 {
		t.Fatalf("support/reply-system at v%v after the refusals, want v3", v)
	}
	if got := promoLabels(t, srv, "support/reply-system"); got["production"] != 1 {
		t.Fatalf("labels after the refusals: %v", got)
	}
}

// A key bound to a tenant cannot use the grant: the prompt routes stay closed to it.
func TestPromptsGrantBoundKey(t *testing.T) {
	srv, _, _, _ := grantStart(t)
	bound := tbNewKey(t, srv, `{"name":"bound-sync","role":"call","tenant":"acme","grants":["prompts:support/"]}`)
	body := `{"prompts":[{"name":"support/tone","spec":{"type":"text","text":"Hi"}}]}`
	resp, got := srv.Do(t, "POST", "/admin/v1/prompts/push", body, "Authorization", "Bearer "+bound, core.HeaderReason, "x")
	wantError(t, resp, got, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")
	resp, got = srv.Do(t, "PUT", "/admin/v1/objects/prompt/support%2Ftone", `{"spec":{"type":"text","text":"Hi"}}`,
		"Authorization", "Bearer "+bound, core.HeaderReason, "x")
	wantError(t, resp, got, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")
	resp, got = srv.Do(t, "PUT", "/admin/v1/prompts/support%2Freply-system/labels/staging", `{"version":2}`,
		"Authorization", "Bearer "+bound, core.HeaderReason, "x")
	wantError(t, resp, got, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")
	if grantVersion(t, srv, "support/tone") != 0 {
		t.Fatal("a bound key wrote support/tone")
	}
}
