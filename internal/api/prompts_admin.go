// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
)

// promptSummary is one entry of GET /admin/v1/prompts (PromptSummary).
type promptSummary struct {
	Name          string           `json:"name"`
	Type          string           `json:"type"`
	NewestVersion int64            `json:"newest_version"`
	Labels        map[string]int64 `json:"labels"`
	Tags          []string         `json:"tags,omitempty"`
	Description   string           `json:"description,omitempty"`
	UpdatedAt     time.Time        `json:"updated_at"`
	UpdatedBy     string           `json:"updated_by"`
	Bindings      []promptBinding  `json:"bindings"`
	Version       int64            `json:"version,omitempty"` // with full=true
	Spec          json.RawMessage  `json:"spec,omitempty"`    // with full=true
}

// promptBinding is one settings block that binds a prompt (PromptBinding).
type promptBinding struct {
	Kind    core.Kind `json:"kind"`
	Name    string    `json:"name"`
	Variant string    `json:"variant,omitempty"`
	Label   string    `json:"label,omitempty"`
	Version int64     `json:"version,omitempty"`
}

// promptVersionDetail is the answer of GET /admin/v1/prompts/{name} (PromptVersionDetail).
type promptVersionDetail struct {
	Name          string               `json:"name"`
	Version       int64                `json:"version"`
	NewestVersion int64                `json:"newest_version"`
	Spec          json.RawMessage      `json:"spec"`
	Labels        []string             `json:"labels"`
	Reason        string               `json:"reason"`
	Actor         string               `json:"actor"`
	ActorKind     string               `json:"actor_kind"`
	OnBehalfOf    string               `json:"on_behalf_of,omitempty"`
	ChangeID      int64                `json:"change_id"`
	CreatedAt     time.Time            `json:"created_at"`
	Resolved      *core.ResolvedPrompt `json:"resolved,omitempty"` // with resolve=true
}

// promptName reads {name}: a prompt name.
func promptName(r *http.Request) (string, error) {
	name := r.PathValue("name")
	if !core.ValidPromptName(name) {
		return "", fmt.Errorf("prompt name %q must be 1-256 characters: segments of a-z, 0-9, '.', '_' and '-', "+
			"each starting with a letter or digit, joined by '/', with no '..'", name)
	}
	return name, nil
}

// promptLabel reads {label}: a label a write may move.
func promptLabel(r *http.Request) (string, error) {
	label := r.PathValue("label")
	if !core.ValidPromptLabel(label) {
		return "", fmt.Errorf("%q is not a label name: 1-64 characters of a-z, 0-9, _ and -, not latest and not v and digits", label)
	}
	return label, nil
}

// readLabels reads the live prompt_labels object of name: its labels and its version. None is an empty map and
// version 0.
func (a *API) readLabels(ctx context.Context, project, name string) (map[string]int64, int64, error) {
	obj, err := a.p.Store.GetObject(ctx, project, core.KindPromptLabels, name)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return map[string]int64{}, 0, nil
	case err != nil:
		return nil, 0, err
	}
	var spec core.PromptLabelsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return nil, 0, fmt.Errorf("prompt_labels %s does not decode: %w", name, err)
	}
	if spec.Labels == nil {
		spec.Labels = map[string]int64{}
	}
	return spec.Labels, obj.Version, nil
}

// queryBool reads a boolean query parameter; absent is false.
func queryBool(r *http.Request, key string) (bool, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", key)
	}
	return b, nil
}

// listPrompts serves GET /admin/v1/prompts: one summary per live prompt, filtered by prefix, label, tag and q.
func (a *API) listPrompts(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	full, err := queryBool(r, "full")
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	prefix, label, tag, text := q.Get("prefix"), q.Get("label"), q.Get("tag"), strings.ToLower(q.Get("q"))

	objs, err := a.p.Store.ListObjects(ctx, project, core.KindPrompt)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	labelObjs, err := a.p.Store.ListObjects(ctx, project, core.KindPromptLabels)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	labels := map[string]map[string]int64{}
	for _, o := range labelObjs {
		if o.Deleted {
			continue
		}
		var spec core.PromptLabelsSpec
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			a.writeStoreError(w, FormatAdmin, fmt.Errorf("prompt_labels %s does not decode: %w", o.Name, err))
			return
		}
		labels[o.Name] = spec.Labels
	}
	bindings, err := prompts.Bindings(ctx, a.p.Store, project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}

	out := []promptSummary{}
	for _, o := range objs {
		if o.Deleted {
			continue
		}
		var spec core.PromptSpec
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			a.writeStoreError(w, FormatAdmin, fmt.Errorf("prompt %s does not decode: %w", o.Name, err))
			return
		}
		s := promptSummary{Name: o.Name, Type: spec.Type, NewestVersion: o.Version, Labels: labels[o.Name], Tags: spec.Tags,
			Description: spec.Description, UpdatedAt: o.UpdatedAt, UpdatedBy: o.UpdatedBy, Bindings: []promptBinding{}}
		if s.Labels == nil {
			s.Labels = map[string]int64{}
		}
		_, hasLabel := s.Labels[label]
		switch {
		case prefix != "" && !strings.HasPrefix(o.Name, prefix),
			label != "" && label != core.LatestLabel && !hasLabel,
			tag != "" && !slices.Contains(spec.Tags, tag),
			text != "" && !strings.Contains(strings.ToLower(o.Name), text) && !strings.Contains(strings.ToLower(spec.Description), text):
			continue
		}
		for _, b := range bindings {
			if b.Ref.Name == o.Name {
				s.Bindings = append(s.Bindings, promptBinding{Kind: b.Kind, Name: b.Name, Variant: b.Variant, Label: b.Ref.Label,
					Version: b.Ref.Version})
			}
		}
		if full {
			s.Version, s.Spec = o.Version, o.Spec
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(x, y promptSummary) int { return strings.Compare(x.Name, y.Name) })

	if full && label != "" && label != core.LatestLabel {
		// The label's version, read for every kept prompt in one call.
		refs := make([]core.ObjectVersionRef, 0, len(out))
		for _, s := range out {
			refs = append(refs, core.ObjectVersionRef{Name: s.Name, Version: s.Labels[label]})
		}
		changes, err := a.p.Store.GetObjectVersions(ctx, project, core.KindPrompt, refs)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		found := map[core.ObjectVersionRef]json.RawMessage{}
		for _, c := range changes {
			found[core.ObjectVersionRef{Name: c.Name, Version: c.Version}] = c.After
		}
		for i, s := range out {
			v := s.Labels[label]
			out[i].Version, out[i].Spec = v, found[core.ObjectVersionRef{Name: s.Name, Version: v}]
			if out[i].Spec == nil {
				out[i].Version = 0 // a version the store no longer returns: no spec to show
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"prompts": out})
}

// getPrompt serves GET /admin/v1/prompts/{name}: one version (version, label's, or the newest) with the change that
// wrote it and the labels that name it.
func (a *API) getPrompt(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	name, err := promptName(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var version int64
	if s := q.Get("version"); s != "" {
		if version, err = strconv.ParseInt(s, 10, 64); err != nil || version < 1 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "version must be a whole number, 1 or more")
			return
		}
	}
	label := q.Get("label")
	if version > 0 && label != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "give version or label, not both")
		return
	}
	if label != "" && label != core.LatestLabel && !core.ValidPromptLabel(label) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("%q is not a label name", label))
		return
	}
	resolve, err := queryBool(r, "resolve")
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}

	obj, err := a.p.Store.GetObject(ctx, project, core.KindPrompt, name)
	if errors.Is(err, core.ErrNotFound) || err == nil && obj.Deleted {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s does not exist", name))
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	labels, _, err := a.readLabels(ctx, project, name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	switch {
	case version > 0:
	case label != "" && label != core.LatestLabel:
		v, ok := labels[label]
		if !ok {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s has no label %s", name, label))
			return
		}
		version = v
	default:
		version = obj.Version
	}
	changes, err := a.p.Store.GetObjectVersions(ctx, project, core.KindPrompt, []core.ObjectVersionRef{{Name: name, Version: version}})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(changes) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s has no version %d", name, version))
		return
	}
	c := changes[0]
	d := promptVersionDetail{Name: name, Version: version, NewestVersion: obj.Version, Spec: c.After, Labels: []string{},
		Reason: c.Reason, Actor: c.Actor, ActorKind: c.ActorKind, OnBehalfOf: c.OnBehalfOf, ChangeID: c.ID, CreatedAt: c.CreatedAt}
	for _, l := range slices.Sorted(maps.Keys(labels)) {
		if labels[l] == version {
			d.Labels = append(d.Labels, l)
		}
	}
	if resolve {
		if d.Resolved, err = prompts.Load(ctx, a.p.Store, project, core.PromptRef{Name: name, Version: version}); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, d)
}

// setPromptLabel serves PUT /admin/v1/prompts/{name}/labels/{label}: it moves the label to a version, a write of the
// prompt's whole prompt_labels object. A protected label runs the checks first, for every caller.
func (a *API) setPromptLabel(w http.ResponseWriter, r *http.Request) {
	in, ok := a.promptLabelWrite(w, r)
	if !ok {
		return
	}
	var body struct {
		Version *int64 `json:"version"`
		Force   bool   `json:"force"`
	}
	if err := readJSON(w, r, 4<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.Version == nil || *body.Version < 1 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "version is required: a version of 1 or more")
		return
	}
	if body.Force && !RoleAtLeast(principal(r).Role, core.RoleAdmin) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "force needs the admin role")
		return
	}
	ctx, label, version := r.Context(), r.PathValue("label"), *body.Version
	var warnings []core.CheckResult
	protected, err := prompts.Protected(ctx, a.p.Store, in.Project, label)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if protected {
		results, err := prompts.CheckMove(ctx, a.p.Store, in.Project, in.Name, label, version)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		for _, c := range results {
			switch {
			case c.OK:
			case c.Advisory:
				warnings = append(warnings, c)
			case !body.Force:
				a.writeStoreError(w, FormatAdmin, &core.CheckError{Checks: results})
				return
			}
		}
	}
	labels, read, err := a.readLabels(ctx, in.Project, in.Name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	labels[label] = version
	if in.Spec, err = json.Marshal(core.PromptLabelsSpec{Labels: labels}); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	in.ExpectedVersion = &read
	a.writeLabels(w, r, in, label, version, warnings)
}

// deletePromptLabel serves DELETE /admin/v1/prompts/{name}/labels/{label}. Removing the last label deletes the
// prompt_labels object.
func (a *API) deletePromptLabel(w http.ResponseWriter, r *http.Request) {
	in, ok := a.promptLabelWrite(w, r)
	if !ok {
		return
	}
	label := r.PathValue("label")
	labels, read, err := a.readLabels(r.Context(), in.Project, in.Name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if _, ok := labels[label]; !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s has no label %s", in.Name, label))
		return
	}
	delete(labels, label)
	if len(labels) == 0 {
		in.Delete = true
	} else if in.Spec, err = json.Marshal(core.PromptLabelsSpec{Labels: labels}); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	in.ExpectedVersion = &read
	a.writeObject(w, r, in)
}

// promptLabelWrite reads what the two label routes share: the audit headers, the name and the label. It builds the
// write of the prompt_labels object as objectWrite does, and answers the error itself and returns false on a bad
// request.
func (a *API) promptLabelWrite(w http.ResponseWriter, r *http.Request) (core.PutObject, bool) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err == nil {
		_, err = promptName(r)
	}
	if err == nil {
		_, err = promptLabel(r)
	}
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return core.PutObject{}, false
	}
	p := principal(r)
	return core.PutObject{Project: p.Project, Kind: core.KindPromptLabels, Name: r.PathValue("name"), Reason: reason,
		Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun}, true
}

// writeLabels is writeObject for the label route. Its no_change answer says "<label> already names v<N>", and its
// 200 answer also carries the failed advisory results of the move in warnings, omitted when none (PromptLabelResult).
func (a *API) writeLabels(w http.ResponseWriter, r *http.Request, in core.PutObject, label string, version int64, warnings []core.CheckResult) {
	if _, ok := a.checkAdmin(w, r, in); !ok {
		return
	}
	obj, ch, err := a.p.Store.Put(r.Context(), in)
	if errors.Is(err, core.ErrNoChange) {
		writeJSON(w, http.StatusOK, struct {
			Error   errorDetail  `json:"error"`
			Changed bool         `json:"changed"`
			Object  *core.Object `json:"object"`
		}{errorDetail{Code: "no_change", Message: fmt.Sprintf("%s already names v%d", label, version)}, false, obj})
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !in.DryRun {
		a.refresh(r, in.Project)
	}
	writeJSON(w, http.StatusOK, struct {
		Object   *core.Object       `json:"object"`
		Change   *core.Change       `json:"change"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{obj, ch, warnings})
}

// bindPrompt serves PUT /admin/v1/operations/{name}/prompt: it binds a prompt to the operation or one of its variants,
// or unbinds it (prompt null), a write of the whole operation read on the server.
func (a *API) bindPrompt(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Variant         string          `json:"variant"`
		Prompt          json.RawMessage `json:"prompt"`
		ExpectedVersion *int64          `json:"expected_version"`
	}
	if err := readJSON(w, r, 4<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if len(body.Prompt) == 0 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "prompt is required: a prompt reference, or null to unbind")
		return
	}
	var ref *core.PromptRef
	if string(body.Prompt) != "null" {
		dec := json.NewDecoder(bytes.NewReader(body.Prompt))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ref); err != nil || ref == nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("prompt is not a prompt reference: %v", err))
			return
		}
	}

	ctx, p, name := r.Context(), principal(r), r.PathValue("name")
	obj, err := a.p.Store.GetObject(ctx, p.Project, core.KindOperation, name)
	if errors.Is(err, core.ErrNotFound) || err == nil && obj.Deleted {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("operation %s does not exist", name))
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var spec core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		a.writeStoreError(w, FormatAdmin, fmt.Errorf("operation %s does not decode: %w", name, err))
		return
	}
	if ref != nil && spec.Type != core.TypeChat {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("only a chat operation takes a prompt: operation %s is %s", name, spec.Type))
		return
	}
	if body.Variant == "" {
		spec.Settings.Prompt = ref
	} else {
		i := slices.IndexFunc(spec.Variants, func(v core.Variant) bool { return v.Name == body.Variant })
		if i < 0 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("operation %s has no variant %s", name, body.Variant))
			return
		}
		spec.Variants[i].Settings.Prompt = ref
	}
	in := core.PutObject{Project: p.Project, Kind: core.KindOperation, Name: name, Reason: reason,
		Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun,
		ExpectedVersion: body.ExpectedVersion}
	if in.ExpectedVersion == nil {
		in.ExpectedVersion = &obj.Version
	}
	if in.Spec, err = json.Marshal(spec); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.writeObject(w, r, in)
}
