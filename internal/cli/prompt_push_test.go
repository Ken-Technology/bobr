// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bufio"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// promptFiles writes files (slash paths relative to dir) with their contents, making folders as needed.
func promptFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, data := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// promptShow is `bobr prompt show <name> --json`, decoded.
type promptShown struct {
	Version int64           `json:"version"`
	Spec    core.PromptSpec `json:"spec"`
	Labels  []string        `json:"labels"`
}

func promptShow(t *testing.T, srv *servertest.Server, name string, args ...string) promptShown {
	t.Helper()
	out := srv.MustCLI(t, append([]string{"prompt", "show", name, "--json"}, args...)...)
	var v promptShown
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return v
}

// promptKey makes a key with role and returns it.
func promptKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"`+name+`","role":"`+string(role)+`"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Key
}

// wantCLI runs bobr and checks the exit code and that stdout is want, when want is not "-".
func wantCLI(t *testing.T, srv *servertest.Server, code int, want string, args ...string) (stdout, stderr string) {
	t.Helper()
	out, errOut, got := srv.CLI(t, args...)
	if got != code {
		t.Fatalf("bobr %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), got, code, out, errOut)
	}
	if want != "-" && out != want {
		t.Fatalf("bobr %s: stdout\n%s\nwant\n%s", strings.Join(args, " "), out, want)
	}
	return out, errOut
}

const pushFileA = "---\nvariables:\n  - name: x\n---\nA {{x}}"

func TestPromptPushDir(t *testing.T) {
	srv := servertest.Start(t)
	d := t.TempDir()
	promptFiles(t, d, map[string]string{"support/a.prompt.md": pushFileA, "support/b.txt": "B {{y}}\n", "support/notes.md": "ignored"})
	wantCLI(t, srv, 0, "created support/a v1\ncreated support/b v1\n", "prompt", "push", "--dir", d, "--reason", "first")
	wantCLI(t, srv, 0, "unchanged support/a v1\nunchanged support/b v1\n", "prompt", "push", "--dir", d, "--reason", "again")
	out, _ := wantCLI(t, srv, 0, "-", "prompt", "push", "--dir", d, "--json")
	var v struct {
		Results []struct{ Name, Status string } `json:"results"`
		Changes []json.RawMessage               `json:"changes"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || len(v.Results) != 2 || v.Results[0].Status != "unchanged" || len(v.Changes) != 0 {
		t.Fatalf("--json: %v %s", err, out)
	}
	if a := promptShow(t, srv, "support/a"); a.Spec.Text != "A {{x}}" || len(a.Spec.Variables) != 1 || a.Spec.Variables[0].Name != "x" {
		t.Fatalf("support/a: %+v", a)
	}
	if b := promptShow(t, srv, "support/b"); b.Spec.Text != "B {{y}}\n" {
		t.Fatalf("support/b: %+v", b)
	}
	// With no --reason, the reason is the command line.
	changes, err := srv.Store.ListChanges(t.Context(), "demo", core.KindPrompt, "support/a", 0, 1)
	if err != nil || len(changes) != 1 || changes[0].Reason != "first" {
		t.Fatalf("the change of support/a: %+v %v", changes, err)
	}
	promptFiles(t, d, map[string]string{"support/c.txt": "C\n"})
	wantCLI(t, srv, 0, "-", "prompt", "push", "--dir", d)
	if changes, _ := srv.Store.ListChanges(t.Context(), "demo", core.KindPrompt, "support/c", 0, 1); len(changes) != 1 ||
		changes[0].Reason != "bobr prompt push --dir "+d {
		t.Fatalf("the default reason: %+v", changes)
	}
}

func TestPromptPushPrefixPrune(t *testing.T) {
	srv := servertest.Start(t)
	d := t.TempDir()
	promptFiles(t, d, map[string]string{"support/a.prompt.md": pushFileA, "support/b.txt": "B\n"})
	wantCLI(t, srv, 0, "created app/support/a v1\ncreated app/support/b v1\n", "prompt", "push", "--dir", d, "--prefix", "app/", "--reason", "r")
	wantCLI(t, srv, 0, "created other/x v1\n", "prompt", "set", "other/x", "--text", "X", "--reason", "r")
	wantCLI(t, srv, 2, "", "prompt", "push", "--dir", d, "--prune", "--reason", "r")
	wantCLI(t, srv, 2, "", "prompt", "push", "--dir", d, "--prefix", "app", "--reason", "r")
	if err := os.Remove(filepath.Join(d, "support", "b.txt")); err != nil {
		t.Fatal(err)
	}
	wantCLI(t, srv, 0, "unchanged app/support/a v1\ndeleted app/support/b\n", "prompt", "push", "--dir", d, "--prefix", "app/", "--prune", "--reason", "r")
	if _, _, code := srv.CLI(t, "prompt", "show", "app/support/b"); code != 5 {
		t.Fatalf("app/support/b still exists: exit %d", code)
	}
	promptShow(t, srv, "other/x")
}

func TestPromptPushFile(t *testing.T) {
	srv := servertest.Start(t)
	d := t.TempDir()
	promptFiles(t, d, map[string]string{"support/a.prompt.md": "---\nname: support/one\n---\nOne\n", "support/b.txt": "Bee\n"})
	wantCLI(t, srv, 0, "created support/one v1\n", "prompt", "push", "--file", filepath.Join(d, "support", "a.prompt.md"), "--reason", "r")
	wantCLI(t, srv, 0, "created b v1\n", "prompt", "push", "--file", filepath.Join(d, "support", "b.txt"), "--reason", "r")
	wantCLI(t, srv, 0, "created x/b v1\n", "prompt", "push", "--file", filepath.Join(d, "support", "b.txt"), "--prefix", "x/", "--reason", "r")
	wantCLI(t, srv, 2, "", "prompt", "push", "--file", filepath.Join(d, "support", "b.txt"), "--dir", d, "--reason", "r")
	wantCLI(t, srv, 2, "", "prompt", "push", "--reason", "r")
	wantCLI(t, srv, 2, "", "prompt", "push", "extra", "--dir", d)
}

func TestPromptPushLocalErrors(t *testing.T) {
	var hits atomic.Int64
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer fake.Close()
	env := map[string]string{"HOME": t.TempDir(), "BOBR_URL": fake.URL, "BOBR_KEY": "bobr_k"}

	dup, upper, bad := t.TempDir(), t.TempDir(), t.TempDir()
	promptFiles(t, dup, map[string]string{"a/b.txt": "one", "a/b.prompt.md": "two"})
	promptFiles(t, upper, map[string]string{"Upper.txt": "x"})
	promptFiles(t, bad, map[string]string{"a.prompt.md": "---\nnope: 1\n---\nx"})
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--dir", filepath.Join(dup, "missing")}, "missing"},
		{[]string{"--dir", dup}, "a/b.prompt.md and a/b.txt both give the name a/b"},
		{[]string{"--dir", upper}, "Upper.txt gives the name Upper, which is not a valid prompt name"},
		{[]string{"--dir", bad}, "a.prompt.md: front matter"},
		{[]string{"--file", filepath.Join(upper, "Upper.txt")}, "Upper.txt gives the name Upper"},
		{[]string{"--file", filepath.Join(upper, "none.txt")}, "none.txt"},
	} {
		out, errOut, code := run(env, "", append([]string{"prompt", "push", "--reason", "r"}, c.args...)...)
		if code != 1 || out != "" || !strings.Contains(errOut, "error: ") || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want exit 1 naming %q", c.args, code, out, errOut, c.want)
		}
	}
	out, _, code := run(env, "", "prompt", "push", "--dir", dup, "--json")
	var v struct {
		Error struct{ Code string } `json:"error"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &v) != nil || v.Error.Code != "local" {
		t.Fatalf("--json local error: exit %d %s", code, out)
	}
	if hits.Load() != 0 {
		t.Fatalf("a push that failed here sent %d requests", hits.Load())
	}
}

// TestPromptPushDryRunAndConflict is acceptance step 16's push part.
func TestPromptPushDryRunAndConflict(t *testing.T) {
	srv := servertest.Start(t)
	d := t.TempDir()
	a := filepath.Join(d, "support", "a.prompt.md")
	promptFiles(t, d, map[string]string{"support/a.prompt.md": "---\n---\none\ntwo\n"})
	wantCLI(t, srv, 0, "created support/a v1\n", "prompt", "push", "--dir", d, "--reason", "first")

	promptFiles(t, d, map[string]string{"support/a.prompt.md": "---\nversion: 1\n---\none\nthree\n"})
	out, _ := wantCLI(t, srv, 0, "-", "prompt", "push", "--dir", d, "--dry-run", "--reason", "edit")
	for _, want := range []string{"--- support/a v1\n", "+++ support/a (pushed)\n", "-two\n", "+three\n", "would be updated support/a v2\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("the dry run has no %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "\n--- ") != 0 || strings.Count(out, "--- support/a") != 1 {
		t.Errorf("the dry run holds more than one diff:\n%s", out)
	}
	if v := promptShow(t, srv, "support/a"); v.Version != 1 {
		t.Fatalf("the dry run wrote: v%d", v.Version)
	}
	wantCLI(t, srv, 0, "updated support/a v2\n", "prompt", "push", "--dir", d, "--reason", "edit")

	wantCLI(t, srv, 0, "-", "prompt", "set", "support/a", "--text", "Changed in bobr.", "--reason", "app edit")
	promptFiles(t, d, map[string]string{"support/a.prompt.md": "---\nversion: 2\n---\none\nfour\n"})
	if _, errOut := wantCLI(t, srv, 5, "", "prompt", "push", "--file", a, "--prefix", "support/", "--reason", "stale"); !strings.Contains(errOut, "conflict") {
		t.Fatalf("--file of a stale file: %s", errOut)
	}
	_, errOut := wantCLI(t, srv, 5, "", "prompt", "push", "--dir", d, "--reason", "stale")
	for _, want := range []string{"conflict", "v2", "v3", "support/a"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("the conflict does not name %q: %s", want, errOut)
		}
	}
	if v := promptShow(t, srv, "support/a"); v.Version != 3 || v.Spec.Text != "Changed in bobr." {
		t.Fatalf("a conflicting push wrote: %+v", v)
	}

	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = promptKey(t, srv, "agent", core.RoleChange)
	_, errOut = wantCLI(t, srv, 5, "", "prompt", "push", "--dir", d, "--reason", "force", "--on-behalf-of", "OPS-1", "--force")
	if !strings.Contains(errOut, "forbidden") {
		t.Fatalf("--force with a change key: %s", errOut)
	}
	srv.Env["BOBR_KEY"] = admin
	wantCLI(t, srv, 0, "updated support/a v4\n", "prompt", "push", "--dir", d, "--reason", "force", "--force")
}

// defaultsDir is the folder of example default prompts, from this package's folder.
const defaultsDir = "../../examples/prompt-defaults"

// readVars reads a .vars file: one name=value line per variable.
func readVars(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	vars := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := sc.Text(); line != "" {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				t.Fatalf("%s: %q is not name=value", path, line)
			}
			vars[k] = v
		}
	}
	return vars
}

// TestPromptDefaultsExamples is acceptance step 17: the ten example prompts become ten versions, byte for
// byte, with their variables inferred.
func TestPromptDefaultsExamples(t *testing.T) {
	srv := servertest.Start(t)
	txts, err := filepath.Glob(filepath.Join(defaultsDir, "*.txt"))
	if err != nil || len(txts) != 10 {
		t.Fatalf("%d .txt files in %s, want 10: %v", len(txts), defaultsDir, err)
	}
	out := srv.MustCLI(t, "prompt", "push", "--dir", defaultsDir, "--prefix", "defaults/", "--reason", "defaults")
	if strings.Count(out, "created defaults/") != 10 || strings.Count(out, " v1\n") != 10 {
		t.Fatalf("push:\n%s", out)
	}
	for _, txt := range txts {
		base := strings.TrimSuffix(filepath.Base(txt), ".txt")
		data, err := os.ReadFile(txt)
		if err != nil {
			t.Fatal(err)
		}
		vars := readVars(t, strings.TrimSuffix(txt, ".txt")+".vars")
		if len(vars) < 1 || len(vars) > 4 {
			t.Errorf("%s: %d variables, want 1 to 4", base, len(vars))
		}
		v := promptShow(t, srv, "defaults/"+base)
		if v.Version != 1 || v.Spec.Text != string(data) {
			t.Errorf("defaults/%s: v%d, text equal %v", base, v.Version, v.Spec.Text == string(data))
		}
		used := v.Spec.UsedVariables()
		want := slices.Sorted(maps.Keys(vars))
		slices.Sort(used)
		if !slices.Equal(used, want) {
			t.Errorf("defaults/%s: variables %v, want those of its .vars file %v", base, used, want)
		}
		for _, d := range v.Spec.Variables {
			if !d.IsRequired() {
				t.Errorf("defaults/%s: variable %s is optional", base, d.Name)
			}
		}
	}
}

// TestPromptDefaultsCheckScript runs examples/prompt-defaults/check.sh with this test binary as bobr (TestMain).
func TestPromptDefaultsCheckScript(t *testing.T) {
	script := filepath.Join(defaultsDir, "check.sh")
	if out, err := exec.Command("sh", "-n", script).CombinedOutput(); err != nil {
		t.Fatalf("sh -n %s: %v\n%s", script, err, out)
	}
	if !slices.ContainsFunc(catalog.All(), func(c catalog.Command) bool { return slices.Equal(c.Path, []string{"prompt", "render"}) }) {
		t.Skip("bobr prompt render is not a command yet (prompts task 10): check.sh needs it")
	}
	srv := servertest.Start(t)
	srv.MustCLI(t, "prompt", "push", "--dir", defaultsDir, "--prefix", "defaults/", "--reason", "defaults")
	srv.Settle(t)
	cmd := exec.Command("sh", script, "defaults/")
	cmd.Env = []string{"BOBR=" + os.Args[0], "BOBR_TEST_RUN_CLI=1", "PATH=" + os.Getenv("PATH")}
	for k, v := range srv.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "10 of 10 equal") {
		t.Fatalf("check.sh: %v\n%s", err, out)
	}
}
