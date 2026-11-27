// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The experiment routes: read one, start it, change its weights.

// getExperiment answers GET /admin/v1/experiments/{name}: one experiment with its phases and events.
func (a *API) getExperiment(w http.ResponseWriter, r *http.Request) {
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("name")
	obj, spec, ok := a.readExperiment(w, r, project, name)
	if !ok {
		return
	}
	phases, err := phase.New(a.p.Store).Phases(ctx, project, name, spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	events, err := phase.Events(ctx, a.p.Store, project, name, spec, phases)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if phases == nil {
		phases = []core.Phase{}
	}
	if events == nil {
		events = []core.PhaseEvent{}
	}
	writeJSON(w, http.StatusOK, core.ExperimentDetail{Name: name, Version: obj.Version, Spec: spec, Phases: phases, Events: events})
}

// startExperiment answers POST /admin/v1/experiments/{name}/start: starts a draft experiment, and with weights sets
// its operation's variant weights, in one audited write. It holds the A/B lock from its first read to the write, so
// the one-per-operation and max_running checks still hold when it writes.
func (a *API) startExperiment(w http.ResponseWriter, r *http.Request) {
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("name")
	base, weights, ok := a.weightsWrite(w, r)
	if !ok {
		return
	}
	unlock, ok := a.lockAB(w, r, project)
	if !ok {
		return
	}
	defer unlock()
	expObj, stored, ok := a.readExperiment(w, r, project, name)
	if !ok {
		return
	}
	spec := stored.WithDefaults()
	switch spec.State {
	case core.ExperimentRunning:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", fmt.Sprintf("running: experiment %s is already running", name))
		return
	case core.ExperimentStopped:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict",
			fmt.Sprintf("stopped: experiment %s was stopped; create a new one to test again", name))
		return
	case core.ExperimentConcluded:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict",
			fmt.Sprintf("concluded: experiment %s is concluded; create a new one to test again", name))
		return
	}

	opObj, op, ok := a.readExperimentOperation(w, r, project, name, spec.Operation)
	if !ok {
		return
	}
	variants, changed, err := withWeights(spec.Operation, op.Variants, weights)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	switch i := slices.IndexFunc(variants, func(v core.Variant) bool { return v.Name == spec.Control }); {
	case i < 0:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict",
			fmt.Sprintf("control: operation %s has no variant %s", spec.Operation, spec.Control))
		return
	case variants[i].Weight <= 0:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict",
			fmt.Sprintf("control: variant %s of operation %s has weight 0", spec.Control, spec.Operation))
		return
	}

	objs, err := a.p.Store.ListObjects(ctx, project, core.KindExperiment)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	running := 0
	for _, o := range objs {
		var other core.ExperimentSpec
		if o.Name == name || json.Unmarshal(o.Spec, &other) != nil || other.State != core.ExperimentRunning {
			continue
		}
		if other.Operation == spec.Operation {
			writeError(w, FormatAdmin, http.StatusConflict, "conflict",
				fmt.Sprintf("running: experiment %s already runs on operation %s", o.Name, spec.Operation))
			return
		}
		running++
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if limit := snap.Settings.AB.RunningLimit(); running >= limit {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict",
			fmt.Sprintf("max_running: project %s already runs %d experiments, the most its settings allow", project, running))
		return
	}

	var puts []core.PutObject
	if changed {
		put, err := withField(base, core.KindOperation, spec.Operation, opObj, map[string]any{"variants": variants})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		puts = append(puts, put)
	}
	put, err := withField(base, core.KindExperiment, name, expObj,
		map[string]any{"state": core.ExperimentRunning, "started_at": a.p.Clock.Now().UTC()})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.writeExperimentPuts(w, r, append(puts, put))
}

// rampExperiment answers POST /admin/v1/experiments/{name}/ramp: changes a running experiment's weights, which
// starts a new phase.
func (a *API) rampExperiment(w http.ResponseWriter, r *http.Request) {
	project, name := principal(r).Project, r.PathValue("name")
	base, weights, ok := a.weightsWrite(w, r)
	if !ok {
		return
	}
	if len(weights) == 0 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "weights is required")
		return
	}
	expObj, stored, ok := a.readExperiment(w, r, project, name)
	if !ok {
		return
	}
	spec := stored.WithDefaults()
	if spec.State != core.ExperimentRunning {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", fmt.Sprintf("not_running: experiment %s is %s", name, spec.State))
		return
	}
	opObj, op, ok := a.readExperimentOperation(w, r, project, name, spec.Operation)
	if !ok {
		return
	}
	variants, changed, err := withWeights(spec.Operation, op.Variants, weights)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var puts []core.PutObject
	if changed {
		put, err := withField(base, core.KindOperation, spec.Operation, opObj, map[string]any{"variants": variants})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		puts = append(puts, put)
	}
	// The experiment as read, unchanged: the store checks its version and writes nothing, so a stop or an
	// auto-stop that landed since the check above refuses the ramp with a version conflict.
	pin, err := withField(base, core.KindExperiment, name, expObj, nil)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.writeExperimentPuts(w, r, append(puts, pin))
}

// The A/B lock: how long start and variant remove wait for it, and how often they try.
const (
	abLockWait = 10 * time.Second
	abLockPoll = 20 * time.Millisecond
)

// lockAB takes project's A/B lock, which start and variant remove hold from their reads of the running experiments
// to their write. Without it two of them could both pass their checks before either writes: two starts on one
// operation, a start past max_running, or the removal of an arm of an experiment that started after the check.
// It is the store's lock, so it holds across processes. It tries for up to abLockWait, then answers 409 busy
// itself and returns false; it answers a store error itself too.
func (a *API) lockAB(w http.ResponseWriter, r *http.Request, project string) (unlock func(), ok bool) {
	wait := time.NewTimer(abLockWait)
	defer wait.Stop()
	tick := time.NewTicker(abLockPoll)
	defer tick.Stop()
	for {
		unlock, ok, err := a.p.Store.TryLock(r.Context(), "ab.write:"+project)
		switch {
		case err != nil:
			a.writeStoreError(w, FormatAdmin, err)
			return nil, false
		case ok:
			return unlock, true
		}
		select {
		case <-tick.C:
		case <-wait.C:
			writeError(w, FormatAdmin, http.StatusConflict, "conflict",
				fmt.Sprintf("busy: another experiment write on project %s is still running; try again", project))
			return nil, false
		case <-r.Context().Done():
			writeError(w, FormatAdmin, http.StatusConflict, "conflict", "busy: the request ended while it waited for the A/B lock")
			return nil, false
		}
	}
}

// weightsWrite reads what start and ramp share: the audit headers into a PutObject with no kind or name yet, and
// the body's weights (nil when the body is empty or has none). It answers a bad request itself and returns false.
func (a *API) weightsWrite(w http.ResponseWriter, r *http.Request) (core.PutObject, map[string]int, bool) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return core.PutObject{}, nil, false
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("the body is larger than %d bytes", limit))
		return core.PutObject{}, nil, false
	}
	var body struct {
		Weights map[string]int `json:"weights"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := readJSON(w, r, limit, &body); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
			return core.PutObject{}, nil, false
		}
	}
	for _, v := range slices.Sorted(maps.Keys(body.Weights)) {
		if body.Weights[v] < 0 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("the weight of %s must be 0 or more", v))
			return core.PutObject{}, nil, false
		}
	}
	p := principal(r)
	return core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf,
		DryRun: dryRun}, body.Weights, true
}

// readExperiment reads and decodes one experiment. A missing one answers 404. It answers an error itself and
// returns false.
func (a *API) readExperiment(w http.ResponseWriter, r *http.Request, project, name string) (*core.Object, core.ExperimentSpec, bool) {
	obj, err := a.p.Store.GetObject(r.Context(), project, core.KindExperiment, name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return nil, core.ExperimentSpec{}, false
	}
	v, err := core.DecodeSpec(core.KindExperiment, obj.Spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, core.Errorf(core.ErrUnreadable, "experiment %s is stored in a form this server cannot read", name))
		return nil, core.ExperimentSpec{}, false
	}
	return obj, *v.(*core.ExperimentSpec), true
}

// readExperimentOperation reads and decodes the operation experiment names. A missing one answers 409.
func (a *API) readExperimentOperation(w http.ResponseWriter, r *http.Request, project, experiment, op string) (*core.Object, core.OperationSpec, bool) {
	obj, err := a.p.Store.GetObject(r.Context(), project, core.KindOperation, op)
	if errors.Is(err, core.ErrNotFound) {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict",
			fmt.Sprintf("operation: experiment %s names operation %s, which does not exist", experiment, op))
		return nil, core.OperationSpec{}, false
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return nil, core.OperationSpec{}, false
	}
	v, err := core.DecodeSpec(core.KindOperation, obj.Spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, core.Errorf(core.ErrUnreadable, "operation %s is stored in a form this server cannot read", op))
		return nil, core.OperationSpec{}, false
	}
	return obj, *v.(*core.OperationSpec), true
}

// withWeights returns a copy of vs with the weights set, and whether a weight changed. No variants counts as
// default at 100. A weight for a variant vs does not have is an error.
func withWeights(op string, vs []core.Variant, weights map[string]int) ([]core.Variant, bool, error) {
	out := slices.Clone(vs)
	if len(out) == 0 {
		out = []core.Variant{{Name: core.DefaultVariant, Weight: 100}}
	}
	changed := false
	for _, name := range slices.Sorted(maps.Keys(weights)) {
		i := slices.IndexFunc(out, func(v core.Variant) bool { return v.Name == name })
		if i < 0 {
			return nil, false, fmt.Errorf("operation %s has no variant %s", op, name)
		}
		if out[i].Weight != weights[name] {
			out[i].Weight, changed = weights[name], true
		}
	}
	return out, changed, nil
}

// withField is base as a write of kind and name: the stored spec of obj with each field of set replaced, and
// obj's version expected. Every other field stays as stored.
func withField(base core.PutObject, kind core.Kind, name string, obj *core.Object, set map[string]any) (core.PutObject, error) {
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

// writeExperimentPuts checks each put's role, writes them in one transaction marked as a state change, refreshes
// the project after a real write, and answers the objects and changes written.
func (a *API) writeExperimentPuts(w http.ResponseWriter, r *http.Request, puts []core.PutObject) {
	for _, put := range puts {
		if _, ok := a.checkAdmin(w, r, put); !ok {
			return
		}
	}
	var warnings []core.CheckResult
	objs, changes, err := a.p.Store.PutMany(ab.CollectWarnings(ab.StateChange(r.Context()), &warnings), puts)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(puts) > 0 && !puts[0].DryRun && len(changes) > 0 {
		a.refresh(r, puts[0].Project)
	}
	if objs == nil {
		objs = []core.Object{}
	}
	if changes == nil {
		changes = []core.Change{}
	}
	writeJSON(w, http.StatusOK, struct {
		Objects  []core.Object      `json:"objects"`
		Changes  []core.Change      `json:"changes"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{objs, changes, warnings})
}
