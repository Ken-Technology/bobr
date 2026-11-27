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
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
)

const (
	lfS1 = agentRoot          // $T's root span
	lfS4 = "00f067aa0ba90203" // $T's retrieval
	lfV2 = "/api/public/v2/observations"
	lfV3 = "/api/public/v3/scores"
)

// lfV2Obs is a v2 observations answer.
type lfV2Obs struct {
	Data []map[string]json.RawMessage `json:"data"`
	Meta struct {
		Cursor string `json:"cursor"`
	} `json:"meta"`
}

func (p lfV2Obs) ids() []string {
	out := []string{}
	for _, o := range p.Data {
		var id string
		_ = json.Unmarshal(o["id"], &id)
		out = append(out, id)
	}
	return out
}

// lfFilter is filter= with the conditions, URL-encoded.
func lfFilter(conds ...string) string {
	return "filter=" + url.QueryEscape("["+strings.Join(conds, ",")+"]")
}

// lfCond is one string condition.
func lfCond(column, op, value string) string {
	return fmt.Sprintf(`{"type":"string","column":%q,"operator":%q,"value":%q}`, column, op, value)
}

// lfAfter is the condition startTime >= 2025-12-31: the fixtures' traces start on 2026-01-01, before the 7-day window.
const lfAfter = `{"type":"datetime","column":"startTime","operator":">=","value":"2025-12-31T00:00:00Z"}`

// lfPages follows the cursors of path from its first page: each page's size and every id, at most 10 pages.
func lfPages(t *testing.T, srv *servertest.Server, key, path string) (sizes []int, ids []string) {
	t.Helper()
	var p lfV2Obs
	for cursor, n := "", 0; n < 10; n++ {
		page := path
		if cursor != "" {
			page += "&cursor=" + url.QueryEscape(cursor)
		}
		lfOK(t, srv, key, page, "ObservationsV2Response", &p)
		sizes, ids = append(sizes, len(p.Data)), append(ids, p.ids()...)
		if cursor = p.Meta.Cursor; cursor == "" {
			return sizes, ids
		}
	}
	t.Fatalf("%s: more than 10 pages", path)
	return nil, nil
}

func distinct(ids []string) int {
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	return len(seen)
}

// Acceptance step 40, paging and fields: $T's observations 3 a page through the cursors, the groups asked, the limits.
func TestLangfuseObservationsV2(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	base := lfV2 + "?traceId=" + agentTrace
	var p lfV2Obs
	lfOK(t, srv, fx.read, base+"&limit=3", "ObservationsV2Response", &p)
	if len(p.Data) != 3 || p.Meta.Cursor == "" {
		t.Fatalf("limit=3: %v, cursor %q", p.ids(), p.Meta.Cursor)
	}
	for _, o := range p.Data {
		if _, has := o["input"]; has || o["name"] == nil || o["isRootObservation"] == nil || string(o["projectId"]) != `"demo"` {
			t.Errorf("core,basic: %v", o)
		}
	}
	sizes, ids := lfPages(t, srv, fx.read, base+"&limit=3")
	if !reflect.DeepEqual(sizes, []int{3, 3, 1}) || distinct(ids) != 7 || ids[0] != lfS1 || ids[6] != fx.node {
		t.Errorf("the pages: %v, ids %v", sizes, ids)
	}

	lfOK(t, srv, fx.read, base+"&fields=core,io", "ObservationsV2Response", &p)
	if len(p.Data) != 7 {
		t.Fatalf("fields=core,io: %v", p.ids())
	}
	for _, o := range p.Data {
		if o["input"] == nil || o["output"] == nil || o["name"] != nil {
			t.Errorf("fields=core,io: %v", o)
		}
	}
	if s3 := p.Data[2]; string(s3["input"]) != `"{\"order_id\":\"1234\"}"` || string(s3["output"]) != `"{\"status\":\"shipped\"}"` {
		t.Errorf("S3's text as raw strings: %s %s", s3["input"], s3["output"])
	}
	if s1 := p.Data[0]; string(s1["input"]) != `"Where is order 1234?"` {
		t.Errorf("S1's input: %s", s1["input"])
	}

	lfOK(t, srv, fx.read, base+"&limit=1000&filter=&isRootObservation=", "ObservationsV2Response", &p)
	if len(p.Data) != 7 || p.Meta.Cursor != "" {
		t.Errorf("limit=1000: %v, cursor %q", p.ids(), p.Meta.Cursor)
	}
	lfOK(t, srv, fx.read, base+"&isRootObservation=true", "ObservationsV2Response", &p)
	if !reflect.DeepEqual(p.ids(), []string{lfS1}) {
		t.Errorf("isRootObservation=true: %v", p.ids())
	}
	lfOK(t, srv, fx.read, base+"&sessionId=sess-42&type=tool", "ObservationsV2Response", &p)
	if !reflect.DeepEqual(p.ids(), []string{lfS3, lfS5}) {
		t.Errorf("sess-42's tools: %v", p.ids())
	}
	lfOK(t, srv, fx.read, base+"&sessionId=sess-50", "ObservationsV2Response", &p)
	if len(p.Data) != 0 {
		t.Errorf("another session: %v", p.ids())
	}
	lfOK(t, srv, fx.read, lfV2+"?userId=user-7&type=TOOL&fromStartTime=2025-12-31T00:00:00Z&toStartTime=2026-01-03T00:00:00Z&fields=core,trace_context",
		"ObservationsV2Response", &p)
	if len(p.Data) != 3 || string(p.Data[0]["traceName"]) != `"invoke_agent support-bot"` {
		t.Errorf("user-7's tools over a window: %v", p.Data)
	}
	lfOK(t, srv, fx.read, lfV2+"?userId=user-7&type=TOOL", "ObservationsV2Response", &p)
	if len(p.Data) != 0 || p.Meta.Cursor != "" {
		t.Errorf("no time: the last 7 days, without the fixtures' traces of 2026-01-01: %v", p.ids())
	}
	// expandMetadata, a comma list: its keys answer in full, the other strings 200 characters.
	long := lfSpan("9af7651916cd43dd8448eb211c80319c", 3, time.Date(2026, 1, 1, 6, 0, 0, 0, time.UTC))
	long.Attributes = map[string]string{"note": strings.Repeat("n", 250), "memo": strings.Repeat("m", 250)}
	putLangfuseTraces(t, srv, []core.SpanRecord{long}, long.TraceID)
	for q, want := range map[string][2]int{"": {200, 200}, "&expandMetadata=other,+note": {250, 200}, "&expandMetadata=note,memo": {250, 250}} {
		lfOK(t, srv, fx.read, lfV2+"?fields=core,metadata,&traceId="+long.TraceID+q, "ObservationsV2Response", &p)
		var meta map[string]any
		if len(p.Data) == 1 {
			_ = json.Unmarshal(p.Data[0]["metadata"], &meta)
		}
		note, _ := meta["note"].(string)
		memo, _ := meta["memo"].(string)
		if len(note) != want[0] || len(memo) != want[1] {
			t.Errorf("metadata%s: note %d, memo %d characters, want %v", q, len(note), len(memo), want)
		}
	}
	resp, body := lfRead(t, srv, fx.read, base+"&limit=1001")
	lfError(t, resp, body, http.StatusBadRequest, "limit must be from 1 to 1000")
	resp, body = lfRead(t, srv, fx.read, base+"&parseIoAsJson=true")
	lfError(t, resp, body, http.StatusBadRequest, "parseIoAsJson is not supported: input and output are raw strings")
}

// 260 traces of one span each: the first page holds 200, its cursor leads to the other 60; a filter that matches
// nothing stops after 200 traces read, with a cursor.
func TestLangfuseObservationsV2Pages(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	day := time.Date(2025, 7, 1, 0, 0, 0, 0, time.UTC)
	var many []core.SpanRecord
	ids := make([]string, 260)
	for i := range ids {
		ids[i] = fmt.Sprintf("8b%030x", i+1)
		many = append(many, lfSpan(ids[i], 1000+i, day.Add(time.Duration(i)*time.Minute)))
	}
	putLangfuseTraces(t, srv, many, ids...)
	window := lfV2 + "?fromStartTime=2025-07-01T00:00:00Z&toStartTime=2025-07-02T00:00:00Z&limit=1000"
	sizes, got := lfPages(t, srv, fx.read, window)
	if !reflect.DeepEqual(sizes, []int{200, 60}) || distinct(got) != 260 || got[0] != lfSpan(ids[259], 1259, day).SpanID {
		t.Errorf("260 traces: pages %v, %d distinct, first %s", sizes, distinct(got), got[0])
	}
	sizes, _ = lfPages(t, srv, fx.read, window+"&name=nope")
	if !reflect.DeepEqual(sizes, []int{0, 0}) {
		t.Errorf("a filter that matches nothing: pages %v, want 200 traces read, then the other 60", sizes)
	}
	resp, body := lfRead(t, srv, fx.read, window+"&cursor=!!")
	lfError(t, resp, body, http.StatusBadRequest, "cursor is not one this list gave")
}

// The filter conditions: by type, start time and metadata, each with a traceId condition; an unknown column is 400.
func TestLangfuseObservationsV2Filter(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	inT := lfCond("traceId", "=", agentTrace)
	var p lfV2Obs
	lfOK(t, srv, fx.read, lfV2+"?"+lfFilter(inT, lfCond("type", "=", "TOOL")), "ObservationsV2Response", &p)
	if !reflect.DeepEqual(p.ids(), []string{lfS3, lfS5}) {
		t.Errorf("type TOOL: %v", p.ids())
	}
	s4 := `{"type":"datetime","column":"startTime","operator":">=","value":"2026-01-01T00:00:01.100Z"}`
	lfOK(t, srv, fx.read, lfV2+"?"+lfFilter(inT, s4), "ObservationsV2Response", &p)
	if !reflect.DeepEqual(p.ids(), []string{lfS4, lfS5, lfS6, fx.node}) {
		t.Errorf("from S4's start: %v", p.ids())
	}
	var node langfuse.Observation
	lfOK(t, srv, fx.read, "/api/public/observations/"+fx.node, "ObservationsViewSingle", &node)
	status, _ := node.Metadata["bobr.cache_status"].(string)
	meta := fmt.Sprintf(`{"type":"stringObject","column":"metadata","key":"bobr.cache_status","operator":"=","value":%q}`, status)
	lfOK(t, srv, fx.read, lfV2+"?"+lfFilter(inT, meta)+"&fields=core,metadata", "ObservationsV2Response", &p)
	if status == "" || !reflect.DeepEqual(p.ids(), []string{fx.node}) {
		t.Errorf("metadata bobr.cache_status %q: %v", status, p.ids())
	}
	// filter replaces the parameters: traceId and type here are not read.
	lfOK(t, srv, fx.read, lfV2+"?traceId="+lfAgentTrace+"&type=SPAN&"+lfFilter(inT, lfCond("name", "=", "retrieval")), "ObservationsV2Response", &p)
	if !reflect.DeepEqual(p.ids(), []string{lfS4}) {
		t.Errorf("filter over the parameters: %v", p.ids())
	}
	lfOK(t, srv, fx.read, lfV2+"?"+lfFilter(lfAfter, lfCond("userId", "=", "user-7"), lfCond("type", "=", "TOOL")), "ObservationsV2Response", &p)
	if len(p.Data) != 3 {
		t.Errorf("user-7's tools from 2025-12-31: %v", p.ids())
	}
	resp, body := lfRead(t, srv, fx.read, lfV2+"?"+lfFilter(`{"type":"number","column":"latency","operator":">","value":1}`))
	lfError(t, resp, body, http.StatusBadRequest, "filter column latency is not supported: use startTime, name, type, level, traceId, "+
		"userId, sessionId, environment, metadata, input or output")
}

// Acceptance step 40, search: output matches is 400 while search is off; on, it finds S3 only, an input match finds the
// gateway call's node, and the sensitive trace's words match nothing.
func TestLangfuseObservationsV2Search(t *testing.T) {
	srv := textServer(t, nil, func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == searchJob }) // the test runs the rounds
	})
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	if err := srv.Parts.Registry.Refresh(context.Background(), srv.Project); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"agent-run.json", "agent-secret.json", "langfuse-agent.json"} {
		b, err := os.ReadFile("../../examples/traces/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
			t.Fatalf("post %s: %d %s", f, resp.StatusCode, body)
		}
	}
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Which carrier has parcel quokka?"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderTraceParent, "00-"+lfAgentTrace+"-a3ce929d0e0e4736-01")
	quokka := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || quokka == "" {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	read := rolesKeys(t, srv)[core.RoleRead]
	shipped := lfV2 + "?" + lfFilter(lfAfter, lfCond("output", "matches", "shipped"))
	resp, body = lfRead(t, srv, read, shipped)
	lfError(t, resp, body, http.StatusBadRequest, searchOffT)

	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	search := traces.NewSearcher()
	for range 2 { // a backfill round, then an index round
		srv.Settle(t)
		rd, _ := srv.Parts.Capturer.(core.CaptureReader)
		if err := search.Round(context.Background(), traces.SearchDeps{Store: srv.Store, Snapshots: srv.Parts.Registry, Reader: rd,
			Now: time.Now, Log: slog.New(slog.DiscardHandler)}); err != nil {
			t.Fatal(err)
		}
	}
	putLangfuseTraces(t, srv, nil, agentTrace, lfSecretTrace, lfAgentTrace)
	var p lfV2Obs
	lfOK(t, srv, read, shipped, "ObservationsV2Response", &p)
	if !reflect.DeepEqual(p.ids(), []string{lfS3}) {
		t.Errorf("output matches shipped: %v, want S3 only", p.ids())
	}
	lfOK(t, srv, read, lfV2+"?fields=core,metadata&"+lfFilter(lfCond("traceId", "=", lfAgentTrace), lfCond("input", "matches", "quokka")),
		"ObservationsV2Response", &p)
	var meta map[string]any
	if len(p.Data) == 1 {
		_ = json.Unmarshal(p.Data[0]["metadata"], &meta)
	}
	if len(p.Data) != 1 || meta["bobr.call_id"] != quokka {
		t.Errorf("input matches quokka in $L: %v, want the call's node", p.Data)
	}
	for _, side := range []string{"input", "output"} {
		lfOK(t, srv, read, lfV2+"?"+lfFilter(lfAfter, lfCond(side, "matches", "7731")), "ObservationsV2Response", &p)
		if len(p.Data) != 0 {
			t.Errorf("%s matches the sensitive trace's 7731: %v", side, p.ids())
		}
	}
}

// A list with a text condition past its statement timeout answers 503 in Langfuse's shape.
func TestLangfuseObservationsV2Slow(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = slowStore{p.Store} })
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	resp, body := lfRead(t, srv, rolesKeys(t, srv)[core.RoleRead], lfV2+"?"+lfFilter(lfCond("output", "matches", "refund")))
	lfError(t, resp, body, http.StatusServiceUnavailable, "search took too long: narrow the time range")
}

// lfScorePage is a score list answer, v2 or v3.
type lfScorePage struct {
	Data []map[string]json.RawMessage `json:"data"`
	Meta struct {
		Cursor     string `json:"cursor"`
		Limit      int    `json:"limit"`
		TotalItems int64  `json:"totalItems"`
	} `json:"meta"`
}

func (p lfScorePage) names() []string {
	out := []string{}
	for _, s := range p.Data {
		var n string
		_ = json.Unmarshal(s["name"], &n)
		out = append(out, n)
	}
	return out
}

func (p lfScorePage) named(name string) map[string]json.RawMessage {
	for i, n := range p.names() {
		if n == name {
			return p.Data[i]
		}
	}
	return nil
}

// lfScoreSetup is lfSetup with a human score on sess-42 and an import run whose one code score is on a call
// outside any trace; it answers the run's id.
func lfScoreSetup(t *testing.T) (lfFixture, string) {
	t.Helper()
	fx := lfSetup(t)
	srv, ctx := fx.srv, context.Background()
	resp, body := chat(t, srv, sayHi)
	call := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || call == "" {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	now := time.Now().UTC()
	run := &core.EvalRun{ID: core.NewID(), Project: srv.Project, Kind: core.RunKindImport, Suite: "smoke", Split: core.SplitAll, Repeats: 1,
		Executor: core.ExecutorClient, Status: core.RunDone, FinishedAt: &now, CreatedBy: "admin", CreatedByKind: "key"}
	if err := srv.Store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.UpsertCallScores(ctx, srv.Parts.EvalKeys, []core.Score{
		{Project: srv.Project, SessionID: "sess-42", Name: "session_quality", Source: core.ScoreSourceHuman, Labeler: "ana",
			State: core.StateScored, Value: lfNum(4), Comment: "kind"},
		{Project: srv.Project, CallID: call, RunID: run.ID, Name: "exact_match", Source: core.ScoreSourceCode, State: core.StateScored,
			Value: lfNum(1)},
	}); err != nil {
		t.Fatal(err)
	}
	return fx, run.ID
}

// Acceptance step 40, the score lists: $T's scores newest first with their trace, the filters, the targets.
func TestLangfuseListScoresV2(t *testing.T) {
	fx, runID := lfScoreSetup(t)
	srv := fx.srv
	var p lfScorePage
	lfOK(t, srv, fx.read, "/api/public/v2/scores?traceId="+agentTrace, "GetScoresResponse", &p)
	if !reflect.DeepEqual(p.names(), []string{"resolved", "trace_limits", "helpfulness"}) || p.Meta.TotalItems != 3 {
		t.Fatalf("$T's scores: %v %+v", p.names(), p.Meta)
	}
	helpful, limits := p.named("helpfulness"), p.named("trace_limits")
	var helpfulID string
	_ = json.Unmarshal(helpful["id"], &helpfulID)
	var trace map[string]any
	_ = json.Unmarshal(limits["trace"], &trace)
	if string(helpful["source"]) != `"API"` || string(helpful["observationId"]) != `"`+lfS1+`"` || string(limits["source"]) != `"EVAL"` ||
		string(limits["dataType"]) != `"NUMERIC"` || trace["userId"] != "user-7" || trace["sessionId"] != "sess-42" ||
		string(limits["traceId"]) != `"`+agentTrace+`"` {
		t.Errorf("helpfulness %v, trace_limits %v", helpful, limits)
	}
	_, v2 := lfRead(t, srv, fx.read, "/api/public/v2/scores?traceId="+agentTrace)
	_, v1 := lfRead(t, srv, fx.read, "/api/public/scores?traceId="+agentTrace)
	if string(v1) != string(v2) {
		t.Errorf("/scores and /v2/scores differ:\n%s\n%s", v1, v2)
	}
	lfOK(t, srv, fx.read, "/api/public/v2/scores?fields=score&traceId="+agentTrace, "GetScoresResponse", &p)
	if p.Data[0]["trace"] != nil {
		t.Errorf("fields=score: %v", p.Data[0])
	}
	for q, want := range map[string][]string{
		"source=EVAL": {"resolved", "trace_limits"}, "value=1&operator==": {"trace_limits"}, "value=0.5&operator=%3E": {"trace_limits", "helpfulness"},
		"dataType=TEXT": {}, "dataType=CATEGORICAL": {"resolved", "helpfulness"}, "configId=x": {}, "queueId=x": {},
		"userId=user-7&traceTags=vip": {"resolved", "trace_limits", "helpfulness"}, "traceTags=nope": {}, "name=resolved": {"resolved"},
		"observationId=" + lfS1: {"helpfulness"}, "environment=staging": {"resolved", "trace_limits", "helpfulness"}, "environment=default": {},
		"limit=1&page=2": {"trace_limits"}, "fromTimestamp=2099-01-01T00:00:00Z": {},
		"name=&value=&configId=&userId=&fields=score": {"resolved", "trace_limits", "helpfulness"}, // "" is as if absent
		"scoreIds=nope," + helpfulID:                  {"helpfulness"}, "toTimestamp=2020-01-01T00:00:00Z": {}, "toTimestamp=2099-01-01T00:00:00Z": {"resolved", "trace_limits", "helpfulness"},
		"fields=score,&userId=": {"resolved", "trace_limits", "helpfulness"}, // an empty item is skipped
	} {
		lfOK(t, srv, fx.read, "/api/public/v2/scores?traceId="+agentTrace+"&"+q, "GetScoresResponse", &p)
		if !slices.Equal(p.names(), want) {
			t.Errorf("%s: %v, want %v", q, p.names(), want)
		}
	}
	lfOK(t, srv, fx.read, "/api/public/v2/scores?sessionId=sess-42", "GetScoresResponse", &p)
	if s := p.named("session_quality"); s == nil || string(s["source"]) != `"ANNOTATION"` || string(s["sessionId"]) != `"sess-42"` ||
		string(s["authorUserId"]) != `"ana"` || string(s["comment"]) != `"kind"` || string(s["traceId"]) != "null" {
		t.Errorf("sess-42's scores: %v", p.Data)
	}
	for _, id := range []string{"%FF", "a%00b", url.QueryEscape(strings.Repeat("s", 257))} { // no score is on such a session
		lfOK(t, srv, fx.read, "/api/public/v2/scores?sessionId="+id, "GetScoresResponse", &p)
		if len(p.Data) != 0 || p.Meta.TotalItems != 0 {
			t.Errorf("sessionId=%s: %v", id, p.Data)
		}
	}
	lfOK(t, srv, fx.read, "/api/public/v2/scores?datasetRunId="+runID, "GetScoresResponse", &p)
	if !reflect.DeepEqual(p.names(), []string{"exact_match"}) || string(p.Data[0]["datasetRunId"]) != `"`+runID+`"` || p.Data[0]["trace"] != nil {
		t.Errorf("the run's scores: %v", p.Data)
	}
	// A target's scores are read up to 1,000: a run of 1,001 answers 1,000.
	now := time.Now().UTC()
	big := &core.EvalRun{ID: core.NewID(), Project: srv.Project, Kind: core.RunKindImport, Suite: "smoke", Split: core.SplitAll, Repeats: 1,
		Executor: core.ExecutorClient, Status: core.RunDone, FinishedAt: &now, CreatedBy: "admin", CreatedByKind: "key"}
	if err := srv.Store.CreateRun(context.Background(), big); err != nil {
		t.Fatal(err)
	}
	many := make([]core.Score, 1001)
	for i := range many {
		many[i] = core.Score{Project: srv.Project, CallID: core.NewID(), RunID: big.ID, Name: "exact_match", Source: core.ScoreSourceCode,
			State: core.StateScored, Value: lfNum(1)}
	}
	if _, err := srv.Store.UpsertCallScores(context.Background(), srv.Parts.EvalKeys, many); err != nil {
		t.Fatal(err)
	}
	lfOK(t, srv, fx.read, "/api/public/v2/scores?limit=1&datasetRunId="+big.ID, "GetScoresResponse", &p)
	if p.Meta.TotalItems != 1000 {
		t.Errorf("a run of 1,001 scores: totalItems %d, want 1000", p.Meta.TotalItems)
	}
	for q, msg := range map[string]string{
		"": "set traceId, sessionId or datasetRunId: bobr reads scores by their target",
		"traceId=" + agentTrace + "&sessionId=sess-42": "set one of traceId, sessionId and datasetRunId",
		"traceId=x&limit=101":                          "limit must be from 1 to 100",
		"traceId=x&userId=user-7&fields=score":         "userId and traceTags need fields to hold trace",
		"traceId=x&fields=all":                         "fields takes score and trace",
		"traceId=x&source=api":                         "source must be ANNOTATION, API or EVAL",
		"traceId=x&dataType=BOOL":                      "dataType must be NUMERIC, BOOLEAN, CATEGORICAL, CORRECTION or TEXT",
		"traceId=x&operator=~&value=1":                 "operator must be one of <, >, <=, >=, !=, =",
		"traceId=x&operator=%3E":                       "operator needs value",
		"traceId=x&value=high":                         "value must be a number",
		"traceId=x&filter=[]":                          "filter is not supported on scores: use the query parameters",
		"traceId=x&page=2001&limit=50":                 "page times limit is at most 100000: narrow the time range",
	} {
		resp, body := lfRead(t, srv, fx.read, "/api/public/v2/scores?"+q)
		lfError(t, resp, body, http.StatusBadRequest, msg)
	}
}

// Acceptance step 40, v3: one score a page through the cursors, the subjects, the groups, and every refusal.
func TestLangfuseListScoresV3(t *testing.T) {
	fx, runID := lfScoreSetup(t)
	srv := fx.srv
	var p lfScorePage
	lfOK(t, srv, fx.read, lfV3+"?traceId="+agentTrace+"&limit=1", "GetScoresV3Response", &p)
	if len(p.Data) != 1 || p.Meta.Cursor == "" || p.Meta.Limit != 1 {
		t.Fatalf("limit=1: %v %+v", p.names(), p.Meta)
	}
	var names []string
	for cursor, n := "", 0; n < 10; n++ {
		path := lfV3 + "?traceId=" + agentTrace + "&limit=1"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		lfOK(t, srv, fx.read, path, "GetScoresV3Response", &p)
		if names = append(names, p.names()...); p.Meta.Cursor == "" {
			break
		}
		cursor = p.Meta.Cursor
	}
	if !reflect.DeepEqual(names, []string{"resolved", "trace_limits", "helpfulness"}) {
		t.Errorf("through the cursors: %v", names)
	}

	lfOK(t, srv, fx.read, lfV3+"?traceId="+agentTrace+"&fields=subject", "GetScoresV3Response", &p)
	if s := string(p.named("trace_limits")["subject"]); s != `{"id":"`+agentTrace+`","kind":"trace"}` {
		t.Errorf("trace_limits' subject: %s", s)
	}
	if s := string(p.named("helpfulness")["subject"]); s != `{"id":"b7ad6b7169203331","kind":"observation","traceId":"`+agentTrace+`"}` {
		t.Errorf("helpfulness' subject: %s", s)
	}
	if v := string(p.named("helpfulness")["value"]); v != `"good"` {
		t.Errorf("helpfulness' value: %s", v)
	}
	var helpfulID string
	_ = json.Unmarshal(p.named("helpfulness")["id"], &helpfulID)
	lfOK(t, srv, fx.read, lfV3+"?traceId="+agentTrace+","+agentTrace, "GetScoresV3Response", &p)
	if !reflect.DeepEqual(p.names(), []string{"resolved", "trace_limits", "helpfulness"}) {
		t.Errorf("a trace id twice: %v, want each score once", p.names())
	}
	lfOK(t, srv, fx.read, lfV3+"?traceId="+agentTrace, "GetScoresV3Response", &p)
	for _, s := range p.Data {
		for _, k := range []string{"subject", "comment", "authorUserId"} {
			if _, has := s[k]; has {
				t.Errorf("no fields: %s in %v", k, s)
			}
		}
	}
	for q, want := range map[string][]string{
		"dataType=numeric": {"trace_limits"}, "dataType=NUMERIC&value=1": {"trace_limits"}, "dataType=CATEGORICAL&value=good,yes": {"resolved", "helpfulness"},
		"dataType=NUMERIC&valueMin=0.5&valueMax=1": {"trace_limits"}, "dataType=NUMERIC&valueMax=0.5": {}, "source=eval": {"resolved", "trace_limits"},
		"observationId=" + lfS1: {"helpfulness"}, "name=resolved,helpfulness": {"resolved", "helpfulness"}, "configId=x": {},
		"environment=staging": {"resolved", "trace_limits", "helpfulness"}, "toTimestamp=2020-01-01T00:00:00Z": {},
		"valueMin=&valueMax=&configId=&id=": {"resolved", "trace_limits", "helpfulness"},
		"id=nope," + helpfulID:              {"helpfulness"}, "authorUserId=ana": {},
	} {
		lfOK(t, srv, fx.read, lfV3+"?traceId="+agentTrace+"&"+q, "GetScoresV3Response", &p)
		if !slices.Equal(p.names(), want) {
			t.Errorf("%s: %v, want %v", q, p.names(), want)
		}
	}
	lfOK(t, srv, fx.read, lfV3+"?fields=subject,details,annotation&experimentId="+runID, "GetScoresV3Response", &p)
	if len(p.Data) != 1 || string(p.Data[0]["subject"]) != `{"id":"`+runID+`","kind":"experiment"}` || string(p.Data[0]["environment"]) != `"default"` {
		t.Errorf("the run's scores: %v", p.Data)
	}
	lfOK(t, srv, fx.read, lfV3+"?fields=subject,annotation&sessionId=sess-42", "GetScoresV3Response", &p)
	if s := p.named("session_quality"); s == nil || string(s["subject"]) != `{"id":"sess-42","kind":"session"}` || string(s["authorUserId"]) != `"ana"` {
		t.Errorf("sess-42's scores: %v", p.Data)
	}
	for q, want := range map[string][]string{"authorUserId=ana": {"session_quality"}, "authorUserId=bob,ana": {"session_quality"},
		"authorUserId=bob": {}} {
		lfOK(t, srv, fx.read, lfV3+"?sessionId=sess-42&"+q, "GetScoresV3Response", &p)
		if !slices.Equal(p.names(), want) {
			t.Errorf("sess-42, %s: %v, want %v", q, p.names(), want)
		}
	}
	for _, id := range []string{"%FF", "a%00b"} { // no score is on such a session
		lfOK(t, srv, fx.read, lfV3+"?sessionId="+id, "GetScoresV3Response", &p)
		if len(p.Data) != 0 {
			t.Errorf("sessionId=%s: %v", id, p.Data)
		}
	}
	eleven := strings.TrimSuffix(strings.Repeat(agentTrace+",", 11), ",")
	for q, msg := range map[string]string{
		"traceId=" + agentTrace + "&value=1":                          "value needs one dataType: NUMERIC, BOOLEAN or CATEGORICAL",
		"traceId=" + agentTrace + "&value=1&dataType=NUMERIC,BOOLEAN": "value needs one dataType: NUMERIC, BOOLEAN or CATEGORICAL",
		"traceId=" + agentTrace + "&value=x&dataType=NUMERIC":         "value must hold numbers for NUMERIC",
		"traceId=" + agentTrace + "&value=NaN&dataType=NUMERIC":       "value must hold numbers for NUMERIC",
		"traceId=" + agentTrace + "&value=yes&dataType=BOOLEAN":       "value must hold true or false for BOOLEAN",
		"traceId=" + agentTrace + "&valueMin=0&dataType=CATEGORICAL":  "valueMin and valueMax need dataType NUMERIC",
		"traceId=" + agentTrace + "&valueMax=x&dataType=NUMERIC":      "valueMax must be a number",
		"observationId=" + lfS1:                                       "observationId needs traceId",
		"traceId=" + agentTrace + "&sessionId=sess-42":                "traceId, sessionId and experimentId cannot be combined",
		"":                                                   "set traceId, sessionId or experimentId: bobr reads scores by their target",
		"traceId=" + eleven:                                  "traceId takes at most 10 values",
		"traceId=" + agentTrace + "&fields=all":              "fields takes details, subject and annotation",
		"traceId=" + agentTrace + "&limit=101":               "limit must be from 1 to 100",
		"traceId=" + agentTrace + "&limit=0":                 "limit must be from 1 to 100",
		"traceId=" + agentTrace + "&cursor=W10":              "cursor is not one this list gave",
		"traceId=" + agentTrace + "&fromTimestamp=yesterday": "fromTimestamp must be an ISO 8601 date-time",
		"traceId=" + agentTrace + "&fromTimestamp=2026-01-02T00:00:00Z&toTimestamp=2026-01-02T00:00:00Z": "fromTimestamp must be before toTimestamp",
	} {
		resp, body := lfRead(t, srv, fx.read, lfV3+"?"+q)
		lfError(t, resp, body, http.StatusBadRequest, msg)
	}
}

// The three routes: no key is 401 and a call key 403 in Langfuse's shape; another project's key reads none of $T.
func TestLangfuseCurrentErrors(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	other := otherProjectKey(t, srv)
	for _, path := range []string{"/api/public/scores?traceId=" + agentTrace, "/api/public/v2/scores?traceId=" + agentTrace,
		lfV2 + "?traceId=" + agentTrace, lfV3 + "?traceId=" + agentTrace} {
		resp, body := lfRead(t, srv, "", path)
		lfError(t, resp, body, http.StatusUnauthorized, "")
		resp, body = lfRead(t, srv, fx.call, path)
		lfError(t, resp, body, http.StatusForbidden, "")
		resp, body = lfRead(t, srv, other, path)
		var page struct {
			Data []json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(body, &page); err != nil || resp.StatusCode != http.StatusOK || len(page.Data) != 0 {
			t.Errorf("%s with the other project's key: %d %s", path, resp.StatusCode, body)
		}
		resp, body = lfRead(t, srv, fx.read, path)
		if err := json.Unmarshal(body, &page); err != nil || resp.StatusCode != http.StatusOK || len(page.Data) == 0 {
			t.Errorf("%s with this project's key: %d %s", path, resp.StatusCode, body)
		}
	}
	for q, msg := range map[string]string{
		"fields=all":              "fields takes core, basic, time, io, metadata, model, usage, prompt, metrics and trace_context",
		"isRootObservation=yes":   "isRootObservation must be true or false",
		"level=info":              "level must be DEBUG, DEFAULT, WARNING or ERROR",
		"cursor=e30=":             "cursor is not one this list gave",
		"limit=0":                 "limit must be from 1 to 1000",
		"userId=a%22b":            "userId must not hold a double quote, a backslash or a line break",
		"filter=%7B%7D":           "filter must be a JSON list of conditions",
		"fromStartTime=yesterday": "fromStartTime must be an ISO 8601 date-time",
		lfFilter(lfCond("name", "contains", "x")):                                                   "filter column name takes =",
		lfFilter(slices.Repeat([]string{lfCond("name", "=", "x")}, 51)...):                          "filter takes at most 50 conditions",
		lfFilter(lfCond("environment", "=", "Prod")):                                                "environment must be lowercase letters, digits, - and _",
		"traceId=" + agentTrace + "&cursor=" + langfuse.EncodeCursor(langfuse.ObsCursor{List: "x"}): "cursor is not one this list gave",
	} {
		resp, body := lfRead(t, srv, fx.read, lfV2+"?"+q)
		lfError(t, resp, body, http.StatusBadRequest, msg)
	}
}
