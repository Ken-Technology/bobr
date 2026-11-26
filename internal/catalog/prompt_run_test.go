// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// promptRunCommand is the registered prompt run command.
func promptRunCommand(t *testing.T) Command {
	t.Helper()
	c, rest, ok := Find([]string{"prompt", "run"})
	if !ok || len(rest) != 0 || len(c.Path) != 2 || c.Path[1] != "run" {
		t.Fatalf("prompt run is not registered: %+v", c.Path)
	}
	return c
}

func TestPromptRunBuild(t *testing.T) {
	c := promptRunCommand(t)
	if c.Write || !c.Mutates {
		t.Errorf("prompt run: Write %v, Mutates %v; want a command that mutates without being a registry write", c.Write, c.Mutates)
	}
	hi := `"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}]`
	for _, tc := range []struct {
		name string
		in   Values
		want string // the body as JSON
	}{
		{"label", Values{"name": "support/reply-system", "label": "staging", "op": "support.reply"},
			`{"columns":[{"operation":"support.reply","prompt":{"name":"support/reply-system","label":"staging"}}]}`},
		{"version, vars and a message",
			Values{"name": "support/reply-system", "version": 2, "op": "support.reply", "message": "Hi",
				"var": []string{"customer_name=Bo", "product=a=b", "customer_name=Ana", "empty="}},
			`{"variables":{"customer_name":"Ana","product":"a=b","empty":""},` + hi + `,` +
				`"columns":[{"operation":"support.reply","prompt":{"name":"support/reply-system","version":2}}]}`},
		{"model alone, the production label",
			Values{"name": "support/reply-system", "model": "small-1", "thinking": "high"},
			`{"columns":[{"model":"small-1","thinking":"high","prompt":{"name":"support/reply-system"}}]}`},
		{"op and model", Values{"name": "a/b", "op": "support.reply", "model": "small-2"},
			`{"columns":[{"operation":"support.reply","model":"small-2","prompt":{"name":"a/b"}}]}`},
	} {
		req, err := c.Prepare(tc.in)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
			t.Fatal(err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/playground/runs" || !reflect.DeepEqual(renderBodyOf(t, req), want) {
			t.Errorf("%s: %s %s %v, want POST /admin/v1/playground/runs %s", tc.name, req.Method, req.Path, renderBodyOf(t, req), tc.want)
		}
		if req.Header[core.HeaderReason] != "" {
			t.Errorf("%s: a reason header %q, want none: prompt run is not a Write", tc.name, req.Header[core.HeaderReason])
		}
	}

	for _, tc := range []struct {
		name string
		in   Values
		want string
	}{
		{"both version and label", Values{"name": "a/b", "op": "o", "version": 2, "label": "production"}, "set --version or --label, not both"},
		{"version 0", Values{"name": "a/b", "op": "o", "version": 0}, "--version must be 1 or more"},
		{"no op and no model", Values{"name": "a/b", "version": 1}, "set --op, --model or both"},
		{"var without =", Values{"name": "a/b", "op": "o", "var": []string{"customer_name"}}, `--var must be name=value, not "customer_name"`},
		{"var without a name", Values{"name": "a/b", "op": "o", "var": []string{"=x"}}, `--var must be name=value, not "=x"`},
		{"no name", Values{"op": "o"}, "<name> is required: bobr prompt run <name>"},
	} {
		if _, err := c.Prepare(tc.in); err == nil || err.Error() != tc.want {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestPromptRunPrintExit(t *testing.T) {
	c := promptRunCommand(t)
	for _, tc := range []struct {
		name, body, out string
		exit            int
	}{
		{"an answer",
			`{"run":"playground-1","columns":[{"call_id":"c1","model":"small-1","vendor":"fake-a",` +
				`"response":{"content":[{"type":"text","text":"Hello"},{"type":"thinking","text":"hmm"},{"type":"text","text":"there"}]},` +
				`"usage":{"input_tokens":12,"output_tokens":5},"cost_usd":0.000022,"latency_ms":31}]}`,
			"Hello\nthere\nsmall-1 via fake-a: 12 in, 5 out tokens, $0.000022, 31 ms, call c1\n", 0},
		{"an answer ending in a newline",
			`{"columns":[{"call_id":"c2","model":"small-1","vendor":"fake-a","response":{"content":[{"type":"text","text":"Done\n"}]},` +
				`"usage":{"input_tokens":1,"output_tokens":2},"cost_usd":0.0000051,"latency_ms":0}]}`,
			"Done\nsmall-1 via fake-a: 1 in, 2 out tokens, $0.000005, 0 ms, call c2\n", 0},
		{"a missing variable",
			`{"columns":[{"call_id":"c3","error":{"status":400,"code":"invalid","message":"prompt a/b: missing variable plan"}}]}`,
			"error: invalid: prompt a/b: missing variable plan\n", 5},
		{"an unknown prompt",
			`{"columns":[{"error":{"status":404,"code":"not_found","message":"prompt a/b does not exist"}}]}`,
			"error: not_found: prompt a/b does not exist\n", 5},
		{"a test spend cap",
			`{"columns":[{"call_id":"c4","error":{"status":429,"code":"budget_exceeded","message":"test spend cap tests:playground-daily reached","kind":"budget"}}]}`,
			"error: budget_exceeded: test spend cap tests:playground-daily reached\n", 6},
		{"a vendor error",
			`{"columns":[{"call_id":"c5","error":{"status":502,"code":"vendor_error","message":"vendor fake-a: server_error","kind":"server_error"}}]}`,
			"error: vendor_error: vendor fake-a: server_error\n", 6},
		{"the first column decides",
			`{"columns":[{"call_id":"c6","model":"m","vendor":"v","response":{"content":[]},"usage":{},"cost_usd":0,"latency_ms":1},` +
				`{"error":{"status":429,"code":"budget_exceeded","message":"x"}}]}`,
			"\nm via v: 0 in, 0 out tokens, $0.000000, 1 ms, call c6\n", 0},
		{"no columns", `{"ok": true}`, "", 0},
	} {
		var out bytes.Buffer
		if err := c.Print(&out, []byte(tc.body)); err != nil {
			t.Errorf("%s: print: %v", tc.name, err)
		}
		if out.String() != tc.out {
			t.Errorf("%s: printed %q, want %q", tc.name, out.String(), tc.out)
		}
		if got := c.Exit([]byte(tc.body)); got != tc.exit {
			t.Errorf("%s: exit %d, want %d", tc.name, got, tc.exit)
		}
	}
}
