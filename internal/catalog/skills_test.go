// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"strings"
	"testing"
)

func TestSkillsCommands(t *testing.T) {
	list := mustFind(t, "skills", "list")
	req, err := list.Prepare(Values{})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/skills" || req.Query != nil {
		t.Fatalf("skills list: %+v %v", req, err)
	}
	show := mustFind(t, "skills", "show")
	req, err = show.Prepare(Values{"name": "bobr", "file": "references/x.md"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/skills/bobr" || req.Query.Get("file") != "references/x.md" {
		t.Fatalf("skills show bobr --file references/x.md: %+v %v", req, err)
	}
	req, err = show.Prepare(Values{"name": "a/b"})
	if err != nil || req.Path != "/admin/v1/skills/a%2Fb" || req.Query != nil {
		t.Fatalf("skills show a/b: %+v %v", req, err)
	}
	if _, err := show.Prepare(Values{}); err == nil {
		t.Fatal("skills show without a name: no error")
	}
	if list.Write || show.Write || list.CLIOnly || show.CLIOnly {
		t.Fatal("the skills commands are reads served over MCP")
	}
	if ToolName(list) != "skills_list" || ToolName(show) != "skills_show" {
		t.Fatalf("tool names %s and %s", ToolName(list), ToolName(show))
	}
}

func TestSkillsShowPrint(t *testing.T) {
	show := mustFind(t, "skills", "show")
	printed := func(body string) string {
		t.Helper()
		var b strings.Builder
		if err := show.Print(&b, []byte(body)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	all := `{"name":"bobr","files":[{"path":"SKILL.md","content":"---\nname: bobr\n---\n# Bobr\n"},` +
		`{"path":"references/a.md","content":"a\n"},{"path":"references/b.md","content":"b\n"}]}`
	if got, want := printed(all), "---\nname: bobr\n---\n# Bobr\n\nFiles:\nreferences/a.md\nreferences/b.md\n"; got != want {
		t.Errorf("all files:\n got %q\nwant %q", got, want)
	}
	only := `{"name":"bobr","files":[{"path":"SKILL.md","content":"# Only\n"}]}`
	if got := printed(only); got != "# Only\n" {
		t.Errorf("only SKILL.md: %q, want no Files: part", got)
	}
	one := `{"name":"bobr","files":[{"path":"references/a.md","content":"as it is"}]}`
	if got := printed(one); got != "as it is" {
		t.Errorf("--file: %q, want the content as it is", got)
	}

	var b strings.Builder
	if err := mustFind(t, "skills", "list").Print(&b, []byte(`{"skills":[{"name":"bobr","description":"Operate bobr."},{"name":"bobr-evals","description":"Run evals."}]}`)); err != nil {
		t.Fatal(err)
	}
	if b.String() != "bobr\tOperate bobr.\nbobr-evals\tRun evals.\n" {
		t.Errorf("skills list: %q", b.String())
	}
}
