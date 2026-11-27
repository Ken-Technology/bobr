// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doctest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The demo's scripts and compose file: examples/demo/setup.sh, scripts/demo.sh, scripts/demo-check.sh and
// deploy/compose.demo.yaml. Each script runs here with stubs in place of bobr and docker, and the ones that
// work on their checkout run from a copy, so a test never touches this checkout's .bobr-demo/ or bin/.

// stub writes an executable sh script named name into dir.
func stub(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// copyTo copies the files at rels under root into dir, at the same relative paths.
func copyTo(t *testing.T, root, dir string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// runScript runs the command in dir with env on top of this process's environment, and returns its exit
// code, stdout and stderr.
func runScript(t *testing.T, dir string, env map[string]string, name string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = withEnv(os.Environ(), env)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatalf("%s: %v", name, err)
	}
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

// When bobr init created the project but could not save its own config file, it exits 1 with the key in
// its JSON. setup.sh keeps that key, since the project cannot be created again, and does not print it.
func TestDemoSetupKeepsTheKeyOfAFailedInit(t *testing.T) {
	root := repoRoot(t)
	for _, c := range []struct {
		name, init string
		exit       int
		key        string
	}{
		{name: "key and error", exit: 0, key: "bk_kept\n", init: `{
  "project": "demo",
  "key": "bk_kept",
  "config_path": "",
  "error": {"code": "local", "message": "save /home/x/.config/bobr/config.json: permission denied"}
}`},
		{name: "error only", exit: 1, init: `{"error": {"code": "conflict", "message": "project demo exists"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin, demo := t.TempDir(), t.TempDir()
			stub(t, bin, "bobr", "case $1 in\ninit) cat <<'EOF'\n"+c.init+"\nEOF\n\texit 1 ;;\n*) cat >/dev/null ;;\nesac\n")
			code, _, stderr := runScript(t, root, map[string]string{
				"PATH":          bin + string(os.PathListSeparator) + os.Getenv("PATH"),
				"BOBR_URL":      "http://127.0.0.1:1",
				"BOBR_FAKE_URL": "http://127.0.0.1:2",
				"BOBR_DEMO_DIR": demo,
			}, "sh", "examples/demo/setup.sh")
			if code != c.exit {
				t.Fatalf("exit %d, want %d; stderr:\n%s", code, c.exit, stderr)
			}
			key, _ := os.ReadFile(filepath.Join(demo, "admin.key"))
			if string(key) != c.key {
				t.Errorf("admin.key holds %q, want %q", key, c.key)
			}
			if strings.Contains(stderr, "bk_kept") {
				t.Errorf("stderr shows the key:\n%s", stderr)
			}
		})
	}
}

// Without .bobr-demo/.env, scripts/demo.sh down still removes a stack this checkout left behind, but not
// one another checkout started under the same project name.
func TestDemoDownLeavesAnotherCheckoutsStack(t *testing.T) {
	root := repoRoot(t)
	for _, c := range []struct {
		name, ps string // ps: the working folders docker ps names, "{here}" for the copy's
		exit     int
		down     bool
	}{
		{name: "no stack", ps: "", exit: 0, down: true},
		{name: "this checkout's", ps: "{here}\n", exit: 0, down: true},
		{name: "another checkout's", ps: "{here}\n/elsewhere/bobr\n", exit: 1, down: false},
	} {
		t.Run(c.name, func(t *testing.T) {
			here, bin := t.TempDir(), t.TempDir()
			here, err := filepath.EvalSymlinks(here) // as compose names it: no symlink in the path
			if err != nil {
				t.Fatal(err)
			}
			copyTo(t, root, here, "scripts/demo.sh")
			ps, log := filepath.Join(bin, "ps.out"), filepath.Join(bin, "docker.log")
			if err := os.WriteFile(ps, []byte(strings.ReplaceAll(c.ps, "{here}", here)), 0o600); err != nil {
				t.Fatal(err)
			}
			stub(t, bin, "docker", "echo \"$*\" >>\""+log+"\"\nif [ \"$1\" = ps ]; then cat \""+ps+"\"; fi\n")
			code, _, stderr := runScript(t, here, map[string]string{
				"PATH": bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			}, "sh", "scripts/demo.sh", "down")
			if code != c.exit {
				t.Fatalf("exit %d, want %d; stderr:\n%s", code, c.exit, stderr)
			}
			calls, _ := os.ReadFile(log)
			if down := strings.Contains(string(calls), " down -v"); down != c.down {
				t.Errorf("ran compose down: %v, want %v; docker calls:\n%s", down, c.down, calls)
			}
			if !c.down && !strings.Contains(stderr, "/elsewhere/bobr") {
				t.Errorf("stderr does not name the other checkout:\n%s", stderr)
			}
		})
	}
}

// A rules variable in the caller's environment does not skip the check that examples/demo/fake-rules.json
// is what --write writes: only DEMO_RULES picks other rules. The script runs from a copy that has no
// bin/fakevendor and no Go to build one, so it stops after the checks of the data and the rules file.
func TestDemoCheckIgnoresARulesVariable(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("scripts/demo-check.sh needs jq")
	}
	root := repoRoot(t)
	here := t.TempDir()
	copyTo(t, root, here, "scripts/demo-check.sh", "examples/demo/triage.jsonl", "examples/demo/fake-rules.json")
	_, stdout, stderr := runScript(t, here, map[string]string{"rules": filepath.Join(here, "no-such-rules.json"), "DEMO_RULES": ""},
		"sh", "scripts/demo-check.sh")
	if want := "ok   examples/demo/fake-rules.json is what scripts/demo-check.sh --write writes"; !strings.Contains(stdout, want) {
		t.Errorf("stdout has no line %q:\n%s\nstderr:\n%s", want, stdout, stderr)
	}
}

// The fake vendor runs as the same host user as the demo setup, so it reads examples/demo in a checkout
// that other users may not read.
func TestDemoComposeRunsTheFakeVendorAsTheReader(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "deploy", "compose.demo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Services map[string]struct {
			User string `yaml:"user"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	setup, fake := f.Services["demo-setup"].User, f.Services["fake-vendor"].User
	if setup != "${DEMO_UID}:${DEMO_GID}" || fake != setup {
		t.Errorf("fake-vendor runs as %q and demo-setup as %q; want both ${DEMO_UID}:${DEMO_GID}", fake, setup)
	}
}
