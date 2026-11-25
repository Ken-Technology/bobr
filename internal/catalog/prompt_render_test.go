// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// promptRenderCommand is the registered prompt render command.
func promptRenderCommand(t *testing.T) Command {
	t.Helper()
	c, rest, ok := Find([]string{"prompt", "render"})
	if !ok || len(rest) != 0 || len(c.Path) != 2 {
		t.Fatalf("prompt render is not registered: %+v", c.Path)
	}
	return c
}

// renderBodyOf is the JSON body req sends, decoded.
func renderBodyOf(t *testing.T, req Request) map[string]any {
	t.Helper()
	b, err := json.Marshal(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPromptRenderBuild(t *testing.T) {
	c := promptRenderCommand(t)
	for _, tc := range []struct {
		name string
		in   Values
		want string // the body as JSON
	}{
		{"name only", Values{"name": "support/reply-system"}, `{"name":"support/reply-system"}`},
		{"vars in order, the later winning",
			Values{"name": "a/b", "var": []string{"x=1", "y=two=2", "x=3", "z="}},
			`{"name":"a/b","variables":{"x":"3","y":"two=2","z":""}}`},
		{"vars file merged, --var winning",
			Values{"name": "a/b", "version": 4, "vars-file": `{"customer_name":"Bo","n":3,"ok":true,"product":"Widget"}`,
				"var": []string{"customer_name=Ana"}},
			`{"name":"a/b","version":4,"variables":{"customer_name":"Ana","n":3,"ok":true,"product":"Widget"}}`},
		{"label", Values{"name": "a/b", "label": "latest"}, `{"name":"a/b","label":"latest"}`},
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
		if req.Method != "POST" || req.Path != "/admin/v1/prompts/render" || !reflect.DeepEqual(renderBodyOf(t, req), want) {
			t.Errorf("%s: %s %s %v, want POST /admin/v1/prompts/render %s", tc.name, req.Method, req.Path, renderBodyOf(t, req), tc.want)
		}
	}

	for _, tc := range []struct {
		name string
		in   Values
		want string
	}{
		{"both version and label", Values{"name": "a/b", "version": 2, "label": "production"}, "set --version or --label, not both"},
		{"var without =", Values{"name": "a/b", "var": []string{"customer_name"}}, `--var must be name=value, not "customer_name"`},
		{"var without a name", Values{"name": "a/b", "var": []string{"=x"}}, `--var must be name=value, not "=x"`},
		{"vars file not an object", Values{"name": "a/b", "vars-file": `["a"]`}, "--vars-file must hold a JSON object of variables"},
		{"vars file null", Values{"name": "a/b", "vars-file": `null`}, "--vars-file must hold a JSON object of variables"},
		{"no name", Values{}, "<name> is required: bobr prompt render <name>"},
	} {
		if _, err := c.Prepare(tc.in); err == nil || err.Error() != tc.want {
			t.Errorf("%s: error %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestPromptRenderPrint(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"text byte for byte", `{"type":"text","text":"You answer for Widget.\n\n","missing":[],"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}]}`,
			"You answer for Widget.\n\n"},
		{"text with no newline adds none", `{"type":"text","text":"Hi Ana.","missing":[]}`, "Hi Ana."},
		{"missing variables", `{"type":"text","text":"Hi {{a}} {{b}}","missing":["a","b"]}`, "Hi {{a}} {{b}}\nmissing variables: a, b\n"},
		{"chat sections",
			`{"type":"chat","system":[{"type":"text","text":"Sort the ticket."},{"type":"text","text":"Be brief."}],` +
				`"messages":[{"role":"user","content":[{"type":"text","text":"Where is my order?"}]},{"role":"assistant","content":[{"type":"text","text":"Category:"}]}],"missing":[]}`,
			"## system\nSort the ticket.\nBe brief.\n\n## user\nWhere is my order?\n\n## assistant\nCategory:\n"},
		{"chat without system", `{"type":"chat","messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}],"missing":["product"]}`,
			"## user\nHi\n\nmissing variables: product\n"},
		{"neither", `{"ok": true}`, ""},
	} {
		var out bytes.Buffer
		if err := printPromptRender(&out, []byte(tc.body)); err != nil || out.String() != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.name, out.String(), err, tc.want)
		}
	}
}
