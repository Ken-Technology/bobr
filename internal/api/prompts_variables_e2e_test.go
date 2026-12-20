// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const pvNoteFile = `---
name: billing/note
variables:
  - name: invoice_id
    description: The invoice number
  - name: tone
    required: false
    default: plain
---
Write a note for invoice {{invoice_id}} in a {{tone}} tone.
`

func TestPromptVariablesRoute(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "prompt", "set", "support/reply-system", "--file", admFile(t, "reply.prompt.md", admStepOneFile), "--reason", "first")
	srv.MustCLI(t, "prompt", "set", "billing/note", "--file", admFile(t, "note.prompt.md", pvNoteFile), "--reason", "first")
	srv.MustCLI(t, "prompt", "label", "set", "billing/note", "production", "--version", "1", "--reason", "ship")

	resp, body := srv.Do(t, "GET", "/admin/v1/prompt-variables", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	got := decode(t, body)
	vars, _ := got["variables"].([]any)
	names := []string{}
	for _, v := range vars {
		names = append(names, at(v, "name").(string))
	}
	if strings.Join(names, ",") != "customer_name,invoice_id,product,tone" {
		t.Fatalf("variables %v", names)
	}
	invoice := at(vars[1], "prompts").([]any)[0]
	if at(invoice, "prompt") != "billing/note" || at(invoice, "required") != true || at(invoice, "description") != "The invoice number" ||
		at(invoice, "default") != nil {
		t.Fatalf("invoice_id %v", invoice)
	}
	tone := at(vars[3], "prompts").([]any)[0]
	if at(tone, "prompt") != "billing/note" || at(tone, "version") != 1.0 || at(tone, "required") != false || at(tone, "default") != "plain" {
		t.Fatalf("tone %v", tone)
	}
	if errs, _ := got["errors"].([]any); errs == nil || len(errs) != 0 {
		t.Fatalf("errors %v", got["errors"])
	}

	_, body = srv.Do(t, "GET", "/admin/v1/prompt-variables?label=production", "")
	if vars, _ := decode(t, body)["variables"].([]any); len(vars) != 2 { // invoice_id, tone
		t.Fatalf("label production: %s", body)
	}
	_, body = srv.Do(t, "GET", "/admin/v1/prompt-variables?prefix=support/", "")
	if vars, _ := decode(t, body)["variables"].([]any); len(vars) != 2 { // customer_name, product
		t.Fatalf("prefix support/: %s", body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/prompt-variables?label=Not%20A%20Label", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", `"Not A Label" is not a label name`)

	out := srv.MustCLI(t, "prompt", "variables")
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		lines = append(lines, strings.Join(strings.Fields(l), " "))
	}
	want := []string{
		"VARIABLE REQUIRED DEFAULT PROMPTS",
		"customer_name yes - support/reply-system v1",
		"invoice_id yes - billing/note v1",
		"product yes - support/reply-system v1",
		"tone no plain billing/note v1",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("bobr prompt variables:\n%s", out)
	}
	if out := srv.MustCLI(t, "prompt", "variables", "--prefix", "nothing/"); out != "no variables\n" {
		t.Fatalf("bobr prompt variables --prefix nothing/: %q", out)
	}
}

// The route sits outside /admin/v1/prompts/ so it shadows no prompt: one named variables still reads at its own
// path, the prompt list still lists it, and the route lists its variables as the resolved prompt has them.
func TestPromptVariablesRouteShadowsNoPrompt(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "prompt", "set", "variables", "--file", admFile(t, "variables.prompt.md", "---\nname: variables\n---\nWrite about {{topic}}.\n"),
		"--reason", "first")

	resp, body := srv.Do(t, "GET", "/admin/v1/prompts/variables?resolve=true", "")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "name") != "variables" {
		t.Fatalf("GET /admin/v1/prompts/variables: %d %s", resp.StatusCode, body)
	}
	resolved, _ := at(decode(t, body), "resolved", "variables").([]any)
	if len(resolved) != 1 || at(resolved[0], "name") != "topic" {
		t.Fatalf("resolved variables: %s", body)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/prompts", "")
	list, _ := decode(t, body)["prompts"].([]any)
	if resp.StatusCode != http.StatusOK || len(list) != 1 || at(list[0], "name") != "variables" {
		t.Fatalf("GET /admin/v1/prompts: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/prompt-variables", "")
	vars, _ := decode(t, body)["variables"].([]any)
	if resp.StatusCode != http.StatusOK || len(vars) != 1 || at(vars[0], "name") != "topic" {
		t.Fatalf("GET /admin/v1/prompt-variables: %d %s", resp.StatusCode, body)
	}
	if in := at(vars[0], "prompts").([]any)[0]; at(in, "prompt") != "variables" || at(in, "version") != 1.0 || at(in, "required") != true {
		t.Fatalf("topic: %s", body)
	}
}

// TestPromptIncludeBehindADraftRoutes: support/close includes support/sign with no label, so it reads sign's
// production version, v1, while sign's newest is a draft v2. The routes that read prompts outside the call path
// (render, a version's detail with resolve, the variables route) resolve it as the gateway does, from sign v1.
func TestPromptIncludeBehindADraftRoutes(t *testing.T) {
	srv := servertest.Start(t)
	for _, w := range [][2]string{
		{"prompt/support%2Fsign", `{"type":"text","text":"Thanks, {{agent}}.","variables":[{"name":"agent","description":"Who signs"}]}`},
		{"prompt_labels/support%2Fsign", `{"labels":{"production":1}}`},
		{"prompt/support%2Fsign", `{"type":"text","text":"Thanks, {{agent}} from {{team}}."}`},
		{"prompt/support%2Fclose", `{"type":"text","text":"Bye. {{> support/sign}}"}`},
	} {
		if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+w[0], `{"spec":`+w[1]+`}`, core.HeaderReason, "include test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("write %s: %d %s", w[0], resp.StatusCode, body)
		}
	}

	out := mustRender(t, srv, srv.AdminKey, `{"name":"support/close","label":"latest","variables":{"agent":"Ana"}}`)
	if out.Version != 1 || out.Text != "Bye. Thanks, Ana." || !reflect.DeepEqual(variableNames(out.Variables), []string{"agent"}) ||
		!slices.Contains(out.Includes, core.PromptVersionRef{Name: "support/sign", Version: 1}) || len(out.Missing) != 0 {
		t.Fatalf("render support/close: %+v", out)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/prompts/support%2Fclose?resolve=true", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail of support/close: %d %s", resp.StatusCode, body)
	}
	if vars := at(decode(t, body), "resolved", "variables").([]any); len(vars) != 1 || at(vars[0], "name") != "agent" {
		t.Fatalf("detail of support/close: %s", body)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/prompt-variables", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("variables: %d %s", resp.StatusCode, body)
	}
	got := decode(t, body)
	if errs, _ := got["errors"].([]any); errs == nil || len(errs) != 0 {
		t.Fatalf("errors %v", got["errors"])
	}
	uses := map[string][]string{}
	for _, v := range got["variables"].([]any) {
		for _, in := range at(v, "prompts").([]any) {
			uses[at(v, "name").(string)] = append(uses[at(v, "name").(string)], fmt.Sprintf("%s v%v", at(in, "prompt"), at(in, "version")))
		}
	}
	if !reflect.DeepEqual(uses, map[string][]string{"agent": {"support/close v1", "support/sign v2"}, "team": {"support/sign v2"}}) {
		t.Fatalf("variables %v", uses)
	}
}
