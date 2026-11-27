// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The traces of examples/traces/agent-run.json and agent-secret.json.
const (
	runTrace    = "0af7651916cd43dd8448eb211c80319c"
	secretTrace = "3c4d5e6f708192a3b4c5d6e7f8091a2b"
)

// searchServer starts bobr without the job observability.trace_search, so the test runs its rounds, with the
// slice registered, bobr.test a gateway host and spans kept 3650 days (the fixtures start on 2026-01-01), and
// posts the named fixtures of examples/traces.
func searchServer(t *testing.T, files ...string) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "observability.trace_search" })
	})
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	for _, f := range files {
		b, err := os.ReadFile("../../examples/traces/" + f)
		if err != nil {
			t.Fatal(err)
		}
		postSpans(t, srv, string(b))
	}
	return srv
}

func postSpans(t *testing.T, srv *servertest.Server, body string) {
	t.Helper()
	if resp, out := srv.Do(t, "POST", "/otlp/v1/traces", body); resp.StatusCode != http.StatusOK {
		t.Fatalf("post spans: %d %s", resp.StatusCode, out)
	}
}

// chatIn sends one gateway call with the user message text inside span parent of trace, and answers its call id.
func chatIn(t *testing.T, srv *servertest.Server, trace, parent, op, text string, header ...string) string {
	t.Helper()
	msg, _ := json.Marshal(text)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":`+string(msg)+`}]}`,
		append([]string{core.HeaderOperation, op, core.HeaderTraceParent, "00-" + trace + "-" + parent + "-01"}, header...)...)
	if resp.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("chat %s: %d %s", op, resp.StatusCode, body)
	}
	return resp.Header.Get(core.HeaderCallID)
}

// spanJSON is one OTLP/JSON span of service loop-agent, started a minute ago, with string attributes.
func spanJSON(trace, span, parent, name string, attrs map[string]string) string {
	type attr struct {
		Key   string            `json:"key"`
		Value map[string]string `json:"value"`
	}
	var list []attr
	for _, k := range slices.Sorted(maps.Keys(attrs)) {
		list = append(list, attr{k, map[string]string{"stringValue": attrs[k]}})
	}
	start := time.Now().Add(-time.Minute)
	s := map[string]any{"traceId": trace, "spanId": span, "parentSpanId": parent, "name": name, "kind": 1,
		"startTimeUnixNano": jsonNum(start.UnixNano()), "endTimeUnixNano": jsonNum(start.Add(time.Second).UnixNano()), "attributes": list}
	b, _ := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []attr{{"service.name", map[string]string{"stringValue": "loop-agent"}}}},
		"scopeSpans": []any{map[string]any{"spans": []any{s}}}}}})
	return string(b)
}

func jsonNum(n int64) string { b, _ := json.Marshal(n); return string(b) }

// round runs one round of the job with now as its clock.
func round(t *testing.T, srv *servertest.Server, s *traces.Searcher, now time.Time) {
	t.Helper()
	srv.Settle(t)
	rd, _ := srv.Parts.Capturer.(core.CaptureReader)
	if err := s.Round(context.Background(), traces.SearchDeps{Store: srv.Store, Snapshots: srv.Parts.Registry, Reader: rd,
		Now: func() time.Time { return now }, Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatalf("round: %v", err)
	}
}

func countSQL(t *testing.T, srv *servertest.Server, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// summarize refreshes the trace summaries until trace is listed.
func summarize(t *testing.T, srv *servertest.Server, trace string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := srv.Store.RefreshTraces(context.Background(), 1000); err != nil {
			t.Fatal(err)
		}
		if _, err := srv.Store.GetTrace(context.Background(), "demo", trace); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("trace %s not summarized", trace)
		}
	}
}

// One round backfills a project just turned on and the next indexes it: the list finds S3's output, with its
// match, and the gateway call made inside the trace is indexed under its call id.
func TestSearchRoundIndexes(t *testing.T) {
	srv := searchServer(t, "agent-run.json")
	gw := chatIn(t, srv, runTrace, "00f067aa0ba90205", "support.reply", "Track parcel wombat")
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	s := traces.NewSearcher()
	round(t, srv, s, time.Now())
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index`); n != 0 {
		t.Fatalf("%d rows after the backfill round, want 0", n)
	}
	round(t, srv, s, time.Now())
	summarize(t, srv, runTrace)
	f, _ := traces.ParseListWhere("text:shipped")
	page, _, err := srv.Store.ListTraces(context.Background(), "demo", core.TraceFilter{Where: f})
	want := []core.TraceTextMatch{{SpanID: "00f067aa0ba90202", Name: "execute_tool lookup_order", Side: core.TextSideOutput}}
	if err != nil || len(page) != 1 || page[0].TraceID != runTrace || !reflect.DeepEqual(page[0].Matches, want) {
		t.Fatalf("text:shipped: %+v %v", page, err)
	}
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE call_id = $1 AND span_id = '' AND trace_id = $2
		AND input @@ to_tsquery('simple', 'wombat')`, gw, runTrace); n != 1 {
		t.Fatalf("the gateway call's rows: %d, want 1", n)
	}
	// S1, S2 (its call's capture), S3, S4, S5 and the gateway call; S6 has no text.
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE project = 'demo'`); n != 6 {
		t.Fatalf("%d index rows, want 6", n)
	}
}

// No sensitive owner is ever indexed, by any of task 43's rules, even when it became sensitive after its capture;
// a sweep takes the rows of an operation, tenant or default turned sensitive (security rule).
func TestSearchNeverSensitive(t *testing.T) {
	srv := searchServer(t)
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	srv.MustCLI(t, "op", "add", "support.later", "--group", "support", "--model", "small-1")
	b, err := os.ReadFile("../../examples/traces/agent-secret.json")
	if err != nil {
		t.Fatal(err)
	}
	postSpans(t, srv, string(b))
	b, _ = os.ReadFile("../../examples/traces/agent-run.json")
	postSpans(t, srv, string(b))
	const flagged = "4c4d5e6f708192a3b4c5d6e7f8091a2b"
	postSpans(t, srv, spanJSON(flagged, "b1b2c3d4e5f60001", "", "invoke_agent flagged-bot",
		map[string]string{"bobr.sensitive": "true", "bobr.input": "flagged 7731 numbat"}))
	reply := chatIn(t, srv, runTrace, "00f067aa0ba90205", "support.reply", "Track parcel wombat")
	secret := chatIn(t, srv, runTrace, "b7ad6b7169203331", "support.secret", "secret 7731")
	later := chatIn(t, srv, runTrace, "b7ad6b7169203331", "support.later", "later 7731")
	tenant := chatIn(t, srv, runTrace, "b7ad6b7169203331", "support.reply", "tenant 7731", core.HeaderTenant, "t-late")
	// Sensitive after their capture: an operation turned sensitive, and a zdr override for a tenant.
	srv.MustCLI(t, "set", "operation", "support.later", "--patch", `{"sensitive":true}`, "--reason", "test")
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/override/late-zdr", `{"spec":{"tenant":"t-late","settings":{"privacy":{"zdr":true}}}}`,
		core.HeaderReason, "test"); resp.StatusCode >= 300 {
		t.Fatalf("override: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	s := traces.NewSearcher()
	round(t, srv, s, time.Now())
	round(t, srv, s, time.Now())

	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE trace_id IN ($1, $2) OR call_id IN ($3, $4, $5)
		OR input @@ to_tsquery('simple', '7731') OR output @@ to_tsquery('simple', '7731')`, secretTrace, flagged, secret, later, tenant); n != 0 {
		t.Fatalf("%d index rows of sensitive owners", n)
	}
	spans := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE trace_id = $1 AND span_id <> ''`, runTrace)
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE call_id = $1`, reply); n != 1 || spans != 5 {
		t.Fatalf("the run's rows: call %d, spans %d, want 1 and 5", n, spans)
	}

	srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"sensitive":true}`, "--reason", "test")
	round(t, srv, s, time.Now())
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE call_id = $1`, reply); n != 0 ||
		countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE trace_id = $1 AND span_id <> ''`, runTrace) != spans {
		t.Fatalf("after support.reply turned sensitive: the call's rows %d, the spans' kept?", n)
	}
	// The project's defaults require zdr (a vendor that meets it first): every unregistered operation is
	// sensitive, so every row goes.
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"privacy":{"zdr":"account","evidence":"test"}}`, "--reason", "test")
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"defaults":{"privacy":{"zdr":true}}}}`,
		core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("defaults: %d %s", resp.StatusCode, body)
	}
	round(t, srv, s, time.Now())
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index`); n != 0 {
		t.Fatalf("%d rows with zdr defaults, want 0", n)
	}
}

// A mark whose owner is not stored goes back with its first mark's time, and is dropped 10 minutes after it.
func TestSearchOrphans(t *testing.T) {
	srv := searchServer(t)
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	s := traces.NewSearcher()
	round(t, srv, s, time.Now())
	marked := time.Now().UTC().Truncate(time.Microsecond)
	const id = "0190a000-0000-7000-8000-0000000000f1"
	if _, err := srv.Store.Pool().Exec(context.Background(),
		`INSERT INTO trace_text_dirty (capture_id, project, marked_at) VALUES ($1, 'demo', $2)`, id, marked); err != nil {
		t.Fatal(err)
	}
	for _, later := range []time.Duration{0, 9 * time.Minute} {
		round(t, srv, s, marked.Add(later))
		if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_dirty WHERE capture_id = $1 AND marked_at = $2`, id, marked); n != 1 {
			t.Fatalf("%v after its mark: %d marks with its first time, want 1", later, n)
		}
	}
	round(t, srv, s, marked.Add(11*time.Minute))
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_dirty`); n != 0 {
		t.Fatalf("11 minutes after its mark: %d marks, want 0", n)
	}
}

// Turning search off unlists the project at once; the next round empties its index, and a capture made while it
// is off is not marked.
func TestSearchOff(t *testing.T) {
	srv := searchServer(t, "agent-run.json")
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	s := traces.NewSearcher()
	round(t, srv, s, time.Now())
	round(t, srv, s, time.Now())
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE project = 'demo'`); n == 0 {
		t.Fatal("nothing indexed")
	}
	srv.MustCLI(t, "traces", "settings", "--search-text", "off", "--reason", "test")
	round(t, srv, s, time.Now())
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_index WHERE project = 'demo'`) +
		countSQL(t, srv, `SELECT count(*) FROM trace_search_projects`); n != 0 {
		t.Fatalf("%d rows left after search went off", n)
	}
	chatIn(t, srv, runTrace, "00f067aa0ba90205", "support.reply", "Track parcel wombat")
	srv.Settle(t)
	if n := countSQL(t, srv, `SELECT count(*) FROM trace_text_dirty`); n != 0 {
		t.Fatalf("%d marks while off", n)
	}
}

// A round whose context ends returns without an error after the step in progress: here the sweep, so no mark is
// claimed and the backfill is not run.
func TestSearchRoundStops(t *testing.T) {
	srv := searchServer(t, "agent-run.json")
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	if err := srv.Store.SyncTextSearch(context.Background(), map[string]bool{"demo": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.MarkTextBackfill(context.Background(), "demo", core.TextBackfillBatch); err != nil {
		t.Fatal(err)
	}
	marks := countSQL(t, srv, `SELECT count(*) FROM trace_text_dirty`)
	ctx, cancel := context.WithCancel(context.Background())
	rd, _ := srv.Parts.Capturer.(core.CaptureReader)
	err := traces.NewSearcher().Round(ctx, traces.SearchDeps{Store: srv.Store, Reader: rd, Now: time.Now, Log: slog.New(slog.DiscardHandler),
		Snapshots: snapshotFunc(func(p string) (*core.Snapshot, error) { cancel(); return srv.Parts.Registry.Snapshot(p) })})
	if err != nil || marks == 0 || countSQL(t, srv, `SELECT count(*) FROM trace_text_dirty`) != marks ||
		countSQL(t, srv, `SELECT count(*) FROM trace_text_index`) != 0 {
		t.Fatalf("round: %v; marks %d before, %d after", err, marks, countSQL(t, srv, `SELECT count(*) FROM trace_text_dirty`))
	}
	if err := traces.NewSearcher().Round(ctx, traces.SearchDeps{Store: srv.Store, Snapshots: srv.Parts.Registry, Now: time.Now,
		Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatalf("a round with an ended context: %v", err)
	}
}

type snapshotFunc func(string) (*core.Snapshot, error)

func (f snapshotFunc) Snapshot(p string) (*core.Snapshot, error) { return f(p) }
