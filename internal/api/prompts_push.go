// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/textdiff"
)

// maxPushPrompts is the most prompts one push may hold.
const maxPushPrompts = 1000

// pushBody is the body of POST /admin/v1/prompts/push (PushPromptsRequest).
type pushBody struct {
	Prompts     []pushPrompt `json:"prompts"`
	PrunePrefix string       `json:"prune_prefix,omitempty"` // ends with "/"
	Force       bool         `json:"force,omitempty"`
}

// pushPrompt is one prompt of a push (PushPrompt).
type pushPrompt struct {
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec"`
	BaseVersion int64           `json:"base_version,omitempty"` // the version the file was pulled at; 0 when absent
	Labels      []string        `json:"labels,omitempty"`       // labels to move to the version this push leaves
	OriginAt    *time.Time      `json:"origin_at,omitempty"`    // when this version was first made, elsewhere (admin only)
	OriginBy    string          `json:"origin_by,omitempty"`    // who first made it; needs origin_at
}

// pushResult is what a push did to one prompt (PushPromptResult).
type pushResult struct {
	Name        string   `json:"name"`
	Status      string   `json:"status"`                 // created | updated | unchanged | deleted
	Version     int64    `json:"version,omitempty"`      // the version after the push; 0 for deleted
	BaseVersion int64    `json:"base_version,omitempty"` // as pushed
	Labels      []string `json:"labels,omitempty"`       // the labels this push moves to Version
	Diff        string   `json:"diff,omitempty"`         // dry run only
}

// pushState is what the push read of one pushed prompt.
type pushState struct {
	live    bool
	version int64           // the live version; 0 when not live
	spec    json.RawMessage // the live spec; nil when not live
	labels  map[string]int64
	lv      int64           // the version of the live prompt_labels object; 0 when none
	lspec   json.RawMessage // its spec; nil when none
}

// pushPrompts serves POST /admin/v1/prompts/push: it writes many prompts and their labels in one transaction,
// refuses a prompt that moved since the version its file was pulled at, and with prune_prefix deletes the live
// prompts under that prefix the body does not hold. Every write goes through the guarded store in one PutMany.
func (a *API) pushPrompts(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body pushBody
	if err := readJSON(w, r, 32<<20, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if err := checkPushBody(&body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	admin := RoleAtLeast(p.Role, core.RoleAdmin)
	if body.Force && !admin {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "force needs an admin key")
		return
	}
	// prompts: a key below change reached this route on a prompts grant (promptsGrantRoute).
	if !RoleAtLeast(p.Role, core.RoleChange) {
		if msg := promptsGrantPushRefusal(p, body); msg != "" {
			writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", msg)
			return
		}
	}
	for i := range body.Prompts {
		pp := &body.Prompts[i]
		pp.OriginBy = strings.TrimSpace(pp.OriginBy)
		if pp.OriginAt == nil && pp.OriginBy == "" {
			continue
		}
		if !admin {
			writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", originNeedsAdmin)
			return
		}
		if pp.OriginAt != nil {
			pp.OriginAt = originTime(*pp.OriginAt)
		}
		if err := checkOrigin(pp.OriginAt, pp.OriginBy, a.p.Clock.Now(), "origin_at", "origin_by"); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "prompt "+pp.Name+": "+err.Error())
			return
		}
	}
	ctx := r.Context()
	put := func(kind core.Kind, name string, expected int64) core.PutObject {
		return core.PutObject{Project: p.Project, Kind: kind, Name: name, Reason: reason, Actor: p.Name, ActorKind: p.Kind,
			ActorRole: p.Role, ActorGrants: p.Grants, OnBehalfOf: onBehalfOf, ExpectedVersion: &expected}
	}

	// Read: each pushed prompt and its labels as they are now.
	states := make([]pushState, len(body.Prompts))
	for i, pp := range body.Prompts {
		s := &states[i]
		switch obj, err := a.p.Store.GetObject(ctx, p.Project, core.KindPrompt, pp.Name); {
		case err == nil:
			s.live, s.version, s.spec = true, obj.Version, obj.Spec
		case !errors.Is(err, core.ErrNotFound):
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		switch obj, err := a.p.Store.GetObject(ctx, p.Project, core.KindPromptLabels, pp.Name); {
		case err == nil:
			var spec core.PromptLabelsSpec
			if err := json.Unmarshal(obj.Spec, &spec); err != nil {
				a.writeStoreError(w, FormatAdmin, fmt.Errorf("prompt_labels %s does not decode: %w", pp.Name, err))
				return
			}
			s.labels, s.lv, s.lspec = spec.Labels, obj.Version, obj.Spec
		case !errors.Is(err, core.ErrNotFound):
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if s.labels == nil {
			s.labels = map[string]int64{}
		}
	}

	// Plan: the prompt puts alone, as a dry run. A prompt with an object in the answer changes, and the object
	// holds its new version; one with none is unchanged. The plan skips the guard (prompts.Unchecked): without
	// this push's label moves the rules would read a state the push never leaves, such as an include of a
	// pushed prompt by a label the same push sets. The batch below goes through the guard whole.
	var plan []core.PutObject
	for i, pp := range body.Prompts {
		in := put(core.KindPrompt, pp.Name, states[i].version)
		in.Spec, in.DryRun = pp.Spec, true
		in.OriginAt, in.OriginBy = pp.OriginAt, pp.OriginBy
		plan = append(plan, in)
	}
	planned := map[string]core.Object{}
	if len(plan) > 0 {
		objs, _, err := a.p.Store.PutMany(prompts.Unchecked(ctx), plan)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		for _, o := range objs {
			planned[o.Name] = o
		}
	}

	// Conflicts: a changing prompt bobr moved past the file's version. None is written.
	var conflicts []string
	for i, pp := range body.Prompts {
		s := states[i]
		if _, changes := planned[pp.Name]; changes && s.live && pp.BaseVersion > 0 && pp.BaseVersion < s.version && !body.Force {
			conflicts = append(conflicts, fmt.Sprintf("prompt %s: the file was pulled at v%d and bobr has v%d; "+
				"pull, merge and push again, or push with --force (admin)", pp.Name, pp.BaseVersion, s.version))
		}
	}
	if len(conflicts) > 0 {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", strings.Join(conflicts, "; "))
		return
	}

	// Batch: the changing prompts as planned, the label moves, then the prune deletes.
	var batch []core.PutObject
	results := make([]pushResult, len(body.Prompts))
	type sides struct {
		kind          core.Kind
		name          string
		before, after json.RawMessage
	}
	var admins []sides // what NeedsAdmin reads below admin
	for i, pp := range body.Prompts {
		s := states[i]
		res := pushResult{Name: pp.Name, Status: "unchanged", Version: s.version, BaseVersion: pp.BaseVersion}
		after := s.spec
		if o, ok := planned[pp.Name]; ok {
			in := plan[i]
			in.DryRun = dryRun
			batch = append(batch, in)
			res.Version, after = o.Version, o.Spec
			res.Status = "updated"
			if !s.live {
				res.Status = "created"
			}
			admins = append(admins, sides{core.KindPrompt, pp.Name, s.spec, o.Spec})
		}
		labels := maps.Clone(s.labels)
		for _, l := range pp.Labels {
			if labels[l] != res.Version {
				labels[l] = res.Version
				res.Labels = append(res.Labels, l)
			}
		}
		if len(res.Labels) > 0 {
			in := put(core.KindPromptLabels, pp.Name, s.lv)
			in.DryRun = dryRun
			if in.Spec, err = json.Marshal(core.PromptLabelsSpec{Labels: labels}); err != nil {
				a.writeStoreError(w, FormatAdmin, err)
				return
			}
			batch = append(batch, in)
			admins = append(admins, sides{core.KindPromptLabels, pp.Name, s.lspec, in.Spec})
		}
		if dryRun {
			res.Diff = pushDiff(pp.Name, s.version, s.spec, after, "(pushed)")
		}
		results[i] = res
	}
	if body.PrunePrefix != "" {
		deletes, err := a.prunePuts(r, body, put)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		for _, d := range deletes {
			d.put.DryRun = dryRun
			batch = append(batch, d.put)
			admins = append(admins, sides{d.put.Kind, d.put.Name, d.before, nil})
			if d.put.Kind != core.KindPrompt {
				continue
			}
			res := pushResult{Name: d.put.Name, Status: "deleted"}
			if dryRun {
				res.Diff = pushDiff(d.put.Name, *d.put.ExpectedVersion, d.before, nil, "(deleted)")
			}
			results = append(results, res)
		}
	}
	if !admin {
		for _, s := range admins {
			if core.NeedsAdmin(s.kind, s.before, s.after) {
				writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", fmt.Sprintf("this change to %s %s needs the admin role", s.kind, s.name))
				return
			}
		}
	}

	changes := []core.Change{}
	var warnings []core.CheckResult
	if len(batch) > 0 {
		if _, changes, err = a.p.Store.PutMany(ctx, batch); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if !dryRun {
			warnings = a.refresh(r, p.Project)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Results  []pushResult       `json:"results"`
		Changes  []core.Change      `json:"changes"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{results, changes, warnings})
}

// checkPushBody checks a push before anything is read: the names, the specs, the labels and the prune prefix.
// It sorts each prompt's labels and drops repeats.
func checkPushBody(body *pushBody) error {
	if len(body.Prompts) == 0 && body.PrunePrefix == "" {
		return errors.New("nothing to push: send prompts, or a prune_prefix")
	}
	if len(body.Prompts) > maxPushPrompts {
		return fmt.Errorf("a push holds at most %d prompts, not %d", maxPushPrompts, len(body.Prompts))
	}
	if pre := body.PrunePrefix; pre != "" && (!strings.HasSuffix(pre, "/") || !core.ValidPromptName(strings.TrimSuffix(pre, "/"))) {
		return fmt.Errorf("prune_prefix %q must be a prompt name followed by /, like app/", pre)
	}
	seen := map[string]bool{}
	for i := range body.Prompts {
		pp := &body.Prompts[i]
		if !core.ValidObjectName(core.KindPrompt, pp.Name) {
			return fmt.Errorf("prompt name %q must be 1-256 characters: segments of a-z, 0-9, '.', '_' and '-', "+
				"each starting with a letter or digit, joined by '/', with no '..'", pp.Name)
		}
		if seen[pp.Name] {
			return fmt.Errorf("prompt %s is pushed twice", pp.Name)
		}
		seen[pp.Name] = true
		if len(pp.Spec) == 0 || string(pp.Spec) == "null" {
			return fmt.Errorf("prompt %s: spec is required", pp.Name)
		}
		if _, err := core.DecodeSpec(core.KindPrompt, pp.Spec); err != nil {
			return fmt.Errorf("prompt %s: %s", pp.Name, err.Error())
		}
		if pp.BaseVersion < 0 {
			return fmt.Errorf("prompt %s: base_version must be 0 or more", pp.Name)
		}
		for _, l := range pp.Labels {
			if !core.ValidPromptLabel(l) {
				return fmt.Errorf("prompt %s: %q is not a label a push may move: 1-64 characters of a-z, 0-9, _ and -, "+
					"not latest and not v and digits", pp.Name, l)
			}
		}
		slices.Sort(pp.Labels)
		pp.Labels = slices.Compact(pp.Labels)
	}
	return nil
}

// pruneDelete is one delete of a prune: the put, and the spec it deletes.
type pruneDelete struct {
	put    core.PutObject
	before json.RawMessage
}

// prunePuts returns the deletes of a prune: each live prompt under body.PrunePrefix that the body does not
// name, by name, each followed by the delete of its live prompt_labels object when it has one.
func (a *API) prunePuts(r *http.Request, body pushBody, put func(core.Kind, string, int64) core.PutObject) ([]pruneDelete, error) {
	ctx, project := r.Context(), principal(r).Project
	named := map[string]bool{}
	for _, pp := range body.Prompts {
		named[pp.Name] = true
	}
	objs, err := a.p.Store.ListObjects(ctx, project, core.KindPrompt)
	if err != nil {
		return nil, err
	}
	labelObjs, err := a.p.Store.ListObjects(ctx, project, core.KindPromptLabels)
	if err != nil {
		return nil, err
	}
	labels := map[string]core.Object{}
	for _, o := range labelObjs {
		if !o.Deleted {
			labels[o.Name] = o
		}
	}
	var out []pruneDelete
	for _, o := range objs {
		if o.Deleted || named[o.Name] || !strings.HasPrefix(o.Name, body.PrunePrefix) {
			continue
		}
		in := put(core.KindPrompt, o.Name, o.Version)
		in.Delete = true
		out = append(out, pruneDelete{in, o.Spec})
		if l, ok := labels[o.Name]; ok {
			in := put(core.KindPromptLabels, o.Name, l.Version)
			in.Delete = true
			out = append(out, pruneDelete{in, l.Spec})
		}
	}
	return out, nil
}

// pushDiff is the unified diff of one prompt from version (spec before, nil when it did not exist) to after (nil
// for a delete), "" when they are equal.
func pushDiff(name string, version int64, before, after json.RawMessage, to string) string {
	from := fmt.Sprintf("%s v%d", name, version)
	if before == nil {
		from = name + " (none)"
	}
	return textdiff.Unified(from, name+" "+to, promptDocument(before), promptDocument(after))
}

// promptDocument is a prompt spec as the push diff shows it: the indented JSON of the spec with text and
// messages left out (keys sorted), a line "---", then the body: the text, or the messages as indented JSON
// holding only their fields that are set. nil gives "".
func promptDocument(spec json.RawMessage) string {
	if len(spec) == 0 {
		return ""
	}
	var meta map[string]any
	var s core.PromptSpec
	if json.Unmarshal(spec, &meta) != nil || json.Unmarshal(spec, &s) != nil {
		return string(spec)
	}
	delete(meta, "text")
	delete(meta, "messages")
	head, _ := json.MarshalIndent(meta, "", "  ")
	text := s.Text
	if s.Type == "chat" {
		msgs := make([]map[string]string, 0, len(s.Messages))
		for _, m := range s.Messages {
			e := map[string]string{}
			for k, v := range map[string]string{"role": string(m.Role), "content": m.Content, "placeholder": m.Placeholder} {
				if v != "" {
					e[k] = v
				}
			}
			msgs = append(msgs, e)
		}
		b, _ := json.MarshalIndent(msgs, "", "  ")
		text = string(b) + "\n"
	}
	return string(head) + "\n---\n" + text
}
