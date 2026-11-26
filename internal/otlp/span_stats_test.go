// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
)

// samples is the metrics as "name{project,outcome}=value" lines, in their order.
func samples(t *testing.T, ms []core.Metric) string {
	t.Helper()
	var out []string
	for _, m := range ms {
		if m.Name != "bobr_trace_spans_total" || m.Type != "counter" ||
			m.Help != "Spans posted to /otlp/v1/traces, by what the trace store did with them" || len(m.Labels) != 2 {
			t.Fatalf("sample %+v", m)
		}
		out = append(out, fmt.Sprintf("%s,%s=%g", m.Labels["project"], m.Labels["outcome"], m.Value))
	}
	return strings.Join(out, " ")
}

// After wide-trace.json with max_spans_per_trace 5: span_stored 5, then span_dropped_limit 3; another Ingester of
// the same process keeps its own totals.
func TestSpanMetrics(t *testing.T) {
	srv, in, _ := postWide(t)
	if got := samples(t, in.SpanMetrics().Metrics()); got != "demo,span_stored=5 demo,span_dropped_limit=3" {
		t.Fatalf("samples %s", got)
	}
	other, _ := newIngester(srv, srv.Store, otlp.Options{})
	if got := other.SpanMetrics().Metrics(); len(got) != 0 {
		t.Fatalf("a new Ingester: %+v", got)
	}
	if out := ingest(other, srv, traceFile(t, "wide-trace.json"), true); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	if got := samples(t, other.SpanMetrics().Metrics()); got != "demo,span_dropped_limit=8" {
		t.Fatalf("the other Ingester: %s", got)
	}
	if got := samples(t, in.SpanMetrics().Metrics()); got != "demo,span_stored=5 demo,span_dropped_limit=3" {
		t.Fatalf("the first Ingester changed: %s", got)
	}
}

// Projects come sorted, each outcome in core.SpanOutcomes order, only totals above 0.
func TestSpanMetricsOrder(t *testing.T) {
	in := memIngester(&memStore{}, &core.Snapshot{})
	for _, project := range []string{"zeta", "alpha", "zeta"} {
		out := in.Ingest(context.Background(), core.IngestInput{Project: project, Caller: "app-1", Body: export(t, chatSpans(0, 2)...)})
		if out.Status != http.StatusOK {
			t.Fatalf("%s: %+v", project, out)
		}
	}
	// memStore answers every span stored, the same two each time.
	if got := samples(t, in.SpanMetrics().Metrics()); got != "alpha,span_stored=2 zeta,span_stored=4" {
		t.Fatalf("samples %s", got)
	}
}

// GET /metrics shows the counter of the server's own Ingester, behind an admin key.
func TestSpanMetricsRoute(t *testing.T) {
	srv := slice(t)
	// The server's clock is the real one and the fixture starts on 2026-01-01: keep its spans 3650 days.
	patchSettings(t, srv, `{"observability":{"traces":{"max_spans_per_trace":5,"keep_days":3650}}}`)
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(traceFile(t, "wide-trace.json"))); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	resp, body := srv.Do(t, "GET", "/metrics", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics: %d %s", resp.StatusCode, body)
	}
	for _, line := range []string{
		"# HELP bobr_trace_spans_total Spans posted to /otlp/v1/traces, by what the trace store did with them",
		"# TYPE bobr_trace_spans_total counter",
		`bobr_trace_spans_total{project="demo",outcome="span_dropped_limit"} 3`,
		`bobr_trace_spans_total{project="demo",outcome="span_stored"} 5`,
	} {
		if !strings.Contains(string(body), line+"\n") {
			t.Errorf("GET /metrics has no line %q:\n%s", line, body)
		}
	}
}
