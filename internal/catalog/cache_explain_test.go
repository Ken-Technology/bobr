// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

func TestCacheExplainCommand(t *testing.T) {
	c := mustFind(t, "cache", "explain")
	if c.Write || c.Print == nil {
		t.Fatalf("cache explain: write %v, print %v; want a read with a printer", c.Write, c.Print != nil)
	}
	req, err := c.Prepare(Values{"call-id": "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/calls/0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b/cache" || req.Body != nil || len(req.Header) != 0 {
		t.Fatalf("request %+v", req)
	}
	// The id is path-escaped.
	if req, err := c.Prepare(Values{"call-id": "a/b c"}); err != nil || req.Path != "/admin/v1/calls/a%2Fb%20c/cache" {
		t.Fatalf("an id with a slash: %+v, %v", req, err)
	}
	if _, err := c.Prepare(Values{}); err == nil || !strings.Contains(err.Error(), "<call-id> is required") {
		t.Errorf("no call id: %v, want a usage error naming <call-id>", err)
	}
}

func TestPrintCacheExplain(t *testing.T) {
	var buf bytes.Buffer
	both := `{"call_id":"0193-c","response_cache":{"status":"miss","reason":"not_found",
		"nearest":{"source_call_id":"0193-s","stored_at":"2026-11-20T10:00:00Z","differs":["messages"]}},
		"prompt_cache":{"vendor":"fake-a","read_tokens":0,"modeled_tokens":1536,"previous_call_id":"0193-p",
		"shared_tokens":1024,"first_difference":4096,"cause":"expired"}}`
	if err := printCacheExplain(&buf, []byte(both)); err != nil {
		t.Fatal(err)
	}
	want := "call 0193-c\n" +
		"response cache: miss (not_found)\n" +
		"  nearest entry: 0193-s, stored 2026-11-20T10:00:00Z, differs: messages\n" +
		"prompt cache: fake-a, read 0 of 1536 modeled tokens\n" +
		"  cause: expired\n" +
		"  previous call: 0193-p, shared 1024 tokens, first difference at byte 4096\n"
	if buf.String() != want {
		t.Errorf("both halves:\n%s\nwant\n%s", buf.String(), want)
	}

	for _, tc := range []struct{ name, body, want string }{
		{"no prompt half", `{"call_id":"0193-c","response_cache":{"status":"hit"}}`,
			"call 0193-c\nresponse cache: hit\nprompt cache: no fingerprint for this call\n"},
		{"nothing differs, the whole prompt shared",
			`{"call_id":"0193-c","response_cache":{"status":"miss","nearest":{"source_call_id":"0193-s","stored_at":"2026-11-20T10:00:00Z","differs":[]}},
			"prompt_cache":{"vendor":"fake-b","read_tokens":900,"modeled_tokens":900,"previous_call_id":"0193-p","shared_tokens":1024,"first_difference":-1,"cause":"hit"}}`,
			"call 0193-c\nresponse cache: miss\n  nearest entry: 0193-s, stored 2026-11-20T10:00:00Z, differs: nothing\n" +
				"prompt cache: fake-b, read 900 of 900 modeled tokens\n  cause: hit\n" +
				"  previous call: 0193-p, shared 1024 tokens, the whole prompt is shared\n"},
		{"no previous call", `{"call_id":"0193-c","response_cache":{"status":"off"},
			"prompt_cache":{"vendor":"fake-a","read_tokens":0,"modeled_tokens":0,"shared_tokens":0,"first_difference":0,"cause":"first_call"}}`,
			"call 0193-c\nresponse cache: off\nprompt cache: fake-a, read 0 of 0 modeled tokens\n  cause: first_call\n"},
	} {
		buf.Reset()
		if err := printCacheExplain(&buf, []byte(tc.body)); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if buf.String() != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.name, buf.String(), tc.want)
		}
	}
	if err := printCacheExplain(&buf, []byte(`[`)); err == nil {
		t.Error("a body that is not JSON: no error")
	}
}
