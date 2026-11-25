// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The audit identity of an auto-stop: bobr itself.
const (
	autoStopActor     = "ab"
	autoStopActorKind = "system"
)

// AutoStop lowers each treatment arm that broke a guardrail to weight 0 and stops the experiment,
// in one write. It never touches the control and never acts on a split mismatch or leak.
//
// The write is one PutMany under ab.StateChange, with actor ab and actor kind system, pinned to the versions it
// read: a person who ramped or stopped the experiment since makes it a version conflict, which the next round,
// reading fresh objects, decides again. It never raises a weight. It does nothing when auto_stop is false, when the
// experiment is not running, or when the report is not of the experiment's operation.
type AutoStop struct{}

var _ ab.ReportHook = AutoStop{}

// AfterReport drains the arms of r that broke a guardrail and stops the experiment. A version conflict is not an
// error: the next round tries again. Any other failed write is returned, wrapped.
func (AutoStop) AfterReport(ctx context.Context, env ab.HookEnv, r *core.Report) error {
	if st := r.SplitCheck.Status; st == core.SplitMismatch || st == core.SplitLeak {
		return nil // bad data is a reason to look, not to change traffic
	}
	broken := brokenGuardrails(r)
	if len(broken) == 0 {
		return nil
	}
	fail := func(err error) error { return fmt.Errorf("auto-stop of experiment %s: %w", r.Experiment, err) }

	expObj, err := env.Store.GetObject(ctx, r.Project, core.KindExperiment, r.Experiment)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fail(err)
	}
	var stored core.ExperimentSpec
	if err := json.Unmarshal(expObj.Spec, &stored); err != nil {
		return fail(err)
	}
	spec := stored.WithDefaults()
	if spec.State != core.ExperimentRunning || !*spec.AutoStop || spec.Operation != r.Operation {
		return nil
	}
	// The stored spec's control counts as much as the report's.
	broken = slices.DeleteFunc(broken, func(g core.GuardrailResult) bool { return g.Variant == spec.Control })
	if len(broken) == 0 {
		return nil
	}

	opObj, err := env.Store.GetObject(ctx, r.Project, core.KindOperation, spec.Operation)
	if err != nil {
		return fail(err)
	}
	var op core.OperationSpec
	if err := json.Unmarshal(opObj.Spec, &op); err != nil {
		return fail(err)
	}
	variants, lowered := drain(op.Variants, broken, spec.Control)

	reasons := make([]string, 0, len(broken))
	for _, g := range broken {
		reasons = append(reasons, guardrailText(g))
	}
	base := core.PutObject{Project: r.Project, Reason: strings.Join(reasons, "; "), Actor: autoStopActor, ActorKind: autoStopActorKind}
	var puts []core.PutObject
	if lowered {
		put, err := withFields(base, core.KindOperation, spec.Operation, opObj, map[string]any{"variants": variants})
		if err != nil {
			return fail(err)
		}
		puts = append(puts, put)
	}
	put, err := withFields(base, core.KindExperiment, r.Experiment, expObj, map[string]any{
		"state":      core.ExperimentStopped,
		"ended_at":   time.Now().UTC(),
		"end_reason": "guardrail " + broken[0].Metric,
	})
	if err != nil {
		return fail(err)
	}
	puts = append(puts, put)

	_, changes, err := env.Store.PutMany(ab.StateChange(ctx), puts)
	if errors.Is(err, core.ErrVersionConflict) {
		return nil // someone changed one of them since the report: the next round decides again
	}
	if err != nil {
		return fail(err)
	}
	if len(changes) > 0 && env.Refresh != nil {
		if err := env.Refresh(ctx, r.Project); err != nil {
			return fail(fmt.Errorf("refresh after the write: %w", err))
		}
	}
	return nil
}

// drain returns a copy of vs with the weight of each broken arm set to 0, and whether a weight went down. It
// never touches the control, never raises a weight, and skips an arm the operation does not have.
func drain(vs []core.Variant, broken []core.GuardrailResult, control string) ([]core.Variant, bool) {
	out := slices.Clone(vs)
	lowered := false
	for _, g := range broken {
		i := slices.IndexFunc(out, func(v core.Variant) bool { return v.Name == g.Variant })
		if i < 0 || out[i].Name == control || out[i].Weight <= 0 {
			continue
		}
		out[i].Weight, lowered = 0, true
	}
	return out, lowered
}

// withFields is base as a write of kind and name: the stored spec of obj with each field of set replaced, and
// obj's version expected. Every other field stays as stored.
func withFields(base core.PutObject, kind core.Kind, name string, obj *core.Object, set map[string]any) (core.PutObject, error) {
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
