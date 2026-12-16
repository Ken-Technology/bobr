// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
)

// renameKinds are the kinds the rename route takes. Later tasks append theirs.
var renameKinds = []core.Kind{core.KindOperation, core.KindModel, core.KindPrompt, core.KindGroup,
	core.KindVendor, core.KindBudget, core.KindAlert, core.KindRateLimit}

// budgetFieldOfKind is the budget scope field that holds names of each kind. A budget that counts that field by the
// renamed name gets a former name, so its calls before the rename keep counting.
var budgetFieldOfKind = map[core.Kind]string{core.KindOperation: "operation", core.KindModel: "model",
	core.KindGroup: "group", core.KindVendor: "vendor"}

// whereKeyOfKind is the call filter key whose values are names of each kind: an alert's where that names the
// renamed name by that key names the new one after the rename.
var whereKeyOfKind = map[core.Kind]string{core.KindOperation: "operation", core.KindModel: "model",
	core.KindGroup: "group", core.KindVendor: "vendor", core.KindPrompt: "prompt"}

// renameResult is the answer of POST /admin/v1/objects/{kind}/{name}/rename and POST /admin/v1/renames: the set
// (nil when only the object itself changed), the changes, the renames' own first, and the write's warnings.
type renameResult struct {
	ChangeSet *core.ChangeSet    `json:"change_set"`
	Changes   []core.Change      `json:"changes"`
	Warnings  []core.CheckResult `json:"warnings"`
}

// renameObject renames an object and every reference to it, as one change set:
// POST /admin/v1/objects/{kind}/{name}/rename. It writes as renameObjects does (applyRenames).
func (a *API) renameObject(w http.ResponseWriter, r *http.Request) {
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	kind, err := objectKind(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", err.Error())
		return
	}
	if !slices.Contains(renameKinds, kind) {
		invalid(notRenamable(kind))
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		invalid(err.Error())
		return
	}
	var body struct {
		To string `json:"to"`
	}
	if err := readJSON(w, r, 4096, &body); err != nil {
		invalid(err.Error())
		return
	}
	from, to := r.PathValue("name"), body.To
	if msg := renameRefusal(kind, from, to); msg != "" {
		invalid(msg)
		return
	}
	a.applyRenames(w, r, kind, []renamePair{{From: from, To: to}}, fmt.Sprintf("Rename %s %s to %s", kind, from, to),
		reason, onBehalfOf, dryRun)
}

// renamePair is one rename: the object's name now, and its new name.
type renamePair struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// maxRenames is the most renames one call of POST /admin/v1/renames takes.
const maxRenames = 200

// renameRefusal is why renaming the object of kind called from to to is refused before anything is read, as both
// rename routes say it; "" when it is not.
func renameRefusal(kind core.Kind, from, to string) string {
	switch {
	case to == "":
		return "to is required: the object's new name"
	case !core.ValidObjectName(kind, to):
		return objectNameRule(kind, to)
	case from == to:
		return fmt.Sprintf("%s %s is already named %s", kind, from, to)
	case kind == core.KindBudget && strings.HasPrefix(from, core.QuotaPrefix):
		return fmt.Sprintf("budget %s is a quota, named after its caller or tenant; it cannot be renamed", from)
	case kind == core.KindBudget && strings.HasPrefix(to, core.QuotaPrefix):
		return `budget names that start with "quota." are kept for quotas; pick another name`
	}
	return ""
}

// applyRenames plans the renames of kind, holds each write to the rule of a single write (checkAdmin), the renames'
// against the objects they move, and writes them as one change set titled title: the tail both rename routes share.
func (a *API) applyRenames(w http.ResponseWriter, r *http.Request, kind core.Kind, pairs []renamePair, title, reason,
	onBehalfOf string, dryRun bool) {
	p := principal(r)
	base := core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role,
		OnBehalfOf: onBehalfOf, DryRun: dryRun}
	puts, err := a.planRenames(r.Context(), p.Project, kind, pairs, base)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	for i := range puts {
		version, ok := a.checkAdmin(w, r, puts[i])
		if !ok {
			return
		}
		if !RoleAtLeast(p.Role, core.RoleAdmin) {
			puts[i].ExpectedVersion = &version // checkAdmin already answered conflict for any other expected version
		}
	}
	var warnings []core.CheckResult
	set, _, changes, err := core.PutSet(ab.CollectWarnings(r.Context(), &warnings), a.p.Store,
		core.ChangeSetInput{Title: title, Note: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, puts)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun && len(changes) > 0 {
		warnings = append(warnings, a.refresh(r, p.Project)...)
	}
	if changes == nil {
		changes = []core.Change{}
	}
	if warnings == nil {
		warnings = []core.CheckResult{}
	}
	writeJSON(w, http.StatusOK, renameResult{ChangeSet: set, Changes: changes, Warnings: warnings})
}

// notRenamable is the refusal of a rename of kind, which the route does not take.
func notRenamable(kind core.Kind) string {
	switch kind {
	case core.KindSettings:
		return "the settings object cannot be renamed"
	case core.KindPromptLabels:
		return "prompt labels are renamed with their prompt; rename the prompt"
	}
	words := strings.ReplaceAll(string(kind), "_", " ")
	if strings.ContainsRune("aeiou", rune(words[0])) {
		return "an " + words + " cannot be renamed yet"
	}
	return "a " + words + " cannot be renamed yet"
}

// objectNameRule is the message for a name of kind that core.ValidObjectName refuses, as the store words it.
func objectNameRule(kind core.Kind, name string) string {
	if kind == core.KindPrompt || kind == core.KindPromptLabels {
		return fmt.Sprintf("%s name %q must be 1-256 characters: segments of a-z, 0-9, '.', '_' and '-', "+
			"each starting with a letter or digit, joined by '/', with no '..'", kind, name)
	}
	return fmt.Sprintf("%s name %q must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit", kind, name)
}

// objectKey is one registry object, by kind and name.
type objectKey struct {
	Kind core.Kind
	Name string
}

// planRenames plans the writes of renaming, for each pair, the object of kind called From to To, each from base: the
// renames themselves (and, for a prompt, the rename of its labels), then one write per object whose spec names a
// renamed name, every such field rewritten (refs.Find), every budget that counts the renamed field by the new name
// given the former name, every bucket_limits entry of a budget or rate limit split by that field moved, and every alert
// whose where names the old name by the kind's filter key (whereKeyOfKind) naming the new one; for a prompt, its exact
// entry in the settings' prompts.locked too. Each rename is planned on the objects as the renames before it leave
// them, so an object several renames change gets one write with all of them; the pairs name no object twice and no
// new name another pair moves away from (the routes refuse both). Each write expects the version it was read at. The
// renames come first, in the pairs' order, then the rest by kind, then name.
func (a *API) planRenames(ctx context.Context, project string, kind core.Kind, pairs []renamePair, base core.PutObject) ([]core.PutObject, error) {
	objs, versions, err := a.loadObjects(ctx, project)
	if err != nil {
		return nil, err
	}
	changed := map[objectKey]bool{}
	set := func(k objectKey, spec json.RawMessage) { objs[k.Kind][k.Name], changed[k] = spec, true }
	var moved []objectKey
	newName := map[objectKey]string{}
	for _, pr := range pairs {
		from, to := pr.From, pr.To
		if _, ok := objs[kind][from]; !ok {
			return nil, core.Errorf(core.ErrNotFound, "%s %s does not exist", kind, from)
		}
		self := objectKey{kind, from}
		changed[self] = true
		for _, ref := range refs.Find(objs, kind, from) {
			k := objectKey{ref.Kind, ref.Name}
			spec, err := refs.Rewrite(objs[k.Kind][k.Name], ref.Path, to)
			if err != nil {
				return nil, fmt.Errorf("rewrite %s %s at %s: %w", ref.Kind, ref.Name, ref.Path, err)
			}
			set(k, spec)
		}
		if kind == core.KindPrompt { // a lock on the prompt by its exact name holds it under the new name too
			for name := range objs[core.KindSettings] {
				k := objectKey{core.KindSettings, name}
				spec, err := settingsWithLock(objs[k.Kind][k.Name], from, to)
				if err != nil {
					return nil, err
				}
				if spec != nil {
					set(k, spec)
				}
			}
		}
		if field, ok := budgetFieldOfKind[kind]; ok {
			for _, name := range slices.Sorted(maps.Keys(objs[core.KindBudget])) {
				k := objectKey{core.KindBudget, name}
				spec, counts, err := budgetWithFormerName(objs[k.Kind][k.Name], field, from, to)
				if err != nil {
					return nil, err
				}
				if counts {
					set(k, spec)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(objs[core.KindRateLimit])) {
				k := objectKey{core.KindRateLimit, name}
				spec, bucket, err := rateLimitWithBucket(objs[k.Kind][k.Name], field, from, to)
				if err != nil {
					return nil, err
				}
				if bucket {
					set(k, spec)
				}
			}
		}
		if key, ok := whereKeyOfKind[kind]; ok {
			for _, name := range slices.Sorted(maps.Keys(objs[core.KindAlert])) {
				k := objectKey{core.KindAlert, name}
				spec, where, err := alertWithWhere(objs[k.Kind][k.Name], key, from, to)
				if err != nil {
					return nil, err
				}
				if where {
					set(k, spec)
				}
			}
		}
		moved, newName[self] = append(moved, self), to
		if _, ok := objs[core.KindPromptLabels][from]; ok && kind == core.KindPrompt {
			k := objectKey{core.KindPromptLabels, from} // a prompt's labels are an object of its name
			moved, newName[k] = append(moved, k), to
		}
	}

	put := func(k objectKey) core.PutObject {
		in, v := base, versions[k]
		in.Kind, in.Name, in.Spec, in.ExpectedVersion = k.Kind, k.Name, objs[k.Kind][k.Name], &v
		return in
	}
	var puts []core.PutObject
	for _, k := range moved {
		in := put(k)
		in.Name, in.RenameFrom = newName[k], k.Name
		puts = append(puts, in)
	}
	keys := slices.SortedFunc(maps.Keys(changed), func(x, y objectKey) int {
		return cmp.Or(cmp.Compare(x.Kind, y.Kind), cmp.Compare(x.Name, y.Name))
	})
	for _, k := range keys {
		if !slices.Contains(moved, k) {
			puts = append(puts, put(k))
		}
	}
	return puts, nil
}

// loadObjects reads every live object of project, as refs.Load does, with the version of each.
func (a *API) loadObjects(ctx context.Context, project string) (refs.Objects, map[objectKey]int64, error) {
	objs, versions := refs.Objects{}, map[objectKey]int64{}
	for _, kind := range core.AllKinds {
		list, err := a.p.Store.ListObjects(ctx, project, kind)
		if err != nil {
			return nil, nil, err
		}
		for _, o := range list {
			if objs[kind] == nil {
				objs[kind] = map[string]json.RawMessage{}
			}
			objs[kind][o.Name], versions[objectKey{kind, o.Name}] = o.Spec, o.Version
		}
	}
	return objs, versions, nil
}

// budgetWithFormerName is a budget spec with from recorded as a former name of to in field, when the budget counts
// field's value to (core.BudgetSpec.Counts). counts is false, and spec as it was, when it does not. A spec that does
// not decode counts nothing: the store refuses its own writes.
func budgetWithFormerName(spec json.RawMessage, field, from, to string) (json.RawMessage, bool, error) {
	v, err := core.DecodeSpec(core.KindBudget, spec)
	if err != nil {
		return spec, false, nil
	}
	b, ok := v.(*core.BudgetSpec)
	if !ok || !b.Counts(field, to) {
		return spec, false, nil
	}
	b.AddFormerName(field, from, to)
	moveBucketLimit(b.BucketLimits, b.SplitBy, field, from, to)
	out, err := json.Marshal(b)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// alertWithWhere is an alert spec whose where names to wherever it named from as a value of key
// (analytics.RewriteWhere). changed is false, and spec as it was, when it names no such value. A where that does not
// parse is left as it is, for its owner to fix: the alert works as it did before the rename.
func alertWithWhere(spec json.RawMessage, key, from, to string) (json.RawMessage, bool, error) {
	var a struct {
		Where string `json:"where"`
	}
	if json.Unmarshal(spec, &a) != nil || a.Where == "" {
		return spec, false, nil
	}
	where, changed, err := analytics.RewriteWhere(a.Where, key, from, to)
	if err != nil || !changed {
		return spec, false, nil
	}
	out, err := refs.Rewrite(spec, "/where", where)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// settingsWithLock is a settings spec whose prompts.locked entry from, an exact prompt name, reads to; nil when it
// has no such entry, or already locks to. A prefix entry, ending in "/", names no one prompt and stays as it is.
func settingsWithLock(spec json.RawMessage, from, to string) (json.RawMessage, error) {
	var s struct {
		Prompts struct {
			Locked []string `json:"locked"`
		} `json:"prompts"`
	}
	if json.Unmarshal(spec, &s) != nil || slices.Contains(s.Prompts.Locked, to) {
		return nil, nil
	}
	i := slices.Index(s.Prompts.Locked, from)
	if i < 0 {
		return nil, nil
	}
	return refs.Rewrite(spec, "/prompts/locked/"+strconv.Itoa(i), to)
}

// rateLimitWithBucket is a rate limit spec with its bucket_limits entry for from moved to to, when it splits by
// field's dimension (moveBucketLimit). moved is false, and spec as it was, when there is no such entry.
func rateLimitWithBucket(spec json.RawMessage, field, from, to string) (json.RawMessage, bool, error) {
	v, err := core.DecodeSpec(core.KindRateLimit, spec)
	if err != nil {
		return spec, false, nil
	}
	rl, ok := v.(*core.RateLimitSpec)
	if !ok || !moveBucketLimit(rl.BucketLimits, rl.SplitBy, field, from, to) {
		return spec, false, nil
	}
	out, err := json.Marshal(rl)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// moveBucketLimit moves limits[from] to limits[to] when splitBy is exactly field's dimension: a bucket_limits key is
// the bare value of that dimension, and the renamed object's calls fall in the bucket of to. It reports whether it
// moved an entry.
func moveBucketLimit[V any](limits map[string]V, splitBy []core.BudgetDim, field, from, to string) bool {
	if len(splitBy) != 1 || splitBy[0].FieldOf() != field {
		return false
	}
	v, ok := limits[from]
	if !ok {
		return false
	}
	delete(limits, from)
	limits[to] = v
	return true
}
