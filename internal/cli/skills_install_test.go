// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/skillset"
)

// skillsRun runs bobr in-process with HOME set to home and no server.
func skillsRun(t *testing.T, home string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	env := map[string]string{"HOME": home}
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{
		Args: args, Getenv: func(k string) string { return env[k] },
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Version: "v-test",
	})
	return out.String(), errOut.String(), code
}

func TestSkillsInstallFolders(t *testing.T) {
	home, cwd, d := t.TempDir(), t.TempDir(), t.TempDir()
	t.Chdir(cwd)
	codex, err := skillset.AgentDir("codex", false)
	if err != nil {
		t.Fatal(err)
	}
	codexHome, _ := skillset.AgentDir("codex", true)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--agent", "codex", "--dir", d}, filepath.Join(d, codex)},
		{[]string{"--agent", "codex", "--global"}, filepath.Join(home, codexHome)},
		{[]string{"--agent", "codex"}, filepath.Join(cwd, codex)},
		{[]string{"--dir", d}, d},
		{nil, filepath.Join(cwd, ".claude", "skills")},
		{[]string{"--global"}, filepath.Join(home, ".claude", "skills")},
	} {
		args := append([]string{"skills", "install", "--check", "--json"}, c.args...)
		out, errOut, code := skillsRun(t, home, args...)
		var rep skillset.Report
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("%v: %v: %q %q", c.args, err, out, errOut)
		}
		if rep.Dir != c.want || code != cli.ExitError || rep.Changed == 0 {
			t.Errorf("%v: dir %q, exit %d, changed %d; want %q, exit 1 and missing skills", c.args, rep.Dir, code, rep.Changed, c.want)
		}
	}
	for _, args := range [][]string{{"--global", "--dir", "x"}, {"--agent", "nope"}, {"extra"}, {"--dir", ""}} {
		out, _, code := skillsRun(t, home, append([]string{"skills", "install", "--json"}, args...)...)
		if code != cli.ExitUsage || !strings.Contains(out, `"usage"`) {
			t.Errorf("%v: exit %d, %q; want 2 and a usage error", args, code, out)
		}
	}
	if entries, _ := os.ReadDir(cwd); len(entries) != 0 {
		t.Errorf("check and usage errors wrote into the current folder: %v", entries)
	}
}

func TestSkillsInstallOutput(t *testing.T) {
	home, d := t.TempDir(), t.TempDir()
	install := func(more ...string) (string, int) {
		t.Helper()
		out, errOut, code := skillsRun(t, home, append([]string{"skills", "install", "--agent", "claude", "--dir", d}, more...)...)
		if errOut != "" {
			t.Errorf("stderr %q", errOut)
		}
		return out, code
	}
	folder := filepath.Join(d, ".claude", "skills")
	if out, code := install(); code != cli.ExitOK || !strings.Contains(out, "written bobr\n") {
		t.Fatalf("first install: exit %d, %q", code, out)
	}
	if out, code := install(); code != cli.ExitOK || !strings.Contains(out, "unchanged bobr\n") || !strings.HasSuffix(out, "0 changed in "+folder+"\n") {
		t.Fatalf("second install: exit %d, %q; want 0 changed", code, out)
	}
	if out, code := install("--check"); code != cli.ExitOK || !strings.HasSuffix(out, "0 changed in "+folder+"\n") {
		t.Fatalf("--check: exit %d, %q", code, out)
	}
	f, err := os.OpenFile(filepath.Join(folder, "bobr", "SKILL.md"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("x\n")
	f.Close()
	if out, code := install("--check"); code != cli.ExitError || !strings.Contains(out, "differs bobr: SKILL.md\n") {
		t.Fatalf("--check after an edit: exit %d, %q; want 1 and differs bobr: SKILL.md", code, out)
	}
	out, code := install("--check", "--json")
	var rep skillset.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil || code != cli.ExitError || rep.Dir != folder || rep.Changed < 1 {
		t.Fatalf("--check --json: exit %d, %v, %q", code, err, out)
	}
	if out, code := install(); code != cli.ExitOK || !strings.Contains(out, "written bobr\n") {
		t.Fatalf("install after an edit: exit %d, %q", code, out)
	}
	if out, code := install("--check"); code != cli.ExitOK {
		t.Fatalf("--check after the repair: exit %d, %q", code, out)
	}
}
