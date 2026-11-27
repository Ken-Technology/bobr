// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// wantInvalid fails unless err wraps core.ErrInvalid with exactly msg.
func wantInvalid(t *testing.T, what string, err error, msg string) {
	t.Helper()
	if !errors.Is(err, core.ErrInvalid) || err.Error() != msg {
		t.Errorf("%s: %v, want invalid %q", what, err, msg)
	}
}

func TestTraceGrainOf(t *testing.T) {
	for _, c := range []struct {
		measures string
		grain    string // q.Grain
		want     string
	}{
		{"traces,trace_cost_usd", "", core.GrainTraces},
		{"tool_calls,step_latency_p95_ms", "", core.GrainSpans},
		{"cost_per_trace_usd", core.GrainTraces, core.GrainTraces},
		{"spans", core.GrainSpans, core.GrainSpans},
	} {
		got, ok, err := traceGrainOf(core.QuerySpec{Measures: strings.Split(c.measures, ","), Grain: c.grain})
		if err != nil || !ok || got != c.want {
			t.Errorf("%s (grain %q): %q %v %v, want %s", c.measures, c.grain, got, ok, err, c.want)
		}
	}
	for _, c := range []struct {
		measures, grain, msg string
	}{
		{"traces,tool_calls", "", "traces reads traces and tool_calls reads spans; one query reads one grain"},
		{"cost_usd,traces", "", "cost_usd reads attempts and traces reads traces; one query reads one grain"},
		{"traces,error_rate", "", "traces reads traces and error_rate reads calls; one query reads one grain"},
		{"traces,trace_cost_usd,spans", "", "traces reads traces and spans reads spans; one query reads one grain"},
		// calls and error_rate read the ledger together; traces is the measure that clashes.
		{"calls,error_rate,traces", "", "calls reads attempts and traces reads traces; one query reads one grain"},
		{"traces,calls,error_rate", "", "traces reads traces and calls reads attempts; one query reads one grain"},
		{"traces", core.GrainSpans, "traces reads traces, not spans"},
		{"tool_calls", core.GrainCalls, "tool_calls reads spans, not calls"},
		{"trace_cost_usd", core.GrainAttempts, "trace_cost_usd reads traces, not attempts"},
		{"cost_usd", core.GrainSpans, "cost_usd reads attempts, not spans"},
		{"error_rate", core.GrainTraces, "error_rate reads calls, not traces"},
		{"traces,nope", "", `unknown measure "nope"`},
	} {
		_, ok, err := traceGrainOf(core.QuerySpec{Measures: strings.Split(c.measures, ","), Grain: c.grain})
		if !ok {
			t.Errorf("%s (grain %q): ok false, want a trace query", c.measures, c.grain)
		}
		wantInvalid(t, c.measures+" at "+c.grain, err, c.msg)
	}
	// A ledger query is not a trace query: grainOf decides it, as before.
	for _, measures := range []string{"error_rate", "cost_usd", "calls,cost_usd"} {
		if g, ok, err := traceGrainOf(core.QuerySpec{Measures: strings.Split(measures, ",")}); ok || err != nil || g != "" {
			t.Errorf("%s: %q %v %v, want not a trace query", measures, g, ok, err)
		}
	}
	q, err := normalize(core.QuerySpec{Measures: []string{"error_rate"}}, planNow)
	if err != nil || q.Grain != core.GrainCalls {
		t.Errorf("error_rate normalizes to grain %q (%v), want calls", q.Grain, err)
	}
	// normalize answers the mixing message: a 400 at the route.
	_, err = normalize(core.QuerySpec{Measures: []string{"traces", "tool_calls"}}, planNow)
	wantInvalid(t, "normalize traces,tool_calls", err, "traces reads traces and tool_calls reads spans; one query reads one grain")
}

func TestTraceNormalizeBy(t *testing.T) {
	_, err := normalize(core.QuerySpec{Measures: []string{"traces"}, By: []string{"tool"}}, planNow)
	wantInvalid(t, "traces by tool", err,
		"dimension tool is not in the traces grain; its dimensions are: environment, release, session, tenant, trace_name, user")
	_, err = normalize(core.QuerySpec{Measures: []string{"tool_calls"}, By: []string{"trace_name"}}, planNow)
	wantInvalid(t, "tool_calls by trace_name", err, "dimension trace_name is not in the spans grain; its dimensions are: "+
		"agent, environment, level, model, operation, service, span_name, span_type, status, tool")
	_, err = normalize(core.QuerySpec{Measures: []string{"traces"}, By: []string{"vendor"}}, planNow)
	wantInvalid(t, "traces by vendor", err,
		"dimension vendor is not in the traces grain; its dimensions are: environment, release, session, tenant, trace_name, user")
	_, err = normalize(core.QuerySpec{Measures: []string{"spans"}, By: []string{"trace_id"}}, planNow)
	wantInvalid(t, "spans by trace_id", err, "trace_id is only a filter, not a breakdown")
	_, err = normalize(core.QuerySpec{Measures: []string{"spans"}, By: []string{"tool", "agent", "model"}}, planNow)
	wantInvalid(t, "spans by three", err, "by takes at most two dimensions")
	// A ledger query keeps its messages.
	_, err = normalize(core.QuerySpec{Measures: []string{"calls"}, By: []string{"tool"}}, planNow)
	wantInvalid(t, "calls by tool", err, `unknown dimension "tool"`)

	q, err := normalize(core.QuerySpec{Measures: []string{"spans"}, By: []string{"tool"}, Where: "env:default user:user-7"}, planNow)
	if err != nil || q.Grain != core.GrainSpans || q.Order != "-spans" || q.Limit != defaultLimit || !q.Until.Equal(planNow) {
		t.Fatalf("spans by tool: %+v %v", q, err)
	}
	// The engine's limits hold at the spans grain.
	_, err = normalize(core.QuerySpec{Measures: []string{"spans"}, By: []string{"tool"}, Since: planNow.Add(-401 * 24 * time.Hour),
		Until: planNow}, planNow)
	wantInvalid(t, "spans over 401 days", err, "a query covers at most 400 days (31 with interval hour); this one covers 401 days")
	_, err = normalize(core.QuerySpec{Measures: []string{"spans"}, Limit: 51}, planNow)
	wantInvalid(t, "spans limit 51", err, "limit must be from 1 to 50, got 51")

	// Without internal/traces linked (as in this package's tests), the traces grain answers why, and it is not the
	// caller's fault.
	_, err = normalize(core.QuerySpec{Measures: []string{"traces"}}, planNow)
	if !errors.Is(err, errTracesNotLinked) || errors.Is(err, core.ErrInvalid) || err.Error() != "the traces grain is not linked into this binary" {
		t.Fatalf("traces without the hooks: %v", err)
	}
	parse, where := ParseTraceWhere, TraceWhereSQL
	t.Cleanup(func() { ParseTraceWhere, TraceWhereSQL = parse, where })
	ParseTraceWhere = func(string) ([]core.Filter, error) { return nil, nil }
	TraceWhereSQL = func(string, []core.Filter, *[]any) (string, error) { return "TRUE", nil }
	if q, err := normalize(core.QuerySpec{Measures: []string{"traces"}, By: []string{"user"}}, planNow); err != nil || q.Grain != core.GrainTraces {
		t.Fatalf("traces by user with the hooks: %+v %v", q, err)
	}
}

func TestTraceMeasureSQLComplete(t *testing.T) {
	want := map[string][]string{}
	for _, m := range core.TraceMeasures {
		want[m.Grain] = append(want[m.Grain], m.Name)
		if m.AfterAggregation {
			t.Errorf("%s is computed after the SQL; no trace measure may be", m.Name)
		}
		if _, ledger := core.MeasureByName(m.Name); ledger {
			t.Errorf("%s is in both catalogs", m.Name)
		}
	}
	for grain, sql := range map[string]map[string]string{core.GrainTraces: traceMeasureSQL, core.GrainSpans: spanMeasureSQL} {
		got := slices.Sorted(maps.Keys(sql))
		slices.Sort(want[grain])
		if !reflect.DeepEqual(got, want[grain]) {
			t.Errorf("%s grain: SQL for %v, want %v", grain, got, want[grain])
		}
		for _, m := range got {
			if measureExpr(grain, m) != sql[m] {
				t.Errorf("measureExpr(%s, %s) is not its SQL", grain, m)
			}
		}
	}
	for _, c := range []struct{ measure, grain, count string }{
		{"tool_error_rate", core.GrainSpans, "spans"},
		{"trace_cost_usd", core.GrainTraces, "traces"},
		{"error_rate", core.GrainCalls, "calls"},
		{"cost_usd", core.GrainAttempts, "calls"},
		{"calls", core.GrainAttempts, "calls"},
	} {
		if g, n, ok := AlertGrain(c.measure); !ok || g != c.grain || n != c.count {
			t.Errorf("AlertGrain(%s) = %s %s %v, want %s %s", c.measure, g, n, ok, c.grain, c.count)
		}
	}
	if g, n, ok := AlertGrain("nope"); ok || g != "" || n != "" {
		t.Errorf("AlertGrain(nope) = %q %q %v, want not found", g, n, ok)
	}
	// The catalog reads the trace catalog: units and Additive.
	cols := columns(core.QuerySpec{Measures: []string{"trace_cost_usd", "tool_error_rate"}})
	if cols[0].Unit != core.UnitUSD || !cols[0].Additive || cols[1].Unit != core.UnitRatio || cols[1].Additive {
		t.Errorf("columns %+v", cols)
	}
}

func TestPlanTraceGrainsRaw(t *testing.T) {
	since, until := planAt("2026-11-24T09:00:00Z"), planAt("2026-11-24T12:00:00Z")
	for _, q := range []core.QuerySpec{
		{Grain: core.GrainTraces, Measures: []string{"traces"}, By: []string{"user"}},
		{Grain: core.GrainSpans, Measures: []string{"spans"}, By: []string{"tool"}},
		// The grain alone decides: these parts would read the rollup at a ledger grain.
		{Grain: core.GrainSpans, Measures: []string{"calls"}, By: []string{"operation"}},
	} {
		if p := PlanWindow(q, since, until, planNow); p.Source != SourceRaw || !p.Since.Equal(since) || !p.Until.Equal(until) {
			t.Errorf("%s grain: %+v, want raw over the window", q.Grain, p)
		}
	}
	q := core.QuerySpec{Grain: core.GrainAttempts, Measures: []string{"calls"}, By: []string{"operation"}}
	if p := PlanWindow(q, since, until, planNow); p.Source != SourceRollup {
		t.Errorf("attempts grain by operation: %+v, want rollup", p)
	}
}

func TestSpanWhereSQL(t *testing.T) {
	filters, err := ParseWhereWith("tool:refund via_gateway:true", SpanKeys)
	if err != nil {
		t.Fatal(err)
	}
	args := []any{"demo"}
	sql, err := spanWhereSQL(filters, &args)
	if err != nil || sql != "tool = ANY($2) AND via_gateway = ANY($3)" {
		t.Fatalf("tool:refund via_gateway:true: %q %v", sql, err)
	}
	if want := []any{"demo", []string{"refund"}, []bool{true}}; !reflect.DeepEqual(args, want) {
		t.Fatalf("args %#v, want %#v", args, want)
	}

	for in, want := range map[string]string{
		"env:default":                  "CASE WHEN environment = '' THEN 'default' ELSE environment END = ANY($1)",
		"-tool:refund span_type:tool":  "NOT (tool = ANY($1)) AND type = ANY($2)",
		"span_name:execute_tool*":      `(name LIKE $1 ESCAPE '\')`,
		"user:user-7 session:s-1":      "user_id = ANY($1) AND session_id = ANY($2)",
		"trace_id:0af7651916cd43dd":    "trace_id = ANY($1)",
		`tool:"x'); DROP TABLE spans"`: "tool = ANY($1)", // a value is a parameter, never SQL
		"":                             "TRUE",
	} {
		f, err := ParseWhereWith(in, SpanKeys)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		var args []any
		if got, err := spanWhereSQL(f, &args); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}

	_, err = ParseWhereWith("colour:red", SpanKeys)
	wantInvalid(t, "colour:red", err, "unknown key colour; the keys are agent, env, environment, level, model, operation, service, "+
		"session, span_name, span_type, status, tool, trace_id, user, via_gateway")
	_, err = ParseWhereWith("via_gateway:maybe", SpanKeys)
	wantInvalid(t, "via_gateway:maybe", err, "via_gateway takes true or false")
	_, err = ParseWhereWith("tool:>2", SpanKeys)
	wantInvalid(t, "tool:>2", err, "no key takes >, >=, < or <=")
	// A filter whose key is not a span key never reaches SQL.
	_, err = spanWhereSQL([]core.Filter{{Key: "cost", Op: core.FilterEq, Values: []string{"1"}}}, new([]any))
	if !errors.Is(err, core.ErrInvalid) {
		t.Errorf("cost at the spans grain: %v, want invalid", err)
	}

	// The spans grain's row source: the project and the window, then the filter, every value a parameter.
	b, err := prepare("demo", core.QuerySpec{Measures: []string{"tool_calls"}, By: []string{"tool"}, Where: "tool:refund",
		Since: planAt("2026-11-24T09:00:00Z"), Until: planAt("2026-11-24T12:00:00Z")}, planNow)
	if err != nil {
		t.Fatal(err)
	}
	args = nil
	src, err := b.rowSource(0, true, &args)
	if want := "(SELECT (tool)::text AS k1, status, type, latency_ms FROM spans WHERE project = $1 AND started_at >= $2 AND " +
		"started_at < $3 AND (tool = ANY($4)))"; err != nil || src != want {
		t.Fatalf("row source\n got %s %v\nwant %s", src, err, want)
	}
	if len(args) != 4 || args[0] != "demo" || !reflect.DeepEqual(args[3], []string{"refund"}) {
		t.Fatalf("args %#v", args)
	}
}
