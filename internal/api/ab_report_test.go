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
	if !strings.HasPrefix(out, "result: ") || !strings.Contains(out, "\ndraft-concise phase 1 of 1, running: split too_few, verdict ") ||
		!strings.Contains(out, "\ndefault sent: ") || !strings.Contains(out, "\ncost_per_call: default ") {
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

// sentTimeoutStore answers what the arms sent with the report timeout.
type sentTimeoutStore struct{ core.Store }

func (sentTimeoutStore) ArmSent(context.Context, string, core.SumsQuery) (map[string][]core.ArmSent, error) {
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
		{"sent", func(s core.Store) core.Store { return sentTimeoutStore{s} }},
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

	after := getReport(t, srv, "?fresh=true") // a plain read would answer the report stored before the ingest
	if unitsOf(after)["concise"] != unitsOf(before)["concise"] || after.Arms[1].Calls != before.Arms[1].Calls {
		t.Fatalf("concise units %d, calls %d after the ingest; were %d, %d",
			unitsOf(after)["concise"], after.Arms[1].Calls, unitsOf(before)["concise"], before.Arms[1].Calls)
	}
}

// TestReportStoredAndFresh: a plain read answers the stored report, fresh computes and stores one, a stored alert
// carries into a fresh report, an old report of the running phase reads stale, and an ended phase's final report
// is stored on its first read.
func TestReportStoredAndFresh(t *testing.T) {
	ctx := context.Background()
	clock := &abClock{}
	srv := reportSlice(t, noReportJob(clock))
	arms := reportCalls(t, srv, 8)

	first := getReport(t, srv, "")
	stored, err := srv.Store.LatestReport(ctx, "demo", "draft-concise", 1)
	if err != nil || !stored.ComputedAt.Equal(first.ComputedAt) || first.Stale {
		t.Fatalf("after the first read: %v, %+v; want it stored", err, stored)
	}

	// Rows after it do not change a plain read; fresh counts them and stores the result.
	for i := 9; i <= 12; i++ {
		resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.draft", core.HeaderUnit, fmt.Sprintf("u%04d", i))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
	}
	second := getReport(t, srv, "")
	if !second.ComputedAt.Equal(first.ComputedAt) || unitsOf(second)["default"] != arms["default"] || second.Stale {
		t.Fatalf("a second read computed at %s with units %v; want the stored report", second.ComputedAt, unitsOf(second))
	}

	// An alert recorded on the stored report carries into the fresh one.
	stored.Alerts = []core.ReportAlert{{Type: core.AlertSRM, At: stored.ComputedAt, Channels: []core.AlertDelivery{{Channel: "ops", Sent: true}}}}
	if err := srv.Store.SaveReport(ctx, "demo", stored); err != nil {
		t.Fatal(err)
	}
	fresh := getReport(t, srv, "?fresh=true")
	if u := unitsOf(fresh); u["default"]+u["concise"] != 12 || !fresh.ComputedAt.After(first.ComputedAt) {
		t.Fatalf("fresh units %v at %s, want 12 units after %s", u, fresh.ComputedAt, first.ComputedAt)
	}
	if len(fresh.Alerts) != 1 || fresh.Alerts[0].Type != core.AlertSRM || !fresh.Alerts[0].At.Equal(stored.ComputedAt) {
		t.Fatalf("fresh alerts = %+v, want the stored ab.srm", fresh.Alerts)
	}
	if again := getReport(t, srv, ""); !again.ComputedAt.Equal(fresh.ComputedAt) || len(again.Alerts) != 1 {
		t.Fatalf("a read after fresh computed at %s, want the fresh report of %s", again.ComputedAt, fresh.ComputedAt)
	}

	// Two report intervals (300 s by default) later, the stored report of the running phase reads stale.
	clock.advance(601 * time.Second)
	if stale := getReport(t, srv, ""); !stale.Stale || !stale.ComputedAt.Equal(fresh.ComputedAt) {
		t.Fatalf("after 601 s: stale %v, computed at %s; want the stored report, stale", stale.Stale, stale.ComputedAt)
	}

	// After a ramp, phase 1's first read computes and stores its final report; a later read answers it.
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/ramp", `{"weights":{"default":20,"concise":80}}`); status != http.StatusOK {
		t.Fatalf("ramp: %d %v", status, v)
	}
	final := getReport(t, srv, "?phase=1")
	if final.Phase != 1 || final.End == nil || final.Phases != 2 || final.Stale || len(final.Alerts) != 1 {
		t.Fatalf("phase 1 after the ramp: %+v, want its final report with the alert", final)
	}
	if !final.ComputedAt.After(fresh.ComputedAt) {
		t.Fatalf("phase 1's final report computed at %s, want after %s", final.ComputedAt, fresh.ComputedAt)
	}
	clock.advance(time.Hour)
	if later := getReport(t, srv, "?phase=1"); !later.ComputedAt.Equal(final.ComputedAt) || later.End == nil || later.Stale {
		t.Fatalf("a later read of phase 1 computed at %s, want the stored final report of %s", later.ComputedAt, final.ComputedAt)
	}

	// A third phase, then a stop: the stored report of phase 1 shows the experiment's phase count and state now.
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/ramp", `{"weights":{"default":50,"concise":50}}`); status != http.StatusOK {
		t.Fatalf("second ramp: %d %v", status, v)
	}
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/stop", ""); status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	if later := getReport(t, srv, "?phase=1"); !later.ComputedAt.Equal(final.ComputedAt) || later.Phases != 3 || later.State != core.ExperimentStopped {
		t.Fatalf("phase 1 after a third phase and a stop: computed at %s, phases %d, state %s; want the stored report, 3, stopped",
			later.ComputedAt, later.Phases, later.State)
	}
}

// TestReportResultAndSent: every read answers the report's result, stored or computed, and the store never keeps
// it; each arm says what its calls sent; a report stored before arms said so still answers a result, and no sent.
func TestReportResultAndSent(t *testing.T) {
	ctx := context.Background()
	srv := reportSlice(t, noReportJob(nil))
	reportCalls(t, srv, 8)

	first := getReport(t, srv, "")
	if first.Result == nil || first.Result.Status != first.Verdict.Status || first.Result.Control != "default" || first.Result.Sentence == "" {
		t.Fatalf("result = %+v, want the verdict's status, control default and a sentence", first.Result)
	}
	for _, a := range first.Arms {
		var calls int64
		for _, s := range a.Sent {
			if s.Model != "small-1" || s.Prompt != "" {
				t.Errorf("%s sent %+v, want small-1 and no prompt", a.Variant, s)
			}
			calls += s.Calls
		}
		if calls != a.Calls || a.Models["small-1"] != a.Calls {
			t.Errorf("%s: sent %+v, models %v, calls %d; want every call under small-1", a.Variant, a.Sent, a.Models, a.Calls)
		}
	}

	// The stored report keeps what each arm sent, never the result, even when one is handed to the store.
	stored, err := srv.Store.LatestReport(ctx, "demo", "draft-concise", 1)
	if err != nil || stored.Result != nil || len(stored.Arms) == 0 || len(stored.Arms[0].Sent) == 0 {
		t.Fatalf("stored: %v, result %+v, arms %+v; want no result and each arm's sent", err, stored.Result, stored.Arms)
	}
	for i := range stored.Arms {
		stored.Arms[i].Sent = nil // as a report stored before arms said what they sent
	}
	stored.Result = &core.ExperimentResult{Status: core.StatusBetter, Control: "default", Sentence: "old words"}
	stored.ComputedAt = stored.ComputedAt.Add(time.Second)
	if err := srv.Store.SaveReport(ctx, "demo", stored); err != nil {
		t.Fatal(err)
	}
	if again, err := srv.Store.LatestReport(ctx, "demo", "draft-concise", 1); err != nil || again.Result != nil {
		t.Fatalf("after saving a report with a result: %v, result %+v; want none stored", err, again.Result)
	}
	old := getReport(t, srv, "")
	if !old.ComputedAt.Equal(stored.ComputedAt) || old.Result == nil || old.Result.Sentence != first.Result.Sentence || len(old.Arms[0].Sent) != 0 {
		t.Fatalf("the older stored report: computed at %s, result %+v, arms %+v; want it with its result worked out now and no sent",
			old.ComputedAt, old.Result, old.Arms)
	}
	if fresh := getReport(t, srv, "?fresh=true"); fresh.Result == nil || len(fresh.Arms[0].Sent) == 0 {
		t.Fatalf("fresh: result %+v, arms %+v; want both", fresh.Result, fresh.Arms)
	}
}

// TestResultOnlyOnTheReportRoute: only the report route answers the result. The experiment list keeps its row
// (the stored report's verdict and primary) and the experiment its phases and events, with no result in either.
func TestResultOnlyOnTheReportRoute(t *testing.T) {
	srv := reportSlice(t, noReportJob(nil))
	reportCalls(t, srv, 8)
	rep := getReport(t, srv, "") // stores the report
	if rep.Result == nil {
		t.Fatal("the report route answered no result")
	}
	for _, path := range []string{"/admin/v1/experiments", "/admin/v1/experiments/draft-concise"} {
		resp, body := srv.Do(t, "GET", path, "")
		if resp.StatusCode != http.StatusOK || strings.Contains(string(body), `"result"`) || strings.Contains(string(body), `"sent"`) {
			t.Errorf("%s: %d %s; want no result and no sent", path, resp.StatusCode, body)
		}
	}
	list := listBody(t, srv, "")
	if len(list) != 1 || list[0].Verdict == nil || list[0].Verdict.Status != rep.Verdict.Status || list[0].Primary == nil {
		t.Errorf("list %+v, want draft-concise with the stored report's verdict %s and primary", list, rep.Verdict.Status)
	}
}
