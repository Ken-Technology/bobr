// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/ab/gate"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Guard wraps st so that an experiment's state changes only through ctx marked by StateChange.
//
// Every registry write ends in Put or PutMany: the object routes, PATCH, revert, apply and audit revert. For a
// write of kind experiment without StateChange, the guard refuses a delete of a running experiment, a write that
// changes a stored experiment's state, a create of a running one, and a write that changes a running experiment's
// operation, control, unit or started_at, dry run or not, with ErrConflict. In PutMany, one refused put refuses
// the batch. It pins a write with no expected version to the version it read, 0 when none is stored, so a write
// that raced a start, or a create that raced another create, answers a version conflict instead of undoing it.
//
// For a write of kind operation, it runs the eval gate on a raise (package gate): when the operation's stored
// eval_gate is required, a write below admin that raises a variant's weight with no passing eval of that variant
// answers a *core.CheckError and writes nothing; advisory lets it through and adds the failed checks to the
// warnings CollectWarnings collects. Every other method passes through.
func Guard(st core.Store) core.Store { return &guard{Store: st} }

type guard struct{ core.Store }

type stateChangeKey struct{}

// StateChange marks ctx as allowed to change an experiment's state (start, stop, conclude, auto-stop).
func StateChange(ctx context.Context) context.Context {
	return context.WithValue(ctx, stateChangeKey{}, true)
}

// changesState reports whether ctx was marked by StateChange.
func changesState(ctx context.Context) bool {
	v, _ := ctx.Value(stateChangeKey{}).(bool)
	return v
}

func (g *guard) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	puts, err := g.check(ctx, []core.PutObject{in})
	if err != nil {
		return nil, nil, err
	}
	return g.Store.Put(ctx, puts[0])
}

func (g *guard) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	puts, err := g.check(ctx, puts)
	if err != nil {
		return nil, nil, err
	}
	return g.Store.PutMany(ctx, puts)
}

type warningsKey struct{}

// CollectWarnings marks ctx as a write whose answer can carry warnings: the guard appends the failed checks of an
// advisory eval gate to *dst, each with Advisory set, when the write passes.
func CollectWarnings(ctx context.Context, dst *[]core.CheckResult) context.Context {
	return context.WithValue(ctx, warningsKey{}, dst)
}

// warningsOf is the collector ctx carries; nil when it carries none.
func warningsOf(ctx context.Context) *[]core.CheckResult {
	dst, _ := ctx.Value(warningsKey{}).(*[]core.CheckResult)
	return dst
}

// check runs the per-put checks that Put and PutMany share, and returns the puts to write. It copies puts
// before it changes one.
func (g *guard) check(ctx context.Context, puts []core.PutObject) ([]core.PutObject, error) {
	out, copied := puts, false
	var refused, warned []opChecks
	renamed := map[string]string{} // the operations the batch renames: old name -> new name
	for _, in := range puts {
		if in.Kind == core.KindOperation && in.RenameFrom != "" {
			renamed[in.RenameFrom] = in.Name
		}
	}
	for i, in := range puts {
		switch in.Kind {
		case core.KindExperiment:
			if changesState(ctx) {
				continue
			}
			version, err := g.checkExperiment(ctx, in, renamed)
			if err != nil {
				return nil, err
			}
			if in.ExpectedVersion == nil {
				if !copied {
					out, copied = slices.Clone(puts), true
				}
				out[i].ExpectedVersion = &version
			}
		case core.KindOperation:
			level, failed, version, err := g.checkRaise(ctx, in)
			if err != nil {
				return nil, err
			}
			switch {
			case level == core.EvalGateRequired && len(failed) > 0:
				refused = append(refused, opChecks{in.Name, failed})
			case level == core.EvalGateRequired && version > 0 && in.ExpectedVersion == nil:
				if !copied {
					out, copied = slices.Clone(puts), true
				}
				out[i].ExpectedVersion = &version
			case level == core.EvalGateAdvisory && len(failed) > 0:
				warned = append(warned, opChecks{in.Name, failed})
			}
		}
	}
	if len(refused) > 0 {
		return nil, &core.CheckError{Checks: flatten(refused, false)}
	}
	if dst := warningsOf(ctx); dst != nil && len(warned) > 0 {
		*dst = append(*dst, flatten(warned, true)...)
	}
	return out, nil
}

// opChecks are the failed eval_gate checks of one operation, in variant order.
type opChecks struct {
	op     string
	checks []core.CheckResult
}

// flatten lists the checks in operation then variant order, each marked advisory when advisory is true.
func flatten(list []opChecks, advisory bool) []core.CheckResult {
	slices.SortStableFunc(list, func(a, b opChecks) int { return strings.Compare(a.op, b.op) })
	var out []core.CheckResult
	for _, oc := range list {
		for _, c := range oc.checks {
			c.Advisory = advisory
			out = append(out, c)
		}
	}
	return out
}

// checkRaise runs the eval gate on a write of operation in.Name. It answers the operation's stored gate, the failed
// checks of the variants the write raises, and the version it read when it checked them under required (0
// otherwise). It answers no gate for a write it skips: an admin's, a delete, a revert, a spec that does not decode
// (the store refuses it with its own message), a new operation (a name never written), and a write that raises
// nothing. Under advisory it checks only when ctx collects warnings. A read that fails refuses the write.
func (g *guard) checkRaise(ctx context.Context, in core.PutObject) (level string, failed []core.CheckResult, version int64, err error) {
	if in.ActorRole == core.RoleAdmin || in.Delete || in.RevertOf != nil {
		return "", nil, 0, nil
	}
	v, err := core.DecodeSpec(core.KindOperation, in.Spec)
	if err != nil {
		return "", nil, 0, nil
	}
	after := *v.(*core.OperationSpec)
	spec, version, err := g.storedOperation(ctx, in.Project, in.Name)
	if err != nil || spec == nil {
		return "", nil, 0, err
	}
	var before core.OperationSpec
	if err := json.Unmarshal(spec, &before); err != nil {
		return g.unreadable(ctx, in, spec)
	}
	raised := gate.Raised(&before, after)
	if len(raised) == 0 {
		return "", nil, 0, nil
	}
	level, err = gate.Of(ctx, g.Store, in.Project, before)
	if err != nil {
		for _, name := range raised {
			failed = append(failed, core.CheckResult{Name: gate.Name, Message: fmt.Sprintf("variant %s of %s: cannot read its eval gate: %v", name, in.Name, err)})
		}
		return core.EvalGateRequired, failed, 0, nil
	}
	switch {
	case level == core.EvalGateRequired:
		return level, gate.Check(ctx, g.Store, in.Project, in.Name, &before, after, raised), version, nil
	case level == core.EvalGateAdvisory && warningsOf(ctx) != nil:
		return level, gate.Check(ctx, g.Store, in.Project, in.Name, &before, after, raised), 0, nil
	}
	return level, nil, 0, nil
}

// storedOperation answers the spec a write of operation name is checked against, and the version to pin: the live
// object's. For a name deleted since it was written, it answers the last live spec at version 0, so a delete and a
// create cannot get past the gate: the newest change row is the delete, whose Before holds that spec (a row written
// since the read holds it in After). It answers nil for a name never written: a new operation, with nothing run on it.
func (g *guard) storedOperation(ctx context.Context, project, name string) (json.RawMessage, int64, error) {
	obj, err := g.Store.GetObject(ctx, project, core.KindOperation, name)
	switch {
	case err == nil && obj.Deleted:
		return obj.Spec, 0, nil // a deleted object keeps its last spec
	case err == nil:
		return obj.Spec, obj.Version, nil
	case !errors.Is(err, core.ErrNotFound):
		return nil, 0, err
	}
	last, err := g.Store.ListChanges(ctx, project, core.KindOperation, name, 0, 1)
	if err != nil || len(last) == 0 {
		return nil, 0, err
	}
	if after := bytes.TrimSpace(last[0].After); len(after) > 0 && !bytes.Equal(after, []byte("null")) {
		return last[0].After, 0, nil
	}
	return last[0].Before, 0, nil
}

// unreadable answers a write of an operation whose stored spec this server cannot decode, such as one a newer
// version wrote. Only its gate is read, leniently: under required, or when the gate cannot be read, the write is
// refused; otherwise it passes, as it did before the gate.
func (g *guard) unreadable(ctx context.Context, in core.PutObject, spec json.RawMessage) (string, []core.CheckResult, int64, error) {
	refuse := core.Errorf(core.ErrUnreadable, "operation %s is stored in a form this server cannot read", in.Name)
	var lenient struct {
		Group    string `json:"group"`
		Settings struct {
			EvalGate string `json:"eval_gate"`
		} `json:"settings"`
	}
	if json.Unmarshal(spec, &lenient) != nil {
		return "", nil, 0, refuse
	}
	level, err := gate.Of(ctx, g.Store, in.Project, core.OperationSpec{Group: lenient.Group, Settings: core.Settings{EvalGate: lenient.Settings.EvalGate}})
	if err != nil || level == core.EvalGateRequired {
		return "", nil, 0, refuse
	}
	return "", nil, 0, nil
}

// checkExperiment refuses a write of experiment in.Name that would change its state, or a running experiment's
// operation, control, unit or started_at. It returns the version of the stored experiment, 0 when there is none.
// renamed maps each operation the same batch renames to its new name: a running experiment that follows its
// operation to the new name still tests the same operation, and its draws, which hash on the experiment's name,
// keep every unit in its arm.
func (g *guard) checkExperiment(ctx context.Context, in core.PutObject, renamed map[string]string) (int64, error) {
	var before core.ExperimentState
	var stored core.ExperimentSpec
	var version int64
	switch obj, err := g.Store.GetObject(ctx, in.Project, core.KindExperiment, in.Name); {
	case err == nil:
		_ = json.Unmarshal(obj.Spec, &stored) // a spec this binary cannot fully read keeps what it can
		stored = stored.WithDefaults()
		before, version = stored.State, obj.Version
	case !errors.Is(err, core.ErrNotFound):
		return 0, err
	}
	refuse := core.Errorf(core.ErrConflict, "experiment %s: its state changes only through bobr ab start, stop and conclude", in.Name)

	if in.Delete {
		if before == core.ExperimentRunning {
			return 0, refuse
		}
		return version, nil
	}
	after, spec, ok := stateAfter(in.Spec)
	if !ok {
		return version, nil // the store refuses it with its own message
	}
	if (before != "" && after != before) || (before == "" && after == core.ExperimentRunning) {
		return 0, refuse
	}
	if before == core.ExperimentRunning && spec != nil {
		was := stored
		if to, ok := renamed[was.Operation]; ok {
			was.Operation = to
		}
		if field := frozenField(was, spec.WithDefaults()); field != "" {
			return 0, core.Errorf(core.ErrConflict,
				"experiment %s: its %s cannot change while it runs; stop it and create a new experiment to test that", in.Name, field)
		}
	}
	return version, nil
}

// frozenField names the first field that a running experiment keeps and that differs between before and after,
// both with defaults applied: operation, control, unit or started_at. Changing one in the middle of a test would
// pool two operations in one phase, move units between arms, or compare against another arm, with no new phase.
// It answers "" when none differs.
func frozenField(before, after core.ExperimentSpec) string {
	switch {
	case after.Operation != before.Operation:
		return "operation"
	case after.Control != before.Control:
		return "control"
	case after.Unit != before.Unit:
		return "unit"
	case (after.StartedAt == nil) != (before.StartedAt == nil) ||
		after.StartedAt != nil && !after.StartedAt.Equal(*before.StartedAt):
		return "started_at"
	}
	return ""
}

// stateAfter is the state a write sets, defaults applied, and the spec it writes when that decodes (nil when it
// does not). When the spec does not decode, it still reads the state field, so a write that changes the state
// answers the guard's refusal and not a message about a field the state needs (setting state alone to running
// lacks started_at). ok is false when no known state can be read: the store then refuses the write with its own
// message.
func stateAfter(spec json.RawMessage) (core.ExperimentState, *core.ExperimentSpec, bool) {
	if v, err := core.DecodeSpec(core.KindExperiment, spec); err == nil {
		e := v.(*core.ExperimentSpec)
		return e.WithDefaults().State, e, true
	}
	var s struct {
		State core.ExperimentState `json:"state"`
	}
	if json.Unmarshal(spec, &s) != nil {
		return "", nil, false
	}
	switch st := (core.ExperimentSpec{State: s.State}).WithDefaults().State; st {
	case core.ExperimentDraft, core.ExperimentRunning, core.ExperimentStopped, core.ExperimentConcluded:
		return st, nil, true
	}
	return "", nil, false
}
