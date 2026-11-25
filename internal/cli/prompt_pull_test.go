// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptfile"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// pulled reads one pulled file.
func pulled(t *testing.T, path string) promptfile.File {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := promptfile.Parse(path, data)
	if err != nil {
		t.Fatalf("%s: %v\n%s", path, err, data)
	}
	return f
}

// pullLabel moves label of name to version.
func pullLabel(t *testing.T, srv *servertest.Server, name, label string, version string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/prompts/"+strings.ReplaceAll(name, "/", "%2F")+"/labels/"+label, `{"version":`+version+`}`,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("label %s %s: %d %s", name, label, resp.StatusCode, body)
	}
}

// TestPromptPull is acceptance step 16's pull part.
func TestPromptPull(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "prompt", "set", "support/reply-system", "--text", "You answer for Acme.", "--reason", "r")
	srv.MustCLI(t, "prompt", "set", "support/reply-system", "--text", "You answer for Acme, {{customer_name}}.\n", "--reason", "r")
	pullLabel(t, srv, "support/reply-system", "staging", "2")
	d := filepath.Join(t.TempDir(), "prompts")
	path := filepath.Join(d, "support", "reply-system.prompt.md")
	wantCLI(t, srv, 0, "wrote "+path+" (v2)\n", "prompt", "pull", "--dir", d)
	f := pulled(t, path)
	if f.Name != "support/reply-system" || f.Version != 2 || !slices.Equal(f.Labels, []string{"staging"}) ||
		f.Spec.Text != "You answer for Acme, {{customer_name}}.\n" {
		t.Fatalf("pulled file: %+v", f)
	}
	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), "---\nname: support/reply-system\nversion: 2\nlabels:\n") {
		t.Fatalf("pulled file:\n%s", data)
	}
	wantCLI(t, srv, 0, "unchanged support/reply-system v2\n", "prompt", "push", "--dir", d, "--reason", "x")

	out, _ := wantCLI(t, srv, 0, "-", "prompt", "pull", "--dir", d, "--json")
	var v struct {
		Files []struct {
			Name    string `json:"name"`
			Version int64  `json:"version"`
			Path    string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || len(v.Files) != 1 || v.Files[0].Path != path || v.Files[0].Version != 2 {
		t.Fatalf("--json: %v %s", err, out)
	}
	wantCLI(t, srv, 0, "no prompts\n", "prompt", "pull", "--dir", d, "--prefix", "none/")
	wantCLI(t, srv, 2, "", "prompt", "pull")
	wantCLI(t, srv, 2, "", "prompt", "pull", "--dir", d, "--label", "Nope")
}

func TestPromptPullLabelPrefix(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "prompt", "set", "support/a", "--text", "A one", "--reason", "r")
	srv.MustCLI(t, "prompt", "set", "support/a", "--text", "A two", "--reason", "r")
	srv.MustCLI(t, "prompt", "set", "support/b", "--text", "B one", "--reason", "r")
	srv.MustCLI(t, "prompt", "set", "other/c", "--text", "C one", "--reason", "r")
	pullLabel(t, srv, "support/a", "production", "1")
	pullLabel(t, srv, "support/a", "staging", "2")
	pullLabel(t, srv, "other/c", "production", "1")
	d := t.TempDir()
	path := filepath.Join(d, "support", "a.prompt.md")
	wantCLI(t, srv, 0, "wrote "+path+" (v1)\n", "prompt", "pull", "--dir", d, "--label", "production", "--prefix", "support/")
	if f := pulled(t, path); f.Version != 1 || f.Spec.Text != "A one" || !slices.Equal(f.Labels, []string{"production"}) {
		t.Fatalf("pulled file: %+v", f)
	}
	for _, p := range []string{"support/b.prompt.md", "other"} {
		if _, err := os.Stat(filepath.Join(d, p)); !os.IsNotExist(err) {
			t.Errorf("%s was written: %v", p, err)
		}
	}
}

// TestPromptPullCopy is acceptance step 22's copy part: pull production from one bobr, push to another.
func TestPromptPullCopy(t *testing.T) {
	one := servertest.Start(t)
	src := t.TempDir()
	promptFiles(t, src, map[string]string{
		"support/reply-system.prompt.md": "---\nlabels: [production]\nvariables:\n  - name: customer_name\n---\nYou answer for Acme. The customer is {{customer_name}}.\n",
		"support/tone.txt":               "Be brief and kind.\n",
		"support/sign-off.txt":           "Thanks, {{agent}}\n",
		"other/x.txt":                    "Not copied\n",
	})
	one.MustCLI(t, "prompt", "push", "--dir", src, "--reason", "start")
	one.MustCLI(t, "prompt", "set", "support/tone", "--text", "Be brief, kind and clear.\n", "--reason", "edit")
	pullLabel(t, one, "support/tone", "production", "2")
	pullLabel(t, one, "support/sign-off", "production", "1")
	pullLabel(t, one, "other/x", "production", "1")

	p := t.TempDir()
	out := one.MustCLI(t, "prompt", "pull", "--dir", p, "--label", "production", "--prefix", "support/")
	if strings.Count(out, "wrote ") != 3 {
		t.Fatalf("pull:\n%s", out)
	}

	two := servertest.Start(t)
	got := two.MustCLI(t, "prompt", "push", "--dir", p, "--reason", "copy")
	want := "created support/reply-system v1\n  label production -> v1\ncreated support/sign-off v1\n  label production -> v1\n" +
		"created support/tone v1\n  label production -> v1\n"
	if got != want {
		t.Fatalf("push to the second bobr:\n%s\nwant\n%s", got, want)
	}
	for _, name := range []string{"support/reply-system", "support/sign-off", "support/tone"} {
		a, b := promptShow(t, one, name, "--label", "production"), promptShow(t, two, name, "--label", "production")
		if b.Version != 1 || a.Spec.Text != b.Spec.Text || !slices.Equal(b.Labels, []string{"production"}) {
			t.Errorf("%s: one v%d %q, two v%d %q %v", name, a.Version, a.Spec.Text, b.Version, b.Spec.Text, b.Labels)
		}
	}
	if _, _, code := two.CLI(t, "prompt", "show", "other/x"); code != 5 {
		t.Fatalf("other/x was copied: exit %d", code)
	}
}

// pullFake answers GET /admin/v1/prompts with body, and 404 to anything else.
func pullFake(t *testing.T, body string) map[string]string {
	t.Helper()
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/admin/v1/prompts" || r.URL.Query().Get("full") != "true" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(fake.Close)
	return map[string]string{"HOME": t.TempDir(), "BOBR_URL": fake.URL, "BOBR_KEY": "bobr_k"}
}

// TestPromptPullStaysInside is security rule 5: pull writes only inside its folder.
func TestPromptPullStaysInside(t *testing.T) {
	for _, name := range []string{"../escape", "a/../../escape", "/escape", "a//b"} {
		parent := t.TempDir()
		d := filepath.Join(parent, "prompts")
		body := `{"prompts":[{"name":"ok/first","labels":{},"version":1,"spec":{"type":"text","text":"fine"}},` +
			`{"name":"` + name + `","labels":{},"version":1,"spec":{"type":"text","text":"x"}}]}`
		out, errOut, code := run(pullFake(t, body), "", "prompt", "pull", "--dir", d)
		if code != 1 || !strings.Contains(errOut, name) {
			t.Errorf("%s: exit %d\nstdout: %s\nstderr: %s", name, code, out, errOut)
		}
		var found []string
		_ = filepath.Walk(parent, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				found = append(found, p)
			}
			return nil
		})
		if len(found) != 0 {
			t.Errorf("%s: files written: %v", name, found)
		}
	}
}

func TestPromptPullWriteFails(t *testing.T) {
	env := pullFake(t, `{"prompts":[{"name":"a","labels":{},"version":1,"spec":{"type":"text","text":"x"}}]}`)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := run(env, "", "prompt", "pull", "--dir", file); code != 1 || !strings.Contains(errOut, "error: ") {
		t.Fatalf("a --dir that is a file: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	// A folder link inside --dir that leads out is not written through.
	outside := t.TempDir()
	d := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(d, "a")); err != nil {
		t.Fatal(err)
	}
	env = pullFake(t, `{"prompts":[{"name":"a/x","labels":{},"version":1,"spec":{"type":"text","text":"x"}}]}`)
	if _, errOut, code := run(env, "", "prompt", "pull", "--dir", d); code != 1 || !strings.Contains(errOut, "a/x") {
		t.Fatalf("a link out: exit %d %s", code, errOut)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("pull wrote outside its folder: %v", entries)
	}
}
