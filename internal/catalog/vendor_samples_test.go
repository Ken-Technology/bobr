// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestMappedVendorTestCommand(t *testing.T) {
	cmd, _, ok := Find([]string{"vendor", "test"})
	if !ok || cmd.Write || cmd.CLIOnly {
		t.Fatalf("vendor test: found %v, write %v, cli only %v", ok, cmd.Write, cmd.CLIOnly)
	}
	if ToolName(cmd) != "vendor_test" {
		t.Fatalf("tool name %s", ToolName(cmd))
	}
	req, err := cmd.Prepare(Values{"name": "fake/j", "type": "evaluation"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	if req.Method != "POST" || req.Path != "/admin/v1/vendors/fake%2Fj/test" || string(body) != `{"type":"evaluation"}` {
		t.Fatalf("request %s %s %s", req.Method, req.Path, body)
	}
	if _, err := cmd.Prepare(Values{"name": "fake-j"}); err == nil {
		t.Fatal("--type is not required")
	}

	for _, c := range []struct {
		body string
		want int
	}{{`{"passed": false}`, 7}, {`{"passed": true}`, 0}, {`{"ok": true}`, 8}, {`{"passed": null}`, 8}, {`not json`, 8}, {``, 8}} {
		if got := cmd.Exit([]byte(c.body)); got != c.want {
			t.Errorf("Exit(%s) = %d, want %d", c.body, got, c.want)
		}
	}

	var out bytes.Buffer
	err = cmd.Print(&out, []byte(`{"vendor": "fake-j", "passed": false, "samples": [
		{"index": 1, "type": "evaluation", "passed": true, "request": {"subjects": [ {"ref": "a"} ]}, "answer": {"verdicts": []}},
		{"index": 2, "type": "evaluation", "passed": false, "request": {"a": 1}, "error": "mapping.evaluation.response: sample 2: no such key: result"}]}`))
	want := "sample 1 (evaluation): passed\n" +
		`  request: {"subjects":[{"ref":"a"}]}` + "\n" +
		`  answer: {"verdicts":[]}` + "\n" +
		"sample 2 (evaluation): failed: mapping.evaluation.response: sample 2: no such key: result\n" +
		`  request: {"a":1}` + "\n" +
		"1 of 2 samples passed\n"
	if err != nil || out.String() != want {
		t.Fatalf("print: %v\n got  %q\n want %q", err, out.String(), want)
	}
	if !strings.Contains(cmd.Summary, "7 when one fails") {
		t.Fatalf("summary %q", cmd.Summary)
	}
}
