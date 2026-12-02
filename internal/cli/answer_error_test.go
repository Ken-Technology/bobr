// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestErrorAnswerNamesFlags checks that an error answer naming a header the CLI sends from a flag names the flag,
// in text and under --json, for a catalog write and a local command: a change key's write without --on-behalf-of
// is told to give --on-behalf-of, not X-Bobr-On-Behalf-Of. An error answer that names no such header is printed as
// it came.
func TestErrorAnswerNamesFlags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet: // price set reads the model first
			_, _ = io.WriteString(w, `{"kind": "model", "name": "swift-1", "version": 1, "spec": {}}`)
		case r.Header.Get("X-Bobr-On-Behalf-Of") != "":
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error": {"code": "conflict", "message": "group support exists"}}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid","message":"X-Bobr-On-Behalf-Of is required for a change key: name the person or issue the change is for"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	env := map[string]string{"BOBR_URL": srv.URL, "BOBR_KEY": "bobr_change", "HOME": t.TempDir()}
	const want = "--on-behalf-of is required for a change key: name the person or issue the change is for"

	for _, args := range [][]string{
		{"group", "add", "support", "--reason", "a group for support"},
		{"price", "set", "swift-1", "--input", "1", "--output", "2", "--reason", "list price"},
	} {
		out, errOut, code := run(env, "", args...)
		if code != 5 || out != "" || errOut != "error: invalid: "+want+"\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 5 and the message naming the flag", args[0], code, out, errOut)
		}
		out, errOut, code = run(env, "", append(args, "--json")...)
		var ans struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &ans); err != nil || code != 5 || errOut != "" ||
			ans.Error.Code != "invalid" || ans.Error.Message != want {
			t.Errorf("%s --json: exit %d, stdout %q, stderr %q; want exit 5 and the message naming the flag", args[0], code, out, errOut)
		}
	}

	// An answer that names no such header comes back as it came.
	out, _, code := run(env, "", "group", "add", "support", "--reason", "r", "--on-behalf-of", "OPS-7", "--json")
	if code != 5 || out != "{\n  \"error\": {\n    \"code\": \"conflict\",\n    \"message\": \"group support exists\"\n  }\n}\n" {
		t.Errorf("a conflict: exit %d, stdout %q", code, out)
	}
}
