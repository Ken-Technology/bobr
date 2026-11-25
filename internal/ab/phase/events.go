// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package phase

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxRows is the most change rows the event reader reads of one object, newest first. An experiment with more
// rows than that on one object after its start loses that object's oldest events, and the list does not say so.
const maxRows = 2000

// Events lists what happened during an experiment that the report shows on its timeline (spec section 5): model,
// family and label changes on what an arm ran, drains, the stop, the conclude, and "not in force". It reads only
// change rows from phase 1's start to the experiment's end, plus the stop and conclude and the operation's rows
// in the stop's write, which come after the end. It returns an empty list, not nil, when there are none.
func Events(ctx context.Context, st core.Store, project, experiment string, spec core.ExperimentSpec, phases []core.Phase) ([]core.PhaseEvent, error) {
	if len(phases) == 0 {
		return []core.PhaseEvent{}, nil
	}
	snap, err := st.LoadSnapshot(ctx, project)
	if err != nil {
		return nil, err
	}
	return events(ctx, st, snap, experiment, spec, phases)
}

// events is Events on a snapshot of the project, which gives the group's and the project's default settings, and
// the experiment in force on the operation.
func events(ctx context.Context, st core.Store, snap *core.Snapshot, experiment string, spec core.ExperimentSpec, phases []core.Phase) ([]core.PhaseEvent, error) {
	out := []core.PhaseEvent{}
	if len(phases) == 0 {
		return out, nil
	}
	spec = spec.WithDefaults()
	start, last := phases[0].Start, phases[len(phases)-1].Number
	var end time.Time // zero while the experiment runs: every row from the start on
	if spec.EndedAt != nil && (spec.State == core.ExperimentStopped || spec.State == core.ExperimentConcluded) {
		end = *spec.EndedAt
	}
	inTime := func(c core.Change) bool {
		return !c.CreatedAt.Before(start) && (end.IsZero() || !c.CreatedAt.After(end))
	}
	rd := &reader{ctx: ctx, st: st, project: snap.Project, start: start, rows: map[objKey][]core.Change{}}
	seen := map[core.PhaseEvent]bool{}
	add := func(e core.PhaseEvent) {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}

	// The stop and the conclude, kept after the end, in the last phase.
	exps, err := rd.changes(core.KindExperiment, experiment)
	if err != nil {
		return nil, err
	}
	var stopAt time.Time
	guardrail := ""
	for _, c := range exps {
		if c.CreatedAt.Before(start) {
			continue
		}
		typ := ""
		switch before, after := stateOf(c.Before), stateOf(c.After); {
		case after == core.ExperimentStopped && before != core.ExperimentStopped:
			typ, stopAt, guardrail = core.EventStop, c.CreatedAt, guardrailOf(c.After)
		case after == core.ExperimentConcluded && before != core.ExperimentConcluded:
			typ = core.EventConclude
		default:
			continue
		}
		add(core.PhaseEvent{At: c.CreatedAt, Type: typ, Phase: last, ChangeID: c.ID, Kind: core.KindExperiment, Name: experiment})
	}

	// Drains: a variant's weight from above 0 to 0. A row in the stop's write is kept after the end, in the last
	// phase. A row in the start's write sets the first weights and drains no arm.
	ops, err := rd.changes(core.KindOperation, spec.Operation)
	if err != nil {
		return nil, err
	}
	for _, c := range ops {
		inStop := !stopAt.IsZero() && c.CreatedAt.Equal(stopAt)
		if !(inTime(c) || inStop) || c.CreatedAt.Equal(start) || isNull(c.Before) || isNull(c.After) {
			continue
		}
		n, detail := phaseAt(phases, c.CreatedAt), ""
		if inStop {
			n = last
			if guardrail != "" {
				detail = " guardrail=" + guardrail
			}
		}
		after := weightsOf(variantsOf(c.After))
		for _, v := range variantsOf(c.Before) {
			if v.Weight > 0 && after[v.Name] == 0 {
				add(core.PhaseEvent{At: c.CreatedAt, Type: core.EventDrain, Phase: n, ChangeID: c.ID, Kind: core.KindOperation,
					Name: spec.Operation, Detail: "arm=" + v.Name + detail})
			}
		}
	}

	// What each arm ran in each phase, and from that the model, family and label events.
	runs := armRuns(snap, spec.Operation, ops, phases)
	at := func(t time.Time) (int, []run) {
		i := phaseIndex(phases, t)
		return phases[i].Number, runs[i]
	}
	ran := make([]map[string]map[string]bool, len(phases)) // per phase: model name to the arms that ran it
	for i, rs := range runs {
		ran[i] = map[string]map[string]bool{}
		for _, r := range rs {
			addRan(ran[i], r.model, r.arm)
		}
	}

	for _, name := range sortedNames(runs, func(r run) string { return r.model }) {
		fams, err := rd.changes(core.KindFamily, name)
		if err != nil {
			return nil, err
		}
		for _, c := range fams {
			from, to := currentOf(c.Before), currentOf(c.After)
			if !inTime(c) || from == "" || to == "" || from == to {
				continue
			}
			n, rs := at(c.CreatedAt)
			for _, r := range rs {
				if r.model == name {
					add(core.PhaseEvent{At: c.CreatedAt, Type: core.EventFamily, Phase: n, ChangeID: c.ID, Kind: core.KindFamily, Name: name,
						Detail: fmt.Sprintf("arm=%s from=%s to=%s", r.arm, from, to)})
				}
			}
		}
		// An arm that names a family runs its current model: the one at each phase's start, and each it moved to.
		for i, p := range phases {
			currents := []string{currentOf(afterAt(fams, p.Start))}
			for _, c := range within(fams, p) {
				currents = append(currents, currentOf(c.After))
			}
			for _, r := range runs[i] {
				for _, cur := range currents {
					if r.model == name {
						addRan(ran[i], cur, r.arm)
					}
				}
			}
		}
	}

	models := map[string]bool{}
	for _, m := range ran {
		for name := range m {
			models[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(models)) {
		rows, err := rd.changes(core.KindModel, name)
		if err != nil {
			return nil, err
		}
		for _, c := range rows {
			if !inTime(c) {
				continue
			}
			i := phaseIndex(phases, c.CreatedAt)
			for _, arm := range slices.Sorted(maps.Keys(ran[i][name])) {
				add(core.PhaseEvent{At: c.CreatedAt, Type: core.EventModel, Phase: phases[i].Number, ChangeID: c.ID, Kind: core.KindModel,
					Name: name, Detail: "arm=" + arm})
			}
		}
	}

	for _, name := range sortedNames(runs, func(r run) string { return r.prompt }) {
		rows, err := rd.changes(core.KindPromptLabels, name)
		if err != nil {
			return nil, err
		}
		for _, c := range rows {
			if !inTime(c) {
				continue
			}
			before, after := labelsOf(c.Before), labelsOf(c.After)
			n, rs := at(c.CreatedAt)
			for _, r := range rs {
				if r.prompt == name && before[r.label] != after[r.label] {
					add(core.PhaseEvent{At: c.CreatedAt, Type: core.EventLabel, Phase: n, ChangeID: c.ID, Kind: core.KindPromptLabels, Name: name,
						Detail: fmt.Sprintf("arm=%s label=%s from=%d to=%d", r.arm, r.label, before[r.label], after[r.label])})
				}
			}
		}
	}

	// Another running experiment on the operation that is in force (spec section 4).
	if spec.State == core.ExperimentRunning {
		if other, o := snap.RunningExperiment(spec.Operation); other != "" && other != experiment {
			t := start
			if o.StartedAt != nil {
				t = *o.StartedAt
			}
			add(core.PhaseEvent{At: t, Type: core.EventNotInForce, Phase: phaseAt(phases, t), Kind: core.KindExperiment, Name: other})
		}
	}

	slices.SortStableFunc(out, func(a, b core.PhaseEvent) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.ChangeID, b.ChangeID))
	})
	return out, nil
}

// run is what one arm ran in one phase: the name its settings gave as the model (a model or a family), and the
// prompt it follows by label. prompt is "" when the arm has no prompt or pins a version.
type run struct {
	arm, model, prompt, label string
}

// armRuns lists, for each phase, what each of its arms ran, sorted. An arm's settings are its variant's in the
// phase, over the operation's as the change rows hold them through the phase (as the phase found it, and each
// write during it), over the group's and the project's defaults from snap. When no row holds the operation as the
// phase found it, snap's operation stands in.
func armRuns(snap *core.Snapshot, operation string, ops []core.Change, phases []core.Phase) [][]run {
	out := make([][]run, len(phases))
	for i, p := range phases {
		var specs []core.OperationSpec
		if raw := afterAt(ops, p.Start); !isNull(raw) {
			specs = append(specs, operationOf(raw))
		} else if op, ok := snap.Operations[operation]; ok {
			specs = append(specs, op)
		}
		for _, c := range within(ops, p) {
			if !isNull(c.After) {
				specs = append(specs, operationOf(c.After))
			}
		}
		set := map[run]bool{}
		for _, op := range specs {
			base := snap.Settings.Defaults
			if g, ok := snap.Groups[op.Group]; ok {
				base = core.MergeSettings(base, g.Settings)
			}
			base = core.MergeSettings(base, op.Settings)
			for _, v := range p.Variants {
				if v.Weight <= 0 {
					continue
				}
				s := core.MergeSettings(base, v.Settings)
				r := run{arm: v.Name, model: s.Model}
				if s.Prompt != nil && s.Prompt.Name != "" && s.Prompt.Version == 0 {
					r.prompt, r.label = s.Prompt.Name, cmp.Or(s.Prompt.Label, "production")
				}
				set[r] = true
			}
		}
		out[i] = slices.SortedFunc(maps.Keys(set), func(a, b run) int {
			return cmp.Or(strings.Compare(a.arm, b.arm), strings.Compare(a.model, b.model), strings.Compare(a.prompt, b.prompt),
				strings.Compare(a.label, b.label))
		})
	}
	return out
}

// objKey names one registry object.
type objKey struct {
	kind core.Kind
	name string
}

// reader reads the change rows of the objects the events come from, each object once.
type reader struct {
	ctx     context.Context
	st      core.Store
	project string
	start   time.Time
	rows    map[objKey][]core.Change
}

// changes returns the rows of one object oldest first: every row from start on, and the newest row before it,
// which holds the object as the experiment found it. It reads newest first, a page at a time, and stops at that
// row or after maxRows rows.
func (rd *reader) changes(kind core.Kind, name string) ([]core.Change, error) {
	k := objKey{kind, name}
	if rows, ok := rd.rows[k]; ok {
		return rows, nil
	}
	var rows []core.Change
	var before int64
	for len(rows) < maxRows {
		page, err := rd.st.ListChanges(rd.ctx, rd.project, kind, name, before, pageSize)
		if err != nil {
			return nil, err
		}
		older := false
		for _, c := range page {
			rows = append(rows, c)
			if older = c.CreatedAt.Before(rd.start); older {
				break
			}
		}
		if older || len(page) < pageSize {
			break
		}
		before = page[len(page)-1].ID
	}
	slices.Reverse(rows)
	rd.rows[k] = rows
	return rows, nil
}

// afterAt is the object as rows hold it at t: the after of the newest row at or before t. Nil when no row is.
func afterAt(rows []core.Change, t time.Time) json.RawMessage {
	var out json.RawMessage
	for _, c := range rows {
		if !c.CreatedAt.After(t) {
			out = c.After
		}
	}
	return out
}

// within is the rows written during phase p, after its start and before its end.
func within(rows []core.Change, p core.Phase) []core.Change {
	var out []core.Change
	for _, c := range rows {
		if c.CreatedAt.After(p.Start) && (p.End == nil || c.CreatedAt.Before(*p.End)) {
			out = append(out, c)
		}
	}
	return out
}

// phaseIndex is the index of the phase that holds t: the last one that started at or before t, else the first.
func phaseIndex(phases []core.Phase, t time.Time) int {
	i := 0
	for j, p := range phases {
		if !p.Start.After(t) {
			i = j
		}
	}
	return i
}

// phaseAt is the number of the phase that holds t.
func phaseAt(phases []core.Phase, t time.Time) int { return phases[phaseIndex(phases, t)].Number }

// addRan records that arm ran model in a phase. An empty model is no model.
func addRan(ran map[string]map[string]bool, model, arm string) {
	if model == "" {
		return
	}
	if ran[model] == nil {
		ran[model] = map[string]bool{}
	}
	ran[model][arm] = true
}

// sortedNames is the distinct names of runs under field, sorted, with "" left out.
func sortedNames(runs [][]run, field func(run) string) []string {
	set := map[string]bool{}
	for _, rs := range runs {
		for _, r := range rs {
			if n := field(r); n != "" {
				set[n] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// operationOf decodes an operation spec as a change holds it. What does not decode is an empty operation.
func operationOf(spec json.RawMessage) core.OperationSpec {
	var op core.OperationSpec
	_ = json.Unmarshal(spec, &op)
	return op
}

// weightsOf is each variant's weight by name.
func weightsOf(vs []core.Variant) map[string]int {
	out := map[string]int{}
	for _, v := range vs {
		out[v.Name] = v.Weight
	}
	return out
}

// currentOf is the model a family spec points at, "" for a null side or one that is not a name.
func currentOf(spec json.RawMessage) string {
	var f struct {
		Current string `json:"current"`
	}
	if isNull(spec) || json.Unmarshal(spec, &f) != nil || !core.ValidName(f.Current) {
		return ""
	}
	return f.Current
}

// labelsOf is the label versions of a prompt_labels spec, empty for a null side.
func labelsOf(spec json.RawMessage) map[string]int64 {
	var l struct {
		Labels map[string]int64 `json:"labels"`
	}
	if !isNull(spec) {
		_ = json.Unmarshal(spec, &l)
	}
	return l.Labels
}

// guardrailOf is the metric of an experiment spec whose end_reason is "guardrail <metric>", else "".
func guardrailOf(spec json.RawMessage) string {
	var e struct {
		EndReason string `json:"end_reason"`
	}
	_ = json.Unmarshal(spec, &e)
	if m, ok := strings.CutPrefix(e.EndReason, "guardrail "); ok && core.ValidMetricName(m) {
		return m
	}
	return ""
}
