// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestOtelStatusRoute(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", "http://127.0.0.1:4318/v1/traces", "--reason", "setup")
	now := time.Now().UTC().Truncate(time.Second)
	rows := []core.ExportHealth{
		{Project: srv.Project, Exporter: "local", Instance: "inst-a", LastSuccessAt: now.Add(-time.Minute), Sent: 4, UpdatedAt: now},
		{Project: srv.Project, Exporter: "local", Instance: "inst-b", LastErrorAt: now.Add(-time.Minute),
			LastError: "the exporter answered 503", Failed: 2, UpdatedAt: now},
		{Project: "elsewhere", Exporter: "local", Instance: "inst-a", Sent: 9, UpdatedAt: now},
		// An exporter deleted from the settings: its fresh row is left out.
		{Project: srv.Project, Exporter: "gone", Instance: "inst-a", LastErrorAt: now, LastError: "the exporter answered 503",
			Failed: 2, UpdatedAt: now},
	}
	if err := srv.Store.PutExportHealth(context.Background(), rows); err != nil {
		t.Fatal(err)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/otel/status", "", "Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var st core.OtelStatus
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Exporters) != 2 {
		t.Fatalf("exporters %+v, want the project's two rows of exporter local", st.Exporters)
	}
	for i, want := range rows[:2] {
		got := st.Exporters[i]
		if got.Project != want.Project || got.Exporter != want.Exporter || got.Instance != want.Instance || got.Sent != want.Sent ||
			got.Failed != want.Failed || got.LastError != want.LastError || !got.LastSuccessAt.Equal(want.LastSuccessAt) ||
			!got.LastErrorAt.Equal(want.LastErrorAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
			t.Errorf("row %d: %+v, want %+v", i, got, want)
		}
	}
	// Nothing ingested today: every outcome of the ledger rows and of the trace store reads 0.
	outcomes := slices.Concat(core.IngestOutcomes, core.SpanOutcomes)
	if day := time.Now().UTC().Format(time.DateOnly); st.Ingest.Day != day || len(st.Ingest.Counts) != len(outcomes) {
		t.Errorf("ingest %+v, want day %s with every outcome", st.Ingest, day)
	}
	for _, o := range outcomes {
		if n, ok := st.Ingest.Counts[o]; !ok || n != 0 {
			t.Errorf("ingest count %s: %d (%v), want 0", o, n, ok)
		}
	}
	// The trace store's outcomes are counted in the same rows, and shown with the others.
	if err := srv.Store.AddIngestStats(context.Background(), srv.Project, time.Now(),
		map[string]int64{"skipped_not_model": 3, core.OutcomeSpanStored: 7, core.OutcomeScoreImported: 2}); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "otel", "status", "--json")), &st); err != nil {
		t.Fatal(err)
	}
	if c := st.Ingest.Counts; c["skipped_not_model"] != 3 || c[core.OutcomeSpanStored] != 7 || c[core.OutcomeScoreImported] != 2 ||
		c[core.OutcomeSpanDuplicate] != 0 || len(c) != len(outcomes) {
		t.Errorf("ingest counts %v", c)
	}
	if out := srv.MustCLI(t, "otel", "status"); !strings.Contains(out, ": skipped_not_model 3, span_stored 7, score_imported 2\n") {
		t.Errorf("otel status:\n%s", out)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/otel/status", "", "Authorization", "Bearer "+keys[core.RoleCall])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}
