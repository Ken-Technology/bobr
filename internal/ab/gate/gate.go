// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package gate is the eval gate on a raise: a write that raises a variant's weight needs a passing eval of that
// variant when its operation's eval_gate is required. The A/B state guard calls it for every put of kind operation.
// It reads the registry, the change rows and the eval runs; it never starts a run and never moves a weight.
package gate

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Name is the name of every check result the gate answers.
const Name = "eval_gate"

// The gate's bounds: change rows read for a variant's last settings change, and runs read per suite.
const (
	changePage = 500
	maxChanges = 1000
	maxRuns    = 200
)

// Raised names, in name order, the variants whose weight in after is above their weight in before (0 when absent)
// and, when the write drains the stable variant of before, every variant it leaves above 0 (see drained). The
// stable variant of before is never named. A nil before raises nothing.
func Raised(before *core.OperationSpec, after core.OperationSpec) []string {
	if before == nil {
		return nil
	}
	was := map[string]int{}
	for _, v := range variantsOf(before.Variants) {
		was[v.Name] = v.Weight
	}
	stable := registry.StableVariant(before.Variants).Name
	out := drained(before, after)
	for _, v := range variantsOf(after.Variants) {
		if v.Name != stable && v.Weight > was[v.Name] {
			out = append(out, v.Name)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// drained names the variants after leaves above 0 when the write takes the stable variant of before from above 0
// to 0 or removes it: all of the operation's traffic moves to them. None when the stable variant stays above 0.
func drained(before *core.OperationSpec, after core.OperationSpec) []string {
	stable := registry.StableVariant(variantsOf(before.Variants))
	if stable.Weight <= 0 {
		return nil
	}
	var left []string
	for _, v := range variantsOf(after.Variants) {
		switch {
		case v.Name == stable.Name && v.Weight > 0:
			return nil
		case v.Weight > 0:
			left = append(left, v.Name)
		}
	}
	return left
}

// Of answers an operation's eval gate as stored: its settings' eval_gate, else its group's; "off" when neither sets one.
// Like core.EvalGateOf, the project defaults' eval_gate stands in before off.
func Of(ctx context.Context, st core.Store, project string, op core.OperationSpec) (string, error) {
	if op.Settings.EvalGate != "" {
		return op.Settings.EvalGate, nil
	}
	if op.Group != "" {
		g, err := storedGate(ctx, st, project, core.KindGroup, op.Group, func(s gateSpec) string { return s.Settings.EvalGate })
		if err != nil || g != "" {
			return g, err
		}
	}
	g, err := storedGate(ctx, st, project, core.KindSettings, "project", func(s gateSpec) string { return s.Defaults.EvalGate })
	return cmp.Or(g, core.EvalGateOff), err
}

// gateSpec is where a group's and the project settings' specs hold an eval_gate.
type gateSpec struct {
	Settings struct {
		EvalGate string `json:"eval_gate"`
	} `json:"settings"`
	Defaults struct {
		EvalGate string `json:"eval_gate"`
	} `json:"defaults"`
}

// storedGate reads one stored object's eval_gate with field; "" when the object does not exist or is deleted.
func storedGate(ctx context.Context, st core.Store, project string, kind core.Kind, name string, field func(gateSpec) string) (string, error) {
	obj, err := st.GetObject(ctx, project, kind, name)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("%s %s: %w", kind, name, err)
	case obj.Deleted:
		return "", nil
	}
	var s gateSpec
	if t := bytes.TrimSpace(obj.Spec); len(t) > 0 {
		if err := json.Unmarshal(t, &s); err != nil {
			return "", fmt.Errorf("%s %s: %w", kind, name, err)
		}
	}
	return field(s), nil
}

// Check answers one failed eval_gate result per raised variant that has no passing eval (rule 4), none when all pass.
// A variant raised only because the write drains the stable variant passes with no eval when the stable variant is
// a treatment arm of an experiment running on op: that write pulls an arm out of the test, as auto-stop does, and
// pulling an arm always passes.
func Check(ctx context.Context, st core.Store, project, op string, before *core.OperationSpec, after core.OperationSpec, raised []string) []core.CheckResult {
	c := &checker{ctx: ctx, st: st, project: project, op: op}
	pullsAnArm := sync.OnceValues(func() (bool, error) {
		return c.pullsAnArm(registry.StableVariant(variantsOf(before.Variants)).Name)
	})
	var out []core.CheckResult
	for _, v := range slices.Sorted(slices.Values(raised)) {
		if drainedOnly(before, after, v) {
			pulls, err := pullsAnArm()
			if err != nil {
				out = append(out, core.CheckResult{Name: Name, OK: false, Message: fmt.Sprintf("variant %s of %s: cannot read the experiments: %v", v, op, err)})
				continue
			}
			if pulls {
				continue
			}
		}
		if msg := c.variant(v, before, after); msg != "" {
			out = append(out, core.CheckResult{Name: Name, OK: false, Message: fmt.Sprintf("variant %s of %s: %s", v, op, msg)})
		}
	}
	return out
}

// checker holds what Check reads once for every raised variant: the default suites and the change rows.
type checker struct {
	ctx     context.Context
	st      core.Store
	project string
	op      string

	suites    []string
	suitesErr error
	suitesRd  bool

	changes    []core.Change
	changesErr error
	changesRd  bool
}

// drainedOnly reports whether the write names v only because it drains the stable variant: v is one of the
// variants drained leaves, and its own weight did not go up.
func drainedOnly(before *core.OperationSpec, after core.OperationSpec, v string) bool {
	if before == nil || !slices.Contains(drained(before, after), v) {
		return false
	}
	return weightOf(after.Variants, v) <= weightOf(before.Variants, v)
}

// pullsAnArm reports whether stable, a variant the write drains, is a treatment arm of an experiment running on
// c.op: one whose control is another variant. A stored experiment that does not decode is passed over.
func (c *checker) pullsAnArm(stable string) (bool, error) {
	objs, err := c.st.ListObjects(c.ctx, c.project, core.KindExperiment)
	if err != nil {
		return false, err
	}
	for _, o := range objs {
		var spec core.ExperimentSpec
		if o.Deleted || json.Unmarshal(o.Spec, &spec) != nil {
			continue
		}
		if spec = spec.WithDefaults(); spec.State == core.ExperimentRunning && spec.Operation == c.op && spec.Control != stable {
			return true, nil
		}
	}
	return false, nil
}

// variant answers why v has no passing eval, "" when it has one.
func (c *checker) variant(v string, before *core.OperationSpec, after core.OperationSpec) string {
	var was core.Settings
	if before != nil {
		was, _ = settingsOf(before.Variants, v)
	}
	is, _ := settingsOf(after.Variants, v)
	if !sameSettings(was, is) {
		return "this write also changes its settings; change them at its current weight, run the eval, then raise it"
	}

	suites, err := c.defaultSuites()
	if err != nil {
		return "cannot read " + err.Error()
	}
	if len(suites) == 0 {
		return "operation " + c.op + " has no default suite"
	}
	since, err := c.lastSettingsChange(v)
	if err != nil {
		return fmt.Sprintf("cannot read the changes of operation %s: %v", c.op, err)
	}
	cand := "variant:" + v
	for _, s := range suites {
		run, err := c.newestRun(s, cand, since)
		if err != nil {
			return fmt.Sprintf("cannot read the runs of suite %s: %v", s, err)
		}
		if run == nil {
			return fmt.Sprintf("suite %s has no finished server run of %s since its settings changed", s, cand)
		}
		d, err := evalgate.Decide(c.ctx, c.st, run)
		if err != nil {
			return fmt.Sprintf("cannot read the gate of run %s: %v", run.ID, err)
		}
		if d.Answer != core.GatePass {
			return fmt.Sprintf("suite %s answered %s on run %s: %s", s, d.Answer, run.ID, strings.Join(d.Reasons, "; "))
		}
	}
	return ""
}

// defaultSuites names, sorted, the live suites whose operation is c.op and whose default is true. A suite that does
// not decode counts as a failed read when it could be one of them.
func (c *checker) defaultSuites() ([]string, error) {
	if c.suitesRd {
		return c.suites, c.suitesErr
	}
	c.suitesRd = true
	objs, err := c.st.ListObjects(c.ctx, c.project, core.KindSuite)
	if err != nil {
		c.suitesErr = fmt.Errorf("the suites: %w", err)
		return nil, c.suitesErr
	}
	for _, o := range objs {
		if o.Deleted {
			continue
		}
		v, err := core.DecodeSpec(core.KindSuite, o.Spec)
		if err != nil {
			var raw struct {
				Operation string `json:"operation"`
				Default   bool   `json:"default"`
			}
			if json.Unmarshal(o.Spec, &raw) == nil && (raw.Operation != c.op || !raw.Default) {
				continue
			}
			c.suitesErr = fmt.Errorf("suite %s: %w", o.Name, err)
			return nil, c.suitesErr
		}
		if s := v.(*core.SuiteSpec); s.Operation == c.op && s.Default {
			c.suites = append(c.suites, o.Name)
		}
	}
	slices.Sort(c.suites)
	return c.suites, nil
}

// readChanges reads the newest change rows of c.op, at most maxChanges, newest first.
func (c *checker) readChanges() ([]core.Change, error) {
	if c.changesRd {
		return c.changes, c.changesErr
	}
	c.changesRd = true
	var beforeID int64
	for len(c.changes) < maxChanges {
		page, err := c.st.ListChanges(c.ctx, c.project, core.KindOperation, c.op, beforeID, min(changePage, maxChanges-len(c.changes)))
		if err != nil {
			c.changes, c.changesErr = nil, err
			return nil, err
		}
		c.changes = append(c.changes, page...)
		if len(page) < changePage {
			break
		}
		beforeID = page[len(page)-1].ID
	}
	return c.changes, nil
}

// lastSettingsChange answers when v's settings last changed: the newest change row of c.op where v is missing from
// Before (a null Before counts) or its settings differ between Before and After. A side that does not decode counts
// as a change. With none in the rows read, the oldest row read stands in; with no row, the zero time.
func (c *checker) lastSettingsChange(v string) (time.Time, error) {
	changes, err := c.readChanges()
	if err != nil || len(changes) == 0 {
		return time.Time{}, err
	}
	for _, ch := range changes {
		before, okB := specOf(ch.Before)
		after, okA := specOf(ch.After)
		if !okB || !okA || before == nil {
			return ch.CreatedAt, nil
		}
		was, found := settingsOf(before.Variants, v)
		var is core.Settings
		if after != nil {
			is, _ = settingsOf(after.Variants, v)
		}
		if !found || !sameSettings(was, is) {
			return ch.CreatedAt, nil
		}
	}
	return changes[len(changes)-1].CreatedAt, nil
}

// newestRun answers the newest finished server run of suite whose compared candidate is cand, created after since;
// nil when the newest maxRuns runs hold none. Runs still running or paused are passed over.
func (c *checker) newestRun(suite, cand string, since time.Time) (*core.EvalRun, error) {
	runs, _, err := c.st.ListEvalRuns(c.ctx, c.project, core.RunFilter{Suite: suite, Executor: core.ExecutorServer, Limit: maxRuns})
	if err != nil {
		return nil, err
	}
	for i := range runs {
		r := &runs[i]
		if !r.CreatedAt.After(since) {
			break // newest first: every run after this one is older
		}
		switch r.Status {
		case core.RunDone, core.RunStopped, core.RunFailed:
		default:
			continue
		}
		if r.Executor == core.ExecutorServer && compared(r) == cand {
			return r, nil
		}
	}
	return nil, nil
}

// compared is the run's compared candidate, as evalgate reads it: the first candidate that is not the baseline (the
// run's baseline, else its first candidate); "" when there is none.
func compared(r *core.EvalRun) string {
	if len(r.Candidates) == 0 {
		return ""
	}
	base := cmp.Or(r.Baseline, r.Candidates[0].Raw)
	for _, c := range r.Candidates {
		if c.Raw != base {
			return c.Raw
		}
	}
	return ""
}

// variantsOf is vs, or default at 100 with no settings when vs is empty.
func variantsOf(vs []core.Variant) []core.Variant {
	if len(vs) == 0 {
		return []core.Variant{{Name: core.DefaultVariant, Weight: 100}}
	}
	return vs
}

// weightOf answers the weight of variant name in vs (see variantsOf), 0 when vs does not have it.
func weightOf(vs []core.Variant, name string) int {
	for _, v := range variantsOf(vs) {
		if v.Name == name {
			return v.Weight
		}
	}
	return 0
}

// settingsOf answers the settings of variant name in vs (see variantsOf), and whether vs has it.
func settingsOf(vs []core.Variant, name string) (core.Settings, bool) {
	for _, v := range variantsOf(vs) {
		if v.Name == name {
			return v.Settings, true
		}
	}
	return core.Settings{}, false
}

// sameSettings compares two decoded settings as JSON.
func sameSettings(a, b core.Settings) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

// specOf decodes one side of a change row; nil for a null side. ok is false when it does not decode.
func specOf(raw json.RawMessage) (*core.OperationSpec, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return nil, true
	}
	var s core.OperationSpec
	if err := json.Unmarshal(t, &s); err != nil {
		return nil, false
	}
	return &s, true
}
