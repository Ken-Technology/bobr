// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package phase finds an experiment's phases from the change log: each stretch with one set of weights and
// arm settings on the experiment's operation.
package phase

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"sort"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// pageSize is the most changes ListChanges answers at once.
const pageSize = 500

// New returns the phase finder that reads st's change log.
func New(st core.Store) ab.PhaseFinder { return finder{st: st} }

type finder struct{ st core.Store }

// Phases lists the phases of experiment (spec section 5). A draft has none, and so has an experiment that was
// never started through bobr (one applied as stopped or concluded). Phase 1 starts at the change that set the
// state to running and holds the operation's variants as that transaction left them. Each later change of the
// operation that moves a weight, or changes the settings of a live arm (its variant's own, or the operation's
// that it inherits), starts the next phase, until the change that ended the experiment.
func (f finder) Phases(ctx context.Context, project, experiment string, spec core.ExperimentSpec) ([]core.Phase, error) {
	spec = spec.WithDefaults()
	if spec.State == core.ExperimentDraft {
		return nil, nil
	}
	exps, err := allChanges(ctx, f.st, project, core.KindExperiment, experiment)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(exps, byID)

	// The start: the newest change into running.
	start := -1
	for i := len(exps) - 1; i >= 0; i-- {
		if stateOf(exps[i].After) == core.ExperimentRunning && stateOf(exps[i].Before) != core.ExperimentRunning {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, nil
	}
	s := exps[start]

	// The end: the first change after the start out of running, once the experiment has ended.
	ended := spec.State == core.ExperimentStopped || spec.State == core.ExperimentConcluded
	var end *core.Change
	if ended {
		for _, c := range exps[start+1:] {
			if stateOf(c.Before) == core.ExperimentRunning && stateOf(c.After) != core.ExperimentRunning {
				end = &c
				break
			}
		}
	}

	ops, err := allChanges(ctx, f.st, project, core.KindOperation, spec.Operation)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(ops, byID)

	// Phase 1 holds the variants of the newest operation change before the start, or in its transaction.
	first := variantsOf(nil)
	for _, c := range ops {
		if c.ID < s.ID || c.CreatedAt.Equal(s.CreatedAt) {
			first = variantsOf(c.After)
		}
	}
	phases := []core.Phase{newPhase(1, s.CreatedAt, s.ID, first)}

	for _, c := range ops {
		if c.ID < s.ID || c.CreatedAt.Equal(s.CreatedAt) {
			continue
		}
		if end != nil && (c.ID > end.ID || c.CreatedAt.Equal(end.CreatedAt)) {
			continue
		}
		if !differ(armsOf(c.Before), armsOf(c.After)) {
			continue
		}
		after := variantsOf(c.After)
		at := c.CreatedAt
		phases[len(phases)-1].End = &at
		phases = append(phases, newPhase(len(phases)+1, c.CreatedAt, c.ID, after))
	}
	if ended && spec.EndedAt != nil {
		at := *spec.EndedAt
		phases[len(phases)-1].End = &at
	}
	return phases, nil
}

// byID orders changes oldest first.
func byID(a, b core.Change) int { return cmp.Compare(a.ID, b.ID) }

func newPhase(n int, start time.Time, changeID int64, vs []core.Variant) core.Phase {
	p := core.Phase{Number: n, Start: start, ChangeID: changeID, Weights: map[string]int{}, Arms: []string{}, Variants: vs}
	for _, v := range vs {
		p.Weights[v.Name] = v.Weight
		if v.Weight > 0 {
			p.Arms = append(p.Arms, v.Name)
		}
	}
	sort.Strings(p.Arms)
	return p
}

// allChanges reads every change of one object, newest first, a page at a time.
func allChanges(ctx context.Context, st core.Store, project string, kind core.Kind, name string) ([]core.Change, error) {
	var out []core.Change
	var before int64
	for {
		page, err := st.ListChanges(ctx, project, kind, name, before, pageSize)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < pageSize {
			return out, nil
		}
		before = page[len(page)-1].ID
	}
}

// stateOf is the state of an experiment spec as a change holds it, defaults applied. A null side is no state.
func stateOf(spec json.RawMessage) core.ExperimentState {
	if isNull(spec) {
		return ""
	}
	var s struct {
		State core.ExperimentState `json:"state"`
	}
	if json.Unmarshal(spec, &s) != nil {
		return ""
	}
	if s.State == "" {
		return core.ExperimentDraft
	}
	return s.State
}

// variantsOf is the variants of an operation spec as a change holds it. No variants, or a null side, is
// default at 100 with no settings.
func variantsOf(spec json.RawMessage) []core.Variant {
	var op core.OperationSpec
	if !isNull(spec) {
		_ = json.Unmarshal(spec, &op)
	}
	if len(op.Variants) == 0 {
		return []core.Variant{{Name: core.DefaultVariant, Weight: 100}}
	}
	return op.Variants
}

// armsOf is variantsOf with each variant's settings as its calls run them: its own over the operation's, merged as a
// call merges them, so a change of the operation's settings that a variant inherits changes that variant. eval_gate,
// which no call reads, is left out.
func armsOf(spec json.RawMessage) []core.Variant {
	var op core.OperationSpec
	if !isNull(spec) {
		_ = json.Unmarshal(spec, &op)
	}
	vs := variantsOf(spec)
	for i := range vs {
		vs[i].Settings = core.MergeSettings(op.Settings, vs[i].Settings)
		vs[i].Settings.EvalGate = ""
	}
	return vs
}

func isNull(spec json.RawMessage) bool {
	s := bytes.TrimSpace(spec)
	return len(s) == 0 || string(s) == "null"
}

// differ reports whether two lists of an operation's variants, as armsOf gives them, differ in a way that starts a
// phase: over the names in either, a weight differs (an absent variant has weight 0), or a variant live in after
// runs other settings than in before. A variant added at weight 0, or a change to the settings of a drained
// variant only, does not.
func differ(before, after []core.Variant) bool {
	weight := func(vs []core.Variant, name string) (int, core.Settings) {
		for _, v := range vs {
			if v.Name == name {
				return v.Weight, v.Settings
			}
		}
		return 0, core.Settings{}
	}
	for _, list := range [][]core.Variant{before, after} {
		for _, v := range list {
			wb, sb := weight(before, v.Name)
			wa, sa := weight(after, v.Name)
			if wb != wa {
				return true
			}
			if wa > 0 {
				jb, _ := json.Marshal(sb)
				ja, _ := json.Marshal(sa)
				if !bytes.Equal(jb, ja) {
					return true
				}
			}
		}
	}
	return false
}
