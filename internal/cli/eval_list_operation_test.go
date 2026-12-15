// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// bobr eval list shows each run's operation, result and cost, and refuses an answer that ignored --operation, as a
// server older than the filter gives.
func TestEvalListOperationResultCost(t *testing.T) {
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/v1/eval/runs" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	const run = `"kind":"run","suite":"smoke","status":"done","spent_usd":0.000012,"created_at":"2026-03-01T10:00:00Z"`
	const want = "listing eval runs by operation needs a newer bobr server"

	// The columns: a run with a verdict, and a calibration run with none.
	body = `{"runs":[{"id":"r1",` + run + `,"operation":"support.reply","verdict":{"candidate":"variant:b","role":"candidate",` +
		`"result":"passed","against":"baseline","n":20,"score":1,"low":0.8,"high":1,"min_n":20,"sentence":"s","reasons":[]}},` +
		`{"id":"r2","kind":"calibration","status":"done","spent_usd":0,"created_at":"2026-03-01T09:00:00Z"}]}`
	out, errOut, code := contractRun(t, srv.URL, "eval", "list")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != cli.ExitOK || errOut != "" || len(lines) != 3 {
		t.Fatalf("eval list: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if got := strings.Join(strings.Fields(lines[0]), " "); got != "ID KIND SUITE OPERATION STATUS RESULT COST CREATED" {
		t.Errorf("header %q", lines[0])
	}
	if got := strings.Join(strings.Fields(lines[1]), " "); got != "r1 run smoke support.reply done passed $0.000012 2026-03-01T10:00:00Z" {
		t.Errorf("row %q", lines[1])
	}
	if got := strings.Join(strings.Fields(lines[2]), " "); got != "r2 calibration - - done - $0.000000 2026-03-01T09:00:00Z" {
		t.Errorf("calibration row %q", lines[2])
	}

	// --operation on a server that filters: every run is of the operation, so it prints.
	body = `{"runs":[{"id":"r1",` + run + `,"operation":"support.reply"}]}`
	if out, errOut, code = contractRun(t, srv.URL, "eval", "list", "--operation", "support.reply"); code != cli.ExitOK || errOut != "" ||
		!strings.Contains(out, "support.reply") {
		t.Fatalf("a filtered answer: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	// An old server: a row with no operation, or with another one. Refused, under --json too.
	for _, b := range []string{
		`{"runs":[{"id":"r1",` + run + `}]}`,
		`{"runs":[{"id":"r1",` + run + `,"operation":"support.reply"},{"id":"r3",` + run + `,"operation":"support.classify"}]}`,
	} {
		body = b
		out, errOut, code = contractRun(t, srv.URL, "eval", "list", "--operation", "support.reply", "--json")
		v := contractJSON(t, "eval list --operation on an old server", out)
		if msg, _ := v["error"].(map[string]any)["message"].(string); code != cli.ExitAPI || contractErrorCode(v) != cli.CodeUnsupported ||
			!strings.Contains(msg, want) || errOut != "" {
			t.Fatalf("answer %s: exit %d, stdout %s, stderr %q", b, code, out, errOut)
		}
	}
}
