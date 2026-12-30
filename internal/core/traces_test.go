// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The trace settings with every field set decode, and a sample of 0 is a real rate, not absent.
func TestTraceSettingsValid(t *testing.T) {
	spec := `{"observability":{"traces":{"disabled":true,"keep_days":30,"sample":0,"max_spans_per_trace":5}}}`
	got, err := DecodeSpec(KindSettings, json.RawMessage(spec))
	if err != nil {
		t.Fatal(err)
	}
	tr := got.(*SettingsSpec).Observability.Traces
	if tr == nil || !tr.Disabled || tr.KeepDays != 30 || tr.MaxSpansPerTrace != 5 || tr.Sample == nil || *tr.Sample != 0 {
		t.Fatalf("decoded %+v", tr)
	}
	for _, edge := range []string{`{"keep_days":1}`, `{"keep_days":3650}`, `{"sample":1}`, `{"max_spans_per_trace":1}`,
		`{"max_spans_per_trace":100000}`, `{}`, `{"keep_attributes":["app.step","app.flags.","` + strings.Repeat("a", 256) + `"]}`} {
		if _, err := DecodeSpec(KindSettings, json.RawMessage(`{"observability":{"traces":`+edge+`}}`)); err != nil {
			t.Errorf("%s: %v", edge, err)
		}
	}
}

// Each bad trace setting is refused with its path and message: the limits of the settings table.
func TestTraceSettingsInvalid(t *testing.T) {
	for _, c := range []struct{ name, traces, want string }{
		{"keep_days -1", `{"keep_days":-1}`, "observability.traces.keep_days: must be from 1 to 3650 (0 or absent means 90), got -1"},
		{"keep_days 3651", `{"keep_days":3651}`, "observability.traces.keep_days: must be from 1 to 3650 (0 or absent means 90), got 3651"},
		{"sample 2", `{"sample":2}`, "observability.traces.sample: must be from 0 to 1 (absent means 1), got 2"},
		{"sample -0.1", `{"sample":-0.1}`, "observability.traces.sample: must be from 0 to 1 (absent means 1), got -0.1"},
		{"max_spans_per_trace -1", `{"max_spans_per_trace":-1}`,
			"observability.traces.max_spans_per_trace: must be from 1 to 100000 (0 or absent means 10000), got -1"},
		{"max_spans_per_trace 100001", `{"max_spans_per_trace":100001}`,
			"observability.traces.max_spans_per_trace: must be from 1 to 100000 (0 or absent means 10000), got 100001"},
		{"unknown field", `{"keep":3}`, `unknown field "keep"`},
		{"keep_attributes empty entry", `{"keep_attributes":[""]}`, "observability.traces.keep_attributes[0]: must be 1 to 256 bytes, got 0"},
		{"keep_attributes long entry", `{"keep_attributes":["` + strings.Repeat("a", 257) + `"]}`,
			"observability.traces.keep_attributes[0]: must be 1 to 256 bytes, got 257"},
		{"keep_attributes space", `{"keep_attributes":["app.step","app step"]}`,
			`observability.traces.keep_attributes[1]: must hold no spaces or control characters, got "app step"`},
		{"keep_attributes control", `{"keep_attributes":["app\u0000step"]}`,
			`observability.traces.keep_attributes[0]: must hold no spaces or control characters`},
		{"keep_attributes wildcard", `{"keep_attributes":["app.*"]}`,
			`observability.traces.keep_attributes[0]: takes an exact attribute name or a prefix ending in ".", not a wildcard, got "app.*"`},
		{"keep_attributes leading dot", `{"keep_attributes":[".step"]}`,
			`observability.traces.keep_attributes[0]: must not start with ".", got ".step"`},
		{"keep_attributes twice", `{"keep_attributes":["app.","app."]}`, `observability.traces.keep_attributes[1]: "app." is listed twice`},
		{"keep_attributes too many", `{"keep_attributes":[` + strings.TrimSuffix(strings.Repeat(`"a",`, 201), ",") + `]}`,
			"observability.traces.keep_attributes: holds at most 200 entries, got 201"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeSpec(KindSettings, json.RawMessage(`{"observability":{"traces":`+c.traces+`}}`))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("DecodeSpec = %v, want an error containing %q", err, c.want)
			}
		})
	}

	// JSON has no NaN, so set it in Go: the check is written so NaN fails.
	nan := math.NaN()
	var p problems
	(&ObservabilitySettings{Traces: &TraceSettings{Sample: &nan}}).validate(&p)
	if len(p) != 1 || !strings.HasPrefix(p[0], "observability.traces.sample: must be from 0 to 1 (absent means 1), got NaN") {
		t.Fatalf("NaN sample: %q", p)
	}
}

// EffectiveTraces fills the defaults and never changes the settings it reads.
func TestEffectiveTraces(t *testing.T) {
	for _, o := range []*ObservabilitySettings{nil, {}, {Traces: &TraceSettings{}}} {
		got := EffectiveTraces(o)
		if got.KeepDays != 90 || got.Sample == nil || *got.Sample != 1 || got.MaxSpansPerTrace != 10000 || got.Disabled {
			t.Fatalf("EffectiveTraces(%+v) = %+v", o, got)
		}
	}
	zero := 0.0
	o := &ObservabilitySettings{Traces: &TraceSettings{Sample: &zero, KeepDays: 7}}
	got := EffectiveTraces(o)
	if *got.Sample != 0 || got.KeepDays != 7 || got.MaxSpansPerTrace != 10000 {
		t.Fatalf("sample 0: %+v", got)
	}
	*got.Sample = 0.5
	if zero != 0 || o.Traces.MaxSpansPerTrace != 0 {
		t.Fatalf("EffectiveTraces changed its input: %+v", o.Traces)
	}
}

// The trace catalogs hold together: names unique and apart from the calls catalog, units and grains known, and
// the lookups answer by grain.
func TestTraceCatalogs(t *testing.T) {
	units := []string{UnitCount, UnitUSD, UnitRatio, UnitMS}
	grains := []string{GrainTraces, GrainSpans}
	seen := map[string]bool{}
	for _, m := range TraceMeasures {
		if seen[m.Name] {
			t.Errorf("measure %s twice", m.Name)
		}
		seen[m.Name] = true
		if _, ok := MeasureByName(m.Name); ok {
			t.Errorf("measure %s is in Measures too", m.Name)
		}
		if !slices.Contains(units, m.Unit) || !slices.Contains(grains, m.Grain) {
			t.Errorf("measure %s: unit %q grain %q", m.Name, m.Unit, m.Grain)
		}
		if m.Grain == GrainSpans && m.Unit == UnitUSD {
			t.Errorf("measure %s is money on the spans grain", m.Name)
		}
		if m.AfterAggregation {
			t.Errorf("measure %s is computed after aggregation", m.Name)
		}
	}
	if len(TraceMeasures) != 24 {
		t.Errorf("%d trace measures, want 24", len(TraceMeasures))
	}
	dims := map[string]bool{}
	var filterOnly []string
	for _, d := range TraceDimensions {
		key := d.Grain + "/" + d.Name
		if dims[key] {
			t.Errorf("dimension %s twice", key)
		}
		dims[key] = true
		if !slices.Contains(grains, d.Grain) || d.Column == "" || d.InRollup {
			t.Errorf("dimension %s: %+v", key, d)
		}
		if d.FilterOnly {
			filterOnly = append(filterOnly, key)
		}
	}
	if want := []string{"spans/trace_id", "spans/user", "spans/session", "spans/via_gateway"}; !slices.Equal(filterOnly, want) {
		t.Errorf("filter-only dimensions %v, want %v", filterOnly, want)
	}
	for _, d := range Dimensions {
		if d.Grain != "" {
			t.Errorf("calls dimension %s has grain %q", d.Name, d.Grain)
		}
	}
	if m, ok := TraceMeasureByName("tool_error_rate"); !ok || m.Grain != GrainSpans || m.Unit != UnitRatio {
		t.Errorf("tool_error_rate: %+v %v", m, ok)
	}
	if _, ok := TraceMeasureByName("error_rate"); ok {
		t.Error("TraceMeasureByName found the calls measure error_rate")
	}
	for _, grain := range grains {
		if d, ok := TraceDimensionByName(grain, "environment"); !ok || d.Grain != grain ||
			d.Column != "CASE WHEN environment = '' THEN 'default' ELSE environment END" {
			t.Errorf("%s environment: %+v %v", grain, d, ok)
		}
	}
	if _, ok := TraceDimensionByName(GrainTraces, "tool"); ok {
		t.Error(`TraceDimensionByName("traces", "tool") found a spans dimension`)
	}
}

// An alert takes a trace measure with a by of that measure's grain, and keeps the calls catalog for the rest.
func TestTraceAlertSpec(t *testing.T) {
	alert := func(measure, by string) error {
		spec, _ := json.Marshal(map[string]any{"measure": measure, "by": by, "window": "5m",
			"condition": map[string]any{"op": ">", "value": 0.2}})
		_, err := DecodeSpec(KindAlert, spec)
		return err
	}
	for _, c := range [][2]string{{"tool_error_rate", "tool"}, {"trace_cost_usd", "user"}, {"traces", ""}, {"error_rate", "vendor"}} {
		if err := alert(c[0], c[1]); err != nil {
			t.Errorf("measure %s by %q: %v", c[0], c[1], err)
		}
	}
	for _, c := range []struct{ measure, by, want string }{
		{"tool_error_rate", "trace_name", `by: unknown dimension "trace_name", or one that is only a filter`},
		{"tool_error_rate", "via_gateway", `by: unknown dimension "via_gateway", or one that is only a filter`},
		{"error_rate", "tool", `by: unknown dimension "tool", or one that is only a filter`},
		{"trace_cost_usd", "vendor", `by: unknown dimension "vendor", or one that is only a filter`},
		{"spans_per_minute", "", `measure: unknown measure "spans_per_minute"`},
	} {
		if err := alert(c.measure, c.by); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("measure %s by %q: %v, want %q", c.measure, c.by, err, c.want)
		}
	}
}

// The trace filter's test vectors are well formed and use only the trace filter's keys.
func TestTraceFilterVectors(t *testing.T) {
	data, err := os.ReadFile("../traces/testdata/where.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		In    *string   `json:"in"`
		Out   *[]Filter `json:"out"`
		Error *string   `json:"error"`
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 23 {
		t.Errorf("%d vectors, want 23", len(vectors))
	}
	for i, v := range vectors {
		if v.In == nil || (v.Out == nil) == (v.Error == nil) {
			t.Errorf("vector %d: needs in and exactly one of out and error", i)
			continue
		}
		if v.Out == nil {
			continue
		}
		for _, f := range *v.Out {
			meta := strings.HasPrefix(f.Key, TraceMetaPrefix) && len(f.Key) > len(TraceMetaPrefix)
			if !slices.Contains(TraceFilterKeys, f.Key) && !meta {
				t.Errorf("vector %q: key %q is not a trace filter key", *v.In, f.Key)
			}
			if !slices.Contains([]string{FilterEq, FilterPrefix, FilterGt, FilterGte, FilterLt, FilterLte}, f.Op) || len(f.Values) == 0 {
				t.Errorf("vector %q: filter %+v", *v.In, f)
			}
			if f.Op != FilterEq && f.Op != FilterPrefix && !slices.Contains(TraceNumericFilterKeys, f.Key) {
				t.Errorf("vector %q: %s takes %s", *v.In, f.Key, f.Op)
			}
		}
	}
	for alias, key := range TraceFilterAliases {
		if slices.Contains(TraceFilterKeys, alias) || !slices.Contains(TraceFilterKeys, key) {
			t.Errorf("alias %s of %s", alias, key)
		}
	}
	for _, k := range append(slices.Clone(TraceNumericFilterKeys), TraceBoolFilterKeys...) {
		if !slices.Contains(TraceFilterKeys, k) {
			t.Errorf("%s is not a trace filter key", k)
		}
	}
}

// A trace deletion is a change-only kind, and a saved view may open the traces page.
func TestTraceDeletionKind(t *testing.T) {
	if !slices.Contains(ChangeOnlyKinds, KindTraceDeletion) || slices.Contains(AllKinds, KindTraceDeletion) {
		t.Fatal("trace_deletion must be in ChangeOnlyKinds and not in AllKinds")
	}
	if _, err := DecodeSpec(KindTraceDeletion, json.RawMessage(`{}`)); err == nil {
		t.Fatal("DecodeSpec knows trace_deletion, a kind with no object")
	}
	if !slices.Equal(ViewPages, []string{"analytics", "calls", "traces", "dashboard"}) {
		t.Fatalf("ViewPages %v", ViewPages)
	}
}

// The span vocabulary is the contract's, and the span row has no field that holds text.
func TestSpanVocabulary(t *testing.T) {
	if want := []string{SpanTypeSpan, SpanTypeGeneration, SpanTypeEmbedding, SpanTypeAgent, SpanTypeTool,
		SpanTypeRetriever, SpanTypeChain, SpanTypeEvaluator, SpanTypeGuardrail, SpanTypeEvent}; !slices.Equal(SpanTypes, want) || len(want) != 10 {
		t.Errorf("SpanTypes %v", SpanTypes)
	}
	if !slices.Equal(SpanKinds, []string{"internal", "server", "client", "producer", "consumer"}) {
		t.Errorf("SpanKinds %v", SpanKinds)
	}
	if !slices.Equal(SpanStatuses, []string{SpanStatusOK, SpanStatusError, SpanStatusUnset}) {
		t.Errorf("SpanStatuses %v", SpanStatuses)
	}
	if !slices.Equal(SpanLevels, []string{SpanLevelDebug, SpanLevelDefault, SpanLevelWarning, SpanLevelError}) {
		t.Errorf("SpanLevels %v", SpanLevels)
	}
	if want := []string{"span_stored", "span_duplicate", "span_dropped_sampled", "span_dropped_limit",
		"span_dropped_time", "span_text_dropped_sensitive", "score_imported"}; !slices.Equal(SpanOutcomes, want) {
		t.Errorf("SpanOutcomes %v, want %v", SpanOutcomes, want)
	}
	for _, o := range SpanOutcomes {
		if slices.Contains(IngestOutcomes, o) {
			t.Errorf("outcome %s is in IngestOutcomes too", o)
		}
	}
	typ := reflect.TypeOf(SpanRecord{})
	for i := range typ.NumField() {
		key, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		for _, word := range []string{"input", "output", "text"} {
			if strings.Contains(key, word) && key != "has_text" {
				t.Errorf("SpanRecord field %s (%q) holds text", typ.Field(i).Name, key)
			}
		}
	}
}

// The trace store's types in the JSON contract.
func init() {
	sample := 0.25
	event := SpanEvent{Name: "retry", At: t0, Attributes: map[string]string{"attempt": "2"}}
	contractCases = append(contractCases,
		contractCase{name: "TraceSettings", value: TraceSettings{Disabled: true, KeepDays: 30, Sample: &sample, MaxSpansPerTrace: 500, SearchText: true,
			KeepAttributes: []string{"app.step"}},
			keys: "disabled keep_days sample max_spans_per_trace search_text keep_attributes", always: ""},
		contractCase{name: "SpanRecord",
			value: SpanRecord{ID: "01900000-0000-7000-8000-000000000001", Project: "p", TraceID: "0af7651916cd43dd8448eb211c80319c",
				SpanID: "b7ad6b7169203331", ParentSpanID: "00f067aa0ba902b7", Name: "lookup_order", Type: SpanTypeTool, Kind: "internal",
				StartedAt: t0, EndedAt: t1, LatencyMS: 120, Status: SpanStatusError, ErrorType: "timeout", Level: SpanLevelError,
				Service: "shop-agent", Operation: "support.reply", Tool: "lookup_order", Agent: "support-bot", Model: "small-1",
				CallID: "01900000-0000-7000-8000-000000000002", ViaGateway: true, TraceName: "reply", UserID: "user-7",
				SessionID: "sess-42", Tenant: "t1", Environment: "staging", Release: "1.4.0", Version: "v2", Tags: []string{"vip"},
				TraceMetadata: map[string]string{"plan": "pro"}, Attributes: map[string]string{"http.status_code": "504"},
				Events: []SpanEvent{event}, DroppedAttributes: 2, CaptureOff: true, HasText: true, Sensitive: true, Caller: "agent-key", ReceivedAt: t1},
			keys: "id trace_id span_id parent_span_id name type kind started_at ended_at latency_ms status error_type level service " +
				"operation tool agent model call_id via_gateway trace_name user_id session_id tenant environment release version tags " +
				"trace_metadata attributes events dropped_attributes has_text sensitive caller received_at",
			always: "id trace_id span_id parent_span_id name type kind started_at ended_at latency_ms status level has_text sensitive received_at"},
		contractCase{name: "SpanEvent", value: event, keys: "name at attributes", always: "name at"},
		contractCase{name: "SpanText",
			value: SpanText{Input: map[string]any{"input.value": "where is my order"}, Output: map[string]any{"status_message": "timeout"},
				Truncated: true},
			keys: "input output truncated", always: ""},
		contractCase{name: "SpanException", value: SpanException{Type: "TimeoutError", Message: "m", Stacktrace: "s", Time: t0},
			keys: "type message stacktrace time", always: "time"},
		contractCase{name: "TraceSummary",
			value: TraceSummary{Project: "p", TraceID: "0af7651916cd43dd8448eb211c80319c", Name: "reply", RootSpanID: "00f067aa0ba902b7",
				StartedAt: t0, EndedAt: t1, DurationMS: 900, Status: SpanStatusError, Errors: 1, Spans: 4, Calls: 2, CostUSD: 0.012,
				InputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 3, ReasoningTokens: 4, OutputTokens: 5, UnpricedCalls: 1,
				UserID: "user-7", SessionID: "sess-42", Tenant: "t1", Environment: "staging", Release: "1.4.0", Tags: []string{"vip"},
				Metadata: map[string]string{"plan": "pro"}, Operations: []string{"support.reply"}, Models: []string{"small-1"},
				Names: []string{"lookup_order"}, Tools: []string{"lookup_order"}, Agents: []string{"support-bot"},
				FailedSteps: []string{"lookup_order"}, RootStatus: SpanStatusOK, FirstFailedStep: "lookup_order", Truncated: true,
				Sensitive: true, UpdatedAt: t1, Stale: true,
				Matches: []TraceTextMatch{evTextMatch}},
			keys: "trace_id name root_span_id started_at ended_at duration_ms status errors spans calls cost_usd input_tokens " +
				"cache_read_tokens cache_write_tokens reasoning_tokens output_tokens unpriced_calls user_id session_id tenant " +
				"environment release tags metadata operations models names tools agents failed_steps root_status first_failed_step " +
				"truncated sensitive updated_at stale matches",
			always: "trace_id name started_at ended_at duration_ms status errors spans calls cost_usd input_tokens cache_read_tokens " +
				"cache_write_tokens reasoning_tokens output_tokens unpriced_calls tags metadata operations models names tools agents " +
				"failed_steps truncated sensitive updated_at"},
		contractCase{name: "SessionSummary",
			value:  SessionSummary{SessionID: "sess-42", FirstAt: t0, LastAt: t1, Traces: 3, Calls: 7, CostUSD: 0.05, Errors: 1, UserID: "user-7"},
			keys:   "session_id first_at last_at traces calls cost_usd errors user_id",
			always: "session_id first_at last_at traces calls cost_usd errors"},
		contractCase{name: "UserSummary",
			value:  UserSummary{UserID: "user-7", Traces: 3, Sessions: 2, CostUSD: 0.05, Errors: 1, FirstAt: t0, LastAt: t1},
			keys:   "user_id traces sessions cost_usd errors first_at last_at",
			always: "user_id traces sessions cost_usd errors first_at last_at"},
		contractCase{name: "TraceComment",
			value: TraceComment{ID: "01900000-0000-7000-8000-000000000003", Project: "p", TraceID: "0af7651916cd43dd8448eb211c80319c",
				SpanID: "b7ad6b7169203331", SessionID: "sess-42", Author: "ana@example.com", Text: "wrong tool", CreatedAt: t0,
				Sealed: []byte("sealed"), PostedBy: "k-admin", CanDelete: true},
			keys:   "id trace_id span_id session_id author text created_at can_delete",
			always: "id author text created_at can_delete"},
		contractCase{name: "TraceMedia",
			value: TraceMedia{ID: "01900000-0000-7000-8000-000000000004", Project: "p", TraceID: "0af7651916cd43dd8448eb211c80319c",
				SpanID: "b7ad6b7169203331", ContentType: "image/png", Size: 2048,
				SHA256: "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08", Source: MediaSourceUpload, CreatedAt: t0,
				UploadedAt: &t1, ExpiresAt: t1},
			keys:   "id trace_id span_id content_type size sha256 source created_at uploaded_at expires_at",
			always: "id content_type size sha256 source created_at expires_at"},
		contractCase{name: "TraceDeletion",
			value: TraceDeletion{Traces: 1, Spans: 4, Comments: 1, Media: 1, Scores: 2, Captures: 4},
			keys:  "traces spans comments media scores captures", always: ""},
	)
}
