// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

const (
	tTrace = "0af7651916cd43dd8448eb211c80319c"
	tS1    = "b7ad6b7169203331"
	tS2    = "00f067aa0ba90201"
	tS3    = "00f067aa0ba90202"
	tS5    = "00f067aa0ba90204"
	tS6    = "00f067aa0ba90205"
	tNode  = "1a2b3c4d5e6f7081"
	tCall  = "0190a000-0000-7000-8000-0000000000c1" // the gateway call under S6
	tS2Row = "0190a000-0000-7000-8000-0000000000a1" // S2's ledger row, its own call
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func ms(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }

func fnum(f float64) *float64 { return &f }

// loadedT is $T as the API loads it: six spans, one call node of two attempts under S6, and five scores.
func loadedT() *Loaded {
	span := func(id, parent, name, typ string, start, end int) core.SpanRecord {
		return core.SpanRecord{ID: "0190a000-0000-7000-8000-00000000" + id[12:], TraceID: tTrace, SpanID: id, ParentSpanID: parent,
			Name: name, Type: typ, Kind: "internal", StartedAt: ms(start), EndedAt: ms(end), LatencyMS: int64(end - start),
			Status: core.SpanStatusOK, Level: core.SpanLevelDefault, HasText: true, Attributes: map[string]string{"gen_ai.operation.name": name}}
	}
	s1 := span(tS1, "", "invoke_agent support-bot", core.SpanTypeAgent, 0, 2000)
	s1.Version = "7"
	s2 := span(tS2, tS1, "chat", core.SpanTypeGeneration, 100, 900)
	s2.Model, s2.CallID = "small-1", tS2Row
	s5 := span(tS5, tS1, "execute_tool refund", core.SpanTypeTool, 1300, 1400)
	s5.Status, s5.Level = core.SpanStatusError, core.SpanLevelError
	spans := []core.SpanRecord{s1, s2, span(tS3, tS1, "execute_tool lookup_order", core.SpanTypeTool, 950, 1050),
		span("00f067aa0ba90203", tS1, "retrieval", core.SpanTypeRetriever, 1100, 1250), s5, span(tS6, tS1, "chat", core.SpanTypeGeneration, 1450, 1950)}
	row := core.CallRow{ID: tS2Row, CallID: tS2Row, Attempt: 1, StartedAt: ms(100), Status: "ok", CostUSD: 0.000123456789,
		Usage: core.Usage{InputTokens: 40, OutputTokens: 12, CacheReadTokens: 5}}
	node := traces.CallNode{NodeID: tNode, ParentSpanID: tS6, CallID: tCall, Operation: "support.reply", Status: "ok", FellBack: true,
		CacheStatus: "miss", Prompt: "support-reply@3", CostUSD: 0.00042, InputTokens: 9, OutputTokens: 3, ReasoningTokens: 2,
		LatencyMS: 400, TTFTMS: 120, StartedAt: ms(1500), Attempts: []traces.CallAttempt{
			{RowID: "row-a", Vendor: "fake-a", VendorModel: "small-1-a", Status: "error", ErrorKind: "rate_limit", CostUSD: 0},
			{RowID: "row-b", Vendor: "fake-b", VendorModel: "small-1-b", Status: "ok", CostUSD: 0.00042}}}
	score := func(id, name, source, state string) core.Score {
		return core.Score{ID: id, TraceID: tTrace, Name: name, Source: source, State: state, CreatedAt: ms(5000)}
	}
	helpful := score("s-1", "helpfulness", core.ScoreSourceImported, core.StateScored)
	helpful.SpanID, helpful.Choice, helpful.Value, helpful.Comment = tS1, "good", fnum(0.9), "clear answer"
	limits := score("s-2", "trace_limits", core.ScoreSourceCode, core.StateScored)
	limits.Value = fnum(0)
	judged := score("s-3", "resolved", core.ScoreSourceJudge, core.StateScored)
	judged.Choice, judged.Judge, judged.JudgeVersion, judged.Criterion = "yes", "resolver", 2, "resolved"
	unscored := score("s-4", "tone", core.ScoreSourceJudge, core.StateUnscored)
	failed := score("s-5", "tone", core.ScoreSourceJudge, core.StateGraderError)
	failed.Value = fnum(1)
	return &Loaded{
		Sum: core.TraceSummary{TraceID: tTrace, Name: "invoke_agent support-bot", RootSpanID: tS1, StartedAt: t0, EndedAt: ms(2000),
			DurationMS: 2000, CostUSD: 0.000543456789, UserID: "user-7", SessionID: "sess-42", Environment: "staging", Release: "1.4.0",
			Tags: []string{"beta", "vip"}, Metadata: map[string]string{"plan": "pro"}, UpdatedAt: ms(9000)},
		Spans: spans, SpanRows: map[string][]core.CallRow{tS2: {row}}, Nodes: []traces.CallNode{node},
		Scores:    []core.Score{helpful, limits, judged, unscored, failed},
		RowStarts: map[string]time.Time{tS2Row: ms(100), "row-a": ms(1500), "row-b": ms(1600)}, // fake-b's retry at 1600
	}
}

// fullTrace is the one-trace answer as the API builds it.
func fullTrace(l *Loaded) Trace {
	t := TraceOf(l, "demo", AllFields)
	t.Observations = Observations(l, "demo")
	list := []ScoreV1{}
	for _, s := range l.Scores {
		if v, ok := ScoreV1Of(l, s); ok {
			list = append(list, v)
		}
	}
	t.Scores = list
	return t
}

func TestTraceOfShape(t *testing.T) {
	l := loadedT()
	item := TraceOf(l, "demo", AllFields)
	checkShape(t, "TraceWithDetails", item)
	if ids, _ := item.Observations.([]string); len(ids) != 7 || ids[0] != tS1 || ids[6] != tNode {
		t.Errorf("observation ids %v", item.Observations)
	}
	if ids, _ := item.Scores.([]string); !reflect.DeepEqual(ids, []string{"s-1", "s-2", "s-3"}) {
		t.Errorf("score ids %v, want the unscored and failed ones left out", item.Scores)
	}
	if item.Version == nil || *item.Version != "7" || *item.Name != "invoke_agent support-bot" || item.Environment != "staging" ||
		item.HTMLPath != "/#/traces/t/"+tTrace || *item.TotalCost != 0.000543456789 || *item.Latency != 2 || item.Timestamp != "2026-01-01T00:00:00.000Z" {
		t.Errorf("trace %+v", item)
	}
	full := fullTrace(l)
	checkShape(t, "TraceWithFullDetails", full)
	if obs := full.Observations.([]Observation); len(obs) != 7 {
		t.Errorf("%d observations, want 7", len(obs))
	}
	if sc := full.Scores.([]ScoreV1); len(sc) != 3 {
		t.Errorf("%d scores, want 3", len(sc))
	}
	b, _ := json.Marshal(full)
	if !strings.Contains(string(b), `"input":null,"output":null`) {
		t.Errorf("io asked without text: %s, want input and output null", b)
	}
	bare := TraceOf(l, "demo", Fields{})
	checkShape(t, "TraceWithDetails", bare)
	b, _ = json.Marshal(bare)
	for _, k := range []string{`"input"`, `"output"`, `"observations"`, `"scores"`, `"latency"`, `"totalCost"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("core only: %s holds %s", b, k)
		}
	}
	l.Sum.Sensitive = true
	if b, _ := json.Marshal(TraceOf(l, "demo", AllFields)); strings.Contains(string(b), `"metadata"`) {
		t.Errorf("a sensitive trace: %s, want no metadata", b)
	}
	// A session's traces have no htmlPath: Trace has none.
	plain := TraceOf(&Loaded{Sum: l.Sum}, "demo", Fields{})
	plain.HTMLPath = ""
	checkShape(t, "SessionWithTraces", SessionWithTraces{Session: SessionOf(core0(), "staging", "demo"), Traces: []Trace{plain}})
	if plain.Version != nil {
		t.Errorf("a trace read without spans: version %q, want null", *plain.Version)
	}
}

func core0() core.SessionSummary {
	return core.SessionSummary{SessionID: "sess-42", FirstAt: t0, LastAt: ms(2000), Traces: 2}
}

func TestObservationFromSpan(t *testing.T) {
	l := loadedT()
	s5 := ObservationFromSpan(l, l.Spans[4], "demo")
	checkShape(t, "ObservationsView", s5)
	if s5.Type != "TOOL" || s5.Level != "ERROR" || *s5.ParentObservationID != tS1 || s5.Usage.Input != 0 || s5.Usage.Output != 0 ||
		s5.Usage.Total != 0 || s5.Usage.Unit != nil || len(s5.CostDetails) != 0 || s5.CalculatedTotalCost != nil || s5.Usage.TotalCost != nil ||
		*s5.Latency != 0.1 || *s5.EndTime != "2026-01-01T00:00:01.400Z" || s5.Environment != "staging" || *s5.TraceID != tTrace {
		t.Errorf("S5 %+v", s5)
	}
	if b, _ := json.Marshal(s5); !strings.Contains(string(b), `"costDetails":{}`) || !strings.Contains(string(b), `"input":null`) {
		t.Errorf("S5 JSON %s", b)
	}
	s2 := ObservationFromSpan(l, l.Spans[1], "demo")
	checkShape(t, "ObservationsView", s2)
	if s2.Type != "GENERATION" || *s2.Model != "small-1" || s2.Usage.Input != 40 || s2.Usage.Output != 12 || s2.Usage.Total != 52 ||
		s2.PromptTokens != 40 || s2.CompletionTokens != 12 || s2.TotalTokens != 52 ||
		!reflect.DeepEqual(s2.UsageDetails, map[string]int64{"input": 40, "output": 12, "total": 52, "input_cache_read": 5}) ||
		*s2.CalculatedTotalCost != 0.000123457 || s2.CostDetails["total"] != 0.000123457 || *s2.Usage.TotalCost != 0.000123457 {
		t.Errorf("S2 %+v", s2)
	}
	root := ObservationFromSpan(l, l.Spans[0], "demo")
	if root.ParentObservationID != nil || *root.Version != "7" || root.Metadata["gen_ai.operation.name"] != "invoke_agent support-bot" {
		t.Errorf("S1 %+v", root)
	}
	l.Spans[0].Sensitive = true
	if b, _ := json.Marshal(ObservationFromSpan(l, l.Spans[0], "demo")); strings.Contains(string(b), `"metadata"`) {
		t.Errorf("a sensitive span: %s, want no metadata", b)
	}
}

func TestObservationFromNode(t *testing.T) {
	l := loadedT()
	n := ObservationFromNode(l, l.Nodes[0], "demo")
	checkShape(t, "ObservationsViewSingle", n)
	if n.ID != tNode || n.Type != "GENERATION" || *n.Name != "support.reply" || *n.ParentObservationID != tS6 ||
		n.StartTime != "2026-01-01T00:00:01.500Z" || *n.EndTime != "2026-01-01T00:00:01.900Z" ||
		*n.CompletionStartTime != "2026-01-01T00:00:01.720Z" || *n.TimeToFirstToken != 0.12 || *n.Latency != 0.4 ||
		*n.Model != "small-1-b" || n.Level != "DEFAULT" || n.StatusMessage != nil || *n.PromptName != "support-reply" || *n.PromptVersion != 3 ||
		*n.Unit != "TOKENS" || *n.Usage.Unit != "TOKENS" || *n.CalculatedTotalCost != 0.00042 || n.CostDetails["total"] != 0.00042 ||
		n.UsageDetails["output_reasoning"] != 2 || n.Version != nil {
		t.Errorf("node %+v", n)
	}
	b, _ := json.Marshal(n.Metadata["bobr.attempts"])
	if string(b) != `[{"vendor":"fake-a","vendor_model":"small-1-a","status":"error","error_kind":"rate_limit","cost_usd":0},`+
		`{"vendor":"fake-b","vendor_model":"small-1-b","status":"ok","error_kind":"","cost_usd":0.00042}]` ||
		n.Metadata["bobr.call_id"] != tCall || n.Metadata["bobr.fell_back"] != true || n.Metadata["bobr.cache_status"] != "miss" {
		t.Errorf("node metadata %v %s", n.Metadata, b)
	}
	// The TTFT is the last attempt's: without that attempt's start completionStartTime is null, not the first's start.
	u := ObservationFromNode(&Loaded{Sum: l.Sum}, l.Nodes[0], "demo")
	if u.CompletionStartTime != nil || u.TimeToFirstToken == nil || *u.TimeToFirstToken != 0.12 {
		t.Errorf("no row starts: completionStartTime %v, timeToFirstToken %v, want null and 0.12", u.CompletionStartTime, u.TimeToFirstToken)
	}
	one := l.Nodes[0]
	one.Attempts, one.StartedAt = one.Attempts[1:], ms(1600)
	if u := ObservationFromNode(&Loaded{Sum: l.Sum}, one, "demo"); u.CompletionStartTime == nil || *u.CompletionStartTime != "2026-01-01T00:00:01.720Z" {
		t.Errorf("one attempt: completionStartTime %v, want its start plus TTFT", u.CompletionStartTime)
	}
	failed := l.Nodes[0]
	failed.Status, failed.TTFTMS, failed.Prompt = "error", 0, "support-reply@latest"
	failed.Attempts = failed.Attempts[:1]
	f := ObservationFromNode(l, failed, "demo")
	if f.Level != "ERROR" || f.StatusMessage == nil || *f.StatusMessage != "rate_limit" || *f.Model != "small-1-a" ||
		f.CompletionStartTime != nil || f.TimeToFirstToken != nil || *f.PromptName != "support-reply" || f.PromptVersion != nil {
		t.Errorf("failed node %+v", f)
	}
	failed.Sensitive = true
	if f := ObservationFromNode(l, failed, "demo"); f.StatusMessage != nil || f.Metadata != nil {
		t.Errorf("a sensitive node: %+v, want no status message and no metadata", f)
	}
	failed.Prompt = ""
	if f := ObservationFromNode(l, failed, "demo"); f.PromptName != nil || f.PromptVersion != nil {
		t.Errorf("no prompt: %+v", f)
	}
}

func TestScoreV1Of(t *testing.T) {
	l := loadedT()
	for src, want := range map[string]string{core.ScoreSourceHuman: "ANNOTATION", core.ScoreSourceJudge: "EVAL",
		core.ScoreSourceCode: "EVAL", core.ScoreSourceFeedback: "API", core.ScoreSourceImported: "API"} {
		v, ok := ScoreV1Of(l, core.Score{ID: "x", Name: "n", Source: src, State: core.StateScored, Value: fnum(1), CreatedAt: t0})
		if !ok || v.Source != want {
			t.Errorf("%s: %q %v, want %s", src, v.Source, ok, want)
		}
	}
	helpful, _ := ScoreV1Of(l, l.Scores[0])
	checkShape(t, "ScoreV1", helpful)
	if helpful.DataType != "CATEGORICAL" || *helpful.StringValue != "good" || *helpful.Value != 0.9 || *helpful.ObservationID != tS1 ||
		*helpful.Comment != "clear answer" || helpful.TraceID != tTrace || helpful.Environment != "staging" {
		t.Errorf("helpfulness %+v", helpful)
	}
	limits, _ := ScoreV1Of(l, l.Scores[1])
	checkShape(t, "ScoreV1", limits)
	if b, _ := json.Marshal(limits); limits.DataType != "NUMERIC" || *limits.Value != 0 || limits.ObservationID != nil ||
		strings.Contains(string(b), "stringValue") {
		t.Errorf("trace_limits %s", b)
	}
	judged, _ := ScoreV1Of(l, l.Scores[2])
	if judged.DataType != "CATEGORICAL" || *judged.Value != 0 || *judged.StringValue != "yes" ||
		!reflect.DeepEqual(judged.Metadata, map[string]any{"judge": "resolver", "judge_version": int64(2), "criterion": "resolved"}) {
		t.Errorf("judge %+v", judged)
	}
	for _, s := range l.Scores[3:] {
		if _, ok := ScoreV1Of(l, s); ok {
			t.Errorf("%s %s kept", s.Name, s.State)
		}
	}
	if _, ok := ScoreV1Of(l, core.Score{ID: "x", Source: core.ScoreSourceCode, State: core.StateScored}); ok {
		t.Error("a score with neither a choice nor a value kept")
	}
	onNode, _ := ScoreV1Of(l, core.Score{ID: "c", Name: "n", Source: core.ScoreSourceFeedback, State: core.StateScored, Value: fnum(1), CallID: tCall})
	onRow, _ := ScoreV1Of(l, core.Score{ID: "r", Name: "n", Source: core.ScoreSourceFeedback, State: core.StateScored, Value: fnum(1), CallID: tS2Row})
	if onNode.ObservationID == nil || *onNode.ObservationID != tNode || onRow.ObservationID == nil || *onRow.ObservationID != tS2 {
		t.Errorf("on the node: %v, on S2's row: %v", onNode.ObservationID, onRow.ObservationID)
	}
	l.Sum.Sensitive = true
	if v, _ := ScoreV1Of(l, l.Scores[0]); v.Comment != nil {
		t.Errorf("a sensitive trace: comment %q, want null", *v.Comment)
	}
}

func TestSides(t *testing.T) {
	for _, c := range []struct {
		raw          string
		output       bool
		want, status string
	}{
		{`{"input":"Where is order 1234?"}`, false, `"Where is order 1234?"`, ""},
		{`{"gen_ai.tool.call.arguments":{"order_id":"1234"}}`, false, `{"order_id":"1234"}`, ""},
		{`{"a":"x","b":"y"}`, false, `{"a":"x","b":"y"}`, ""},
		{`{"n":1.50}`, false, `1.50`, ""},
		{`{}`, false, `null`, ""},
		{``, true, `null`, ""},
		{`{"output":"no","status_message":"slow formatter"}`, true, `"no"`, "slow formatter"},
		{`{"exceptions":[{"type":"E","message":"refund not allowed"},{"message":"second"}]}`, true, `null`, "refund not allowed"},
		{`{"status_message":"","exceptions":[{"message":"first"}]}`, true, `null`, "first"},
		{`{"status_message":"kept","output":"x","truncated":true}`, false, `{"output":"x","status_message":"kept"}`, ""},
		{`{"input":"cut","truncated":true}`, false, `"cut"`, ""},
		{`not json`, false, `"not json"`, ""},
	} {
		got, status := SpanSide([]byte(c.raw), c.output)
		if string(got) != c.want || status != c.status {
			t.Errorf("SpanSide(%s, %v) = %s %q, want %s %q", c.raw, c.output, got, status, c.want, c.status)
		}
	}
	big := strings.Repeat("é", core.LangfuseMaxIOBytes) // 2 MiB of two-byte runes
	got, _ := SpanSide([]byte(`{"input":"`+big+`"}`), false)
	var s string
	if err := json.Unmarshal(got, &s); err != nil || len(s) > core.LangfuseMaxIOBytes || len(s) < core.LangfuseMaxIOBytes-1 || !strings.HasPrefix(big, s) {
		t.Errorf("a big side: %d bytes, %v", len(s), err)
	}
	obj, _ := SpanSide([]byte(`{"a":"`+big+`","b":1}`), false)
	if err := json.Unmarshal(obj, &s); err != nil || len(s) > core.LangfuseMaxIOBytes || !strings.HasPrefix(s, `{"a":"é`) {
		t.Errorf("a big object: %d bytes, %v", len(s), err)
	}
	for raw, want := range map[string]string{``: `null`, `{"model":"small-1"}`: `{"model":"small-1"}`, `plain text`: `"plain text"`} {
		if got := CallSide([]byte(raw)); string(got) != want {
			t.Errorf("CallSide(%s) = %s, want %s", raw, got, want)
		}
	}
	if err := json.Unmarshal(CallSide([]byte(`{"x":"`+big+`"}`)), &s); err != nil || len(s) > core.LangfuseMaxIOBytes {
		t.Errorf("a big call side: %d bytes, %v", len(s), err)
	}
}

func TestPageMeta(t *testing.T) {
	if got := MetaFor(1, 2, 3); got != (Meta{Page: 1, Limit: 2, TotalItems: 3, TotalPages: 2}) {
		t.Errorf("(1, 2, 3): %+v", got)
	}
	if got := MetaFor(1, 50, 0); got.TotalPages != 0 {
		t.Errorf("(1, 50, 0): %+v", got)
	}
	if got := MetaFor(3, 3, 7); got.TotalPages != 3 {
		t.Errorf("(3, 3, 7): %+v", got)
	}
	if Env("") != "default" || Env("staging") != "staging" || Upper("") != "DEFAULT" || Upper("tool") != "TOOL" {
		t.Error("Env or Upper")
	}
}
