// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func promptCheckCommand(t *testing.T) Command {
	t.Helper()
	c, _, ok := Find([]string{"prompt", "check"})
	if !ok {
		t.Fatal("no prompt check command")
	}
	return c
}

func TestPromptCheckBuild(t *testing.T) {
	c := promptCheckCommand(t)
	if c.Write || c.CLIOnly || ToolName(c) != "prompt_check" {
		t.Fatalf("prompt check: write %v, CLI only %v, tool %s; want a read the MCP serves as prompt_check", c.Write, c.CLIOnly, ToolName(c))
	}
	// The CLI passes a positional word as a string, the MCP server a number; label defaults to production.
	for _, v := range []Values{{"name": "support/reply-system", "version": "3"}, {"name": "support/reply-system", "version": 3.0}} {
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatal(err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/prompts/support%2Freply-system/check" || req.Query != nil ||
			!reflect.DeepEqual(req.Body, map[string]any{"version": 3, "label": "production"}) {
			t.Fatalf("request = %+v", req)
		}
	}
	req, err := c.Prepare(Values{"name": "support/reply-system", "version": "2", "label": "staging"})
	if err != nil || !reflect.DeepEqual(req.Body, map[string]any{"version": 2, "label": "staging"}) {
		t.Fatalf("request with --label = %+v, %v", req, err)
	}
	for _, bad := range []any{"0", "three", "-1", 0} {
		if _, err := c.Prepare(Values{"name": "a", "version": bad}); err == nil || err.Error() != "the version must be a whole number, 1 or more" {
			t.Errorf("version %v: %v", bad, err)
		}
	}
}

func TestPromptCheckExit(t *testing.T) {
	c := promptCheckCommand(t)
	advisory := `{"name":"support/reply-system","label":"production","from_version":1,"version":3,"protected":true,"ok":true,` +
		`"checks":[{"name":"render","ok":true,"message":"1 example renders"},{"name":"evals","ok":false,"message":"score fell","advisory":true}]}`
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"ok": false}`, 7},
		{`{"ok": true}`, 0},
		{`{}`, 8},
		{`{"changed": false}`, 8},
		{`{"ok": null}`, 8},
		{`not json`, 8},
		{``, 8},
		{advisory, 0},
	} {
		if got := c.Exit([]byte(tc.body)); got != tc.want {
			t.Errorf("Exit(%s) = %d, want %d", tc.body, got, tc.want)
		}
	}

	var out bytes.Buffer
	if err := c.Print(&out, []byte(advisory)); err != nil {
		t.Fatal(err)
	}
	if want := "ok    render  1 example renders\nwarn  evals   score fell\nall checks that count pass; 1 advisory warning\n"; out.String() != want {
		t.Errorf("advisory answer printed %q, want %q", out.String(), want)
	}
}

func TestPromptCheckPrint(t *testing.T) {
	c := promptCheckCommand(t)
	for _, tc := range []struct{ body, want string }{
		{`{"ok":false,"checks":[{"name":"render","ok":true,"message":"1 example renders"},` +
			`{"name":"variables","ok":false,"message":"v3 needs variable plan, which v1 does not declare"},` +
			`{"name":"includes","ok":true,"message":"no includes"}]}`,
			"ok    render     1 example renders\n" +
				"FAIL  variables  v3 needs variable plan, which v1 does not declare\n" +
				"ok    includes   no includes\n" +
				"1 of 3 checks fail\n"},
		{`{"ok":true,"checks":[{"name":"render","ok":true,"message":"no examples"},{"name":"variables","ok":true,"message":"new label"}]}`,
			"ok    render     no examples\nok    variables  new label\nall checks pass\n"},
		{`{"ok":true,"checks":[{"name":"a","ok":false,"advisory":true},{"name":"b","ok":false,"advisory":true}]}`,
			"warn  a  \nwarn  b  \nall checks that count pass; 2 advisory warnings\n"},
		{`{"label":"production","from_version":3,"version":3,"ok":true,"checks":[]}`, "production already names v3; nothing to check\n"},
		{`{"ok": true}`, "no checks ran\n"},
		{`{"changed": false}`, "no checks ran\n"},
	} {
		var out bytes.Buffer
		if err := c.Print(&out, []byte(tc.body)); err != nil {
			t.Fatalf("Print(%s): %v", tc.body, err)
		}
		if out.String() != tc.want {
			t.Errorf("Print(%s) = %q, want %q", tc.body, out.String(), tc.want)
		}
	}
	if err := c.Print(&bytes.Buffer{}, []byte("not json")); err == nil || !strings.Contains(err.Error(), "invalid character") {
		t.Errorf("Print of a body that is not JSON: %v", err)
	}
}
