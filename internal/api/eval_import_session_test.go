// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// esImport posts the json import of file with mapping, for tenant.
func esImport(t *testing.T, srv *servertest.Server, file, mapping, tenant string) (*http.Response, []byte) {
	t.Helper()
	body := `{"file":"` + base64.StdEncoding.EncodeToString([]byte(file)) + `","encoding":"base64","map":` + jsonText(mapping) +
		`,"tenant":` + jsonText(tenant) + `}`
	return srv.Do(t, "POST", "/admin/v1/eval/import?format=json", body)
}

// A json mapping's session_id names the session of each imported result: the result and its scores carry it, so the
// session scores delete of the run's tenant removes that session's imported ratings, with their output, and leaves the
// tenant's other sessions and another tenant's run of the same session. A session_id that is missing, not text, or
// holds a control character is refused, and the import writes nothing.
func TestEvalImportSessionID(t *testing.T) {
	srv := servertest.Start(t)
	const mapping = "items: items\ncase_id: id\nsession_id: chat\noutput: out\nscores:\n  - name: rating\n    value: s\n"
	for _, c := range []struct{ file, want string }{
		{`{"items":[{"id":"r1","out":"good","s":1}]}`, "item 0: session_id path chat is missing"},
		{`{"items":[{"id":"r1","chat":true,"out":"good","s":1}]}`, "item 0: session_id path chat is not a string or a number"},
		{`{"items":[{"id":"r1","chat":"chat\u0001","out":"good","s":1}]}`,
			"result 0: its session_id must be at most 256 bytes of valid UTF-8, with no control characters"},
	} {
		resp, body := esImport(t, srv, c.file, mapping, "acme")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.want)
	}
	if n := tdCount(t, srv, `eval_runs`); n != 0 {
		t.Fatalf("refused imports wrote %d runs", n)
	}

	const file = `{"items":[{"id":"r1","chat":"chat-1","out":"good","s":1},{"id":"r2","chat":"chat-1","out":"fine","s":0.5},` +
		`{"id":"r3","chat":"chat-2","out":"bad","s":0}]}`
	for _, tenant := range []string{"acme", "beta"} {
		if resp, body := esImport(t, srv, file, mapping, tenant); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s's import: %d %s", tenant, resp.StatusCode, body)
		}
	}
	for q, want := range map[string]int{
		`eval_results WHERE session_id = 'chat-1'`:                       4,
		`eval_results WHERE session_id = 'chat-2'`:                       2,
		`eval_scores WHERE session_id = 'chat-1' AND run_id IS NOT NULL`: 4,
	} {
		if n := tdCount(t, srv, q); n != want {
			t.Fatalf("%s: %d, want %d", q, n, want)
		}
	}

	resp, body := srv.Do(t, "DELETE", tdPath("acme", "chat-1")+"?dry_run=true", "")
	want := core.SessionScoreDeletion{Scores: 2, EvalResults: 2}
	if dry := tkDecode[core.SessionScoreDeleteResult](t, body); resp.StatusCode != http.StatusOK || dry.Counts != want {
		t.Fatalf("dry run: %d %s, want %+v", resp.StatusCode, body, want)
	}
	resp, body = srv.Do(t, "DELETE", tdPath("acme", "chat-1"), "", core.HeaderReason, "the user purged the chat")
	if res := tkDecode[core.SessionScoreDeleteResult](t, body); resp.StatusCode != http.StatusOK || res.Counts != want || res.ChangeID == 0 {
		t.Fatalf("delete: %d %s, want %+v", resp.StatusCode, body, want)
	}
	for q, want := range map[string]int{
		`eval_results r JOIN eval_runs u ON u.id = r.run_id WHERE r.session_id = 'chat-1' AND u.tenant = 'acme'`: 0,
		`eval_scores e JOIN eval_runs u ON u.id = e.run_id WHERE e.session_id = 'chat-1' AND u.tenant = 'acme'`:  0,
		`eval_results r JOIN eval_runs u ON u.id = r.run_id WHERE r.session_id = 'chat-1' AND u.tenant = 'beta'`: 2,
		`eval_results WHERE session_id = 'chat-2'`:                                                               2,
		`eval_runs`: 2,
	} {
		if n := tdCount(t, srv, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
}
