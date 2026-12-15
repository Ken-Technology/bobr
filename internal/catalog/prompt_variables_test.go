// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

func TestPromptVariablesBuild(t *testing.T) {
	c, rest, ok := Find([]string{"prompt", "variables"})
	if !ok || len(rest) != 0 || ToolName(c) != "prompt_variables" || c.Write {
		t.Fatalf("prompt variables: found %v, rest %v, tool %s, write %v", ok, rest, ToolName(c), c.Write)
	}
	req, err := c.Prepare(Values{"prefix": "billing/", "label": "production", "tag": "support"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/prompt-variables" || req.Query.Get("prefix") != "billing/" ||
		req.Query.Get("label") != "production" || req.Query.Get("tag") != "support" {
		t.Fatalf("prompt variables request: %+v", req)
	}
	if req, err := c.Prepare(Values{}); err != nil || len(req.Query) != 0 {
		t.Fatalf("prompt variables with no flags: %v %+v", err, req)
	}
}

func TestPromptVariablesPrint(t *testing.T) {
	body := `{"variables":[
		{"name":"product","prompts":[
			{"prompt":"onboarding/welcome","version":3,"required":true},
			{"prompt":"support/reply","version":2,"required":false,"default":"Widget"},
			{"prompt":"support/reply-system","version":3,"required":true,"description":"The product"}]},
		{"name":"tone","prompts":[
			{"prompt":"billing/note","version":1,"required":false,"default":"plain"},
			{"prompt":"support/reply","version":2,"required":false,"default":"warm"}]},
		{"name":"style","prompts":[
			{"prompt":"support/tone","version":1,"required":false,"default":"calm"},
			{"prompt":"support/triage","version":4,"required":false}]},
		{"name":"message","prompts":[{"prompt":"support/triage","version":4,"required":false}]}],
		"errors":[{"prompt":"support/broken","version":2,"message":"prompt support/none does not exist"}]}`
	var out bytes.Buffer
	if err := printPromptVariables(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		lines = append(lines, strings.Join(strings.Fields(l), " "))
	}
	want := []string{
		"VARIABLE REQUIRED DEFAULT PROMPTS",
		"product in 2 of 3 Widget onboarding/welcome v3, support/reply v2, support/reply-system v3",
		"tone no varies billing/note v1, support/reply v2",
		"style no calm support/tone v1, support/triage v4",
		"message no - support/triage v4",
		"cannot read the variables of support/broken v2: prompt support/none does not exist",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("printed:\n%s\nwant:\n%s", out.String(), strings.Join(want, "\n"))
	}

	for body, want := range map[string]string{
		`{"variables":[],"errors":[]}`: "no variables\n",
		`{"variables":[],"errors":[{"prompt":"a","version":1,"message":"variable x has default \"1\" in a v1 and \"2\" in b v1"}]}`:
		// An answer with only errors prints no empty table.
		"cannot read the variables of a v1: variable x has default \"1\" in a v1 and \"2\" in b v1\n",
	} {
		out.Reset()
		if err := printPromptVariables(&out, []byte(body)); err != nil || out.String() != want {
			t.Errorf("print %s = %q, %v; want %q", body, out.String(), err, want)
		}
	}
}
