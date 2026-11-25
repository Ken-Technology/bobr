// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkAllKey marks a context whose write CheckMove sends: the guard runs the checks for every label move of the
// batch, whatever the role and protection, puts the results in the mark and refuses nothing for a failed check.
type checkAllKey struct{}

// checkAll is the mark: the results of every check the guard ran for CheckMove's write. ran holds each guard and
// project whose results are in: a guard inside another runs on the outer guard's dry run and again on its write,
// and adds its results once.
type checkAll struct {
	results []core.CheckResult
	ran     map[checkRun]bool
}

// checkRun is one guard's checks on one project, for checkAll.ran.
type checkRun struct {
	guard   *store
	project string
}

// guard checks a batch and returns the batch to write: the same puts in the same order, each that had no
// ExpectedVersion pinned to the version the check read.
//
// It runs the batch as a dry run on the store beneath it (the store's own rules answer there first), builds each
// project's state after the whole batch, runs the rules (rules.go), runs the checks on each protected-label move
// by a caller below admin that is not a revert, and pins every put. A write that lands between the check and the
// write then fails with a version conflict instead of slipping past the check.
func (w *store) guard(ctx context.Context, puts []core.PutObject) ([]core.PutObject, error) {
	changes, err := w.dryRun(ctx, puts)
	if err != nil {
		return nil, err
	}
	mark, _ := ctx.Value(checkAllKey{}).(*checkAll)
	out := slices.Clone(puts)
	var projects []string
	for _, p := range puts {
		if !slices.Contains(projects, p.Project) {
			projects = append(projects, p.Project)
		}
	}
	for _, project := range projects {
		b := &batch{project: project, marked: mark != nil}
		for _, p := range puts {
			if p.Project == project {
				b.puts = append(b.puts, p)
			}
		}
		for _, c := range changes {
			if c.Project == project {
				b.changes = append(b.changes, c)
			}
		}
		b.after, err = loadState(ctx, w.Store, project, func(objs map[core.Kind]map[string]core.Object) {
			b.before = make(map[core.Kind]map[string]core.Object, len(objs))
			for kind, m := range objs {
				b.before[kind] = maps.Clone(m)
			}
			for _, c := range b.changes {
				m, ok := objs[c.Kind]
				switch {
				case !ok: // a kind the state does not hold
				case absent(c.After):
					delete(m, c.Name)
				default:
					m[c.Name] = core.Object{Project: project, Kind: c.Kind, Name: c.Name, Version: c.Version, Spec: c.After}
				}
			}
		})
		if err != nil {
			return nil, err
		}
		if err := b.rules(); err != nil {
			return nil, err
		}
		if err := w.runChecks(ctx, b, mark); err != nil {
			return nil, err
		}
		for i, p := range out {
			if p.Project != project || p.ExpectedVersion != nil {
				continue
			}
			v, err := w.startVersion(ctx, b, p)
			if err != nil {
				return nil, err
			}
			out[i].ExpectedVersion = &v
		}
	}
	return out, nil
}

// dryRun runs puts as a dry run on the store beneath and returns the changes they would make. One put goes
// through Put, so its errors read exactly as an unguarded write's; an unchanged put makes no change.
func (w *store) dryRun(ctx context.Context, puts []core.PutObject) ([]core.Change, error) {
	dry := slices.Clone(puts)
	for i := range dry {
		dry[i].DryRun = true
	}
	if len(dry) != 1 {
		_, changes, err := w.Store.PutMany(ctx, dry)
		return changes, err
	}
	_, ch, err := w.Store.Put(ctx, dry[0])
	switch {
	case errors.Is(err, core.ErrNoChange) || err == nil && ch == nil:
		return nil, nil
	case err != nil:
		return nil, err
	}
	return []core.Change{*ch}, nil
}

// runChecks runs the checks on the batch's label moves. With CheckMove's mark it runs them on every move and
// keeps every result in the mark. Otherwise it runs them on each move of a protected label by a caller below
// admin that is not a revert, and refuses a move with a failed result that is not advisory, listing every result.
func (w *store) runChecks(ctx context.Context, b *batch, mark *checkAll) error {
	if mark != nil {
		run := checkRun{guard: w, project: b.project}
		if mark.ran[run] {
			return nil
		}
		if mark.ran == nil {
			mark.ran = map[checkRun]bool{}
		}
		mark.ran[run] = true
	}
	for _, m := range b.moves() {
		if mark == nil && (!protected(b.after.settings, m.label) || m.put.ActorRole == core.RoleAdmin || m.put.RevertOf != nil) {
			continue
		}
		in := MoveInput{Project: b.project, Name: m.name, Label: m.label, From: m.from, To: m.to,
			Read: b.after.readVersion, Operations: b.after.operationsUsing(m.name, m.label)}
		results := make([]core.CheckResult, 0, len(w.checks))
		failed := false
		for _, check := range w.checks {
			r := check(ctx, in)
			results = append(results, r)
			failed = failed || !r.OK && !r.Advisory
		}
		if mark != nil {
			mark.results = append(mark.results, results...)
			continue
		}
		if failed {
			w.log.Info("prompt label move refused by a check", "project", b.project, "prompt", m.name, "label", m.label,
				"from", m.from, "to", m.to)
			return &core.CheckError{Checks: results}
		}
	}
	return nil
}

// startVersion is the version put's object had when the dry run read it: the version before its change, 0 for an
// object that was not live. A put the batch leaves as it was gets its live version, and is a version conflict when
// its object no longer holds its spec: a write landed between the dry run and the state read, so writing the put
// would make a change no rule saw.
func (w *store) startVersion(ctx context.Context, b *batch, p core.PutObject) (int64, error) {
	if c := b.change(p.Kind, p.Name); c != nil {
		if absent(c.Before) {
			return 0, nil // a create, or a re-create after a delete: the store wants 0 for an object that is not live
		}
		return c.Version - 1, nil
	}
	cur, ok := b.before[p.Kind][p.Name]
	if _, held := b.before[p.Kind]; !held {
		obj, err := w.Store.GetObject(ctx, p.Project, p.Kind, p.Name)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return 0, err
		}
		if ok = err == nil; ok {
			cur = *obj
		}
	}
	if !ok || !sameSpec(p.Kind, p.Spec, cur.Spec) {
		return 0, core.Errorf(core.ErrVersionConflict, "%s %s changed while this write was checked; send it again", p.Kind, p.Name)
	}
	return cur.Version, nil
}

// sameSpec reports whether spec, decoded for kind and marshaled again as the store stores it, equals stored as JSON.
func sameSpec(kind core.Kind, spec, stored json.RawMessage) bool {
	v, err := core.DecodeSpec(kind, spec)
	if err != nil {
		return false
	}
	canon, err := json.Marshal(v)
	if err != nil {
		return false
	}
	var x, y any
	return json.Unmarshal(canon, &x) == nil && json.Unmarshal(stored, &y) == nil && reflect.DeepEqual(x, y)
}

// readVersion reads one version of prompt name in the state: its spec and the prompt the snapshot would serve.
// It is MoveInput.Read.
func (s *state) readVersion(ctx context.Context, name string, version int64) (core.PromptSpec, *core.ResolvedPrompt, error) {
	if err := s.read(ctx, []core.PromptVersionRef{{Name: name, Version: version}}); err != nil {
		return core.PromptSpec{}, nil, err
	}
	spec, v, err := s.lookup(core.PromptRef{Name: name, Version: version})
	if err != nil {
		return core.PromptSpec{}, nil, err
	}
	rp, err := s.resolve(name, v, spec)
	if err != nil {
		return core.PromptSpec{}, nil, err
	}
	return spec, rp, nil
}

// CheckMove runs the configured checks on moving label of prompt name to version, through st, writing nothing. It
// sends a dry-run write of the labels through st with a mark the guard finds however many wrappers sit outside
// it; the guard runs every check on the move, whatever the role and protection, and refuses nothing for a failed
// check. Every other rule still answers: a label on a version that does not exist is ErrInvalid. A label already
// on version gives no results.
func CheckMove(ctx context.Context, st core.Store, project, name, label string, version int64) ([]core.CheckResult, error) {
	labels := map[string]int64{}
	var expected int64
	obj, err := st.GetObject(ctx, project, core.KindPromptLabels, name)
	switch {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return nil, err
	default:
		spec, ok := decode[core.PromptLabelsSpec](core.KindPromptLabels, obj.Spec)
		if !ok {
			return nil, core.Errorf(core.ErrUnreadable, "prompt_labels %s does not decode", name)
		}
		if spec.Labels != nil {
			labels = maps.Clone(spec.Labels)
		}
		expected = obj.Version
	}
	if v, ok := labels[label]; ok && v == version {
		return nil, nil
	}
	labels[label] = version
	spec, err := json.Marshal(core.PromptLabelsSpec{Labels: labels})
	if err != nil {
		return nil, err
	}
	mark := &checkAll{}
	_, _, err = st.Put(context.WithValue(ctx, checkAllKey{}, mark), core.PutObject{Project: project, Kind: core.KindPromptLabels,
		Name: name, Spec: spec, Reason: "check", Actor: "check", ActorKind: "system", ActorRole: core.RoleRead,
		ExpectedVersion: &expected, DryRun: true})
	if err != nil && !errors.Is(err, core.ErrNoChange) {
		return nil, err
	}
	return mark.results, nil
}
