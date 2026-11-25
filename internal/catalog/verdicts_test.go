// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"testing"
)

func TestVerdictCommand(t *testing.T) {
	c, _, ok := Find([]string{"calls", "verdicts"})
	if !ok {
		t.Fatal("no calls verdicts command")
	}
	if got := ToolName(c); got != "calls_verdicts" {
		t.Fatalf("tool name %q", got)
	}
	req, err := c.Prepare(Values{"id": "a b/c"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/calls/a%20b%2Fc/verdicts" || req.Query != nil || req.Body != nil {
		t.Fatalf("request = %+v", req)
	}

	var out bytes.Buffer
	body := `{"call_id":"c-1","verdicts":[
		{"item_id":"c1","question_id":"b2b","kind":"boolean","value_num":1,"probability":0.9,"abstained":false,"probability_source":"vendor"},
		{"item_id":"c1","question_id":"size","kind":"choice","value_text":"mid","confidence":0.8,"abstained":false,"probability_source":"stated"},
		{"item_id":"c2\u001b[31m","question_id":"b2b","kind":"boolean","abstained":true,"probability_source":"vendor"}]}`
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	const want = "ITEM     QUESTION  KIND     VALUE  PROBABILITY  CONFIDENCE  ABSTAINED  SOURCE\n" +
		"c1       b2b       boolean  1      0.9          -           false      vendor\n" +
		"c1       size      choice   mid    -            0.8         false      stated\n" +
		"c2�[31m  b2b       boolean         -            -           true       vendor\n"
	if out.String() != want {
		t.Fatalf("printed:\n%s\nwant:\n%s", out.String(), want)
	}

	for _, body := range []string{`{"call_id":"c-1","verdicts":[]}`, `{"ok": true}`} {
		out.Reset()
		if err := c.Print(&out, []byte(body)); err != nil || out.String() != "no verdicts\n" {
			t.Errorf("%s printed %q, %v", body, out.String(), err)
		}
	}
}
