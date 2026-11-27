// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// p95 sends 20 calls, each required to answer 200, and returns the 95th percentile of their latencies.
func p95(t *testing.T, srv *servertest.Server) time.Duration {
	t.Helper()
	var took []time.Duration
	for range 20 {
		req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(chatBody))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(core.HeaderOperation, "support.reply")
		start := time.Now()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		took = append(took, time.Since(start))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
	}
	slices.Sort(took)
	return took[18] // the 19th of 20
}

// TestBackendDownStatus is acceptance step 9's status part: a trace backend that refuses every export changes
// no call's latency, and bobr otel status shows the exporter failing with its last error.
func TestBackendDownStatus(t *testing.T) {
	otel.ShortWaits(t)
	srv, _ := exportSlice(t)
	rcv := oteltest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--sample", "1", "--reason", "test")
	exp := srv.Parts.Spans.(*otel.Exporter)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	p95(t, srv) // warm up: the first calls open connections and fill caches
	if err := exp.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	up := p95(t, srv)
	if err := exp.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	rcv.Answer(http.StatusServiceUnavailable)
	down := p95(t, srv)
	// Only slower counts: a dead backend must not add latency; a faster run is noise.
	if down > up+50*time.Millisecond {
		t.Errorf("p95 with the backend refusing: %s; with it up: %s; want within 50ms", down, up)
	}
	if err := exp.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := exp.WriteHealth(ctx); err != nil {
		t.Fatal(err)
	}

	var st core.OtelStatus
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "otel", "status", "--json")), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Exporters) != 1 {
		t.Fatalf("otel status: %+v, want one exporter row", st.Exporters)
	}
	h := st.Exporters[0]
	if h.Exporter != "local" || h.LastErrorAt.IsZero() || !h.LastErrorAt.After(h.LastSuccessAt) ||
		h.LastError != "the exporter answered 503" || h.Failed == 0 || h.Sent == 0 {
		t.Errorf("otel status row %+v: want local failing with its last error", h)
	}
	if len(st.Ingest.Counts) != len(core.IngestOutcomes)+len(core.SpanOutcomes) {
		t.Errorf("ingest counts %v, want every outcome", st.Ingest.Counts)
	}
	out := srv.MustCLI(t, "otel", "status")
	t.Logf("p95 up %s, down %s\n%s", up, down, out)
	if !strings.Contains(out, "failing") || !strings.Contains(out, "last error (local, ") ||
		!strings.Contains(out, "the exporter answered 503") || !strings.Contains(out, "no spans ingested today") ||
		strings.Contains(out, strings.TrimSuffix(strings.TrimPrefix(rcv.URL, "http://"), "/v1/traces")) {
		t.Errorf("otel status:\n%s", out)
	}
}

func TestExporterListDelete(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", "http://127.0.0.1:4318/v1/traces", "--reason", "setup")
	srv.MustCLI(t, "otel", "exporter", "set", "other", "--endpoint", "http://127.0.0.1:4319/v1/traces", "--protocol", "http/json",
		"--content", "none", "--sample", "0.25", "--disable", "--reason", "setup")

	lines := strings.Split(strings.TrimSpace(srv.MustCLI(t, "otel", "exporter", "list")), "\n")
	want := [][]string{
		{"NAME", "ENDPOINT", "PROTOCOL", "CONTENT", "SAMPLE", "STATE"},
		{"local", "http://127.0.0.1:4318/v1/traces", "http/protobuf", "ref", "1", "enabled"},
		{"other", "http://127.0.0.1:4319/v1/traces", "http/json", "none", "0.25", "disabled"},
	}
	if len(lines) != len(want) {
		t.Fatalf("otel exporter list:\n%s", strings.Join(lines, "\n"))
	}
	for i, w := range want {
		if got := strings.Fields(lines[i]); !slices.Equal(got, w) {
			t.Errorf("line %d: %q, want %q", i+1, got, w)
		}
	}
	var listed core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "otel", "exporter", "list", "--json")), &listed); err != nil || listed.Kind != core.KindSettings {
		t.Errorf("otel exporter list --json: %+v, %v", listed, err)
	}

	// A read key may list but not delete.
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "reader", "--role", "read", "--json")), &key); err != nil || key.Key == "" {
		t.Fatalf("key create: %v", err)
	}
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = key.Key
	srv.MustCLI(t, "otel", "exporter", "list")
	if out, errOut, code := srv.CLI(t, "otel", "exporter", "delete", "other", "--reason", "test"); code != 5 {
		t.Errorf("a read key's delete: exit %d, %s %s; want 5", code, out, errOut)
	}
	srv.Env["BOBR_KEY"] = admin

	srv.MustCLI(t, "otel", "exporter", "delete", "other", "--reason", "test")
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--json")), &audit); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(audit.Changes, func(c core.Change) bool { return c.Kind == core.KindSettings && c.Reason == "test" }) {
		t.Errorf("no settings change with reason test in %+v", audit.Changes)
	}
	var settings struct {
		Spec core.SettingsSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "settings", "project", "--json")), &settings); err != nil {
		t.Fatal(err)
	}
	if obs := settings.Spec.Observability; obs == nil || len(obs.Exporters) != 1 || obs.Exporters["local"].Endpoint == "" {
		t.Errorf("settings after the delete: %+v, want only local", obs)
	}

	srv.MustCLI(t, "otel", "exporter", "delete", "local", "--reason", "test")
	if out := srv.MustCLI(t, "otel", "exporter", "list"); out != "no exporters; add one with bobr otel exporter set\n" {
		t.Errorf("otel exporter list with none: %q", out)
	}
}
