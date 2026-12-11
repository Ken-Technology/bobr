// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// When bobr stops answering after a batch was imported, bobr prompt archive import still reports what it did and
// exits as unreachable: under --json the totals, "lines" and the error; in text the batch's counts and the rerun hint.
func TestPromptArchiveImportUnreachableAfterABatch(t *testing.T) {
	var mu sync.Mutex
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		posts++
		second := posts%2 == 0
		mu.Unlock()
		if second { // the second batch of each run: the connection drops with no answer
			if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
				_ = conn.Close()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"inserted": 5000, "skipped": 0, "out_of_order": 0, "dry_run": false}`)
	}))
	t.Cleanup(srv.Close)
	var b strings.Builder
	for i := range 5001 { // two batches: 5,000 lines and 1
		fmt.Fprintf(&b, `{"name":"bulk/a","spec":{"type":"text","text":"v"},"origin_at":"2024-01-01T00:00:00Z","external_id":"b-%d"}`+"\n", i)
	}
	env := map[string]string{"BOBR_URL": srv.URL, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}

	out, stderr, code := run(env, b.String(), "prompt", "archive", "import", "-", "--json")
	var got struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Inserted int64 `json:"inserted"`
		Lines    int64 `json:"lines"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != cli.ExitNetwork || got.Inserted != 5000 || got.Lines != 5001 ||
		got.Error == nil || got.Error.Code != cli.CodeUnreachable || !strings.Contains(got.Error.Message, "cannot reach bobr") || stderr != "" {
		t.Fatalf("--json: exit %d, stdout %s, stderr %q (%v)", code, out, stderr, err)
	}

	out, stderr, code = run(env, b.String(), "prompt", "archive", "import", "-")
	if code != cli.ExitNetwork || out != "" || !strings.Contains(stderr, "lines 1-5000: 5000 inserted, 0 skipped, 0 out of order\nerror: cannot reach bobr") ||
		!strings.HasSuffix(stderr, "\nearlier batches were imported; running the import again is safe: versions are matched by external_id\n") {
		t.Fatalf("text: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}
