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

// checkAllKey marks a context whose dry run CheckMove sends: the guard runs the checks for every label move of the
// batch, whatever the role and protection, puts the results in the mark and refuses nothing for a failed check. A
// batch with a put that writes is guarded as always, mark or not.
type checkAllKey struct{}

// checkAll is the mark: the results of every check the guard ran for CheckMove's dry run. ran holds each guard and
// project whose results are in, so each adds its results once.
type checkAll struct {
	results []core.CheckResult
	ran     map[checkRun]bool
}

// checkRun is one guard's checks on one project, for checkAll.ran.
type checkRun struct {
	guard   *store
	project string
}

// guard checks a batch and pins it in place: each put that had no ExpectedVersion gets the version the check read.
// It returns the store beneath's answer to its dry run, which a batch of dry runs answers with.
//
// It runs the batch as a dry run on the store beneath it (the store's own rules answer there first), builds each
// project's state after the whole batch, runs the rules (rules.go), runs the checks on each protected-label move
// by a caller below admin that is not a revert, and pins every put. A write that lands between the check and the
// write then fails with a version conflict instead of slipping past the check.
func (w *store) guard(ctx context.Context, puts []core.PutObject) (*dryAnswer, error) {
	dryCtx := ctx
	if !dryRunOnly(puts) {
		// The write that follows runs the store's checks again and answers their warnings, so the dry run's go
		// nowhere: each warning is answered once.
		dryCtx = core.CollectWarnings(ctx, new([]core.CheckResult))
	}
	dry, err := w.dryRun(dryCtx, puts)
	if err != nil {
		return nil, err
	}
	mark, _ := ctx.Value(checkAllKey{}).(*checkAll)
	if !dryRunOnly(puts) {
		mark = nil
	}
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
		history := renamedHistory{Store: w.Store, from: map[string]string{}}
		for _, c := range dry.changes {
			if c.Project == project {
				b.changes = append(b.changes, c)
				if c.Kind == core.KindPrompt && c.RenamedFrom != "" {
					history.from[c.Name] = c.RenamedFrom
				}
			}
		}
		b.after, err = loadState(ctx, history, project, func(objs map[core.Kind]map[string]core.Object) {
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
					delete(m, c.RenamedFrom) // a rename leaves its old name; "" when it is none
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
		for i, p := range puts {
			if p.Project != project || p.ExpectedVersion != nil {
				continue
			}
			v, err := w.startVersion(ctx, b, p)
			if err != nil {
				return nil, err
			}
			puts[i].ExpectedVersion = &v
		}
	}
	return dry, nil
}

// renamedHistory is the store the guard reads a batch's state through. A prompt the batch renames keeps its versions
// under its old name until the store writes the rename and relabels them, so a read of a version of its new name
// reads the old name's.
type renamedHistory struct {
	core.Store
	from map[string]string // the new name of each prompt the batch renames -> its name before the batch
}

// GetObjectVersions reads refs, each version of a renamed prompt under its old name, and answers them under the
// names they were asked by.
func (h renamedHistory) GetObjectVersions(ctx context.Context, project string, kind core.Kind, refs []core.ObjectVersionRef) ([]core.Change, error) {
	if kind != core.KindPrompt || len(h.from) == 0 {
		return h.Store.GetObjectVersions(ctx, project, kind, refs)
	}
	asked, to := slices.Clone(refs), map[string]string{}
	for i, r := range asked {
		if old, ok := h.from[r.Name]; ok {
			asked[i].Name, to[old] = old, r.Name
		}
	}
	changes, err := h.Store.GetObjectVersions(ctx, project, kind, asked)
	for i := range changes {
		if cur, ok := to[changes[i].Name]; ok {
			changes[i].Name = cur
		}
	}
	return changes, err
}

// dryAnswer is the store beneath's answer to the guard's dry run.
type dryAnswer struct {
	objs    []core.Object
	changes []core.Change // the changes the batch would make; an unchanged put makes none
	err     error         // Put's core.ErrNoChange, for a batch of one put that changes nothing
}

// put is the answer as Put gives it, for a batch of one put.
func (a *dryAnswer) put() (*core.Object, *core.Change, error) {
	var obj *core.Object
	var ch *core.Change
	if len(a.objs) > 0 {
		obj = &a.objs[0]
	}
	if len(a.changes) > 0 {
		ch = &a.changes[0]
	}
	return obj, ch, a.err
}

// putMany is the answer as PutMany gives it: an unchanged put is skipped, not an error.
func (a *dryAnswer) putMany() ([]core.Object, []core.Change, error) {
	if len(a.changes) == 0 {
		return []core.Object{}, []core.Change{}, nil
	}
	return a.objs, a.changes, nil
}

// dryRun runs puts as a dry run on the store beneath and returns its answer. One put goes through Put, so its
// errors read exactly as an unguarded write's.
func (w *store) dryRun(ctx context.Context, puts []core.PutObject) (*dryAnswer, error) {
	dry := slices.Clone(puts)
	for i := range dry {
		dry[i].DryRun = true
	}
	if len(dry) != 1 {
		objs, changes, err := w.Store.PutMany(ctx, dry)
		if err != nil {
			return nil, err
		}
		return &dryAnswer{objs: objs, changes: changes}, nil
	}
	obj, ch, err := w.Store.Put(ctx, dry[0])
	a := &dryAnswer{}
	switch {
	case errors.Is(err, core.ErrNoChange):
		a.err = err
	case err != nil:
		return nil, err
	}
	if obj != nil {
		a.objs = []core.Object{*obj}
	}
	if ch != nil {
		a.changes = []core.Change{*ch}
	}
	return a, nil
}

// runChecks runs the checks on the batch's label moves. With CheckMove's mark it runs them on every move and
// keeps every result in the mark. Otherwise it runs them on each move of a protected label by a caller below
// admin that is not a revert, and refuses a move with a failed result that is not advisory, listing every result.
// A store failure while a check reads (MoveInput.Read) is the answer, not a failed check.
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
		var readErr error
		read := func(ctx context.Context, name string, version int64) (core.PromptSpec, *core.ResolvedPrompt, error) {
			spec, rp, err := b.after.readVersion(ctx, name, version)
			if err != nil && readErr == nil && !errors.Is(err, core.ErrNotFound) && !errors.Is(err, core.ErrInvalid) {
				readErr = err
			}
			return spec, rp, err
		}
		in := MoveInput{Project: b.project, Name: m.name, Label: m.label, From: m.from, To: m.to,
			Read: read, Operations: b.after.operationsUsing(m.name, m.label)}
		results := make([]core.CheckResult, 0, len(w.checks))
		failed := false
		for _, check := range w.checks {
			r := check(ctx, in)
			results = append(results, r)
			failed = failed || !r.OK && !r.Advisory
		}
		if readErr != nil {
			return readErr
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
// would make a change no rule saw. A kind the state does not hold is read whole, once per batch, into b.before.
func (w *store) startVersion(ctx context.Context, b *batch, p core.PutObject) (int64, error) {
	if c := b.change(p.Kind, p.Name); c != nil {
		if absent(c.Before) {
			return 0, nil // a create, or a re-create after a delete: the store wants 0 for an object that is not live
		}
		return c.Version - 1, nil
	}
	if _, held := b.before[p.Kind]; !held {
		objs, err := w.Store.ListObjects(ctx, p.Project, p.Kind)
		if err != nil {
			return 0, err
		}
		b.before[p.Kind] = make(map[string]core.Object, len(objs))
		for _, o := range objs {
			b.before[p.Kind][o.Name] = o
		}
	}
	cur, ok := b.before[p.Kind][p.Name]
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
// on version gives no results. The store beneath sees one dry run, so one write transaction.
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
