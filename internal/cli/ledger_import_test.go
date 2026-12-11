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

// When bobr stops answering after a batch was imported, bobr ledger import still reports what it did and exits as
// unreachable: under --json the totals, "lines" and the error; in text the batch's counts and the rerun hint.
func TestLedgerImportUnreachableAfterABatch(t *testing.T) {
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
		_, _ = io.WriteString(w, `{"inserted": 2, "skipped": 0}`)
	}))
	t.Cleanup(srv.Close)
	var b strings.Builder
	for i := range 3 { // two batches with --batch 2: 2 lines and 1
		fmt.Fprintf(&b, `{"external_id":"row-%d"}`+"\n", i)
	}
	env := map[string]string{"BOBR_URL": srv.URL, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}

	out, stderr, code := run(env, b.String(), "ledger", "import", "-", "--batch", "2", "--json")
	var got struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Inserted int64 `json:"inserted"`
		Lines    int64 `json:"lines"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != cli.ExitNetwork || got.Inserted != 2 || got.Lines != 3 ||
		got.Error == nil || got.Error.Code != cli.CodeUnreachable || !strings.Contains(got.Error.Message, "cannot reach bobr") || stderr != "" {
		t.Fatalf("--json: exit %d, stdout %s, stderr %q (%v)", code, out, stderr, err)
	}

	out, stderr, code = run(env, b.String(), "ledger", "import", "-", "--batch", "2")
	if code != cli.ExitNetwork || out != "" || !strings.Contains(stderr, "lines 1-2: 2 inserted, 0 skipped\nerror: cannot reach bobr") ||
		!strings.HasSuffix(stderr, "\n2 rows were inserted before the error; running the import again is safe: rows already stored are skipped by external_id\n") {
		t.Fatalf("text: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

// When bobr cannot be reached at all, nothing was inserted, so there is no rerun hint.
func TestLedgerImportUnreachableFirstBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing listens there any more
	env := map[string]string{"BOBR_URL": url, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
	out, stderr, code := run(env, `{"external_id":"row-1"}`+"\n", "ledger", "import", "-")
	if code != cli.ExitNetwork || out != "" || !strings.HasPrefix(stderr, "error: cannot reach bobr") || strings.Contains(stderr, "running the import again") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}
