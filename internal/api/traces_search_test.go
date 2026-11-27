// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The loop trace this file builds: an invoke_agent loop-bot root and one lookup_order tool span.
const (
	searchLoopTrace = "7af7651916cd43dd8448eb211c80319c"
	loopRoot        = "c000000000000001"
	loopTool        = "c000000000000002"
	secretRun       = "3c4d5e6f708192a3b4c5d6e7f8091a2b" // examples/traces/agent-secret.json
	searchJob       = "observability.trace_search"
	searchOffT      = "full-text search is off for project demo: turn on observability.traces.search_text"
)

// loopSpans is the loop trace as an OTLP/JSON request, started a minute ago.
func loopSpans() string {
	start := time.Now().Add(-time.Minute).UnixNano()
	span := func(id, parent, name string, n int, attrs ...string) string {
		var kvs []string
		for i := 0; i < len(attrs); i += 2 {
			kvs = append(kvs, fmt.Sprintf(`{"key":%q,"value":{"stringValue":%q}}`, attrs[i], attrs[i+1]))
		}
		return fmt.Sprintf(`{"traceId":%q,"spanId":%q,"parentSpanId":%q,"name":%q,"kind":1,"startTimeUnixNano":"%d",`+
			`"endTimeUnixNano":"%d","attributes":[%s]}`, searchLoopTrace, id, parent, name, start+int64(n)*1e6, start+int64(n+500)*1e6,
			strings.Join(kvs, ","))
	}
	return `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"loop-agent"}}]},` +
		`"scopeSpans":[{"spans":[` +
		span(loopRoot, "", "invoke_agent loop-bot", 0, "gen_ai.operation.name", "invoke_agent", "gen_ai.agent.name", "loop-bot",
			"bobr.input", "Find order 5678") + `,` +
		span(loopTool, loopRoot, "execute_tool lookup_order", 10, "gen_ai.operation.name", "execute_tool",
			"gen_ai.tool.name", "lookup_order", "gen_ai.tool.call.arguments", `{"order_id":"5678"}`) +
		`]}]}]}`
}

// textHits is a TraceList answer's trace ids and matches.
type textHits struct {
	Traces []struct {
		TraceID string                `json:"trace_id"`
		Matches []core.TraceTextMatch `json:"matches"`
	} `json:"traces"`
}

func (h textHits) ids() []string {
	out := []string{}
	for _, t := range h.Traces {
		out = append(out, t.TraceID)
	}
	slices.Sort(out)
	return out
}

// listQ is GET /admin/v1/traces?q=q with the read key: its status, body and decoded hits.
func listQ(t *testing.T, srv *servertest.Server, key, q string) (*http.Response, []byte, textHits) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/traces?"+url.Values{"q": {q}}.Encode(), "", "Authorization", "Bearer "+key)
	var h textHits
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &h); err != nil {
			t.Fatal(err)
		}
	}
	return resp, body, h
}

// Acceptance steps 28 to 31: the text keys answer 400 while search is off and stay unknown to the traces grain;
// on, after the job's rounds, words, phrases, prefixes, alternatives and negation find the traces whose text
// holds them, with the steps that matched; sensitive text is never found; an expired capture leaves the search
// at once and its row goes with the purge; off answers 400 at once and the next round empties the index.
func TestTraceTextSearchSteps(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) {
		i := slices.IndexFunc(p.Jobs, func(j api.Job) bool { return j.Name == searchJob })
		if i < 0 || p.Jobs[i].Every != 5*time.Second || p.Jobs[i].PerProcess || p.Jobs[i].Run == nil {
			t.Errorf("job %s is not wired every 5 seconds, locked", searchJob)
		}
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == searchJob }) // the test runs the rounds
	})
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	for _, f := range []string{"agent-run.json", "agent-secret.json"} {
		b, err := os.ReadFile("../../examples/traces/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
			t.Fatalf("post %s: %d %s", f, resp.StatusCode, body)
		}
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", loopSpans()); resp.StatusCode != http.StatusOK {
		t.Fatalf("post the loop: %d %s", resp.StatusCode, body)
	}
	gateway := func(trace, parent, text string) string {
		msg, _ := json.Marshal(text)
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":`+string(msg)+`}]}`,
			core.HeaderOperation, "support.reply", core.HeaderTraceParent, "00-"+trace+"-"+parent+"-01")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat: %d %s", resp.StatusCode, body)
		}
		return resp.Header.Get(core.HeaderCallID)
	}
	gateway(agentTrace, "00f067aa0ba90205", "Say hi")
	quokka := gateway(searchLoopTrace, loopRoot, "Which carrier has parcel quokka?")
	read := rolesKeys(t, srv)[core.RoleRead]

	// Step 28: search is off.
	resp, body, _ := listQ(t, srv, read, "text:shipped")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", searchOffT)
	if _, stderr, code := srv.CLI(t, "traces", "list", "--where", "text:shipped", "--since", "1h"); code == 0 ||
		!strings.Contains(stderr, "full-text search is off for project demo") {
		t.Fatalf("traces list, search off: exit %d %s", code, stderr)
	}
	if _, stderr, code := srv.CLI(t, "query", "--measure", "traces", "--where", "text:shipped", "--since", "1h"); code == 0 ||
		!strings.Contains(stderr, "unknown key text") || !strings.Contains(stderr, "trace_id") {
		t.Fatalf("query --measure traces: exit %d %s", code, stderr)
	}

	// Step 29: on, within the job's rounds (a backfill round, then an index round).
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	search := traces.NewSearcher()
	runRound := func() {
		srv.Settle(t)
		rd, _ := srv.Parts.Capturer.(core.CaptureReader)
		if err := search.Round(context.Background(), traces.SearchDeps{Store: srv.Store, Snapshots: srv.Parts.Registry, Reader: rd,
			Now: time.Now, Log: slog.New(slog.DiscardHandler)}); err != nil {
			t.Fatal(err)
		}
	}
	runRound()
	runRound()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := srv.Store.RefreshTraces(context.Background(), 1000); err != nil {
			t.Fatal(err)
		}
		_, e1 := srv.Store.GetTrace(context.Background(), "demo", agentTrace)
		_, e2 := srv.Store.GetTrace(context.Background(), "demo", searchLoopTrace)
		if e1 == nil && e2 == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summaries: %v %v", e1, e2)
		}
	}
	both := []string{agentTrace, searchLoopTrace}
	slices.Sort(both)
	for q, want := range map[string][]string{
		"text:shipped": {agentTrace}, "input:shipped": {}, `output:"ships today"`: {agentTrace}, `text:"today ships"`: {},
		"text:ship*": {agentTrace}, "text:5678,1234": both, "text:5678,1234 -output:shipped": {searchLoopTrace}, "input:quokka": {searchLoopTrace},
		"text:7731": {}, "text:policy": {agentTrace},
	} {
		resp, body, h := listQ(t, srv, read, q)
		if resp.StatusCode != http.StatusOK || !slices.Equal(h.ids(), want) {
			t.Errorf("%s: %d %v, want %v: %s", q, resp.StatusCode, h.ids(), want, body)
		}
	}
	_, _, h := listQ(t, srv, read, "text:shipped")
	if want := []core.TraceTextMatch{{SpanID: "00f067aa0ba90202", Name: "execute_tool lookup_order", Side: core.TextSideOutput}}; len(h.Traces) != 1 ||
		!reflect.DeepEqual(h.Traces[0].Matches, want) {
		t.Errorf("text:shipped's matches: %+v, want %+v", h.Traces, want)
	}
	_, _, h = listQ(t, srv, read, "input:quokka")
	if want := []core.TraceTextMatch{{CallID: quokka, Name: "support.reply", Side: core.TextSideInput}}; len(h.Traces) != 1 ||
		!reflect.DeepEqual(h.Traces[0].Matches, want) {
		t.Errorf("input:quokka's matches: %+v, want %+v", h.Traces, want)
	}
	resp, body, _ = listQ(t, srv, read, "text:sh*")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "text: a prefix needs at least 3 characters before the *")

	// Step 30: the sensitive trace has no index row.
	var n int
	db := srv.Store.Pool()
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM trace_text_index WHERE trace_id = $1`, secretRun).Scan(&n); err != nil || n != 0 {
		t.Fatalf("index rows of the sensitive trace: %d %v", n, err)
	}

	// Step 31: S4's capture expires: gone from the search at once, and its row goes with the capture purge.
	var s4 string
	if err := db.QueryRow(context.Background(), `SELECT id::text FROM spans WHERE trace_id = $1 AND span_id = '00f067aa0ba90203'`,
		agentTrace).Scan(&s4); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(context.Background(), `UPDATE captures SET expires_at = now() - interval '1 hour' WHERE call_id = $1`, s4); err != nil {
		t.Fatal(err)
	}
	if _, _, h := listQ(t, srv, read, "text:policy"); len(h.Traces) != 0 {
		t.Fatalf("text:policy after S4's capture expired: %v", h.ids())
	}
	if _, err := srv.Store.DeleteExpiredCaptures(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM trace_text_index WHERE capture_id = $1`, s4).Scan(&n); err != nil || n != 0 {
		t.Fatalf("S4's index rows after the purge: %d %v", n, err)
	}
	srv.MustCLI(t, "traces", "settings", "--search-text", "off", "--reason", "test")
	resp, body, _ = listQ(t, srv, read, "text:shipped")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", searchOffT)
	runRound()
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM trace_text_index WHERE project = 'demo'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("demo's index rows after search went off: %d %v", n, err)
	}
}

// slowStore answers every trace list with ErrTextSearchSlow.
type slowStore struct{ core.Store }

func (slowStore) ListTraces(context.Context, string, core.TraceFilter) ([]core.TraceSummary, string, error) {
	return nil, "", core.ErrTextSearchSlow
}

// A list with a text term past its statement timeout answers 503 unavailable.
func TestTraceTextSearchSlow(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = slowStore{p.Store} })
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	resp, body := srv.Do(t, "GET", "/admin/v1/traces?q=text:refund", "")
	wantError(t, resp, body, http.StatusServiceUnavailable, "unavailable", "search took too long: narrow the time range")
}
