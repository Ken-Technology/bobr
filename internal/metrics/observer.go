// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// MaxOperations is how many distinct operation label values a project keeps; any later one is OtherOperation.
const MaxOperations = 200

// OtherOperation is the operation label of a project's operations past its first MaxOperations.
const OtherOperation = "_other"

// MaxModels is how many distinct model label values a project keeps on bobr_attempts_total,
// bobr_input_left_out_total and bobr_rate_limit_left_out_total; any later one is OtherModel. A call refused before it
// resolves carries the model its request named, so without the cap a caller could grow the series without end.
const MaxModels = 200

// OtherModel is the model label of a project's models past its first MaxModels.
const OtherModel = "_other"

// The histogram bounds, in seconds.
var (
	durationBounds = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}
	overheadBounds = []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1}
)

type callKey struct{ project, operation, status string }

type attemptKey struct{ project, vendor, model, status, errorKind string }

type costKey struct{ project, operation, vendor string }

type tokenKey struct{ project, vendor, kind string }

type leftOutKey struct{ project, vendor, model string }

type rateLeftOutKey struct{ project, vendor, model, rateLimit string }

// hist is one histogram series: counts[i] holds the observations above bounds[i-1] and at or below bounds[i].
type hist struct {
	counts []uint64
	sum    float64
	count  uint64
}

// histFamily is one histogram metric, one series per project.
type histFamily struct {
	name, help string
	bounds     []float64
	byProject  map[string]*hist
}

func newHistFamily(name, help string, bounds []float64) *histFamily {
	return &histFamily{name: name, help: help, bounds: bounds, byProject: map[string]*hist{}}
}

func (f *histFamily) observe(project string, v float64) {
	h := f.byProject[project]
	if h == nil {
		h = &hist{counts: make([]uint64, len(f.bounds))}
		f.byProject[project] = h
	}
	if i := sort.SearchFloat64s(f.bounds, v); i < len(f.bounds) {
		h.counts[i]++
	}
	h.sum += v
	h.count++
}

// Observer counts every call in memory for GET /metrics. It is a core.CallObserver and a core.MetricsSource.
type Observer struct {
	mu       sync.Mutex
	ops      map[string]map[string]struct{} // project: the operations that keep their name
	models   map[string]map[string]struct{} // project: the models that keep their name
	calls    map[callKey]float64
	attempts map[attemptKey]float64
	cost     map[costKey]float64
	tokens   map[tokenKey]float64
	leftOut  map[leftOutKey]float64
	// rateLeftOut: by the rate limit's name too, which a project holds at most core.MaxRateLimitsPerProject of
	rateLeftOut map[rateLeftOutKey]float64
	callDur     *histFamily
	attDur      *histFamily
	ttft        *histFamily
	overhead    *histFamily
}

var (
	_ core.CallObserver  = (*Observer)(nil)
	_ core.MetricsSource = (*Observer)(nil)
)

// NewObserver answers an Observer with nothing counted.
func NewObserver() *Observer {
	return &Observer{
		ops:         map[string]map[string]struct{}{},
		models:      map[string]map[string]struct{}{},
		calls:       map[callKey]float64{},
		attempts:    map[attemptKey]float64{},
		cost:        map[costKey]float64{},
		tokens:      map[tokenKey]float64{},
		leftOut:     map[leftOutKey]float64{},
		rateLeftOut: map[rateLeftOutKey]float64{},
		callDur: newHistFamily("bobr_call_duration_seconds",
			"Call duration in seconds, from the start of the pipeline to its end", durationBounds),
		attDur: newHistFamily("bobr_attempt_duration_seconds",
			"Duration of each attempt sent to a vendor, in seconds", durationBounds),
		ttft: newHistFamily("bobr_ttft_seconds",
			"Time to the first chunk of each ok streamed attempt, in seconds", durationBounds),
		overhead: newHistFamily("bobr_gateway_overhead_seconds",
			"Time bobr added to a call outside its vendor attempts, in seconds", overheadBounds),
	}
}

// seconds is d in seconds, clamped at 0.
func seconds(d time.Duration) float64 { return max(d, 0).Seconds() }

// capped is v as a label value of project: v for the first limit distinct values seen holds for the project,
// else other.
func capped(seen map[string]map[string]struct{}, project, v string, limit int, other string) string {
	named := seen[project]
	if named == nil {
		named = map[string]struct{}{}
		seen[project] = named
	}
	if _, ok := named[v]; ok {
		return v
	}
	if len(named) >= limit {
		return other
	}
	named[v] = struct{}{}
	return v
}

// operation is op as a label of project: its name for the project's first MaxOperations, else OtherOperation.
// The caller holds o.mu.
func (o *Observer) operation(project, op string) string {
	return capped(o.ops, project, op, MaxOperations, OtherOperation)
}

// model is m as a label of project: its name for the project's first MaxModels, else OtherModel.
// The caller holds o.mu.
func (o *Observer) model(project, m string) string {
	return capped(o.models, project, m, MaxModels, OtherModel)
}

// CallEnded counts e under one mutex, with no I/O. A CallEnd with no rows is ignored.
func (o *Observer) CallEnded(e core.CallEnd) {
	if len(e.Rows) == 0 {
		return
	}
	p := e.Project
	o.mu.Lock()
	defer o.mu.Unlock()

	last := e.Rows[len(e.Rows)-1]
	o.calls[callKey{p, o.operation(p, last.Operation), last.Status}]++
	o.callDur.observe(p, seconds(e.EndedAt.Sub(e.StartedAt)))

	var first, final *core.CallRow // the first and last sent attempts
	for i := range e.Rows {
		row := &e.Rows[i]
		o.attempts[attemptKey{p, row.Vendor, o.model(p, row.Model), row.Status, string(row.ErrorKind)}]++
		o.cost[costKey{p, o.operation(p, row.Operation), row.Vendor}] += row.CostUSD
		for _, t := range [...]struct {
			kind string
			n    int64
		}{
			{"input", row.Usage.InputTokens}, {"cache_read", row.Usage.CacheReadTokens},
			{"cache_write", row.Usage.CacheWriteTokens}, {"cache_write_long", row.Usage.CacheWriteLongTokens},
			{"reasoning", row.Usage.ReasoningTokens}, {"output", row.Usage.OutputTokens},
		} {
			if t.n != 0 {
				o.tokens[tokenKey{p, row.Vendor, t.kind}] += float64(t.n)
			}
		}
		if row.Status == "ok" && row.TTFTMS > 0 {
			o.ttft.observe(p, float64(row.TTFTMS)/1000)
		}
		if row.Sent() {
			o.attDur.observe(p, float64(row.LatencyMS)/1000)
			if first == nil {
				first = row
			}
			final = row
		}
	}
	for _, rv := range e.LeftOut {
		o.leftOut[leftOutKey{p, rv.Vendor, o.model(p, last.Model)}]++
	}
	for _, rv := range e.RateLeftOut {
		o.rateLeftOut[rateLeftOutKey{p, rv.Vendor, o.model(p, last.Model), rv.RateLimit}]++
	}
	if first != nil {
		before := first.StartedAt.Sub(e.StartedAt)
		after := e.EndedAt.Sub(final.StartedAt.Add(time.Duration(final.LatencyMS) * time.Millisecond))
		o.overhead.observe(p, seconds(before+after))
	}
}

// Metrics answers a copy of every series, taken under the mutex.
func (o *Observer) Metrics() []core.Metric {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]core.Metric, 0, len(o.calls)+len(o.attempts)+len(o.cost)+len(o.tokens))
	counter := func(name, help string, v float64, labels map[string]string) {
		out = append(out, core.Metric{Name: name, Help: help, Type: "counter", Labels: labels, Value: v})
	}
	for k, v := range o.calls {
		counter("bobr_calls_total", "Calls, by the operation and status of their last attempt", v,
			map[string]string{"project": k.project, "operation": k.operation, "status": k.status})
	}
	for k, v := range o.attempts {
		counter("bobr_attempts_total", "Attempts, one per ledger row", v,
			map[string]string{"project": k.project, "vendor": k.vendor, "model": k.model, "status": k.status, "error_kind": k.errorKind})
	}
	for k, v := range o.cost {
		counter("bobr_cost_usd_total", "Cost in USD, summed over attempts", v,
			map[string]string{"project": k.project, "operation": k.operation, "vendor": k.vendor})
	}
	for k, v := range o.tokens {
		counter("bobr_tokens_total", "Tokens, by kind", v,
			map[string]string{"project": k.project, "vendor": k.vendor, "kind": k.kind})
	}
	for k, v := range o.leftOut {
		counter("bobr_input_left_out_total", "Route entries a call left out because its input estimate was over their max_input_tokens", v,
			map[string]string{"project": k.project, "vendor": k.vendor, "model": k.model})
	}
	for k, v := range o.rateLeftOut {
		counter("bobr_rate_limit_left_out_total", "Route entries a call left out because the bucket of the rate limit at entry they name was full", v,
			map[string]string{"project": k.project, "vendor": k.vendor, "model": k.model, "rate_limit": k.rateLimit})
	}
	for _, f := range []*histFamily{o.callDur, o.attDur, o.ttft, o.overhead} {
		for project, h := range f.byProject {
			out = append(out, core.Metric{Name: f.name, Help: f.help, Type: "histogram", Labels: map[string]string{"project": project},
				Buckets: slices.Clone(f.bounds), Counts: slices.Clone(h.counts), Sum: h.sum, Count: h.count})
		}
	}
	return out
}
