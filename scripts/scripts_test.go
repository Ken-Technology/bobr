// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package scripts holds the tests of the shell scripts in this folder. Each
// script works on the repo it sits in, so a test copies it into a temporary
// repo, writes the files it reads there, and runs it with sh.
package scripts

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// repo makes a temporary repo that holds files (path from the root: content)
// and a copy of each named script in its scripts folder, and returns its root.
func repo(t *testing.T, files map[string]string, scripts ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, s := range scripts {
		b, err := os.ReadFile(s)
		if err != nil {
			t.Fatal(err)
		}
		files["scripts/"+s] = string(b)
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// run runs root/scripts/<script> with sh, the environment plus env, and
// returns its output and exit code.
func run(t *testing.T, root, script string, env ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", filepath.Join(root, "scripts", script))
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	t.Fatalf("%s: %v", script, err)
	return "", 0
}

func TestCheckOpenAPIEnums(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec string // "" leaves api/openapi.yaml out
		code int
		line string // a line the output names
	}{
		{"block style", "kind:\n  enum:\n    - vendor\n    - model\n", 0, ""},
		{"flow style", "kind:\n  enum: [vendor, model]\n", 1, "2:  enum: [vendor, model]"},
		{"no space", "kind:\n  enum:[vendor]\n", 1, "2:  enum:[vendor]"},
		{"two spaces", "kind:\n  enum:  [vendor]\n", 1, "2:  enum:  [vendor]"},
		{"on the next line", "kind:\n  enum:\n    [vendor, model]\n", 1, "3:    [vendor, model]"},
		{"a block list of lists", "kind:\n  enum:\n    - [vendor]\n", 0, ""},
		{"no file", "", 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{}
			if tc.spec != "" {
				files["api/openapi.yaml"] = tc.spec
			}
			out, code := run(t, repo(t, files, "check-openapi-enums.sh"), "check-openapi-enums.sh")
			if code != tc.code || !strings.Contains(out, tc.line) {
				t.Errorf("exit %d, want %d, with a line %q; output:\n%s", code, tc.code, tc.line, out)
			}
		})
	}
}

func TestCheckWorkflowRunners(t *testing.T) {
	const guard = "github.event.pull_request && github.event.pull_request.head.repo.full_name != github.repository && 'ubuntu-latest' ||"
	for _, tc := range []struct {
		name, runsOn string
		code         int
	}{
		{"the guard", "${{ " + guard + " fromJSON(vars.BOBR_CI_RUNNER || '\"ubuntu-latest\"') }}", 0},
		// A pull request whose fork was deleted has no head repo, so .fork is
		// empty and the job would go to the runner the variable names.
		{"the fork flag", "${{ github.event.pull_request.head.repo.fork && 'ubuntu-latest' || fromJSON(vars.BOBR_CI_RUNNER || '\"ubuntu-latest\"') }}", 1},
		{"a hosted runner", "ubuntu-latest", 0},
		{"a hosted runner and a comment", "ubuntu-latest # hosted", 0},
		{"another label", "ubuntu-latest-big", 1},
		{"the variable alone", "${{ fromJSON(vars.BOBR_CI_RUNNER || '\"ubuntu-latest\"') }}", 1},
		{"self-hosted", "[self-hosted]", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wf := "jobs:\n  a:\n    runs-on: " + tc.runsOn + "\n    steps: []\n"
			root := repo(t, map[string]string{".github/workflows/ci.yml": wf}, "check-workflow-runners.sh")
			out, code := run(t, root, "check-workflow-runners.sh")
			if code != tc.code {
				t.Errorf("exit %d, want %d; output:\n%s", code, tc.code, out)
			}
		})
	}
}

// The release-web job runs npm code. On a runner that keeps its files between
// jobs it could leave a Go toolchain behind that the release job, which signs
// and attests, would build with, so it always runs on a fresh hosted runner.
func TestReleaseWebRunsOnAHostedRunner(t *testing.T) {
	b, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			RunsOn string `yaml:"runs-on"`
		}
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	if got := wf.Jobs["release-web"].RunsOn; got != "ubuntu-latest" {
		t.Errorf("release-web runs on %q, want ubuntu-latest", got)
	}
}

// A component line with an empty field shifts the fields after it: read takes
// the tabs between them as one. The notices then named the component's folder
// as its license and gave the repo's own LICENSE as its text.
func TestThirdPartyNoticesEmptyField(t *testing.T) {
	bootstrap, err := filepath.Abs("bootstrap-go.sh")
	if err != nil {
		t.Fatal(err)
	}
	const mit = "Permission is hereby granted, free of charge, to any person obtaining a copy.\n"
	for _, tc := range []struct {
		name, version string
		code          int
		want          string // in THIRD_PARTY_NOTICES, or in the output when code is not 0
	}{
		{"every field", "1.3.0", 0, "Component: left-pad\nVersion: 1.3.0\nLicense: MIT\n"},
		{"an empty version", "", 1, "has no folder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := repo(t, map[string]string{
				"go.mod":                  "module example.com/notices\n\ngo 1.22\n",
				"cmd/bobr/main.go":        "package main\n\nfunc main() {}\n",
				"LICENSE":                 "the repo's own license\n",
				"web/package.json":        "{}\n",
				"pkg/LICENSE":             mit,
				"scripts/bootstrap-go.sh": "#!/bin/sh\nexec '" + bootstrap + "'\n",
				// pnpm and node stand in for the web app's packages: node
				// prints the one component line the test gives it.
				"bin/pnpm": "#!/bin/sh\n[ \"$1\" = licenses ] && echo '{}'\nexit 0\n",
				"bin/node": "#!/bin/sh\nprintf 'left-pad\\t%s\\tMIT\\t%s\\n' \"$VERSION\" \"$PKG\"\n",
			}, "third-party-notices.sh")
			out, code := run(t, root, "third-party-notices.sh",
				"PATH="+filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
				"VERSION="+tc.version, "PKG="+filepath.Join(root, "pkg"),
				"GOFLAGS=", "GOPROXY=off", "GOWORK=off", "TMPDIR="+t.TempDir())
			if code != tc.code {
				t.Fatalf("exit %d, want %d; output:\n%s", code, tc.code, out)
			}
			if code != 0 {
				if !strings.Contains(out, tc.want) {
					t.Errorf("output lacks %q:\n%s", tc.want, out)
				}
				if _, err := os.Stat(filepath.Join(root, "THIRD_PARTY_NOTICES")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("THIRD_PARTY_NOTICES was written (stat: %v)", err)
				}
				return
			}
			notices, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(notices), tc.want+"\n--- LICENSE ---\n\n"+mit) {
				t.Errorf("THIRD_PARTY_NOTICES lacks %q and its license text:\n%s", tc.want, notices)
			}
		})
	}
}

// ci-changes.sh on a commit that changes files, in a temporary git repo that holds the script: the
// docs_compose line it prints. The quickstart on the compose stack runs on any change but docs/ pages other
// than the quickstart and the web app's sources (web/src), which do not change what it runs.
func TestCIChanges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string // changed in the commit; "" runs the script with no base
		want  string
	}{
		{"the app's sources", []string{"web/src/x.tsx", "web/src/screens/a/A.tsx"}, "docs_compose=false"},
		{"a page", []string{"docs/web.md"}, "docs_compose=false"},
		{"a page and the app's sources", []string{"docs/web.md", "web/src/x.tsx"}, "docs_compose=false"},
		{"the quickstart", []string{"docs/quickstart.md"}, "docs_compose=true"},
		{"the app's packages", []string{"web/package.json"}, "docs_compose=true"},
		{"the lockfile", []string{"web/pnpm-lock.yaml"}, "docs_compose=true"},
		{"the node version", []string{"web/.node-version"}, "docs_compose=true"},
		{"the app's sources and the Dockerfile", []string{"web/src/x.tsx", "Dockerfile"}, "docs_compose=true"},
		{"a Go file", []string{"internal/a/a.go"}, "docs_compose=true"},
		{"no base", []string{""}, "docs_compose=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := repo(t, map[string]string{"README.md": "# demo\n"}, "ci-changes.sh")
			git := func(args ...string) {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=demo", "-c", "user.email=demo@example.com",
					"-c", "commit.gpgsign=false"}, args...)...)
				cmd.Env = gitEnv()
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			git("init", "-q")
			git("add", "-A")
			git("commit", "-q", "-m", "base")
			args := []string{filepath.Join(root, "scripts", "ci-changes.sh"), "HEAD~1", "HEAD"}
			for _, f := range tc.files {
				if f == "" {
					args = args[:1]
					continue
				}
				p := filepath.Join(root, filepath.FromSlash(f))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("changed\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			git("add", "-A")
			git("commit", "-q", "--allow-empty", "-m", "change")
			cmd := exec.Command("sh", args...)
			cmd.Env = gitEnv()
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("ci-changes.sh: %v\n%s", err, out)
			}
			key, _, _ := strings.Cut(tc.want, "=")
			var got string
			for _, line := range strings.Fields(string(out)) {
				if strings.HasPrefix(line, key+"=") {
					got = line
				}
			}
			if got != tc.want {
				t.Errorf("got %q, want %q; output:\n%s", got, tc.want, out)
			}
		})
	}
}

// gitEnv is the environment without the GIT_ variables, so a git hook's GIT_DIR or GIT_INDEX_FILE never
// points git at another repo.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}
