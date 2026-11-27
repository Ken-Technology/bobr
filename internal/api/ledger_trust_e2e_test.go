// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestTrustedImportReplacesPostedTwin: a call key posts a row with an external_id an admin's import then carries.
// The import's row takes the posted row's place, so spend is the import's cost, and posting the row again is
// skipped.
func TestTrustedImportReplacesPostedTwin(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "app-1", "--role", "call", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	posted := ingestBody(t, ingestRow(map[string]any{"external_id": "twin-x", "model": "small-1", "vendor": "fake-a",
		"usage": map[string]any{"input_tokens": 12, "output_tokens": 5}}))
	post := func() string {
		t.Helper()
		resp, got := srv.Do(t, "POST", "/v1/ledger/calls", posted, "Authorization", "Bearer "+created.Key)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("post: %d %s", resp.StatusCode, got)
		}
		return strings.TrimSpace(string(got))
	}
	if got := post(); got != `{"inserted":1,"skipped":0}` {
		t.Fatalf("post: %s", got)
	}

	line, err := json.Marshal(map[string]any{"external_id": "twin-x", "started_at": "2026-09-01T10:00:00Z",
		"operation": "support.reply", "model": "small-1", "vendor": "fake-a", "status": "ok",
		"usage": map[string]any{"input_tokens": 12, "output_tokens": 5}, "cost_usd": 0.75, "cost_source": "vendor_reported"})
	if err != nil {
		t.Fatal(err)
	}
	resp, got := srv.Do(t, "POST", "/admin/v1/ledger/import", string(line)+"\n", "Content-Type", "application/x-ndjson")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"inserted":1,"skipped":0}` {
		t.Fatalf("import: %d %s; want the imported row inserted", resp.StatusCode, got)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{ExternalID: "twin-x"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows of twin-x: %d, %v; want 1", len(rows), err)
	}
	if r := rows[0]; !r.Trusted || r.Source != core.SourceImport || r.CostUSD != 0.75 || r.CostSource != core.CostVendorReported {
		t.Fatalf("row of twin-x: trusted %v, source %q, cost %v %q; want the import's, 0.75 vendor_reported",
			r.Trusted, r.Source, r.CostUSD, r.CostSource)
	}
	if _, total := spendAnswer(t, srv, ""); total.Calls != 1 || !spendNear(total.CostUSD, 0.75) {
		t.Fatalf("spend: %+v; want 1 call costing the import's 0.75", total)
	}

	if got := post(); got != `{"inserted":0,"skipped":1}` {
		t.Fatalf("post again: %s; want the row skipped", got)
	}
}
