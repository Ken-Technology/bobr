// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// reportSlice is the slice with operation support.draft (default at 100, concise at 0, both on small-1) and the
// draft experiment draft-concise.
func reportSlice(t *testing.T, tweaks ...func(*api.Parts)) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "operation", "support.draft", `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"max_tokens":256}}]}`)
	put(t, srv, "experiment", "draft-concise", abDraft)
	return srv
}

// reportCalls starts draft-concise at 50/50 and makes one call through the gateway for each of u0001 to u<n>. It
// returns the units each arm drew.
func reportCalls(t *testing.T, srv *servertest.Server, n int) map[string]int64 {
	t.Helper()
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":50,"concise":50}}`); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, v)
	}
	vs := []core.Variant{{Name: "default", Weight: 50}, {Name: "concise", Weight: 50}}
	arms := map[string]int64{}
	for i := 1; i <= n; i++ {
		unit := fmt.Sprintf("u%04d", i)
		resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.draft", core.HeaderUnit, unit)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call for %s: %d %s", unit, resp.StatusCode, body)
		}
		arms[registry.PickVariant("draft-concise", vs, unit).Name]++
	}
	return arms
}

// getReport reads the report with query (such as "?phase=1") and decodes a 200.
func getReport(t *testing.T, srv *servertest.Server, query string) core.Report {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/report"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("report%s: %d %s", query, resp.StatusCode, body)
	}
	var r core.Report
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func unitsOf(r core.Report) map[string]int64 {
	out := map[string]int64{}
	for _, a := range r.Arms {
		out[a.Variant] = a.Units
	}
	return out
}

func TestGetExperimentReport(t *testing.T) {
	srv := reportSlice(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/report", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "experiment draft-concise has not started")
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments/nope/report", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "experiment nope does not exist")

	arms := reportCalls(t, srv, 8)
	r := getReport(t, srv, "")
	if r.Phase != 1 || r.Phases != 1 || r.Experiment != "draft-concise" || r.Project != "demo" || r.State != core.ExperimentRunning {
		t.Fatalf("report = %+v, want phase 1 of draft-concise", r)
	}
	if got := unitsOf(r); got["default"] != arms["default"] || got["concise"] != arms["concise"] || r.Arms[0].Variant != "default" {
		t.Fatalf("units %v, want %v with the control first", got, arms)
	}
	if r.SplitCheck.Status != core.SplitTooFew || r.SplitCheck.Evidence != nil || len(r.Metrics) == 0 ||
		r.Metrics[0].Metric != "cost_per_call" || r.Verdict.Status == "" {
		t.Fatalf("report = %+v", r)
	}
	if again := getReport(t, srv, "?phase=1&fresh=true"); again.Phase != 1 || unitsOf(again)["default"] != arms["default"] {
		t.Fatalf("?phase=1&fresh=true = %+v", again)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/report?phase=9", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "experiment draft-concise has no phase 9")
	for _, q := range []string{"?phase=x", "?phase=0", "?phase=-1", "?phase=1.5", "?fresh=maybe", "?fresh="} {
		resp, body = srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/report"+q, "")
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
			t.Errorf("%s: %d %s, want 400 invalid", q, resp.StatusCode, body)
		}
	}

	// A read key reads it.
	keys := rolesKeys(t, srv)
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/report", "", "Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with a read key: %d %s", resp.StatusCode, body)
	}

	// The CLI prints the same report as JSON, and a summary line without --json.
	var cli core.Report
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "ab", "report", "draft-concise", "--json")), &cli); err != nil {
		t.Fatal(err)
	}
	cli.ComputedAt, r.ComputedAt = time.Time{}, time.Time{}
	if a, b := mustJSON(t, cli), mustJSON(t, r); a != b {
		t.Fatalf("bobr ab report --json:\n%s\nGET:\n%s", a, b)
	}
	out := srv.MustCLI(t, "ab", "report", "draft-concise", "--phase", "1")
	t.Logf("bobr ab report draft-concise --phase 1:\n%s", out)
	if !strings.HasPrefix(out, "draft-concise phase 1 of 1, running: split too_few, verdict ") || !strings.Contains(out, "\ncost_per_call: default ") {
		t.Fatalf("bobr ab report:\n%s", out)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// timeoutStore answers every sums query with the report timeout.
type timeoutStore struct{ core.Store }

func (timeoutStore) ArmSums(context.Context, string, core.SumsQuery) ([]core.ArmSums, error) {
	return nil, fmt.Errorf("%w: experiment draft-concise", core.ErrReportTimeout)
}

// modelsTimeoutStore answers the models query with the report timeout.
type modelsTimeoutStore struct{ core.Store }

func (modelsTimeoutStore) ArmModels(context.Context, string, core.SumsQuery) (map[string]map[string]int64, error) {
	return nil, fmt.Errorf("%w: experiment draft-concise", core.ErrReportTimeout)
}

// sampleTimeoutStore answers the latency sample with the report timeout.
type sampleTimeoutStore struct{ core.Store }

func (sampleTimeoutStore) LatencySample(context.Context, string, core.SumsQuery, int) (map[string][]core.UnitSample, error) {
	return nil, fmt.Errorf("%w: experiment draft-concise", core.ErrReportTimeout)
}

// TestGetExperimentReportTimeout: the report timeout of any of the report's reads answers 503.
func TestGetExperimentReportTimeout(t *testing.T) {
	for _, tc := range []struct {
		read string
		wrap func(core.Store) core.Store
	}{
		{"sums", func(s core.Store) core.Store { return timeoutStore{s} }},
		{"models", func(s core.Store) core.Store { return modelsTimeoutStore{s} }},
		{"sample", func(s core.Store) core.Store { return sampleTimeoutStore{s} }},
	} {
		t.Run(tc.read, func(t *testing.T) {
			srv := reportSlice(t, func(p *api.Parts) { p.Store = tc.wrap(p.Store) })
			if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":50,"concise":50}}`); status != http.StatusOK {
				t.Fatalf("start: %d %v", status, v)
			}
			resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/report", "")
			wantError(t, resp, body, http.StatusServiceUnavailable, "unavailable", "the report query ran past its 60-second limit; try again later")
		})
	}
}

// TestIngestedRowDoesNotCount: a row an app posts is untrusted, so the report never reads it, even one that
// names the experiment, an arm and a unit inside the running phase.
func TestIngestedRowDoesNotCount(t *testing.T) {
	srv := reportSlice(t)
	reportCalls(t, srv, 6)
	before := getReport(t, srv, "")

	raw, err := os.ReadFile("../../examples/ab/ingest-row.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Calls []map[string]any `json:"calls"`
	}
	if err := json.Unmarshal(raw, &file); err != nil || len(file.Calls) != 1 {
		t.Fatalf("examples/ab/ingest-row.json: %v, %d rows", err, len(file.Calls))
	}
	row := file.Calls[0]
	if row["operation"] != "support.draft" || row["variant"] != "concise" || row["experiment"] != "draft-concise" ||
		row["unit_key"] != "u9999" || row["status"] != "ok" || row["external_id"] == nil {
		t.Fatalf("the example row = %v", row)
	}
	// The ingest requires started_at; now puts the row inside the running phase.
	row["started_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	keys := rolesKeys(t, srv)
	resp, body := srv.Do(t, "POST", "/v1/ledger/calls", mustJSON(t, file), "Authorization", "Bearer "+keys[core.RoleCall])
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "inserted") != float64(1) {
		t.Fatalf("ingest: %d %s, want inserted 1", resp.StatusCode, body)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{Experiment: "draft-concise", Source: "ingest"})
	if err != nil || len(rows) != 1 || rows[0].Trusted || rows[0].UnitKey != "u9999" || rows[0].StartedAt.Before(before.Start) {
		t.Fatalf("the ingested row = %+v, %v; want one untrusted row of u9999 in the phase", rows, err)
	}

	after := getReport(t, srv, "")
	if unitsOf(after)["concise"] != unitsOf(before)["concise"] || after.Arms[1].Calls != before.Arms[1].Calls {
		t.Fatalf("concise units %d, calls %d after the ingest; were %d, %d",
			unitsOf(after)["concise"], after.Arms[1].Calls, unitsOf(before)["concise"], before.Arms[1].Calls)
	}
}
