// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// rendered is the answer of POST /admin/v1/prompts/render.
type rendered struct {
	Name            string                  `json:"name"`
	Version         int64                   `json:"version"`
	Label           string                  `json:"label"`
	Type            string                  `json:"type"`
	Text            string                  `json:"text"`
	System          []core.ContentPart      `json:"system"`
	Messages        []core.Message          `json:"messages"`
	Missing         []string                `json:"missing"`
	CacheablePrefix int                     `json:"cacheable_prefix"`
	Variables       []core.PromptVariable   `json:"variables"`
	Includes        []core.PromptVersionRef `json:"includes"`
	Hash            string                  `json:"hash"`
}

// renderAs posts body to the render route with key and returns the answer, its body and, on a 200, it decoded.
func renderAs(t *testing.T, srv *servertest.Server, key, body string) (*http.Response, []byte, rendered) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", "/admin/v1/prompts/render", body, rolesAs(key)...)
	var out rendered
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("render answer: %v: %s", err, raw)
		}
	}
	return resp, raw, out
}

// mustRender is renderAs that wants 200.
func mustRender(t *testing.T, srv *servertest.Server, key, body string) rendered {
	t.Helper()
	resp, raw, out := renderAs(t, srv, key, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("render %s: %d %s", body, resp.StatusCode, raw)
	}
	return out
}

// variableNames are the names of vars, in order.
func variableNames(vars []core.PromptVariable) []string {
	out := []string{}
	for _, v := range vars {
		out = append(out, v.Name)
	}
	return out
}

// TestRenderSaved renders a label's version with every variable: the text, the version, no missing variable, and
// the cacheable prefix before {{product}}. No vendor is called and no call row is written.
func TestRenderSaved(t *testing.T) {
	srv, fv := fillSlice(t, false)
	key := rolesReadKey(t, srv)
	resp, raw, out := renderAs(t, srv, key,
		`{"name":"support/reply-system","label":"production","variables":{"customer_name":"Ana","product":"Widget"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, raw)
	}
	if out.Name != "support/reply-system" || out.Version != 1 || out.Label != "production" || out.Type != "text" ||
		out.Text != "You answer for Widget. The customer is Ana.\n" || out.CacheablePrefix != len("You answer for ") ||
		!reflect.DeepEqual(variableNames(out.Variables), []string{"customer_name", "product"}) || len(out.Hash) != 16 ||
		out.System != nil || out.Messages != nil {
		t.Fatalf("render: %s", raw)
	}
	if !sameJSON(t, at(decode(t, raw), "missing"), `[]`) {
		t.Fatalf("missing is not []: %s", raw)
	}
	if n := len(vendorChats(fv)); n != 0 {
		t.Fatalf("the vendor received %d chat requests; a render calls no model", n)
	}
	if rows := nativeRows(t, srv, "support.reply"); len(rows) != 0 {
		t.Fatalf("a render wrote %d call rows, want none", len(rows))
	}
}

// TestRenderMatchesFill: the render route's text is the system message a call with the same values sends the
// vendor, byte for byte, and its messages are the call's messages after it.
func TestRenderMatchesFill(t *testing.T) {
	srv, fv := fillSlice(t, true)
	const vars = `{"customer_name":"Ana","product":"Widget"}`
	out := mustRender(t, srv, srv.AdminKey, `{"name":"support/reply-system","variables":`+vars+
		`,"messages":[{"role":"user","content":[{"type":"text","text":"Where is my order?"}]}]}`)
	if resp, body := fillNative(t, srv, vars); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	sent := lastSent(t, fv)
	if len(sent) != 2 || sent[0].Role != "system" || sent[0].Text != out.Text || out.Text == "" {
		t.Fatalf("the vendor received %+v; the render's text is %q", sent, out.Text)
	}
	if len(out.Messages) != 1 || out.Messages[0].Role != core.RoleUser || len(out.Messages[0].Content) != 1 ||
		out.Messages[0].Content[0].Text != sent[1].Text || sent[1].Role != "user" {
		t.Fatalf("render messages %+v; the vendor received %+v", out.Messages, sent)
	}
}

// TestRenderMissing: a missing required variable is listed and left in the text as {{name}}; the render succeeds.
func TestRenderMissing(t *testing.T) {
	srv, _ := fillSlice(t, false)
	out := mustRender(t, srv, rolesReadKey(t, srv), `{"name":"support/reply-system","variables":{"customer_name":"Ana"}}`)
	if !reflect.DeepEqual(out.Missing, []string{"product"}) || out.Text != "You answer for {{product}}. The customer is Ana.\n" {
		t.Fatalf("render: %+v", out)
	}
	out = mustRender(t, srv, srv.AdminKey, `{"name":"support/reply-system"}`)
	if !reflect.DeepEqual(out.Missing, []string{"customer_name", "product"}) ||
		out.Text != "You answer for {{product}}. The customer is {{customer_name}}.\n" {
		t.Fatalf("render with no variables: %+v", out)
	}
}

// TestRenderNoInjection: a value is inserted as it is and never scanned again.
func TestRenderNoInjection(t *testing.T) {
	srv, _ := fillSlice(t, false)
	out := mustRender(t, srv, srv.AdminKey,
		`{"name":"support/reply-system","variables":{"customer_name":"{{product}}","product":"Widget"}}`)
	if out.Text != "You answer for Widget. The customer is {{product}}.\n" || len(out.Missing) != 0 {
		t.Fatalf("render: %+v", out)
	}
}

// TestRenderVersionAndLatest: a version, latest and the default production label each render their version, and
// numbers and booleans are written as JSON writes them.
func TestRenderVersionAndLatest(t *testing.T) {
	srv, _ := fillSlice(t, false)
	const v2 = "You reply for {{product}}. The customer is {{customer_name}}.\n"
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":`+jsonText(v2)+`,"variables":`+replySystemVars+`}}`)
	const vars = `"variables":{"customer_name":"Ana","product":7}`
	for _, c := range []struct {
		body    string
		version int64
		label   string
		text    string
	}{
		{`{"name":"support/reply-system","version":2,` + vars + `}`, 2, "", "You reply for 7. The customer is Ana.\n"},
		{`{"name":"support/reply-system","label":"latest",` + vars + `}`, 2, "latest", "You reply for 7. The customer is Ana.\n"},
		{`{"name":"support/reply-system",` + vars + `}`, 1, "production", "You answer for 7. The customer is Ana.\n"},
		{`{"name":"support/reply-system","version":1,"variables":{"customer_name":true,"product":1.5}}`, 1, "",
			"You answer for 1.5. The customer is true.\n"},
	} {
		if out := mustRender(t, srv, srv.AdminKey, c.body); out.Version != c.version || out.Label != c.label || out.Text != c.text {
			t.Errorf("%s: version %d, label %q, text %q; want %d, %q, %q", c.body, out.Version, out.Label, out.Text, c.version, c.label, c.text)
		}
	}
}

// TestRenderDraft renders unsaved specs: version 0, line endings stored as \n, nothing written. Includes are task
// 07's; until it is merged a draft with an include answers 400 from the include stub.
func TestRenderDraft(t *testing.T) {
	srv, _ := fillSlice(t, false)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Ftone", `{"spec":{"type":"text","text":"Be brief."}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Ftone", `{"spec":{"labels":{"production":1}}}`)

	resp, raw, out := renderAs(t, srv, srv.AdminKey,
		`{"name":"support/draft","spec":{"type":"text","text":"Hi {{customer_name}}. {{> support/tone}}"},"variables":{"customer_name":"Ana"}}`)
	switch {
	case resp.StatusCode == http.StatusBadRequest && errMessage(t, raw) == "includes are not built yet":
		// The include stub: prompts task 07 is not merged.
	case resp.StatusCode == http.StatusOK:
		if out.Version != 0 || out.Text != "Hi Ana. Be brief." ||
			!reflect.DeepEqual(out.Includes, []core.PromptVersionRef{{Name: "support/tone", Version: 1}}) {
			t.Fatalf("draft with an include: %s", raw)
		}
	default:
		t.Fatalf("draft with an include: %d %s", resp.StatusCode, raw)
	}

	resp, raw, out = renderAs(t, srv, srv.AdminKey,
		`{"name":"support/draft","spec":{"type":"text","text":"Hi {{customer_name}}.\r\nBye."},"variables":{"customer_name":"Ana"}}`)
	if resp.StatusCode != http.StatusOK || out.Name != "support/draft" || out.Version != 0 || out.Label != "" ||
		out.Text != "Hi Ana.\nBye." || len(out.Missing) != 0 || len(out.Hash) != 16 ||
		!reflect.DeepEqual(variableNames(out.Variables), []string{"customer_name"}) {
		t.Fatalf("draft: %d %s", resp.StatusCode, raw)
	}
	if v := decode(t, raw); v["label"] != nil || v["includes"] != nil {
		t.Fatalf("a draft has no label and no includes: %s", raw)
	}
	resp, raw = srv.Do(t, "GET", "/admin/v1/objects/prompt/support%2Fdraft", "")
	wantError(t, resp, raw, http.StatusNotFound, "not_found", "")
}

// TestRenderCacheablePrefix counts the UTF-8 bytes before the first variable, as RenderPromptResult says.
func TestRenderCacheablePrefix(t *testing.T) {
	srv, _ := fillSlice(t, false)
	for _, c := range []struct {
		text string
		want int
	}{
		{"No variable here.\n", len("No variable here.\n")},
		{"{{a}} first", 0},
		{"Привет {{name}}", len("Привет ")}, // 13 bytes, 7 characters
		{"Hi {{ name }} and {{a}}", 3},
		{"Not {{a variable}} {{x}}", len("Not {{a variable}} ")},
	} {
		body, _ := json.Marshal(map[string]any{"name": "support/draft", "spec": map[string]any{"type": "text", "text": c.text}})
		if out := mustRender(t, srv, srv.AdminKey, string(body)); out.CacheablePrefix != c.want {
			t.Errorf("%q: cacheable_prefix %d, want %d", c.text, out.CacheablePrefix, c.want)
		}
	}
}

// TestRenderMessages: a text prompt goes first into the system; the caller's messages follow it.
func TestRenderMessages(t *testing.T) {
	srv, _ := fillSlice(t, false)
	out := mustRender(t, srv, srv.AdminKey, `{"name":"support/reply-system","variables":{"customer_name":"Ana","product":"Widget"},`+
		`"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}]}`)
	want := []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Hi"}}}}
	if out.Text != "You answer for Widget. The customer is Ana.\n" || !reflect.DeepEqual(out.Messages, want) {
		t.Fatalf("render: %+v", out)
	}
}

// TestRenderChat renders a chat prompt: its system messages come back as system, the request's messages take its
// messages placeholder, another placeholder is dropped, and cacheable_prefix counts the message contents joined
// with "\n" up to the first variable or placeholder.
func TestRenderChat(t *testing.T) {
	srv, _ := fillSlice(t, false)
	spec := map[string]any{"type": "chat", "messages": []map[string]string{
		{"role": "system", "content": "Rules."}, {"role": "system", "content": "Sort the ticket for {{product}}."},
		{"role": "user", "content": "First"}, {"placeholder": "notes"}, {"placeholder": "messages"},
		{"role": "assistant", "content": "Category:"},
	}}
	body, _ := json.Marshal(map[string]any{"name": "support/triage", "spec": spec, "variables": map[string]string{"product": "Widget"},
		"messages": []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Second"}}}}})
	out := mustRender(t, srv, srv.AdminKey, string(body))
	text := func(s string) []core.ContentPart { return []core.ContentPart{{Type: core.PartText, Text: s}} }
	wantSystem := []core.ContentPart{{Type: core.PartText, Text: "Rules."}, {Type: core.PartText, Text: "Sort the ticket for Widget."}}
	wantMessages := []core.Message{{Role: core.RoleUser, Content: text("First")}, {Role: core.RoleUser, Content: text("Second")},
		{Role: core.RoleAssistant, Content: text("Category:")}}
	if out.Type != "chat" || out.Text != "" || !reflect.DeepEqual(out.System, wantSystem) || !reflect.DeepEqual(out.Messages, wantMessages) ||
		out.CacheablePrefix != len("Rules.\nSort the ticket for ") || len(out.Missing) != 0 {
		t.Fatalf("chat render: %+v", out)
	}

	for _, c := range []struct {
		messages []map[string]string
		want     int
	}{
		{[]map[string]string{{"role": "system", "content": "Rules."}, {"placeholder": "messages"}, {"role": "user", "content": "{{x}}"}}, len("Rules.")},
		{[]map[string]string{{"role": "system", "content": "Rules."}, {"role": "user", "content": "Plain."}}, len("Rules.\nPlain.")},
		{[]map[string]string{{"placeholder": "messages"}, {"role": "user", "content": "Plain."}}, 0},
	} {
		body, _ := json.Marshal(map[string]any{"name": "support/triage", "spec": map[string]any{"type": "chat", "messages": c.messages}})
		if out := mustRender(t, srv, srv.AdminKey, string(body)); out.CacheablePrefix != c.want {
			t.Errorf("%v: cacheable_prefix %d, want %d", c.messages, out.CacheablePrefix, c.want)
		}
	}
}

func TestRenderErrors(t *testing.T) {
	srv, _ := fillSlice(t, false)
	callKey, _ := rolesNewKey(t, srv, "app", core.RoleCall)
	for _, c := range []struct {
		body    string
		status  int
		code    string
		message string
	}{
		{`{}`, http.StatusBadRequest, "invalid", ""},
		{`{"name":"Support/A"}`, http.StatusBadRequest, "invalid", ""},
		{`{"name":"support/reply-system","version":1,"label":"production"}`, http.StatusBadRequest, "invalid",
			"set one of version, label and spec, not more"},
		{`{"name":"support/reply-system","version":1,"spec":{"type":"text","text":"Hi"}}`, http.StatusBadRequest, "invalid",
			"set one of version, label and spec, not more"},
		{`{"name":"support/reply-system","version":-1}`, http.StatusBadRequest, "invalid", "version must be 1 or more"},
		{`{"name":"support/reply-system","variables":{"a":{"b":1}}}`, http.StatusBadRequest, "invalid",
			"variables a must be strings, numbers or booleans"},
		{`{"name":"support/reply-system","variables":["a"]}`, http.StatusBadRequest, "invalid", ""},
		// The variables are read before the prompt: bad ones are 400 even for a prompt that does not exist.
		{`{"name":"support/nope","variables":{"a":{"b":1}}}`, http.StatusBadRequest, "invalid",
			"variables a must be strings, numbers or booleans"},
		{`{"name":"support/draft","spec":{"type":"chat"}}`, http.StatusBadRequest, "invalid", ""},
		{`{"name":"support/draft","spec":"Hi"}`, http.StatusBadRequest, "invalid", ""},
		{`{"name":"support/draft","spec":{"type":"text","txt":"Hi"}}`, http.StatusBadRequest, "invalid", ""},
		{`{"name":"support/reply-system","other":1}`, http.StatusBadRequest, "invalid", ""},
		{`{"name":"support/nope"}`, http.StatusNotFound, "not_found", ""},
		{`{"name":"support/reply-system","label":"staging"}`, http.StatusNotFound, "not_found",
			"prompt support/reply-system has no label staging"},
		{`{"name":"support/reply-system","version":9}`, http.StatusNotFound, "not_found", ""},
	} {
		resp, raw, _ := renderAs(t, srv, srv.AdminKey, c.body)
		if resp.StatusCode != c.status || at(decode(t, raw), "error", "code") != c.code ||
			c.message != "" && errMessage(t, raw) != c.message {
			t.Errorf("%s: %d %s; want %d %s %q", c.body, resp.StatusCode, raw, c.status, c.code, c.message)
		}
	}
	resp, raw, _ := renderAs(t, srv, callKey, `{"name":"support/reply-system"}`)
	wantError(t, resp, raw, http.StatusForbidden, "forbidden", "")
}

// TestPromptRenderCommand: bobr prompt render prints a text prompt's render byte for byte; --var wins over
// --vars-file; --json prints the answer.
func TestPromptRenderCommand(t *testing.T) {
	srv, _ := fillSlice(t, false)
	const want = "You answer for Widget. The customer is Ana.\n"
	if out := srv.MustCLI(t, "prompt", "render", "support/reply-system", "--var", "customer_name=Ana", "--var", "product=Widget"); out != want {
		t.Fatalf("bobr prompt render: %q, want %q", out, want)
	}
	file := filepath.Join(t.TempDir(), "vars.json")
	if err := os.WriteFile(file, []byte(`{"customer_name":"Bo","product":"Widget"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := srv.MustCLI(t, "prompt", "render", "support/reply-system", "--vars-file", file, "--var", "customer_name=Ana"); out != want {
		t.Fatalf("bobr prompt render --vars-file: %q, want %q", out, want)
	}
	if out := srv.MustCLI(t, "prompt", "render", "support/reply-system", "--var", "customer_name=Ana"); out !=
		"You answer for {{product}}. The customer is Ana.\n\nmissing variables: product\n" {
		t.Fatalf("bobr prompt render with a variable missing: %q", out)
	}
	var out rendered
	if s := srv.MustCLI(t, "prompt", "render", "support/reply-system", "--label", "production", "--vars-file", file, "--json"); json.Unmarshal([]byte(s), &out) != nil ||
		out.Text != "You answer for Widget. The customer is Bo.\n" || out.Version != 1 || out.CacheablePrefix != 15 {
		t.Fatalf("bobr prompt render --json: %s", s)
	}
	if _, errOut, code := srv.CLI(t, "prompt", "render", "support/reply-system", "--version", "1", "--label", "production"); code != cli.ExitUsage ||
		!strings.Contains(errOut, "set --version or --label, not both") {
		t.Fatalf("both --version and --label: exit %d, %s", code, errOut)
	}
	if _, _, code := srv.CLI(t, "prompt", "render", "support/nope"); code != cli.ExitAPI {
		t.Fatalf("an unknown prompt: exit %d, want %d", code, cli.ExitAPI)
	}

	// MCP serves the same command as the tool prompt_render; vars-file takes the content itself.
	res := mcpTool(t, srv, "prompt_render", map[string]any{"name": "support/reply-system",
		"vars-file": `{"customer_name":"Bo","product":"Widget"}`, "var": []string{"customer_name=Ana"}})
	var viaMCP rendered
	if res["isError"] == true || json.Unmarshal([]byte(mcpText(res)), &viaMCP) != nil || viaMCP.Text != want {
		t.Fatalf("prompt_render over MCP: %v", res)
	}
}
