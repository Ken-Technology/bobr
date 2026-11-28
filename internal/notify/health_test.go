// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeSource answers the counters a test sets.
type fakeSource struct {
	mu      sync.Mutex
	metrics map[string]core.Metric // seriesKey: the metric
}

func newFakeSource() *fakeSource { return &fakeSource{metrics: map[string]core.Metric{}} }

// set sets the counter name with labels (key, value pairs) to v.
func (s *fakeSource) set(name string, v float64, labels ...string) {
	m := core.Metric{Name: name, Type: "counter", Labels: map[string]string{}, Value: v}
	for i := 0; i+1 < len(labels); i += 2 {
		m.Labels[labels[i]] = labels[i+1]
	}
	s.mu.Lock()
	s.metrics[seriesKey(m)] = m
	s.mu.Unlock()
}

func (s *fakeSource) Metrics() []core.Metric {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]core.Metric, 0, len(s.metrics))
	for _, m := range s.metrics {
		out = append(out, m)
	}
	return out
}

// emptySource answers nothing.
type emptySource struct{}

func (emptySource) Metrics() []core.Metric { return nil }

// sentNote is one notification a fakeNotifier took.
type sentNote struct {
	project, channel string
	n                core.Notification
}

// fakeNotifier keeps every notification and answers err.
type fakeNotifier struct {
	got []sentNote
	err error
}

func (f *fakeNotifier) Notify(_ context.Context, project, channel string, n core.Notification) error {
	f.got = append(f.got, sentNote{project, channel, n})
	return f.err
}

// take returns what was sent since the last take.
func (f *fakeNotifier) take() []sentNote {
	got := f.got
	f.got = nil
	return got
}

// healthSetup is a store with two projects, demo (health channel ops-health) and other (none), a source, a
// notifier and a Health.
func healthSetup(t *testing.T) (*fakeStore, *fakeSource, *fakeNotifier, *Health) {
	t.Helper()
	st := newFakeStore()
	st.projects = []string{"demo", "other"}
	st.channels("demo", "ops-health", map[string]core.ChannelSpec{
		"ops-health": {Type: core.ChannelWebhook, URL: "http://127.0.0.1:9/health"},
		"ops":        {Type: core.ChannelWebhook, URL: "http://127.0.0.1:9/ops"},
	})
	st.channels("other", "", map[string]core.ChannelSpec{"ops": {Type: core.ChannelWebhook, URL: "http://127.0.0.1:9/ops"}})
	return st, newFakeSource(), &fakeNotifier{}, NewHealth(slog.New(slog.DiscardHandler), "")
}

var t0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// round runs a round with demo as the catalog admin project.
func round(t *testing.T, h *Health, st core.Store, n core.Notifier, src core.MetricsSource, at time.Time) {
	t.Helper()
	if err := h.Round(context.Background(), st, n, []core.MetricsSource{src, emptySource{}}, at, adminIs("demo")); err != nil {
		t.Fatal(err)
	}
}

// adminIs answers admin as the catalog admin project.
func adminIs(admin string) func(context.Context) string {
	return func(context.Context) string { return admin }
}

func healthDataOf(t *testing.T, n core.Notification) healthData {
	t.Helper()
	var d healthData
	if err := json.Unmarshal(n.Data, &d); err != nil {
		t.Fatalf("data %s: %v", n.Data, err)
	}
	return d
}

// A ledger spill or loss goes to the catalog admin project's health channel, at most once an hour.
func TestHealthLedger(t *testing.T) {
	st, src, n, h := healthSetup(t)
	src.set("bobr_ledger_spilled_total", 0)
	src.set("bobr_ledger_lost_total", 0)
	round(t, h, st, n, src, t0)
	if got := n.take(); len(got) != 0 {
		t.Fatalf("round 1: %+v", got)
	}

	src.set("bobr_ledger_spilled_total", 3)
	round(t, h, st, n, src, t0.Add(time.Minute))
	got := n.take()
	if len(got) != 1 {
		t.Fatalf("spilled 3: %d notifications, want 1: %+v", len(got), got)
	}
	g := got[0]
	if g.project != "demo" || g.channel != "ops-health" || g.n.Kind != "health" || g.n.Severity != "warning" ||
		g.n.Title != "bobr health: ledger rows spilled" || g.n.Link != "/#/observability" || !g.n.At.Equal(t0.Add(time.Minute)) ||
		g.n.Text != "This process spilled 3 ledger rows to its spill file and lost 0 since the last check. Spilled rows are written later; lost rows are gone." {
		t.Errorf("spilled 3: %+v", g)
	}
	host, _ := os.Hostname()
	if d := healthDataOf(t, g.n); d != (healthData{Instance: host + ":" + strconv.Itoa(os.Getpid()), Problem: "ledger", Project: "demo", Name: ""}) {
		t.Errorf("data %+v", d)
	}
	if !strings.Contains(string(g.n.Data), `"name":""`) {
		t.Errorf("data %s has no name", g.n.Data)
	}

	// Within the hour: nothing more, even when rows are lost.
	src.set("bobr_ledger_lost_total", 2)
	round(t, h, st, n, src, t0.Add(30*time.Minute))
	if got := n.take(); len(got) != 0 {
		t.Fatalf("within the hour: %+v", got)
	}
	// An hour after the first: one, critical when rows were lost.
	src.set("bobr_ledger_lost_total", 3)
	round(t, h, st, n, src, t0.Add(61*time.Minute))
	got = n.take()
	if len(got) != 1 || got[0].n.Severity != "critical" || got[0].n.Title != "bobr health: ledger rows lost" ||
		!strings.Contains(got[0].n.Text, "spilled 0 ledger rows to its spill file and lost 1 since") {
		t.Fatalf("after an hour: %+v", got)
	}
	// No rise: nothing.
	round(t, h, st, n, src, t0.Add(3*time.Hour))
	if got := n.take(); len(got) != 0 {
		t.Fatalf("no rise: %+v", got)
	}
}

// ledgerSetup is healthSetup with a third project, acme, whose health channel is acme-health, and every
// ledger counter at 0 in a first round: the whole process's, and demo's and acme's own.
func ledgerSetup(t *testing.T) (*fakeStore, *fakeSource, *fakeNotifier, *Health) {
	t.Helper()
	st, src, n, h := healthSetup(t)
	st.projects = append(st.projects, "acme")
	st.channels("acme", "acme-health", map[string]core.ChannelSpec{"acme-health": {Type: core.ChannelWebhook, URL: "http://127.0.0.1:9/acme"}})
	for _, labels := range [][]string{nil, {"project", "demo"}, {"project", "acme"}} {
		src.set("bobr_ledger_spilled_total", 0, labels...)
		src.set("bobr_ledger_lost_total", 0, labels...)
	}
	round(t, h, st, n, src, t0)
	if got := n.take(); len(got) != 0 {
		t.Fatalf("round 1: %+v", got)
	}
	return st, src, n, h
}

// ledgerRows sets the ledger counters: the whole process's, and demo's and acme's own.
func ledgerRows(src *fakeSource, demoSpilled, demoLost, acmeSpilled, acmeLost float64) {
	src.set("bobr_ledger_spilled_total", demoSpilled+acmeSpilled)
	src.set("bobr_ledger_lost_total", demoLost+acmeLost)
	src.set("bobr_ledger_spilled_total", demoSpilled, "project", "demo")
	src.set("bobr_ledger_lost_total", demoLost, "project", "demo")
	src.set("bobr_ledger_spilled_total", acmeSpilled, "project", "acme")
	src.set("bobr_ledger_lost_total", acmeLost, "project", "acme")
}

// sentTo is the notifications got sent to project.
func sentTo(got []sentNote, project string) []sentNote {
	var out []sentNote
	for _, g := range got {
		if g.project == project {
			out = append(out, g)
		}
	}
	return out
}

// A project other than the catalog admin project hears of its own ledger rows only, with its own counts: never
// of another project's rows, nor the whole process's counts.
func TestHealthLedgerOwnRows(t *testing.T) {
	st, src, n, h := ledgerSetup(t)

	// Only demo's rows spilled: acme hears nothing.
	ledgerRows(src, 4, 0, 0, 0)
	round(t, h, st, n, src, t0.Add(time.Minute))
	if got := sentTo(n.take(), "acme"); len(got) != 0 {
		t.Fatalf("demo's rows spilled: acme got %+v", got)
	}

	// acme's rows spilled and were lost, and more of demo's: acme hears of its own, critical.
	ledgerRows(src, 9, 5, 2, 1)
	round(t, h, st, n, src, t0.Add(2*time.Minute))
	got := sentTo(n.take(), "acme")
	if len(got) != 1 {
		t.Fatalf("acme's rows lost: %d notifications to acme, want 1: %+v", len(got), got)
	}
	g := got[0]
	if g.channel != "acme-health" || g.n.Kind != "health" || g.n.Severity != "critical" || g.n.Title != "bobr health: ledger rows lost" ||
		g.n.Text != "This process spilled 2 of this project's ledger rows to its spill file and lost 1 since the last check. "+
			"Spilled rows are written later; lost rows are gone." {
		t.Errorf("acme's rows lost: %+v", g)
	}
	if d := healthDataOf(t, g.n); d.Problem != "ledger" || d.Project != "acme" {
		t.Errorf("data %+v", d)
	}

	// An hour later only demo's rows spilled: acme hears nothing; then its own spill, a warning.
	ledgerRows(src, 12, 5, 2, 1)
	round(t, h, st, n, src, t0.Add(63*time.Minute))
	if got := sentTo(n.take(), "acme"); len(got) != 0 {
		t.Fatalf("an hour later, demo's rows spilled: acme got %+v", got)
	}
	ledgerRows(src, 12, 5, 5, 1)
	round(t, h, st, n, src, t0.Add(64*time.Minute))
	got = sentTo(n.take(), "acme")
	if len(got) != 1 || got[0].n.Severity != "warning" || got[0].n.Title != "bobr health: ledger rows spilled" ||
		!strings.Contains(got[0].n.Text, "spilled 3 of this project's ledger rows to its spill file and lost 0 since") {
		t.Fatalf("an hour later, acme's rows spilled: %+v", got)
	}
}

// The catalog admin project hears the whole process's ledger counts, other projects' rows too; with no admin
// project known, none does. Round asks for the admin project only when rows spilled or were lost.
func TestHealthLedgerAdmin(t *testing.T) {
	st, src, n, h := ledgerSetup(t)
	asked := 0
	admin := func(project string) func(context.Context) string {
		return func(context.Context) string { asked++; return project }
	}
	roundAs := func(project string, at time.Time) {
		t.Helper()
		if err := h.Round(context.Background(), st, n, []core.MetricsSource{src}, at, admin(project)); err != nil {
			t.Fatal(err)
		}
	}

	// Only acme's rows spilled and were lost: demo, the admin project, hears the whole process's counts.
	ledgerRows(src, 0, 0, 2, 1)
	roundAs("demo", t0.Add(time.Minute))
	got := sentTo(n.take(), "demo")
	if len(got) != 1 || got[0].channel != "ops-health" || got[0].n.Severity != "critical" || got[0].n.Title != "bobr health: ledger rows lost" ||
		got[0].n.Text != "This process spilled 2 ledger rows to its spill file and lost 1 since the last check. "+
			"Spilled rows are written later; lost rows are gone." {
		t.Fatalf("acme's rows: demo got %+v", got)
	}
	// Both projects' rows: the whole process's counts, an hour later.
	ledgerRows(src, 3, 0, 6, 1)
	roundAs("demo", t0.Add(62*time.Minute))
	got = sentTo(n.take(), "demo")
	if len(got) != 1 || got[0].n.Severity != "warning" ||
		!strings.Contains(got[0].n.Text, "spilled 7 ledger rows to its spill file and lost 0 since") {
		t.Fatalf("both projects' rows: demo got %+v", got)
	}

	// No rows spilled or lost: nothing, and the admin project is not asked.
	asked = 0
	roundAs("demo", t0.Add(3*time.Hour))
	if got := n.take(); len(got) != 0 || asked != 0 {
		t.Fatalf("no rise: %+v, admin asked %d times", got, asked)
	}

	// No admin project known: demo hears only of its own rows, as any project does.
	ledgerRows(src, 3, 0, 9, 1)
	roundAs("", t0.Add(4*time.Hour))
	if got := n.take(); len(got) != 1 || got[0].project != "acme" || asked != 1 {
		t.Fatalf("no admin project, acme's rows: %+v, admin asked %d times; want acme's own only", got, asked)
	}
	ledgerRows(src, 4, 0, 9, 1)
	roundAs("", t0.Add(4*time.Hour+time.Minute))
	got = n.take()
	if len(got) != 1 || got[0].project != "demo" ||
		!strings.Contains(got[0].n.Text, "spilled 1 of this project's ledger rows to its spill file and lost 0 since") {
		t.Fatalf("no admin project, demo's rows: %+v", got)
	}
}

// An exporter that failed and sent nothing for 10 minutes is one problem per stretch; a round that sends ends
// the stretch.
func TestHealthExporter(t *testing.T) {
	st, src, n, h := healthSetup(t)
	ex := func(outcome string, v float64) {
		src.set("bobr_otel_export_spans_total", v, "project", "demo", "exporter", "local", "outcome", outcome)
	}
	ex("sent", 100)
	ex("failed", 0)
	ex("dropped", 0)
	round(t, h, st, n, src, t0.Add(-time.Minute))
	n.take()

	failed := 0.0
	for m := 0; m <= 9; m++ {
		failed += 2
		ex("failed", failed)
		round(t, h, st, n, src, t0.Add(time.Duration(m)*time.Minute))
		if got := n.take(); len(got) != 0 {
			t.Fatalf("minute %d: %+v", m, got)
		}
	}
	ex("dropped", 1)
	round(t, h, st, n, src, t0.Add(10*time.Minute))
	got := n.take()
	if len(got) != 1 {
		t.Fatalf("minute 10: %d notifications, want 1", len(got))
	}
	if g := got[0]; g.channel != "ops-health" || g.n.Severity != "warning" || g.n.Title != "bobr health: exporter local is failing" ||
		g.n.Text != "Exporter local has sent nothing for 10 minutes; 21 spans failed or were dropped." ||
		healthDataOf(t, g.n).Problem != "exporter" || healthDataOf(t, g.n).Name != "local" {
		t.Errorf("minute 10: %+v", g)
	}
	// Still failing: the stretch raised its problem already.
	ex("failed", failed+5)
	round(t, h, st, n, src, t0.Add(11*time.Minute))
	if got := n.take(); len(got) != 0 {
		t.Fatalf("minute 11: %+v", got)
	}

	// sent rises: the stretch ends. A new stretch, more than an hour after the first notification, needs
	// another 10 minutes.
	ex("sent", 101)
	round(t, h, st, n, src, t0.Add(12*time.Minute))
	start := t0.Add(80 * time.Minute)
	for m := 0; m <= 10; m++ {
		failed += 10
		ex("failed", failed)
		round(t, h, st, n, src, start.Add(time.Duration(m)*time.Minute))
		got := n.take()
		if m < 10 && len(got) != 0 {
			t.Fatalf("new stretch, minute %d: %+v", m, got)
		}
		if m == 10 && len(got) != 1 {
			t.Fatalf("new stretch, minute 10: %d notifications, want 1", len(got))
		}
	}
}

// An exporter problem that could not reach the health channel, because the settings read failed in the round
// that raised it, is sent by the next round that can read them.
func TestHealthExporterSettingsUnreadable(t *testing.T) {
	st, src, n, h := healthSetup(t)
	ex := func(outcome string, v float64) {
		src.set("bobr_otel_export_spans_total", v, "project", "demo", "exporter", "local", "outcome", outcome)
	}
	ex("sent", 100)
	ex("failed", 0)
	round(t, h, st, n, src, t0.Add(-time.Minute))
	for m := 0; m <= 9; m++ {
		ex("failed", float64(m+1))
		round(t, h, st, n, src, t0.Add(time.Duration(m)*time.Minute))
	}
	ex("failed", 11)
	round(t, h, settingsDown{st}, n, src, t0.Add(10*time.Minute))
	if got := n.take(); len(got) != 0 {
		t.Fatalf("minute 10, settings down: %+v", got)
	}
	ex("failed", 12)
	round(t, h, st, n, src, t0.Add(11*time.Minute))
	if got := n.take(); len(got) != 1 || got[0].n.Title != "bobr health: exporter local is failing" {
		t.Fatalf("minute 11: %+v, want the exporter problem", got)
	}
	ex("failed", 13)
	round(t, h, st, n, src, t0.Add(12*time.Minute))
	if got := n.take(); len(got) != 0 {
		t.Fatalf("minute 12: %+v, want nothing: the stretch raised its problem", got)
	}
}

// warnLines is the Warn lines of a JSON log, each decoded.
func warnLines(t *testing.T, log *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(log.Bytes()))
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("log line %q: %v", sc.Text(), err)
		}
		if line["level"] == "WARN" {
			out = append(out, line)
		}
	}
	return out
}

// A failed health send and the health channel's own failures are logged at Warn, with no URL or host.
func TestHealthWarnLogs(t *testing.T) {
	closed := newReceiver(t, http.StatusOK)
	closed.Close()
	st := newFakeStore()
	st.projects = []string{"demo"}
	st.channels("demo", "ops-health", map[string]core.ChannelSpec{
		"ops-health": {Type: core.ChannelWebhook, URL: closed.URL + "/secret-path"},
	})
	c, _ := newTestNotifier(st)
	var log bytes.Buffer
	h := NewHealth(slog.New(slog.NewJSONHandler(&log, nil)), "")
	src := newFakeSource()
	round := func(at time.Time) {
		t.Helper()
		if err := h.Round(context.Background(), st, c, []core.MetricsSource{src, c}, at, adminIs("demo")); err != nil {
			t.Fatal(err)
		}
	}
	src.set("bobr_ingest_spans_total", 0, "project", "demo", "outcome", "rejected_limit")
	round(t0)

	// Ingest hit its limit: the problem goes to ops-health, which refuses the connection.
	src.set("bobr_ingest_spans_total", 3, "project", "demo", "outcome", "rejected_limit")
	round(t0.Add(time.Minute))
	// ops-health failed: the next round logs it and sends nothing.
	round(t0.Add(2 * time.Minute))

	lines := warnLines(t, &log)
	if len(lines) != 2 {
		t.Fatalf("%d Warn lines, want 2:\n%s", len(lines), log.String())
	}
	if l := lines[0]; l["msg"] != "health: the notification was not sent" || l["project"] != "demo" || l["problem"] != "ingest" ||
		l["channel"] != "ops-health" || l["err"] != "channel ops-health: connection refused after 3 tries" {
		t.Errorf("failed send: %v", l)
	}
	if l := lines[1]; l["msg"] != "health: the health channel is failing" || l["project"] != "demo" || l["channel"] != "ops-health" ||
		l["text"] != "Channel ops-health failed 1 times since the last check." {
		t.Errorf("the health channel failing: %v", l)
	}
	host := strings.TrimPrefix(closed.URL, "http://")
	if out := log.String(); strings.Contains(out, "http://") || strings.Contains(out, host) || strings.Contains(out, "secret-path") {
		t.Errorf("the log shows the URL:\n%s", out)
	}
}

// A failing channel is a problem; the health channel's own failures are not sent.
func TestHealthChannel(t *testing.T) {
	st, src, n, h := healthSetup(t)
	src.set("bobr_notify_total", 1, "project", "demo", "channel", "ops", "outcome", "sent")
	src.set("bobr_notify_total", 0, "project", "demo", "channel", "ops", "outcome", "failed")
	round(t, h, st, n, src, t0)

	src.set("bobr_notify_total", 2, "project", "demo", "channel", "ops", "outcome", "failed")
	src.set("bobr_notify_total", 5, "project", "demo", "channel", "ops", "outcome", "sent")
	round(t, h, st, n, src, t0.Add(time.Minute))
	got := n.take()
	if len(got) != 1 || got[0].channel != "ops-health" || got[0].n.Title != "bobr health: channel ops is failing" ||
		got[0].n.Text != "Channel ops failed 2 times since the last check." || healthDataOf(t, got[0].n).Name != "ops" {
		t.Fatalf("ops failed: %+v", got)
	}

	src.set("bobr_notify_total", 4, "project", "demo", "channel", "ops-health", "outcome", "failed")
	src.set("bobr_notify_total", 1, "project", "other", "channel", "ops", "outcome", "failed") // other has no health channel
	round(t, h, st, n, src, t0.Add(2*time.Minute))
	if got := n.take(); len(got) != 0 {
		t.Fatalf("the health channel failed: %+v", got)
	}
}

// Ingest refusing spans over its limit is a problem that names the setting.
func TestHealthIngest(t *testing.T) {
	st, src, n, h := healthSetup(t)
	src.set("bobr_ingest_spans_total", 50, "project", "demo", "outcome", "accepted")
	round(t, h, st, n, src, t0)
	src.set("bobr_ingest_spans_total", 7, "project", "demo", "outcome", "rejected_limit")
	src.set("bobr_ingest_spans_total", 90, "project", "demo", "outcome", "accepted")
	round(t, h, st, n, src, t0.Add(time.Minute))
	got := n.take()
	if len(got) != 1 || got[0].n.Severity != "warning" || got[0].n.Title != "bobr health: ingest hit its limit" ||
		got[0].n.Text != "Ingest refused 7 spans over its limit since the last check (observability.ingest.max_spans_per_minute)." ||
		healthDataOf(t, got[0].n).Problem != "ingest" {
		t.Fatalf("rejected_limit: %+v", got)
	}
}

// A counter that goes down is a new baseline, not a rise; a failed send is logged and the round goes on.
func TestHealthRestart(t *testing.T) {
	st, src, n, h := healthSetup(t)
	src.set("bobr_ingest_spans_total", 40, "project", "demo", "outcome", "rejected_limit")
	round(t, h, st, n, src, t0)
	n.take() // the first sight of a series counts from 0

	src.set("bobr_ingest_spans_total", 5, "project", "demo", "outcome", "rejected_limit")
	round(t, h, st, n, src, t0.Add(2*time.Hour))
	if got := n.take(); len(got) != 0 {
		t.Fatalf("went down: %+v", got)
	}
	n.err = errors.New("channel ops-health: answered HTTP 500 after 3 tries")
	src.set("bobr_ingest_spans_total", 6, "project", "demo", "outcome", "rejected_limit")
	round(t, h, st, n, src, t0.Add(2*time.Hour+time.Minute))
	if got := n.take(); len(got) != 1 || !strings.Contains(got[0].n.Text, "refused 1 spans") {
		t.Fatalf("rose from the new baseline: %+v", got)
	}
}

// listFails is a store that cannot list its projects.
type listFails struct{ *fakeStore }

func (listFails) ListProjects(context.Context) ([]string, error) { return nil, errors.New("down") }

// The round fails only when it cannot list the projects.
func TestHealthListFails(t *testing.T) {
	st, src, n, h := healthSetup(t)
	if err := h.Round(context.Background(), listFails{st}, n, []core.MetricsSource{src}, t0, adminIs("demo")); err == nil {
		t.Fatal("no error")
	}
}

// With BOBR_PUBLIC_URL set, a health notification links to the Observability page under it, as an alert's does.
func TestHealthLinkPublicURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://bobr.example.com/": "https://bobr.example.com/#/observability",
		"https://example.com/bobr":  "https://example.com/bobr/#/observability",
		"":                          "/#/observability",
	} {
		st, src, n, _ := healthSetup(t)
		h := NewHealth(slog.New(slog.DiscardHandler), base)
		src.set("bobr_ledger_spilled_total", 0)
		round(t, h, st, n, src, t0)
		src.set("bobr_ledger_spilled_total", 3)
		round(t, h, st, n, src, t0.Add(time.Minute))
		if got := n.take(); len(got) != 1 || got[0].n.Link != want {
			t.Errorf("public URL %q: %+v, want one notification linking %q", base, got, want)
		}
	}
}
