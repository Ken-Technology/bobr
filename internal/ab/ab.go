// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package ab holds the A/B workstream's shared parts: the interfaces of phases, metrics and report hooks, the
// metric registry, and the state guard. It and its packages, except internal/ab/job, never import internal/api:
// the handlers import internal/ab/report, so an import back would be a cycle.
package ab

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PhaseFinder finds an experiment's phases from the change log (spec section 5).
type PhaseFinder interface {
	Phases(ctx context.Context, project, experiment string, spec core.ExperimentSpec) ([]core.Phase, error)
}

// Metric is one metric a report can show.
type Metric interface {
	Name() string
	Better() string    // core.BetterLower, BetterHigher or BetterNone
	Descriptive() bool // never decides
}

// CallMetric is a numerator and a denominator over the per-call aggregate's unit columns.
type CallMetric interface {
	Metric
	Columns() (num, den core.UnitColumn)
}

// UnitMetric brings its own per-unit values (outcomes, scores), joined to the phase's units by the report.
type UnitMetric interface {
	Metric
	UnitValues(ctx context.Context, st core.Store, project string, q core.SumsQuery) (UnitResult, error)
}

// UnitResult is a unit metric's values for one phase.
type UnitResult struct {
	Values   []UnitValue
	Advisory bool   // shown, never deciding
	Note     string // such as "matured units 0 of 1010"

	// Scores is a score metric's: which scores it read. The report copies it onto the metric's result.
	Scores *core.ScoreDetail
}

// UnitValue is one unit's numerator and denominator.
type UnitValue struct {
	Unit, Variant string
	X, Y          float64
	Matured       bool
}

// MetricSet is the metric registry. A metric file registers itself in init(). The zero value is ready to use.
type MetricSet struct {
	mu       sync.Mutex
	byName   map[string]Metric
	families map[string]func(arg string) Metric // by prefix, such as "outcome:"
}

// Register adds m under its name. It panics on a repeated name: two metrics of one name are a bug.
func (s *MetricSet) Register(m Metric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byName == nil {
		s.byName = map[string]Metric{}
	}
	if _, ok := s.byName[m.Name()]; ok {
		panic(fmt.Sprintf("ab: metric %s is registered twice", m.Name()))
	}
	s.byName[m.Name()] = m
}

// RegisterFamily adds the metrics named prefix and a name, such as "outcome:" and "outcome:reply": Lookup calls f
// with the name after the prefix. It panics on a repeated prefix.
func (s *MetricSet) RegisterFamily(prefix string, f func(arg string) Metric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.families == nil {
		s.families = map[string]func(arg string) Metric{}
	}
	if _, ok := s.families[prefix]; ok {
		panic(fmt.Sprintf("ab: metric family %s is registered twice", prefix))
	}
	s.families[prefix] = f
}

// Lookup finds a metric by its name, then by a family prefix whose rest passes core.ValidName. When two prefixes
// match, the longer one wins.
func (s *MetricSet) Lookup(name string) (Metric, bool) {
	s.mu.Lock()
	if m, ok := s.byName[name]; ok {
		s.mu.Unlock()
		return m, true
	}
	var f func(string) Metric
	var rest, best string
	for prefix, fam := range s.families {
		if r, ok := strings.CutPrefix(name, prefix); ok && core.ValidName(r) && len(prefix) > len(best) {
			f, rest, best = fam, r, prefix
		}
	}
	s.mu.Unlock()
	if f == nil {
		return nil, false
	}
	return f(rest), true // outside the lock: f may look up other metrics
}

// Calls lists every registered call metric, by name.
func (s *MetricSet) Calls() []CallMetric {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []CallMetric
	for _, m := range s.byName {
		if c, ok := m.(CallMetric); ok {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b CallMetric) int { return strings.Compare(a.Name(), b.Name()) })
	return out
}

// HookEnv is what a report hook may use. The report job builds it from a.Parts() each round.
type HookEnv struct {
	Store    core.Store // the wrapped store: writes pass the state guard and fire the change webhook
	Notifier core.Notifier
	Refresh  func(ctx context.Context, project string) error // the registry's Refresh, after a write
	Now      func() time.Time                                // the server's clock; nil is the wall clock
}

// ReportHook acts on a report before the job stores it. It may append to r.Alerts.
type ReportHook interface {
	AfterReport(ctx context.Context, env HookEnv, r *core.Report) error
}

// WithFields is base as a write of kind and name: the stored spec of obj with each field of set replaced, and
// obj's version expected. Every other field stays as stored. The A/B routes and auto-stop write with it.
func WithFields(base core.PutObject, kind core.Kind, name string, obj *core.Object, set map[string]any) (core.PutObject, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(obj.Spec, &fields); err != nil {
		return core.PutObject{}, err
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	for k, v := range set {
		b, err := json.Marshal(v)
		if err != nil {
			return core.PutObject{}, err
		}
		fields[k] = b
	}
	spec, err := json.Marshal(fields)
	if err != nil {
		return core.PutObject{}, err
	}
	version := obj.Version
	base.Kind, base.Name, base.Spec, base.ExpectedVersion = kind, name, spec, &version
	return base, nil
}
