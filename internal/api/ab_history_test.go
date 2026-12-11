// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// abClock is the real time plus an offset the test moves forward, so the ledger rows a call writes are never
// after it.
type abClock struct {
	mu  sync.Mutex
	off time.Duration
}

func (c *abClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return time.Now().Add(c.off) }

func (c *abClock) advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.off += d }

// noReportJob takes the report job out of the server and puts clock in, so only the test's reads store reports.
func noReportJob(clock core.Clock) func(*api.Parts) {
	return func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "ab.report" })
		if clock != nil {
			p.Clock = clock
		}
	}
}

// history reads the history with query and decodes a 200.
func history(t *testing.T, srv *servertest.Server, query string) []core.ReportPoint {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/history"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("history%s: %d %s", query, resp.StatusCode, body)
	}
	var out struct {
		Points []core.ReportPoint `json:"points"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Points == nil {
		t.Fatalf("history%s: %v: %s", query, err, body)
	}
	return out.Points
}

func TestExperimentHistory(t *testing.T) {
	ctx := context.Background()
	srv := reportSlice(t, noReportJob(nil))
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/history?metric=cost_per_call", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "experiment draft-concise has not started")
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments/nope/history?metric=cost_per_call", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "experiment nope does not exist")

	reportCalls(t, srv, 6)
	r := getReport(t, srv, "") // computes and stores phase 1's first report
	// Two more hours, and a report of an earlier experiment of the same name, computed before the phase began.
	for _, at := range []time.Time{r.ComputedAt.Add(time.Hour), r.ComputedAt.Add(2 * time.Hour), r.Start.Add(-2 * time.Hour)} {
		c := r
		c.ComputedAt = at
		if at.Before(r.Start) {
			c.Start = at.Add(-time.Minute)
		}
		if err := srv.Store.SaveReport(ctx, "demo", &c); err != nil {
			t.Fatal(err)
		}
	}

	points := history(t, srv, "?metric=cost_per_call") // the current phase
	if len(points) != 3 {
		t.Fatalf("%d points, want 3: %+v", len(points), points)
	}
	for i, p := range points {
		want := r.ComputedAt.Add(time.Duration(i) * time.Hour).Truncate(time.Microsecond) // the column keeps microseconds
		if !p.ComputedAt.Equal(want) || !p.Hour.Equal(want.UTC().Truncate(time.Hour)) || p.Phase != 1 || p.Metric != "cost_per_call" ||
			len(p.Arms) != 2 || p.Arms[0].Variant != "default" {
			t.Errorf("point %d = %+v, want computed at %s", i, p, want)
		}
	}
	if got := history(t, srv, "?metric=error_rate&phase=1"); len(got) != 3 || got[0].Metric != "error_rate" {
		t.Fatalf("error_rate of phase 1: %+v", got)
	}

	// After a ramp, the current phase is 2, which has no stored report yet.
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/ramp", `{"weights":{"default":20,"concise":80}}`); status != http.StatusOK {
		t.Fatalf("ramp: %d %v", status, v)
	}
	if got := history(t, srv, "?metric=cost_per_call"); len(got) != 0 {
		t.Fatalf("phase 2: %+v, want no point", got)
	}
	if got := history(t, srv, "?metric=cost_per_call&phase=1"); len(got) != 3 {
		t.Fatalf("phase 1 after the ramp: %d points, want 3", len(got))
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/history?metric=cost_per_call&phase=3", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "experiment draft-concise has no phase 3")

	for q, msg := range map[string]string{
		"":                                  "metric is required",
		"?phase=1":                          "metric is required",
		"?metric=nope":                      "metric must be a metric name",
		"?metric=%00":                       "metric must be a metric name",
		"?metric=cost_per_call&phase=0":     "phase must be a whole number of at least 1",
		"?metric=cost_per_call&phase=first": "phase must be a whole number of at least 1",
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/history"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", msg)
	}

	// The CLI prints one line per point.
	out := srv.MustCLI(t, "ab", "history", "draft-concise", "--metric", "cost_per_call", "--phase", "1")
	t.Logf("bobr ab history draft-concise --metric cost_per_call --phase 1:\n%s", out)
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 3 || !strings.Contains(lines[0], " phase 1 cost_per_call: default ") {
		t.Fatalf("bobr ab history:\n%s", out)
	}
}

// listBody reads the experiment list with query and decodes a 200.
func listBody(t *testing.T, srv *servertest.Server, query string) []core.ExperimentSummary {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list%s: %d %s", query, resp.StatusCode, body)
	}
	var out struct {
		Experiments []core.ExperimentSummary `json:"experiments"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Experiments == nil {
		t.Fatalf("list%s: %v: %s", query, err, body)
	}
	return out.Experiments
}

func names(list []core.ExperimentSummary) []string {
	var out []string
	for _, e := range list {
		out = append(out, e.Name)
	}
	return out
}

func TestListExperiments(t *testing.T) {
	srv := servertest.Start(t, noReportJob(nil))
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"archived":0,"experiments":[]}` {
		t.Fatalf("no experiment: %d %s", resp.StatusCode, body)
	}
	if out := srv.MustCLI(t, "ab", "list"); strings.TrimSpace(out) != "no experiments" {
		t.Fatalf("bobr ab list with no experiment:\n%s", out)
	}

	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "operation", "support.draft", `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"max_tokens":256}}]}`)
	put(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":100},{"name":"short","weight":0,"settings":{"max_tokens":128}}]}`)
	put(t, srv, "experiment", "draft-concise", abDraft)
	put(t, srv, "experiment", "draft-long", abDraft)
	put(t, srv, "experiment", "reply-short", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`)
	reportCalls(t, srv, 6)
	r := getReport(t, srv, "") // stores draft-concise's report

	all := listBody(t, srv, "")
	if got := names(all); !slices.Equal(got, []string{"draft-concise", "draft-long", "reply-short"}) {
		t.Fatalf("list = %v", got)
	}
	running := all[0]
	if running.Spec.State != core.ExperimentRunning || running.Spec.Operation != "support.draft" || running.Version < 2 ||
		running.Phase == nil || running.Phase.Number != 1 || running.Phase.Weights["concise"] != 50 || running.Phase.End != nil {
		t.Fatalf("draft-concise = %+v, want running in phase 1 at 50/50", running)
	}
	if running.ReportPhase != 1 || running.ComputedAt == nil || !running.ComputedAt.Equal(r.ComputedAt) || running.Split != r.SplitCheck.Status ||
		running.Verdict == nil || running.Verdict.Status != r.Verdict.Status || running.Primary == nil ||
		running.Primary.Metric != "cost_per_call" || len(running.Primary.Arms) != 2 {
		t.Fatalf("draft-concise's report summary = %+v, want the stored report's", running)
	}
	draft := all[1]
	if draft.Spec.State != "" || draft.Phase != nil || draft.ReportPhase != 0 || draft.ComputedAt != nil || draft.Verdict != nil || draft.Primary != nil {
		t.Fatalf("draft-long = %+v, want the spec as stored and no phase or report", draft)
	}

	for q, want := range map[string][]string{
		"?operation=support.reply":                    {"reply-short"},
		"?state=running":                              {"draft-concise"},
		"?state=draft":                                {"draft-long", "reply-short"},
		"?operation=support.draft&state=draft":        {"draft-long"},
		"?state=concluded":                            nil,
		"?operation=support.other&state=running":      nil,
		"?operation=support.draft&state=running&x=on": {"draft-concise"},
	} {
		if got := names(listBody(t, srv, q)); !slices.Equal(got, want) {
			t.Errorf("list%s = %v, want %v", q, got, want)
		}
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments?state=paused", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "state must be draft, running, stopped or concluded")
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments?operation=Support%20Draft", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "operation must be an operation name")

	// The CLI prints a table.
	out := srv.MustCLI(t, "ab", "list")
	t.Logf("bobr ab list:\n%s", out)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "NAME") || !strings.HasPrefix(lines[1], "draft-concise ") ||
		!strings.Contains(lines[1], "concise 50, default 50") || !strings.Contains(lines[2], " draft ") {
		t.Fatalf("bobr ab list:\n%s", out)
	}
}
