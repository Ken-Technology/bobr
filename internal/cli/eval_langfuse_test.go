// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/eval/importers/langfusetest"
)

func init() {
	contractNotAudited["eval import langfuse"] = "imports datasets, runs and scores from Langfuse: the server audits each dataset it writes, and an import has no dry run"
}

func TestEvalImportLangfuseCommand(t *testing.T) {
	e := evaltest.Start(t)
	lf := langfusetest.Start(t)
	for name, value := range map[string]string{"lf-public": langfusetest.PublicKey, "lf-secret": langfusetest.SecretKey} {
		if resp, body := e.Srv.Do(t, "PUT", "/admin/v1/secrets/"+name, `{"value":"`+value+`"}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("store secret %s: %d %s", name, resp.StatusCode, body)
		}
	}
	args := []string{"eval", "import", "langfuse", "--url", lf.URL, "--public-key-secret", "lf-public", "--secret-key-secret", "lf-secret",
		"--op", "support.reply", "--dataset", "smoke", "--since", "2026-01-01"}

	out := e.Srv.MustCLI(t, args...)
	want := "imported 1 datasets (2 cases), 0 runs (0 results), 0 scores\n4 scores had no matching call\nnext: bobr dataset list\n"
	if out != want {
		t.Fatalf("eval import langfuse printed:\n%s\nwant:\n%s", out, want)
	}
	for _, p := range lf.Paths() {
		if strings.HasPrefix(p, "/api/public/v3/scores?") && !strings.Contains(p, "fromTimestamp=2026-01-01T00%3A00%3A00Z") {
			t.Fatalf("--since was not sent as an RFC 3339 time: %s", p)
		}
	}

	var ans struct {
		Datasets      int      `json:"datasets"`
		Cases         int      `json:"cases"`
		SkippedNoCall int      `json:"skipped_no_call"`
		Capped        []string `json:"capped"`
	}
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, append(args, "--json")...)), &ans); err != nil || ans.Datasets != 1 || ans.Cases != 0 ||
		ans.SkippedNoCall != 4 || ans.Capped == nil {
		t.Fatalf("eval import langfuse --json: %v %+v", err, ans)
	}

	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, "key", "create", "lf-change", "--role", "change", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	admin := e.Srv.Env["BOBR_KEY"]
	e.Srv.Env["BOBR_KEY"] = created.Key
	_, errOut, code := e.Srv.CLI(t, args...)
	e.Srv.Env["BOBR_KEY"] = admin
	if code != 5 || !strings.Contains(errOut, "forbidden") {
		t.Fatalf("with a change key: exit %d, stderr %q; want 5", code, errOut)
	}

	before := len(lf.Paths())
	_, errOut, code = e.Srv.CLI(t, append(args[:len(args)-1], "yesterday")...)
	if code == 0 || !strings.Contains(errOut, "--since must be a date like 2026-10-01") || len(lf.Paths()) != before {
		t.Fatalf("--since yesterday: exit %d, stderr %q, %d requests to Langfuse", code, errOut, len(lf.Paths())-before)
	}
}
