// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// observability.traces.search_text is a bool: a string is refused by the strict decode, true is kept.
func TestTraceSearchTextSetting(t *testing.T) {
	_, err := DecodeSpec(KindSettings, json.RawMessage(`{"observability":{"traces":{"search_text":"yes"}}}`))
	if err == nil || !strings.Contains(err.Error(), "search_text") {
		t.Fatalf("search_text \"yes\": %v, want an error naming search_text", err)
	}
	got, err := DecodeSpec(KindSettings, json.RawMessage(`{"observability":{"traces":{"search_text":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	o := got.(*SettingsSpec).Observability
	if o == nil || o.Traces == nil || !o.Traces.SearchText {
		t.Fatalf("search_text true decoded to %+v", o)
	}
	if !EffectiveTraces(o).SearchText {
		t.Error("EffectiveTraces dropped search_text")
	}
	if EffectiveTraces(nil).SearchText {
		t.Error("search_text is on by default")
	}
}

func TestTraceExtraJSON(t *testing.T) {
	for _, c := range []struct {
		name string
		v    any
		want string
	}{
		{"a match", TraceTextMatch{SpanID: "00f067aa0ba90202", Side: TextSideOutput}, `{"span_id":"00f067aa0ba90202","side":"output"}`},
		{"a call case's meta", CaseMeta{CallID: "c1"}, `{"call_id":"c1"}`}, // a call case's MAC input is unchanged
		{"no skipped trace", TraceCaseCounts{Skipped: map[string]int{}}, `{"added":0,"changed":0,"unchanged":0,"skipped":{}}`},
	} {
		got, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// The new keys are absent where they are not set: a summary with no matches, a call case, result, label item
	// and task, a call suite.
	for _, c := range []struct {
		v    any
		keys []string
	}{
		{TraceSummary{TraceID: "0af7651916cd43dd8448eb211c80319c"}, []string{"matches"}},
		{Case{ID: "c1", Meta: CaseMeta{CallID: "c1"}}, []string{"trace", "trace_id", "session_id"}},
		{EvalResult{CallID: "c1"}, []string{"trace_id", "session_id"}},
		{LabelItem{CallID: "c1"}, []string{"trace_id", "session_id"}},
		{LabelTask{CallID: "c1"}, []string{"trace"}},
		{SuiteSpec{Operation: "support.reply", Online: &OnlineSpec{Share: 1, Every: "1h"}}, []string{"subject", "where", "settle"}},
		{Dataset{Name: "gold"}, []string{"subject"}},
	} {
		got, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range c.keys {
			if bytes.Contains(got, []byte(`"`+k+`"`)) {
				t.Errorf("%T: %s holds %q", c.v, got, k)
			}
		}
	}
	settings, err := json.Marshal(TraceSettings{})
	if err != nil || string(settings) != `{}` {
		t.Errorf("empty trace settings: %s (%v), want {}", settings, err)
	}

	snake := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	for _, v := range []any{TraceGraph{}, GraphNode{}, GraphEdge{}, TraceTranscript{}, TranscriptStep{}, TranscriptTurn{},
		TraceTextMatch{}, TextTerm{}, TraceLimits{}, TraceLabelSource{}, TraceCaseSource{}, TraceCaseCounts{},
		TraceSettings{}, TraceSummary{}, RubricSpec{}, SuiteSpec{}, ScorerSpec{}, OnlineSpec{}, Dataset{}, Case{},
		CaseMeta{}, EvalResult{}, LabelItem{}, LabelTask{}} {
		typ := reflect.TypeOf(v)
		for i := 0; i < typ.NumField(); i++ {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			if name != "-" && !snake.MatchString(name) {
				t.Errorf("%s.%s: JSON name %q is not snake case", typ.Name(), typ.Field(i).Name, name)
			}
		}
	}
}

// decodeSpecJSON decodes one rubric or suite spec as DecodeSpec does, without evals' own checks.
func decodeSpecJSON(t *testing.T, kind, spec string) any {
	t.Helper()
	var v any = new(SuiteSpec)
	if kind == "rubric" {
		v = new(RubricSpec)
	}
	if err := decodeStrict([]byte(spec), v); err != nil {
		t.Fatalf("decode %s: %v", spec, err)
	}
	return v
}

func TestValidateEvalSubject(t *testing.T) {
	long := `"` + strings.Repeat("a", 2049) + `"`
	const callSuite = `"operation":"support.reply","dataset":"gold"`
	for _, c := range []struct {
		name, kind, spec string
		want             []string // "field: message part", each a problem must hold; none means no problem
	}{
		// Invalid.
		{"a rubric of subject robot", "rubric", `{"criteria":[],"subject":"robot"}`, []string{`subject: must be call, trace or session, got "robot"`}},
		{"a suite of subject robot", "suite", `{"subject":"robot","operation":"","where":"tag:vip","scorers":[]}`,
			[]string{`subject: must be call, trace or session, got "robot"`}},
		{"a call suite with no operation", "suite", `{"dataset":"gold","scorers":[]}`, []string{"operation: required on a call suite"}},
		{"a call suite with where", "suite", `{` + callSuite + `,"where":"tag:vip","scorers":[]}`,
			[]string{"where: only a trace or session suite takes where"}},
		{"a call suite with settle", "suite", `{` + callSuite + `,"scorers":[],"online":{"share":0.1,"every":"1h","settle":"2m"}}`,
			[]string{"online.settle: only a trace or session suite takes settle"}},
		{"a trace suite with an operation", "suite", `{"subject":"trace","operation":"support.reply","scorers":[]}`,
			[]string{"operation: a trace suite names no operation"}},
		{"a session suite with an operation", "suite", `{"subject":"session","operation":"support.reply","scorers":[]}`,
			[]string{"operation: a session suite names no operation"}},
		{"a where of 2049 bytes", "suite", `{"subject":"trace","where":` + long + `,"scorers":[]}`,
			[]string{"where: takes at most 2048 bytes"}},
		{"settle 5s", "suite", `{"subject":"trace","scorers":[],"online":{"share":1,"every":"1h","settle":"5s"}}`,
			[]string{"online.settle: must be from 10s to 24h, got 5s"}},
		{"settle 25h", "suite", `{"subject":"trace","scorers":[],"online":{"share":1,"every":"1h","settle":"25h"}}`,
			[]string{"online.settle: must be from 10s to 24h, got 25h"}},
		{"settle soon", "suite", `{"subject":"session","scorers":[],"online":{"share":1,"every":"1h","settle":"soon"}}`,
			[]string{`online.settle: must be a Go duration such as 2m, got "soon"`}},
		{"trace_tools on a call suite", "suite", `{` + callSuite + `,"scorers":[{"name":"t","type":"trace_tools","tools":["refund"]}]}`,
			[]string{"scorers[0].type: trace_tools reads a trace: the suite's subject must be trace or session"}},
		{"tools on a regex scorer", "suite", `{` + callSuite + `,"scorers":[{"name":"r","type":"regex","pattern":"x","tools":["refund"]}]}`,
			[]string{"scorers[0].tools: only trace_tools takes tools"}},
		{"match on a regex scorer", "suite", `{` + callSuite + `,"scorers":[{"name":"r","type":"regex","pattern":"x","match":"strict"}]}`,
			[]string{"scorers[0].match: only trace_tools takes match"}},
		{"limits on trace_tools", "suite", `{"subject":"trace","scorers":[{"name":"t","type":"trace_tools","tools":["refund"],"limits":{"max_steps":3}}]}`,
			[]string{"scorers[0].limits: only trace_loops and trace_limits take limits"}},
		{"trace_tools with no tools", "suite", `{"subject":"trace","scorers":[{"name":"t","type":"trace_tools"}]}`,
			[]string{"scorers[0].tools: trace_tools needs at least one tool"}},
		{"trace_tools with an empty tool name", "suite", `{"subject":"trace","scorers":[{"name":"t","type":"trace_tools","tools":["refund",""]}]}`,
			[]string{"scorers[0].tools[1]: must not be empty"}},
		{"trace_tools with match exact", "suite", `{"subject":"trace","scorers":[{"name":"t","type":"trace_tools","tools":["refund"],"match":"exact"}]}`,
			[]string{`scorers[0].match: must be one of superset, subset, unordered, strict, in_order or none, got "exact"`}},
		{"trace_loops with max_steps", "suite", `{"subject":"trace","scorers":[{"name":"l","type":"trace_loops","limits":{"max_steps":3}}]}`,
			[]string{"scorers[0].limits: trace_loops takes only max_in_parent and max_in_a_row"}},
		{"trace_loops with max_in_parent 0", "suite", `{"subject":"trace","scorers":[{"name":"l","type":"trace_loops","limits":{"max_in_parent":0}}]}`,
			[]string{"scorers[0].limits.max_in_parent: must be 1 or more, got 0"}},
		{"trace_loops with max_in_a_row 0", "suite", `{"subject":"trace","scorers":[{"name":"l","type":"trace_loops","limits":{"max_in_a_row":0}}]}`,
			[]string{"scorers[0].limits.max_in_a_row: must be 1 or more, got 0"}},
		{"trace_limits with no limit", "suite", `{"subject":"trace","scorers":[{"name":"m","type":"trace_limits"}]}`,
			[]string{"scorers[0].limits: trace_limits needs at least one of max_steps, max_calls, max_errors, max_cost_usd and max_duration_ms"}},
		{"trace_limits with max_in_a_row", "suite", `{"subject":"trace","scorers":[{"name":"m","type":"trace_limits","limits":{"max_steps":5,"max_in_a_row":2}}]}`,
			[]string{"scorers[0].limits: trace_limits takes no max_in_parent or max_in_a_row"}},
		{"trace_limits with max_errors -1", "suite", `{"subject":"trace","scorers":[{"name":"m","type":"trace_limits","limits":{"max_errors":-1}}]}`,
			[]string{"scorers[0].limits.max_errors: must be 0 or more, got -1"}},
		{"trace_limits with max_cost_usd -0.5", "suite", `{"subject":"session","scorers":[{"name":"m","type":"trace_limits","limits":{"max_cost_usd":-0.5}}]}`,
			[]string{"scorers[0].limits.max_cost_usd: must be 0 or more, got -0.5"}},
		{"every problem is collected", "suite", `{"subject":"trace","operation":"support.reply","scorers":[{"name":"t","type":"trace_tools","match":"exact"}]}`,
			[]string{"operation: a trace suite names no operation", "scorers[0].tools: trace_tools needs at least one tool",
				`scorers[0].match: must be one of superset`}},

		// Valid.
		{"a rubric of subject trace", "rubric", `{"criteria":[],"subject":"trace"}`, nil},
		{"a rubric with no subject", "rubric", `{"criteria":[]}`, nil},
		{"a trace suite with where and settle 10s", "suite", `{"subject":"trace","where":"tag:vip","scorers":[],"online":{"share":0.5,"every":"1h","settle":"10s"}}`, nil},
		{"a session suite with settle 24h", "suite", `{"subject":"session","scorers":[],"online":{"share":0.5,"every":"1h","settle":"24h"}}`, nil},
		{"trace_tools in_order", "suite", `{"subject":"trace","scorers":[{"name":"t","type":"trace_tools","tools":["lookup_order","refund"],"match":"in_order"}]}`, nil},
		{"trace_loops with no limits", "suite", `{"subject":"trace","scorers":[{"name":"l","type":"trace_loops"}]}`, nil},
		{"trace_loops with both limits", "suite", `{"subject":"trace","scorers":[{"name":"l","type":"trace_loops","limits":{"max_in_parent":3,"max_in_a_row":2}}]}`, nil},
		{"trace_limits with max_errors 0", "suite", `{"subject":"session","scorers":[{"name":"m","type":"trace_limits","limits":{"max_errors":0}}]}`, nil},
		{"a call suite as evals writes it today", "suite", `{` + callSuite + `,"scorers":[{"name":"r","type":"regex","pattern":"x"},
			{"name":"j","type":"judge","judge":"helpful"}],"online":{"share":0.1,"every":"1h"}}`, nil},
		{"a call suite of subject call", "suite", `{"subject":"call",` + callSuite + `,"scorers":[]}`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var p problems
			ValidateEvalSubject(&p, decodeSpecJSON(t, c.kind, c.spec))
			if len(c.want) == 0 && len(p) > 0 {
				t.Fatalf("problems %q, want none", p)
			}
			for _, w := range c.want {
				if !slices.ContainsFunc(p, func(got string) bool { return strings.HasPrefix(got, w) }) {
					t.Errorf("problems %q, want one starting %q", p, w)
				}
			}
			if strings.Contains(c.name, "robot") && len(p) != 1 {
				t.Errorf("a bad subject stops the checks: problems %q", p)
			}
		})
	}

	// Any other value adds nothing.
	var p problems
	for _, v := range []any{nil, SuiteSpec{Subject: "robot"}, (*SuiteSpec)(nil), (*RubricSpec)(nil), &JudgeSpec{}} {
		ValidateEvalSubject(&p, v)
	}
	if len(p) > 0 {
		t.Errorf("other values added %q", p)
	}
}

// The text terms' vectors are well formed: task 73's parser must pass them.
func TestWhereTextVectors(t *testing.T) {
	data, err := os.ReadFile("../traces/testdata/where_text.json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		In         string       `json:"in"`
		Terms      [][]TextTerm `json:"terms"`
		Error      *string      `json:"error"`
		SearchText *bool        `json:"search_text"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) < 13 {
		t.Fatalf("%d entries, want at least 13", len(entries))
	}
	word := regexp.MustCompile(`^[\p{Ll}\p{Lo}\p{N}]+$`)
	for i, e := range entries {
		if e.In == "" {
			t.Errorf("entry %d has no in", i)
		}
		if (e.Terms == nil) == (e.Error == nil) {
			t.Errorf("entry %d (%q): want exactly one of terms and error", i, e.In)
		}
		if e.Error != nil && *e.Error == "" {
			t.Errorf("entry %d (%q): an empty error", i, e.In)
		}
		for _, filter := range e.Terms {
			if len(filter) == 0 {
				t.Errorf("entry %d (%q): a text filter with no term", i, e.In)
			}
			for _, term := range filter {
				if !slices.Contains(TraceTextKeys, term.Side) {
					t.Errorf("entry %d (%q): side %q is not a text key", i, e.In, term.Side)
				}
				if len(term.Words) == 0 {
					t.Errorf("entry %d (%q): a term with no word", i, e.In)
				}
				for _, w := range term.Words {
					if !word.MatchString(w) || strings.ToLower(w) != w {
						t.Errorf("entry %d (%q): word %q is not lowercase letters and digits", i, e.In, w)
					}
				}
				if term.Phrase != (len(term.Words) > 1) {
					t.Errorf("entry %d (%q): phrase %v with %d words", i, e.In, term.Phrase, len(term.Words))
				}
			}
		}
	}
}

// The limits hold the numbers of the task's plan, so a change to one shows in review.
func TestTraceExtraLimits(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want int64
	}{
		{"GraphMaxNodes", GraphMaxNodes, 200},
		{"GraphMaxRuns", GraphMaxRuns, 200},
		{"GraphMaxEdges", GraphMaxEdges, 2000},
		{"GraphSpanIDs", GraphSpanIDs, 20},
		{"LoopMaxInParent", LoopMaxInParent, 9},
		{"LoopMaxInARow", LoopMaxInARow, 4},
		{"TextMaxSide", TextMaxSide, 262144},
		{"TextIndexBatch", TextIndexBatch, 500},
		{"TextBackfillBatch", TextBackfillBatch, 1000},
		{"TextDeleteBatch", TextDeleteBatch, 10000},
		{"TextRound", int64(TextRound), int64(30 * time.Second)},
		{"TextOrphanKeep", int64(TextOrphanKeep), int64(10 * time.Minute)},
		{"TextMaxTerms", TextMaxTerms, 5},
		{"TextMaxValue", TextMaxValue, 200},
		{"TextMinPrefix", TextMinPrefix, 3},
		{"TextSearchTimeout", int64(TextSearchTimeout), int64(10 * time.Second)},
		{"TextMaxMatches", TextMaxMatches, 20},
		{"TranscriptMaxIO", TranscriptMaxIO, 32768},
		{"TranscriptMaxSide", TranscriptMaxSide, 4096},
		{"TranscriptMaxSteps", TranscriptMaxSteps, 200},
		{"TranscriptKeepFirst", TranscriptKeepFirst, 150},
		{"TranscriptKeepLast", TranscriptKeepLast, 50},
		{"TranscriptMaxText", TranscriptMaxText, 65536},
		{"TranscriptMaxTurns", TranscriptMaxTurns, 50},
		{"TranscriptStepTraces", TranscriptStepTraces, 5},
		{"FromTracesMaxIDs", FromTracesMaxIDs, 100},
		{"FromTracesMaxSample", FromTracesMaxSample, 500},
		{"FromTracesMaxRead", FromTracesMaxRead, 1000},
		{"LangfuseDefaultLimit", LangfuseDefaultLimit, 50},
		{"LangfuseMaxLimit", LangfuseMaxLimit, 100},
		{"LangfuseMaxRows", LangfuseMaxRows, 100000},
		{"LangfuseV2PageMax", LangfuseV2PageMax, 200},
		{"LangfuseV2MaxLimit", LangfuseV2MaxLimit, 1000},
		{"LangfuseMaxIOBytes", LangfuseMaxIOBytes, 1048576},
		{"LangfuseDefaultWindow", int64(LangfuseDefaultWindow), int64(7 * 24 * time.Hour)},
		{"MinSettle", int64(MinSettle), int64(10 * time.Second)},
		{"MaxSettle", int64(MaxSettle), int64(24 * time.Hour)},
		{"DefaultTraceSettle", int64(DefaultTraceSettle), int64(2 * time.Minute)},
		{"DefaultSessionSettle", int64(DefaultSessionSettle), int64(10 * time.Minute)},
		{"maxSuiteWhere", maxSuiteWhere, 2048},
	} {
		if c.got != c.want {
			t.Errorf("%s is %d, want %d", c.name, c.got, c.want)
		}
	}
	if TranscriptKeepFirst+TranscriptKeepLast != TranscriptMaxSteps {
		t.Error("the steps kept from the start and the end do not add up to TranscriptMaxSteps")
	}
	if ErrTextSearchSlow.Error() != "search took too long: narrow the time range" {
		t.Errorf("ErrTextSearchSlow: %q", ErrTextSearchSlow)
	}
	for _, c := range []struct {
		name string
		got  []string
		want []string
	}{
		{"GraphModes", GraphModes, []string{"aggregated", "expanded"}},
		{"GraphEdgeKinds", GraphEdgeKinds, []string{"calls", "next"}},
		{"TraceTextKeys", TraceTextKeys, []string{"text", "input", "output"}},
		{"TextSides", TextSides, []string{"input", "output"}},
		{"EvalSubjects", EvalSubjects, []string{"call", "trace", "session"}},
		{"ToolMatchModes", ToolMatchModes, []string{"superset", "subset", "unordered", "strict", "in_order", "none"}},
		{"skip reasons", []string{SkipTraceSensitive, SkipNoText, SkipNotFound}, []string{"trace_sensitive", "no_text", "not_found"}},
		{"trace scorers", []string{ScorerTraceTools, ScorerTraceLoops, ScorerTraceLimits}, []string{"trace_tools", "trace_loops", "trace_limits"}},
		{"trace run kinds", []string{RunKindTraceBackfill, RunKindTraceOnline}, []string{"trace_backfill", "trace_online"}},
		{"sealed field", []string{string(FieldCaseTrace)}, []string{"case.trace"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, c.got, c.want)
		}
	}
}

// Values of the traces' second part the contract cases share.
var (
	evTraceLimits = TraceLimits{MaxInParent: intp(3), MaxInARow: intp(2), MaxSteps: intp(50), MaxCalls: intp(10), MaxErrors: intp(0),
		MaxCostUSD: f(0.5), MaxDurationMS: &id42}
	evStep = TranscriptStep{SpanID: "b7ad6b7169203331", ParentSpanID: "00f067aa0ba902b7", Depth: 1, Type: SpanTypeTool,
		Name: "lookup_order", Tool: "lookup_order", Agent: "support-bot", Model: "small-1", Status: SpanStatusError,
		ErrorType: "timeout", LatencyMS: 120, CostUSD: 0.002, Input: "order 42", Output: "not found"}
	evTurn       = TranscriptTurn{TraceID: "0af7651916cd43dd8448eb211c80319c", Input: "where is my order", Output: "it ships today", Status: "ok", StartedAt: t0}
	evTranscript = TraceTranscript{TraceID: "0af7651916cd43dd8448eb211c80319c", SessionID: "sess-42", Name: "reply",
		Input: "where is my order", Output: "it ships today", DurationMS: 900, CostUSD: 0.012, Steps: []TranscriptStep{evStep},
		Turns: []TranscriptTurn{evTurn}, StepsDropped: 2, Truncated: true}
	evTextMatch = TraceTextMatch{SpanID: "b7ad6b7169203331", CallID: "c1", Name: "lookup_order", Side: TextSideOutput}
	evNode      = GraphNode{ID: "tool:lookup_order", Type: SpanTypeTool, Name: "lookup_order", Count: 12, Errors: 1, TotalMS: 1400,
		P95MS: 300, CostUSD: 0.01, InputTokens: 100, OutputTokens: 20, SubtreeCostUSD: 0.02, FirstStartedAt: t0, MaxInParent: 11,
		MaxInARow: 5, Loop: true, SpanIDs: []string{"b7ad6b7169203331"}, Folded: 3}
	evEdge = GraphEdge{From: "agent:support-bot", To: "tool:lookup_order", Kind: GraphEdgeCalls, Count: 12, Back: true, Failing: true}
)

func intp(v int) *int { return &v }

func init() { contractCases = append(contractCases, traceExtraContractCases...) }

// The JSON contract of the traces' second part.
var traceExtraContractCases = []contractCase{
	{name: "TraceGraph",
		value: TraceGraph{TraceID: "0af7651916cd43dd8448eb211c80319c", Mode: GraphModeAggregated, Nodes: []GraphNode{evNode},
			Edges: []GraphEdge{evEdge}, Folded: 3, Truncated: true, Stale: true},
		keys: "trace_id mode nodes edges folded truncated stale", always: "trace_id mode nodes edges folded truncated"},
	{name: "GraphNode", value: evNode,
		keys: "id type name count errors total_ms p95_ms cost_usd input_tokens output_tokens subtree_cost_usd first_started_at " +
			"max_in_parent max_in_a_row loop span_ids folded",
		always: "id type name count errors total_ms p95_ms cost_usd input_tokens output_tokens subtree_cost_usd first_started_at " +
			"max_in_parent max_in_a_row loop span_ids"},
	{name: "GraphEdge", value: evEdge, keys: "from to kind count back failing", always: "from to kind count back failing"},
	{name: "TraceTranscript", value: withTenant(evTranscript), // Tenant is never written
		keys:   "trace_id session_id name input output duration_ms cost_usd steps turns steps_dropped truncated",
		always: "input output duration_ms cost_usd steps"},
	{name: "TranscriptStep", value: evStep,
		keys:   "span_id parent_span_id depth type name tool agent model status error_type latency_ms cost_usd input output",
		always: "span_id depth type name status latency_ms cost_usd"},
	{name: "TranscriptTurn", value: evTurn, keys: "trace_id input output status started_at", always: "trace_id status started_at"},
	{name: "TraceTextMatch", value: evTextMatch, keys: "span_id call_id name side", always: "side"},
	{name: "TextTerm", value: TextTerm{Side: TextKeyOutput, Words: []string{"ships", "tod"}, Phrase: true, Prefix: true, Negate: true},
		keys: "side words phrase prefix negate", always: "side words"},
	{name: "TraceLimits", value: evTraceLimits,
		keys: "max_in_parent max_in_a_row max_steps max_calls max_errors max_cost_usd max_duration_ms", always: ""},
	{name: "TraceLabelSource",
		value: TraceLabelSource{TraceIDs: []string{"0af7651916cd43dd8448eb211c80319c"}, Where: "tag:vip", Since: t0, Until: t1, N: 20},
		keys:  "trace_ids where since until n", always: ""},
	{name: "TraceCaseSource",
		value: TraceCaseSource{TraceIDs: []string{"0af7651916cd43dd8448eb211c80319c"}, Where: "tag:vip", Since: t0, Until: t1, Sample: 50,
			Expected: "recorded"},
		keys: "trace_ids where since until sample expected", always: ""},
	{name: "TraceCaseCounts", value: TraceCaseCounts{Added: 1, Changed: 2, Unchanged: 3, Skipped: map[string]int{SkipNoText: 4}},
		keys: "added changed unchanged skipped", always: "added changed unchanged skipped"},
}

// withTenant is tr with its tenant set, which JSON never carries.
func withTenant(tr TraceTranscript) TraceTranscript {
	tr.Tenant = "acme"
	return tr
}
