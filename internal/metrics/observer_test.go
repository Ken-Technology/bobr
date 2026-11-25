// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"fmt"
	"maps"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// ms is d milliseconds after t0.
func ms(d int) time.Time { return t0.Add(time.Duration(d) * time.Millisecond) }

// series answers the samples of name in ms.
func series(all []core.Metric, name string) []core.Metric {
	var out []core.Metric
	for _, m := range all {
		if m.Name == name {
			out = append(out, m)
		}
	}
	return out
}

// find answers the sample of name with exactly labels.
func find(t *testing.T, all []core.Metric, name string, labels map[string]string) core.Metric {
	t.Helper()
	for _, m := range series(all, name) {
		if maps.Equal(m.Labels, labels) {
			return m
		}
	}
	t.Fatalf("no %s%v in %+v", name, labels, series(all, name))
	return core.Metric{}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// TestObserverCounts: one call of two attempts, a rate-limited one on fake-a and an ok one on fake-b,
// counts one call by its last row, two attempts, the cost per vendor, the tokens per kind (none for a zero
// field), the call's duration and both attempts' durations. A CallEnd with no rows is ignored.
func TestObserverCounts(t *testing.T) {
	o := NewObserver()
	var _ core.CallObserver = o
	var _ core.MetricsSource = o
	o.CallEnded(core.CallEnd{Project: "demo", StartedAt: ms(0), EndedAt: ms(320), Rows: []core.CallRow{
		{Project: "demo", Operation: "support.reply", Vendor: "fake-a", Model: "small-1", Status: "error",
			ErrorKind: core.ErrRateLimit, HTTPStatus: 429, StartedAt: ms(5), LatencyMS: 100},
		{Project: "demo", Operation: "support.reply", Vendor: "fake-b", Model: "small-1", Status: "ok", HTTPStatus: 200,
			StartedAt: ms(110), LatencyMS: 200, CostUSD: 0.002,
			Usage: core.Usage{InputTokens: 12, CacheReadTokens: 40, CacheWriteLongTokens: 3, OutputTokens: 5}},
	}})
	o.CallEnded(core.CallEnd{Project: "demo", StartedAt: ms(0), EndedAt: ms(1)})
	all := o.Metrics()

	if c := series(all, "bobr_calls_total"); len(c) != 1 {
		t.Fatalf("bobr_calls_total = %+v, want one series", c)
	}
	calls := find(t, all, "bobr_calls_total", map[string]string{"project": "demo", "operation": "support.reply", "status": "ok"})
	if calls.Value != 1 || calls.Type != "counter" || calls.Help != "Calls, by the operation and status of their last attempt" {
		t.Errorf("bobr_calls_total = %+v", calls)
	}

	if a := series(all, "bobr_attempts_total"); len(a) != 2 || a[0].Help != "Attempts, one per ledger row" {
		t.Fatalf("bobr_attempts_total = %+v, want two series", a)
	}
	for _, want := range []map[string]string{
		{"project": "demo", "vendor": "fake-a", "model": "small-1", "status": "error", "error_kind": "rate_limit"},
		{"project": "demo", "vendor": "fake-b", "model": "small-1", "status": "ok", "error_kind": ""},
	} {
		if m := find(t, all, "bobr_attempts_total", want); m.Value != 1 || m.Type != "counter" {
			t.Errorf("bobr_attempts_total%v = %+v", want, m)
		}
	}

	if m := find(t, all, "bobr_cost_usd_total", map[string]string{"project": "demo", "operation": "support.reply", "vendor": "fake-b"}); !near(m.Value, 0.002) ||
		m.Help != "Cost in USD, summed over attempts" {
		t.Errorf("bobr_cost_usd_total fake-b = %+v", m)
	}
	if m := find(t, all, "bobr_cost_usd_total", map[string]string{"project": "demo", "operation": "support.reply", "vendor": "fake-a"}); m.Value != 0 {
		t.Errorf("bobr_cost_usd_total fake-a = %+v", m)
	}

	tokens := series(all, "bobr_tokens_total")
	if len(tokens) != 4 || tokens[0].Help != "Tokens, by kind" {
		t.Fatalf("bobr_tokens_total = %+v, want four series (no zero field)", tokens)
	}
	for kind, want := range map[string]float64{"input": 12, "cache_read": 40, "cache_write_long": 3, "output": 5} {
		if m := find(t, all, "bobr_tokens_total", map[string]string{"project": "demo", "vendor": "fake-b", "kind": kind}); m.Value != want {
			t.Errorf("bobr_tokens_total %s = %v, want %v", kind, m.Value, want)
		}
	}

	att := find(t, all, "bobr_attempt_duration_seconds", map[string]string{"project": "demo"})
	if att.Type != "histogram" || att.Count != 2 || !near(att.Sum, 0.3) || len(att.Buckets) != 15 || len(att.Counts) != 15 {
		t.Errorf("bobr_attempt_duration_seconds = %+v", att)
	}
	// 0.1 s is in the 0.1 bucket (index 4), 0.2 s in the 0.25 bucket (index 5).
	if att.Counts[4] != 1 || att.Counts[5] != 1 {
		t.Errorf("bobr_attempt_duration_seconds counts = %v", att.Counts)
	}
	call := find(t, all, "bobr_call_duration_seconds", map[string]string{"project": "demo"})
	if call.Count != 1 || !near(call.Sum, 0.32) || call.Counts[6] != 1 {
		t.Errorf("bobr_call_duration_seconds = %+v", call)
	}
	if ttft := series(all, "bobr_ttft_seconds"); len(ttft) != 0 {
		t.Errorf("bobr_ttft_seconds = %+v, want none without a TTFT", ttft)
	}

	// Metrics answers a copy: changing it changes nothing in the observer.
	att.Counts[4] = 99
	if again := find(t, o.Metrics(), "bobr_attempt_duration_seconds", map[string]string{"project": "demo"}); again.Counts[4] != 1 {
		t.Errorf("Metrics shares its counts with the observer")
	}
}

// TestObserverOverhead: the overhead is the time before the first sent attempt plus the time after the
// last one; a call with no sent attempt has a duration and no overhead; a budget refusal with HTTP status 0
// is not a sent attempt; a negative overhead counts as 0.
func TestObserverOverhead(t *testing.T) {
	o := NewObserver()
	o.CallEnded(core.CallEnd{Project: "two", StartedAt: ms(0), EndedAt: ms(320), Rows: []core.CallRow{
		{Operation: "op", Vendor: "fake-a", Status: "error", ErrorKind: core.ErrServer, HTTPStatus: 500, StartedAt: ms(5), LatencyMS: 100},
		{Operation: "op", Vendor: "fake-b", Status: "ok", HTTPStatus: 200, StartedAt: ms(110), LatencyMS: 200},
	}})
	o.CallEnded(core.CallEnd{Project: "refused", StartedAt: ms(0), EndedAt: ms(2), Rows: []core.CallRow{
		{Operation: "op", Status: "refused", ErrorKind: core.ErrBadRequest, StartedAt: ms(1)},
	}})
	o.CallEnded(core.CallEnd{Project: "budget", StartedAt: ms(0), EndedAt: ms(130), Rows: []core.CallRow{
		{Operation: "op", Vendor: "fake-a", Status: "error", ErrorKind: core.ErrBudget, StartedAt: ms(1)},
		{Operation: "op", Vendor: "fake-b", Status: "ok", HTTPStatus: 200, StartedAt: ms(20), LatencyMS: 100},
	}})
	o.CallEnded(core.CallEnd{Project: "late", StartedAt: ms(0), EndedAt: ms(50), Rows: []core.CallRow{
		{Operation: "op", Vendor: "fake-a", Status: "ok", HTTPStatus: 200, StartedAt: ms(0), LatencyMS: 100},
	}})
	all := o.Metrics()

	over := find(t, all, "bobr_gateway_overhead_seconds", map[string]string{"project": "two"})
	if over.Type != "histogram" || over.Count != 1 || !near(over.Sum, 0.015) || len(over.Buckets) != 11 {
		t.Fatalf("overhead of two = %+v, want one observation of 0.015 s", over)
	}
	// Bounds 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025: 0.015 s is in the 0.025 bucket.
	if over.Buckets[5] != 0.025 || over.Counts[5] != 1 {
		t.Errorf("overhead of two: buckets %v, counts %v", over.Buckets, over.Counts)
	}

	for _, m := range series(all, "bobr_gateway_overhead_seconds") {
		if m.Labels["project"] == "refused" {
			t.Errorf("a call with no sent attempt has an overhead: %+v", m)
		}
	}
	if m := find(t, all, "bobr_call_duration_seconds", map[string]string{"project": "refused"}); m.Count != 1 {
		t.Errorf("call duration of refused = %+v", m)
	}
	for _, m := range series(all, "bobr_attempt_duration_seconds") {
		if m.Labels["project"] == "refused" {
			t.Errorf("a refused row has an attempt duration: %+v", m)
		}
	}

	// Sent only at 20 ms: 20 ms before, 10 ms after. Counting the budget row would give 1 + 10 ms.
	if m := find(t, all, "bobr_gateway_overhead_seconds", map[string]string{"project": "budget"}); m.Count != 1 || !near(m.Sum, 0.03) {
		t.Errorf("overhead of budget = %+v, want one observation of 0.03 s", m)
	}
	if m := find(t, all, "bobr_attempt_duration_seconds", map[string]string{"project": "budget"}); m.Count != 1 {
		t.Errorf("attempt duration of budget = %+v, want the sent attempt only", m)
	}

	if m := find(t, all, "bobr_gateway_overhead_seconds", map[string]string{"project": "late"}); m.Count != 1 || m.Sum != 0 || m.Counts[0] != 1 {
		t.Errorf("overhead of late = %+v, want one observation clamped to 0", m)
	}
}

// TestObserverTTFT: an ok streamed row with a TTFT is one observation; a row with TTFT 0 or a failed one is none.
func TestObserverTTFT(t *testing.T) {
	o := NewObserver()
	o.CallEnded(core.CallEnd{Project: "demo", StartedAt: ms(0), EndedAt: ms(600), Rows: []core.CallRow{
		{Operation: "op", Status: "error", ErrorKind: core.ErrServer, HTTPStatus: 500, Stream: true, StartedAt: ms(1), LatencyMS: 50, TTFTMS: 40},
		{Operation: "op", Status: "ok", HTTPStatus: 200, Stream: true, StartedAt: ms(60), LatencyMS: 500, TTFTMS: 300},
	}})
	o.CallEnded(core.CallEnd{Project: "demo", StartedAt: ms(0), EndedAt: ms(100), Rows: []core.CallRow{
		{Operation: "op", Status: "ok", HTTPStatus: 200, StartedAt: ms(1), LatencyMS: 90},
	}})
	m := find(t, o.Metrics(), "bobr_ttft_seconds", map[string]string{"project": "demo"})
	// 0.3 s is in the 0.5 bucket (index 6).
	if m.Count != 1 || !near(m.Sum, 0.3) || m.Counts[6] != 1 {
		t.Errorf("bobr_ttft_seconds = %+v, want one observation of 0.3 s", m)
	}
}

// TestObserverOperationCap: a project's first 200 operations keep their names and any later one is _other,
// in every metric with an operation label; another project has its own 200.
func TestObserverOperationCap(t *testing.T) {
	o := NewObserver()
	call := func(project, op string) {
		o.CallEnded(core.CallEnd{Project: project, StartedAt: ms(0), EndedAt: ms(1), Rows: []core.CallRow{
			{Operation: op, Vendor: "fake-a", Status: "ok", HTTPStatus: 200, StartedAt: ms(0), CostUSD: 1},
		}})
	}
	for i := range 201 {
		call("a", fmt.Sprintf("op-%03d", i))
	}
	call("a", "op-000")
	call("a", "op-201")
	call("b", "op-b")
	all := o.Metrics()

	for _, name := range []string{"bobr_calls_total", "bobr_cost_usd_total"} {
		named, other := 0, 0.0
		for _, m := range series(all, name) {
			switch {
			case m.Labels["project"] != "a":
			case m.Labels["operation"] == "_other":
				other = m.Value
			default:
				named++
			}
		}
		if named != 200 || other != 2 {
			t.Errorf("%s in a: %d named series and _other %v, want 200 and 2", name, named, other)
		}
	}
	if m := find(t, all, "bobr_calls_total", map[string]string{"project": "a", "operation": "op-000", "status": "ok"}); m.Value != 2 {
		t.Errorf("op-000 in a = %v, want 2", m.Value)
	}
	find(t, all, "bobr_calls_total", map[string]string{"project": "b", "operation": "op-b", "status": "ok"})
}

// TestObserverModelCap: a project's first 200 models keep their names on bobr_attempts_total and any later
// one is _other, so calls refused before they resolve, which carry the model their request named, cannot grow
// the series without end; another project has its own 200.
func TestObserverModelCap(t *testing.T) {
	o := NewObserver()
	refused := func(project, model string) {
		o.CallEnded(core.CallEnd{Project: project, StartedAt: ms(0), EndedAt: ms(1), Rows: []core.CallRow{
			{Operation: "op", Model: model, Status: "refused", ErrorKind: core.ErrBadRequest, StartedAt: ms(0)},
		}})
	}
	for i := range 201 {
		refused("a", fmt.Sprintf("model-%03d", i))
	}
	refused("a", "model-000")
	refused("a", "model-201")
	refused("b", "model-b")
	all := o.Metrics()

	named, other := 0, 0.0
	for _, m := range series(all, "bobr_attempts_total") {
		switch {
		case m.Labels["project"] != "a":
		case m.Labels["model"] == "_other":
			other = m.Value
		default:
			named++
		}
	}
	if named != 200 || other != 2 {
		t.Errorf("bobr_attempts_total in a: %d named series and _other %v, want 200 and 2", named, other)
	}
	labels := func(project, model string) map[string]string {
		return map[string]string{"project": project, "vendor": "", "model": model, "status": "refused", "error_kind": "bad_request"}
	}
	if m := find(t, all, "bobr_attempts_total", labels("a", "model-000")); m.Value != 2 {
		t.Errorf("model-000 in a = %v, want 2", m.Value)
	}
	find(t, all, "bobr_attempts_total", labels("b", "model-b"))
}

// TestObserverConcurrent: calls from many goroutines while another reads the metrics, under -race.
func TestObserverConcurrent(t *testing.T) {
	o := NewObserver()
	done := make(chan struct{})
	read := make(chan struct{})
	go func() {
		defer close(read)
		for {
			select {
			case <-done:
				return
			default:
				_ = o.Metrics()
			}
		}
	}()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 1000 {
				o.CallEnded(core.CallEnd{Project: "demo", StartedAt: ms(0), EndedAt: ms(i % 50), Rows: []core.CallRow{
					{Operation: fmt.Sprintf("op-%d", g), Vendor: "fake-a", Status: "ok", HTTPStatus: 200, StartedAt: ms(0), LatencyMS: 1,
						Usage: core.Usage{InputTokens: 1}},
				}})
			}
		})
	}
	wg.Wait()
	close(done)
	<-read
	total := 0.0
	for _, m := range series(o.Metrics(), "bobr_calls_total") {
		total += m.Value
	}
	if total != 8000 {
		t.Errorf("calls = %v, want 8000", total)
	}
}
