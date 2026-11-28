// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The variant routes: add, change or remove one variant of an operation. Each reads the operation, changes one
// variant and writes the operation back as the experiment routes write: audited, the admin rule, the version it
// read expected, a refresh after a real write, and the ABWriteResult answer.

// variantBodyLimit is the most bytes the body of a variant route may have.
const variantBodyLimit = 64 << 10

// addVariant answers POST /admin/v1/operations/{name}/variants: adds a variant to an operation.
func (a *API) addVariant(w http.ResponseWriter, r *http.Request) {
	var body core.Variant // the Variant schema: name, weight and settings
	if err := readJSON(w, r, variantBodyLimit, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	switch {
	case !core.ValidName(body.Name):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			"name must be 1 to 128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
		return
	case body.Weight < 0:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "weight must be 0 or more")
		return
	}
	a.editVariants(w, r, func(op string, vs []core.Variant) ([]core.Variant, error) {
		if slices.ContainsFunc(vs, func(v core.Variant) bool { return v.Name == body.Name }) {
			return nil, core.Errorf(core.ErrConflict, "operation %s already has variant %s", op, body.Name)
		}
		return append(vs, body), nil
	})
}

// setVariant answers PATCH /admin/v1/operations/{name}/variants/{variant}: changes a variant's weight or settings.
// The settings given are a merge patch on the variant's own settings: a field set to null is removed.
func (a *API) setVariant(w http.ResponseWriter, r *http.Request) {
	var body struct { // the VariantPatch schema
		Weight   *int            `json:"weight"`
		Settings json.RawMessage `json:"settings"`
	}
	if err := readJSON(w, r, variantBodyLimit, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	switch {
	case body.Settings != nil && !bytes.HasPrefix(bytes.TrimSpace(body.Settings), []byte("{")):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "settings must be a JSON object")
		return
	case body.Weight == nil && body.Settings == nil:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "give weight or settings, or both")
		return
	case body.Weight != nil && *body.Weight < 0:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "weight must be 0 or more")
		return
	}
	name := r.PathValue("variant")
	a.editVariants(w, r, func(op string, vs []core.Variant) ([]core.Variant, error) {
		i := slices.IndexFunc(vs, func(v core.Variant) bool { return v.Name == name })
		if i < 0 {
			return nil, core.Errorf(core.ErrNotFound, "operation %s has no variant %s", op, name)
		}
		if body.Weight != nil {
			vs[i].Weight = *body.Weight
		}
		if body.Settings != nil {
			s, err := patchSettings(vs[i].Settings, body.Settings)
			if err != nil {
				return nil, err
			}
			vs[i].Settings = s
		}
		return vs, nil
	})
}

// removeVariant answers DELETE /admin/v1/operations/{name}/variants/{variant}: removes a variant. It refuses the
// control of a running experiment, and an arm with weight above 0, with 409 "in_experiment: ...". It holds the A/B
// lock from that check to its write, so a start cannot land in between and lose an arm.
func (a *API) removeVariant(w http.ResponseWriter, r *http.Request) {
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("variant")
	unlock, ok := a.lockAB(w, r, project)
	if !ok {
		return
	}
	defer unlock()
	a.editVariants(w, r, func(op string, vs []core.Variant) ([]core.Variant, error) {
		i := slices.IndexFunc(vs, func(v core.Variant) bool { return v.Name == name })
		if i < 0 {
			return nil, core.Errorf(core.ErrNotFound, "operation %s has no variant %s", op, name)
		}
		if err := a.inExperiment(ctx, project, op, vs[i]); err != nil {
			return nil, err
		}
		if len(vs) == 1 {
			return nil, core.Errorf(core.ErrInvalid, "operation %s has only variant %s", op, name)
		}
		return slices.Delete(vs, i, i+1), nil
	})
}

// editVariants reads operation {name}, lets edit change its variants, and writes the result as the experiment
// routes write: audited, the admin rule, the version it read expected, a refresh after a real write, and the
// ABWriteResult answer. An operation with no variants runs default at 100, so edit gets that variant. edit answers
// an error made with core.Errorf, which is answered with writeStoreError. When edit changes nothing, nothing is
// written and the answer has no objects and no changes.
func (a *API) editVariants(w http.ResponseWriter, r *http.Request, edit func(op string, vs []core.Variant) ([]core.Variant, error)) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p, name := principal(r), r.PathValue("name")
	obj, err := a.p.Store.GetObject(r.Context(), p.Project, core.KindOperation, name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	spec, err := core.DecodeSpec(core.KindOperation, obj.Spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, core.Errorf(core.ErrUnreadable, "operation %s is stored in a form this server cannot read", name))
		return
	}
	before := spec.(*core.OperationSpec).Variants
	if len(before) == 0 {
		before = []core.Variant{{Name: core.DefaultVariant, Weight: 100}}
	}
	after, err := edit(name, slices.Clone(before))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var objs []core.Object
	var changes []core.Change
	var warnings []core.CheckResult
	if !reflect.DeepEqual(after, before) {
		base := core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role,
			OnBehalfOf: onBehalfOf, DryRun: dryRun}
		put, err := ab.WithFields(base, core.KindOperation, name, obj, map[string]any{"variants": after})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if _, ok := a.checkAdmin(w, r, put); !ok {
			return
		}
		if objs, changes, err = a.p.Store.PutMany(ab.CollectWarnings(r.Context(), &warnings), []core.PutObject{put}); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if !dryRun && len(changes) > 0 {
			warnings = append(warnings, a.refresh(r, p.Project)...)
		}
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

// patchSettings applies patch, a JSON merge patch, to s. A field the settings do not have is ErrInvalid.
func patchSettings(s core.Settings, patch json.RawMessage) (core.Settings, error) {
	cur, err := json.Marshal(s)
	if err != nil {
		return core.Settings{}, err
	}
	merged, err := mergePatch(cur, patch)
	if err != nil {
		return core.Settings{}, core.Errorf(core.ErrInvalid, "settings: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(merged))
	dec.DisallowUnknownFields()
	var out core.Settings
	if err := dec.Decode(&out); err != nil {
		return core.Settings{}, core.Errorf(core.ErrInvalid, "settings are not the JSON this route takes: %v", err)
	}
	return out, nil
}

// inExperiment refuses removing variant v of operation op while a running experiment on op uses it: as its control,
// or as an arm with weight above 0, which would change the running split. It reads the live experiments, not the
// registry snapshot, which can lag. Its caller holds the A/B lock (lockAB), which every start takes too.
func (a *API) inExperiment(ctx context.Context, project, op string, v core.Variant) error {
	objs, err := a.p.Store.ListObjects(ctx, project, core.KindExperiment)
	if err != nil {
		return err
	}
	for _, o := range objs {
		var spec core.ExperimentSpec
		if json.Unmarshal(o.Spec, &spec) != nil {
			continue
		}
		spec = spec.WithDefaults()
		if spec.State != core.ExperimentRunning || spec.Operation != op {
			continue
		}
		switch {
		case v.Name == spec.Control:
			return core.Errorf(core.ErrConflict,
				"in_experiment: variant %s is the control of running experiment %s; stop the experiment first", v.Name, o.Name)
		case v.Weight > 0:
			return core.Errorf(core.ErrConflict,
				"in_experiment: variant %s is an arm with weight %d of running experiment %s; stop the experiment first", v.Name, v.Weight, o.Name)
		}
	}
	return nil
}
