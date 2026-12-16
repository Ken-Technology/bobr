// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// TestSendingToolsAreNotReadOnly checks that the tools that send stored data or a test message to an outside
// endpoint are not listed as read-only, so a client that runs read-only tools without asking still asks for these.
// They change no config, so they are not destructive either.
func TestSendingToolsAreNotReadOnly(t *testing.T) {
	byName := map[string]mcp.Tool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"otel_replay", "traces_send", "otel_test", "channel_test"} {
		tool, ok := byName[name]
		if !ok {
			t.Errorf("no tool %s", name)
			continue
		}
		if a := tool.Annotations; a.ReadOnlyHint || a.DestructiveHint {
			t.Errorf("%s: annotations %+v, want neither read-only nor destructive", name, a)
		}
	}
}

// dropWords are the last words of a command that deletes data or drops work not done yet: its tool must be
// destructive, as the MCP page says, whether or not it is an audited write.
var dropWords = map[string]bool{"delete": true, "rm": true, "revoke": true, "cancel": true, "stop": true,
	"purge": true, "prune": true, "clear": true, "remove": true, "drop": true}

// TestDroppingToolsAreDestructive checks every tool whose command deletes data or drops work: comment_delete,
// batch_cancel and eval_stop are not audited writes, and are destructive all the same.
func TestDroppingToolsAreDestructive(t *testing.T) {
	byName := map[string]mcp.Tool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		byName[tool.Name] = tool
	}
	for _, c := range catalog.All() {
		if c.CLIOnly || !dropWords[c.Path[len(c.Path)-1]] {
			continue
		}
		if a := byName[catalog.ToolName(c)].Annotations; a.ReadOnlyHint || !a.DestructiveHint {
			t.Errorf("%s: annotations %+v, want destructive and not read-only", catalog.ToolName(c), a)
		}
	}
	for _, name := range []string{"comment_delete", "batch_cancel", "eval_stop", "view_delete"} {
		if a := byName[name].Annotations; a.ReadOnlyHint || !a.DestructiveHint {
			t.Errorf("%s: annotations %+v, want destructive and not read-only", name, a)
		}
	}
}

// toolCall makes one tools/call of s with d and returns its isError and its text.
func toolCall(t *testing.T, s *mcp.Server, d mcp.Doer, name string, args map[string]any) (bool, string) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	params := map[string]any{"name": name, "arguments": args, "_meta": mcpMeta("2026-07-28")}
	r := s.Handle(context.Background(), d, mcpMessage(1, "tools/call", params), nil)
	code, res := mcpAnswer(t, r)
	if code != 0 {
		t.Fatalf("tools/call %s: error %d: %s", name, code, r.Body)
	}
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("tools/call %s: content %v, want one block", name, res["content"])
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	isErr, _ := res["isError"].(bool)
	return isErr, text
}

// TestMessagesNameArguments checks that a tool's messages name its arguments, never the CLI's flags or the headers
// they become: a usage error from Build, and the admin API's refusal of a change key's write without on-behalf-of.
func TestMessagesNameArguments(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"comment_list", map[string]any{}, "name one target: trace or session"},
		{"comment_list", map[string]any{"session": "s1", "span": "00f067aa0ba902b7"}, "span needs trace"},
		{"score_list", map[string]any{}, "name one target: call, trace or session"},
		{"score_list", map[string]any{"call": "c1", "session": "s1"}, "name one target: call, trace or session"},
	} {
		d := &mcpFakeDoer{status: 200, body: `{}`}
		isErr, text := toolCall(t, s, d, c.tool, c.args)
		if !isErr || !strings.Contains(text, `"usage"`) || !strings.Contains(text, c.want) || strings.Contains(text, "--") || len(d.got) != 0 {
			t.Errorf("%s %v: isError %v, text %q, %d requests; want a usage error %q and no request", c.tool, c.args, isErr, text, len(d.got), c.want)
		}
	}

	// The admin API names the header; over MCP the answer names the argument, with the code as it came.
	d := &mcpFakeDoer{status: 400, body: `{"error":{"code":"invalid","message":"X-Bobr-On-Behalf-Of is required for a change key: name the person or issue the change is for"}}`}
	isErr, text := toolCall(t, s, d, "group_add", map[string]any{"name": "support", "reason": "a group for support"})
	var ans struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(text), &ans); err != nil || !isErr || ans.Error.Code != "invalid" ||
		ans.Error.Message != "on-behalf-of is required for a change key: name the person or issue the change is for" {
		t.Errorf("a change key's write without on-behalf-of: isError %v, text %q", isErr, text)
	}
	// An error answer that names no argument's header comes back as it came.
	const conflict = `{"error":{"code":"conflict","message":"group support changed"}}`
	d = &mcpFakeDoer{status: 409, body: conflict}
	if isErr, text = toolCall(t, s, d, "group_add", map[string]any{"name": "support", "reason": "r"}); !isErr || !strings.Contains(text, `"message": "group support changed"`) {
		t.Errorf("a conflict: isError %v, text %q", isErr, text)
	}
}

// TestOneOfInDescription checks that a tool whose command takes exactly one of some arguments says so in its
// description, and that its arguments' descriptions name arguments, not flags. The input schema holds no oneOf at its
// top level, which several clients refuse.
func TestOneOfInDescription(t *testing.T) {
	byName := map[string]mcp.Tool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		byName[tool.Name] = tool
	}
	for name, want := range map[string]string{
		"comment_list": "Give exactly one of trace and session.",
		"comment_add":  "Give exactly one of trace and session.",
		"score_list":   "Give exactly one of call, trace and session.",
		"score_add":    "Give exactly one of call, trace and session.",
	} {
		tool := byName[name]
		if !strings.HasSuffix(tool.Description, want) {
			t.Errorf("%s: description %q, want it to end %q", name, tool.Description, want)
		}
		for _, k := range []string{"oneOf", "anyOf", "allOf"} {
			if _, ok := tool.InputSchema[k]; ok {
				t.Errorf("%s: the input schema has %s at its top level", name, k)
			}
		}
	}
	props, _ := byName["comment_list"].InputSchema["properties"].(map[string]any)
	for arg, want := range map[string]string{"span": "with trace: a span id of that trace, 16 lowercase hex", "session": "a session id; give trace or session"} {
		if p, _ := props[arg].(map[string]any); p["description"] != want {
			t.Errorf("comment_list %s: description %q, want %q", arg, p["description"], want)
		}
	}
	// A description that names a boolean flag reads as the argument's value over MCP.
	if d := byName["view_delete"].Description; !strings.Contains(d, "or the shared one when shared is true (needs the change role)") {
		t.Errorf("view_delete: description %q", d)
	}
	// A flag of another bobr command stays a flag.
	props, _ = byName["traces_send"].InputSchema["properties"].(map[string]any)
	if p, _ := props["where"].(map[string]any); !strings.Contains(p["description"].(string), "bobr traces list --where") {
		t.Errorf("traces_send where: description %q", p["description"])
	}
	// on-behalf-of says a change key needs it, over MCP as in the CLI's help.
	props, _ = byName["group_add"].InputSchema["properties"].(map[string]any)
	if p, _ := props["on-behalf-of"].(map[string]any); p["description"] != catalog.OnBehalfHelp || !strings.Contains(catalog.OnBehalfHelp, "change role") {
		t.Errorf("group_add on-behalf-of: description %q", p["description"])
	}
}

// TestListToolsAnswerLists checks the four list tools whose route answers a whole object: each answers the list, as
// {"<items>": [...]} like the other list tools.
func TestListToolsAnswerLists(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	settings := `{"project":"demo","kind":"settings","name":"project","version":2,"spec":{"members":{"ana@example.com":"admin"},` +
		`"observability":{"channels":{"ops":{"type":"slack","url_ref":"ops-url"}},"exporters":{"tempo":{"endpoint":"https://otel.example.com/v1/traces"}}}}}`
	operation := `{"project":"demo","kind":"operation","name":"support.reply","version":1,"spec":{"group":"support","type":"chat","settings":{"model":"small-1"}}}`
	for _, c := range []struct {
		tool, body, key string
		args            map[string]any
	}{
		{"variant_list", operation, "variants", map[string]any{"op": "support.reply"}},
		{"member_list", settings, "members", nil},
		{"channel_list", settings, "channels", nil},
		{"otel_exporter_list", settings, "exporters", nil},
	} {
		d := &mcpFakeDoer{status: 200, body: c.body}
		isErr, text := toolCall(t, s, d, c.tool, c.args)
		var ans map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &ans); err != nil || isErr {
			t.Fatalf("%s: isError %v, text %q", c.tool, isErr, text)
		}
		var items []map[string]any
		if err := json.Unmarshal(ans[c.key], &items); err != nil || len(items) != 1 || ans["spec"] != nil {
			t.Errorf("%s: %s, want {%q: [one item]}", c.tool, text, c.key)
		}
	}
	// An answer the tool cannot read is a tool error, not the object.
	d := &mcpFakeDoer{status: 200, body: `[1, 2]`}
	if isErr, text := toolCall(t, s, d, "member_list", nil); !isErr || !strings.Contains(text, `"local"`) {
		t.Errorf("member_list on an answer it cannot read: isError %v, text %q", isErr, text)
	}
}

// eval_list with tenant refuses an answer that holds a run of another tenant, or of none, as a server older than the
// filter gives, with the code the CLI prints for it; the tenant's runs alone, or no tenant asked, answer as before.
func TestEvalListRefusesAnotherTenantsRuns(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	old := `{"runs":[{"id":"r1","tenant":"acme"},{"id":"r2"}]}`
	for _, c := range []struct {
		args    map[string]any
		body    string
		refused bool
	}{
		{map[string]any{"tenant": "acme"}, old, true},
		{map[string]any{"tenant": "acme"}, `{"runs":[{"id":"r1","tenant":"acme"},{"id":"r2","tenant":"globex"}]}`, true},
		{map[string]any{"tenant": "acme"}, `{"runs":[{"id":"r1","tenant":"acme"}]}`, false},
		{map[string]any{"tenant": "acme"}, `{"runs":[]}`, false},
		{map[string]any{}, old, false},
	} {
		d := &mcpFakeDoer{status: 200, body: c.body}
		isErr, text := toolCall(t, s, d, "eval_list", c.args)
		switch {
		case len(d.got) != 1:
			t.Errorf("%v on %s: %d requests, want 1", c.args, c.body, len(d.got))
		case c.refused && (!isErr || !strings.Contains(text, `"unsupported"`) || !strings.Contains(text, "v0.2.8 or newer")):
			t.Errorf("%v on %s: isError %v, text %s; want the unsupported error", c.args, c.body, isErr, text)
		case !c.refused && (isErr || !strings.Contains(text, `"runs"`)):
			t.Errorf("%v on %s: isError %v, text %s; want the runs", c.args, c.body, isErr, text)
		}
	}
}

// TestEvalStartDryRun checks that eval_start takes dry-run, a boolean, and sends it as the start route's dry_run, so an
// agent can see what a run would test and run before it spends anything.
func TestEvalStartDryRun(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	byName := map[string]mcp.Tool{}
	for _, tool := range s.Tools() {
		byName[tool.Name] = tool
	}
	tool, ok := byName["eval_start"]
	if !ok {
		t.Fatal("no tool eval_start")
	}
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil || schema.Properties["dry-run"].Type != "boolean" {
		t.Fatalf("eval_start's dry-run: %s (%v), want a boolean", raw, err)
	}
	d := &mcpFakeDoer{status: 200, body: `{"run":{"id":""},"tested":{},"items":0}`}
	if isErr, text := toolCall(t, s, d, "eval_start", map[string]any{"suite": "smoke", "candidate": []any{"stable"}, "dry-run": true}); isErr {
		t.Fatalf("eval_start with dry-run: %s", text)
	}
	if len(d.got) != 1 || d.got[0].Method != "POST" || d.got[0].Path != "/admin/v1/eval/runs" || d.got[0].Query.Get("dry_run") != "true" {
		t.Fatalf("eval_start with dry-run sent %+v, want POST /admin/v1/eval/runs?dry_run=true", d.got)
	}
}

// TestEvalStartArgs checks that eval_start takes dataset, a string, and sends it in the start body.
func TestEvalStartArgs(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	d := &mcpFakeDoer{status: 201, body: `{"id":"r1","status":"running"}`}
	if isErr, text := toolCall(t, s, d, "eval_start", map[string]any{"suite": "smoke", "candidate": []any{"stable"}, "dataset": "gold-2"}); isErr {
		t.Fatalf("eval_start with dataset: %s", text)
	}
	body, err := json.Marshal(d.got[0].Body)
	if err != nil || !strings.Contains(string(body), `"dataset":"gold-2"`) {
		t.Fatalf("eval_start sent %s (%v)", body, err)
	}
}

// TestEvalRescoreDryRun checks that eval_rescore takes dry-run, a boolean, and sends it as the rescore route's dry_run,
// and that without it the tool still starts the rescore with no dry_run.
func TestEvalRescoreDryRun(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	byName := map[string]mcp.Tool{}
	for _, tool := range s.Tools() {
		byName[tool.Name] = tool
	}
	tool, ok := byName["eval_rescore"]
	if !ok {
		t.Fatal("no tool eval_rescore")
	}
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil || schema.Properties["dry-run"].Type != "boolean" {
		t.Fatalf("eval_rescore's dry-run: %s (%v), want a boolean", raw, err)
	}
	d := &mcpFakeDoer{status: 200, body: `{"run":{"id":"","kind":"rescore"},"tested":{},"items":0}`}
	if isErr, text := toolCall(t, s, d, "eval_rescore", map[string]any{"run": "r1", "dry-run": true}); isErr {
		t.Fatalf("eval_rescore with dry-run: %s", text)
	}
	if len(d.got) != 1 || d.got[0].Method != "POST" || d.got[0].Path != "/admin/v1/eval/runs/r1/rescore" || d.got[0].Query.Get("dry_run") != "true" {
		t.Fatalf("eval_rescore with dry-run sent %+v, want POST /admin/v1/eval/runs/r1/rescore?dry_run=true", d.got)
	}
	d = &mcpFakeDoer{status: 201, body: `{"id":"r2","kind":"rescore","parent_run":"r1"}`}
	if isErr, text := toolCall(t, s, d, "eval_rescore", map[string]any{"run": "r1"}); isErr {
		t.Fatalf("eval_rescore: %s", text)
	}
	if len(d.got) != 1 || d.got[0].Path != "/admin/v1/eval/runs/r1/rescore" || d.got[0].Query.Has("dry_run") {
		t.Fatalf("eval_rescore sent %+v, want POST /admin/v1/eval/runs/r1/rescore with no dry_run", d.got)
	}
}

// TestLabelEnqueueCases checks that label_enqueue takes case, a list, and sends it as the route's cases.
func TestLabelEnqueueCases(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	d := &mcpFakeDoer{status: 200, body: `{"added":2,"duplicates":0,"skipped":0}`}
	if isErr, text := toolCall(t, s, d, "label_enqueue", map[string]any{"rubric": "helpful", "from-run": "r1", "case": []any{"c01", "c02"}}); isErr {
		t.Fatalf("label_enqueue with case: %s", text)
	}
	body, err := json.Marshal(d.got[0].Body)
	if err != nil || string(body) != `{"cases":["c01","c02"],"rubric":"helpful","run":"r1"}` {
		t.Fatalf("label_enqueue sent %s (%v)", body, err)
	}
}
