// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestLedgerImportJSONKeepsStderrEmpty is L6: under --json a successful import prints one JSON answer on
// stdout and nothing on stderr, not even the progress of each batch, which the text form prints there.
func TestLedgerImportJSONKeepsStderrEmpty(t *testing.T) {
	srv := servertest.Start(t)
	var file strings.Builder
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&file, `{"external_id":"json-ext-%d","started_at":"2026-09-01T10:00:00Z","operation":"support.reply",`+
			`"model":"small-1","vendor":"fake-a","status":"ok","usage":{"input_tokens":10,"output_tokens":5},`+
			`"cost_usd":0.000020000,"cost_source":"price_table"}`+"\n", i)
	}
	path := filepath.Join(t.TempDir(), "calls.ndjson")
	if err := os.WriteFile(path, []byte(file.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := srv.CLI(t, "ledger", "import", path, "--batch", "2", "--json")
	dec := json.NewDecoder(strings.NewReader(stdout))
	var got struct {
		Inserted int64 `json:"inserted"`
		Skipped  int64 `json:"skipped"`
		Lines    int64 `json:"lines"`
	}
	if err := dec.Decode(&got); err != nil || dec.More() || code != 0 || stderr != "" ||
		got.Inserted != 5 || got.Skipped != 0 || got.Lines != 5 {
		t.Fatalf("ledger import --json: exit %d, %v, stdout %q, stderr %q", code, err, stdout, stderr)
	}

	// Without --json the progress goes to stderr, one line per batch.
	stdout, stderr, code = srv.CLI(t, "ledger", "import", path, "--batch", "2")
	if code != 0 || stdout != "5 lines: 0 inserted, 5 skipped\n" || strings.Count(stderr, " skipped\n") != 3 || !strings.HasPrefix(stderr, "lines 1-2: ") {
		t.Fatalf("ledger import: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
