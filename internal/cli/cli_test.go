// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// run runs bobr with the given environment and stdin.
func run(env map[string]string, stdin string, args ...string) (stdout, stderr string, code int) {
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{
		Args:    args,
		Getenv:  func(k string) string { return env[k] },
		Stdin:   strings.NewReader(stdin),
		Stdout:  &out,
		Stderr:  &errOut,
		Version: "1.2.3",
	})
	return out.String(), errOut.String(), code
}

func TestUsageAndLocalCommands(t *testing.T) {
	env := map[string]string{"HOME": t.TempDir()}
	for _, c := range []struct {
		args       []string
		code       int
		stdout     string // a substring stdout must hold; "" means stdout must be empty
		stderrHint string
	}{
		{nil, 2, "", "Usage: bobr"},
		{[]string{"nope"}, 2, "", `unknown command "nope"`},
		{[]string{"vendor"}, 2, "", "unknown command"},
		{[]string{"help"}, 0, "vendor key set <vendor>", ""},
		{[]string{"version"}, 0, "bobr 1.2.3", ""},
		{[]string{"version", "--json"}, 0, `"version": "1.2.3"`, ""},
		{[]string{"version", "extra"}, 2, "", "Usage: bobr version"},
		{[]string{"vendor", "add", "--help"}, 0, "--base-url string", ""},
		{[]string{"vendor", "add", "fake-a"}, 2, "", "--adapter is required"},
		{[]string{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "x", "extra"}, 2, "", "unexpected"},
		{[]string{"vendor", "add", "fake-a", "--nope"}, 2, "", "nope"},
		{[]string{"group", "add", "support", "--max-tokens", "many"}, 2, "", "max-tokens"},
		// A note of two lines fails as a header: the message says where to look.
		{[]string{"group", "add", "support", "--note", "a\nb"}, 2, "", "check --note"},
		{[]string{"group", "add", "support", "--reason", "a\nb"}, 2, "", "check --note"},
		{[]string{"op", "show"}, 2, "", "<name> is required"},
		{[]string{"init"}, 2, "", "--project is required"},
		{[]string{"serve", "now"}, 2, "", "unexpected"},
		{[]string{"serve"}, 2, "", "BOBR_DATABASE_URL is required"},
	} {
		stdout, stderr, code := run(env, "", c.args...)
		if code != c.code {
			t.Errorf("bobr %q: exit %d, want %d\nstderr: %s", c.args, code, c.code, stderr)
		}
		if c.stdout == "" && stdout != "" || !strings.Contains(stdout, c.stdout) {
			t.Errorf("bobr %q: stdout %q, want %q", c.args, stdout, c.stdout)
		}
		if !strings.Contains(stderr, c.stderrHint) {
			t.Errorf("bobr %q: stderr %q, want %q", c.args, stderr, c.stderrHint)
		}
	}
}

// TestPromptSetTextFile: prompt set --file passes the file's name, so a .txt file that starts with a --- line is a
// text prompt byte for byte, not front matter.
func TestPromptSetTextFile(t *testing.T) {
	dir := t.TempDir()
	const text = "---\n---\nHi {{name}}\n"
	for name, want := range map[string]string{"a.txt": text, "a.prompt.md": "Hi {{name}}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{"HOME": dir, "BOBR_URL": "http://127.0.0.1:9", "BOBR_KEY": "bobr_test"}
		stdout, stderr, code := run(env, "", "prompt", "set", "a", "--file", filepath.Join(dir, name), "--curl", "--json")
		var out struct{ Curl string }
		if err := json.Unmarshal([]byte(stdout), &out); code != 0 || err != nil {
			t.Fatalf("%s: exit %d, %v\nstdout: %s\nstderr: %s", name, code, err, stdout, stderr)
		}
		body, err := json.Marshal(map[string]any{"spec": core.PromptSpec{Type: "text", Text: want}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Curl, string(body)) {
			t.Errorf("%s: curl %s\nwant the body %s", name, out.Curl, body)
		}
	}
}

func TestConnection(t *testing.T) {
	srv := servertest.Start(t)

	// No key and no config file: the CLI says how to set one, and sends nothing. --curl, which sends nothing either,
	// still prints the request.
	keyless := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a command with no key sent %s %s", r.Method, r.URL.Path)
	}))
	defer keyless.Close()
	env := map[string]string{"BOBR_URL": keyless.URL, "HOME": t.TempDir()}
	_, stderr, code := run(env, "", "status")
	if code != 3 || stderr != "error: no API key: set BOBR_KEY, or run bobr init to create a project and save its key\n" {
		t.Fatalf("status with no key: exit %d, %q", code, stderr)
	}
	stdout, _, code := run(env, "", "status", "--json")
	if code != 3 || !strings.Contains(stdout, `"code": "config"`) || !strings.Contains(stdout, "no API key: set BOBR_KEY") {
		t.Fatalf("status --json with no key: exit %d, %q", code, stdout)
	}
	if stdout, _, code = run(env, "", "status", "--curl"); code != 0 || !strings.HasPrefix(stdout, "curl ") || !strings.Contains(stdout, "/admin/v1/status") {
		t.Fatalf("status --curl with no key: exit %d, %q", code, stdout)
	}
	// A local command that sends a request says it too.
	if _, stderr, code = run(env, "", "price", "set", "small-1", "--input", "1", "--output", "2"); code != 3 || !strings.Contains(stderr, "no API key") {
		t.Fatalf("price set with no key: exit %d, %q", code, stderr)
	}

	// The config file fills what the environment leaves unset.
	home := t.TempDir()
	path := filepath.Join(home, ".config", "bobr", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"url": srv.URL, "key": srv.AdminKey})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = run(map[string]string{"HOME": home}, "", "status")
	if code != 0 || !strings.Contains(stdout, "ready: true") || !strings.Contains(stdout, "project: demo") {
		t.Fatalf("status from the config file: exit %d, %q %q", code, stdout, stderr)
	}
	// BOBR_KEY wins over the file.
	_, stderr, code = run(map[string]string{"HOME": home, "BOBR_KEY": "bobr_wrong"}, "", "status")
	if code != 3 || !strings.Contains(stderr, "invalid API key") {
		t.Fatalf("status with a wrong BOBR_KEY: exit %d, %q", code, stderr)
	}
	// BOBR_URL equal to the file's URL takes the file's key.
	stdout, stderr, code = run(map[string]string{"HOME": home, "BOBR_URL": srv.URL + "/"}, "", "status")
	if code != 0 || !strings.Contains(stdout, "ready: true") {
		t.Fatalf("status with BOBR_URL equal to the file's: exit %d, %q %q", code, stdout, stderr)
	}

	// The saved key never goes to another server: BOBR_URL to it needs BOBR_KEY.
	var mu sync.Mutex
	var sent []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ready":true,"project":"other"}`))
	}))
	defer other.Close()
	_, stderr, code = run(map[string]string{"HOME": home, "BOBR_URL": other.URL}, "", "status")
	if code != 3 || !strings.Contains(stderr, "set BOBR_KEY") || strings.Contains(stderr, srv.AdminKey) {
		t.Fatalf("status with BOBR_URL to another server: exit %d, %q", code, stderr)
	}
	if _, _, code = run(map[string]string{"HOME": home, "BOBR_URL": other.URL, "BOBR_KEY": "bobr_other"}, "", "status"); code != 0 {
		t.Fatalf("status with BOBR_URL and BOBR_KEY for another server: exit %d", code)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || sent[0] != "Bearer bobr_other" {
		t.Fatalf("the other server got Authorization %q, want only BOBR_KEY's", sent)
	}

	// Nothing listens: exit 4.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := "http://" + ln.Addr().String()
	ln.Close()
	_, stderr, code = run(map[string]string{"BOBR_URL": dead, "BOBR_KEY": "x"}, "", "status")
	if code != 4 || !strings.Contains(stderr, "error: cannot reach bobr at "+dead) {
		t.Fatalf("unreachable: exit %d, %q", code, stderr)
	}
}

func TestWrites(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()

	out := srv.MustCLI(t, "group", "add", "support", "--dry-run")
	if !strings.Contains(out, "dry run: group support would be version 1; nothing was written") {
		t.Fatalf("dry run output: %q", out)
	}
	if _, err := srv.Store.GetObject(ctx, "demo", core.KindGroup, "support"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a dry run wrote the group: %v", err)
	}
	out = srv.MustCLI(t, "group", "add", "support", "--reason", "new team", "--on-behalf-of", "OPS-7", "--owner", "a@example.com")
	if !strings.HasPrefix(out, "group support is now version 1 (change ") {
		t.Fatalf("group add output: %q", out)
	}
	changes, _ := srv.Store.ListChanges(ctx, "demo", core.KindGroup, "support", 0, 0)
	if len(changes) != 1 || changes[0].Reason != "new team" || changes[0].OnBehalfOf != "OPS-7" {
		t.Fatalf("group change: %+v", changes)
	}
	_, stderr, code := srv.CLI(t, "group", "add", "support")
	if code != 5 || !strings.HasPrefix(stderr, "error: conflict: ") {
		t.Fatalf("group add twice: exit %d, %q", code, stderr)
	}

	// vendor key set reads the key from stdin; with no --note its change has no note.
	if _, stderr, code := run(srv.Env, "  sk-from-stdin\n", "vendor", "key", "set", "fake-a", "--value", "-"); code != 0 {
		t.Fatalf("vendor key set: exit %d, %q", code, stderr)
	}
	sealed, err := srv.Store.GetSecret(ctx, "demo", "fake-a")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("demo", "fake-a")); err != nil || string(plain) != "sk-from-stdin" {
		t.Fatalf("stored key: %q %v", plain, err)
	}
	changes, _ = srv.Store.ListChanges(ctx, "demo", core.KindSecret, "fake-a", 0, 0)
	if len(changes) != 1 || changes[0].Reason != "" {
		t.Fatalf("secret change: %+v", changes)
	}

	out = srv.MustCLI(t, "vendor", "key", "set", "fake-a", "--value", "x", "--dry-run")
	if out != "dry run: secret fake-a would be version 2; nothing was written\n" {
		t.Fatalf("dry run output: %q", out)
	}
	sealed, _ = srv.Store.GetSecret(ctx, "demo", "fake-a")
	if plain, _ := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("demo", "fake-a")); string(plain) != "sk-from-stdin" {
		t.Fatalf("a dry run replaced the key with %q", plain)
	}
	if out = srv.MustCLI(t, "vendor", "key", "set", "fake-a", "--value", "y", "--json"); strings.Join(strings.Fields(out), "") != `{"vendors":[]}` {
		t.Fatalf("vendor key set --json: %q", out)
	}

	// The server's validation comes back as an invalid error.
	_, stderr, code = srv.CLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", "http://127.0.0.1:9", "--header", "Authorization=x")
	if code != 5 || !strings.HasPrefix(stderr, "error: invalid:") || !strings.Contains(stderr, "headers") {
		t.Fatalf("vendor add with the key header: exit %d, %q", code, stderr)
	}
	srv.MustCLI(t, "vendor", "add", "fake-d", "--adapter", "openai", "--base-url", "http://127.0.0.1:9", "--key-header", "api-key",
		"--header", "X-Team=support")
	obj, err := srv.Store.GetObject(ctx, "demo", core.KindVendor, "fake-d")
	if err != nil {
		t.Fatal(err)
	}
	var vendor core.VendorSpec
	if err := json.Unmarshal(obj.Spec, &vendor); err != nil || vendor.KeyHeader != "api-key" || vendor.KeyRef != "fake-d" ||
		vendor.Headers["X-Team"] != "support" {
		t.Fatalf("vendor fake-d: %s %v", obj.Spec, err)
	}

	// op show prints the object and its spec.
	srv.MustCLI(t, "op", "add", "support.reply", "--group", "support", "--temperature", "0.2", "--sensitive")
	out = srv.MustCLI(t, "op", "show", "support.reply")
	if !strings.HasPrefix(out, "operation support.reply, version 1, updated by admin at ") || !strings.Contains(out, `"temperature": 0.2`) ||
		!strings.Contains(out, `"sensitive": true`) {
		t.Fatalf("op show: %q", out)
	}
	_, stderr, code = srv.CLI(t, "op", "show", "nope")
	if code != 5 || !strings.HasPrefix(stderr, "error: not_found: ") {
		t.Fatalf("op show of a missing operation: exit %d, %q", code, stderr)
	}
}

func TestInitWithBootstrapToken(t *testing.T) {
	srv := servertest.StartEmpty(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	_, stderr, code := srv.CLI(t, "init", "--project", "demo")
	if code != 3 || !strings.Contains(stderr, "error: unauthorized: creating a project needs the bootstrap token") {
		t.Fatalf("init without the token: exit %d, %q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(srv.Home, ".config", "bobr", "config.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed init wrote the config file: %v", err)
	}
	srv.Env["BOBR_BOOTSTRAP_TOKEN"] = "tok"
	out := srv.MustCLI(t, "init", "--project", "demo")
	if !strings.HasPrefix(out, "Created project demo.\nAdmin key (shown once, saved to ") || !strings.Contains(out, "\n"+core.KeyPrefix) {
		t.Fatalf("init output: %q", out)
	}
	// --force replaces the file with a second project's key.
	out = srv.MustCLI(t, "init", "--project", "other", "--force", "--json")
	var created struct{ Project, Key string }
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Project != "other" {
		t.Fatalf("init --force: %q %v", out, err)
	}
	raw, _ := os.ReadFile(filepath.Join(srv.Home, ".config", "bobr", "config.json"))
	if !strings.Contains(string(raw), created.Key) {
		t.Fatalf("config file after --force: %s", raw)
	}
}

// TestInitKeepsTheSavedURL checks that init --force with a key HTTP cannot carry still creates the project on the
// saved server, not on the default URL: init sends no key, so the key does not matter.
func TestInitKeepsTheSavedURL(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	saved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"project":"demo","key":"bobr_new"}`))
	}))
	defer saved.Close()
	home := t.TempDir()
	path := filepath.Join(home, ".config", "bobr", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"url": saved.URL, "key": "bobr_old"})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := run(map[string]string{"HOME": home, "BOBR_KEY": "bobr_a\nb"}, "", "init", "--project", "demo", "--force")
	mu.Lock()
	defer mu.Unlock()
	if code != 0 || len(paths) != 1 || paths[0] != "POST /admin/v1/projects" {
		t.Fatalf("init --force with a garbled BOBR_KEY: exit %d, the saved server got %q\n%s%s", code, paths, stdout, stderr)
	}
	var f struct{ URL, Key string }
	if raw, _ = os.ReadFile(path); json.Unmarshal(raw, &f) != nil || f.URL != saved.URL || f.Key != "bobr_new" {
		t.Fatalf("config file after init: %s", raw)
	}
}

// TestHelpReadsTheSame checks that help says one thing about --note and --reason on every write, and that a
// local command's help writes its flags the way a catalog command's does: two dashes, the kind, the help, the default.
func TestHelpReadsTheSame(t *testing.T) {
	env := map[string]string{"HOME": t.TempDir()}
	for _, args := range [][]string{{"op", "set", "--help"}, {"group", "add", "--help"}, {"price", "set", "--help"}, {"model", "cache", "set", "--help"}} {
		out, _, code := run(env, "", args...)
		if code != cli.ExitOK || strings.Contains(out, "default: the command line") || strings.Contains(out, "stored on the change (required)") ||
			!strings.Contains(out, "\n  --note string ") || !strings.Contains(out, catalog.NoteHelp) ||
			!strings.Contains(out, "\n  --reason string ") || !strings.Contains(out, "the older name of --note") {
			t.Errorf("bobr %q: exit %d\n%s", args, code, out)
		}
	}
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"price", "set", "--help"}, []string{"\n  --vendor string ", "\n  --input float ", "\n  --clear ", "\n  --json "}},
		{[]string{"price", "import", "--help"}, []string{"\n  --reason string ", "\n  --dry-run "}},
		{[]string{"ledger", "import", "--help"}, []string{"\n  --batch int ", "rows per request, 1 to 20000 (default 5000)\n"}},
	} {
		out, _, code := run(env, "", c.args...)
		if code != cli.ExitOK {
			t.Errorf("bobr %q: exit %d", c.args, code)
		}
		for _, want := range c.want {
			if !strings.Contains(out, want) {
				t.Errorf("bobr %q has no %q:\n%s", c.args, want, out)
			}
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "  -") && !strings.HasPrefix(line, "  --") {
				t.Errorf("bobr %q: a flag with one dash: %q", c.args, line)
			}
		}
	}
}
