// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package prompts holds prompts in the registry: the store wrapper that reads them into each snapshot and guards
// every write, the resolver that puts the bound prompt into a call's config, and the fill step.
package prompts

import (
	"context"
	"log/slog"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Wrap returns st with prompts read into every snapshot and every registry write guarded.
func Wrap(st core.Store, log *slog.Logger, checks ...Check) core.Store {
	return &store{Store: st, log: log, checks: checks}
}

// store is the prompt store wrapper. Every core.Store method it does not change passes through.
type store struct {
	core.Store
	log    *slog.Logger
	checks []Check
}

// Check is one promotion check, run on a protected-label move. OK false refuses the move unless the result is
// Advisory or an admin forces it.
type Check func(ctx context.Context, in MoveInput) core.CheckResult

// MoveInput is one label move as a check sees it.
type MoveInput struct {
	Project string
	Name    string // the prompt
	Label   string
	From    int64 // the version behind the label now; 0 for a new label
	To      int64 // the version the label moves to
	// Read reads any version of any prompt in the state after the batch: its spec, and the prompt as the
	// snapshot would serve it. A prompt, label or version that does not exist is an error wrapping
	// core.ErrNotFound; one that fails to expand returns that error (core.ErrInvalid). Any other error is the
	// store's (it is down, the request ended): the guard then answers with it, whatever the checks return.
	Read func(ctx context.Context, name string, version int64) (core.PromptSpec, *core.ResolvedPrompt, error)
	// Operations are the operations whose calls fill this prompt at this label in the state after the batch
	// (state.operationsUsing), sorted. A prompt that apps fetch and no operation binds has none.
	Operations []string
}

// guardedKinds are the kinds whose writes the guard reads: the prompts, and every kind with a settings block.
var guardedKinds = []core.Kind{core.KindPrompt, core.KindPromptLabels, core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride}

// guarded reports whether the guard reads a batch: whether any put is of a kind of guardedKinds.
func guarded(puts []core.PutObject) bool {
	return slices.ContainsFunc(puts, func(p core.PutObject) bool { return slices.Contains(guardedKinds, p.Kind) })
}

// Put writes one object, after the guard when it reads the object's kind. A dry run answers with the guard's own
// dry run, so the store beneath runs it once.
func (w *store) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	puts := []core.PutObject{in}
	if !guarded(puts) {
		return w.Store.Put(ctx, in)
	}
	dry, err := w.guard(ctx, puts)
	if err != nil {
		return nil, nil, err
	}
	if in.DryRun {
		return dry.put()
	}
	return w.Store.Put(ctx, puts[0])
}

// uncheckedKey marks a context that Unchecked returned.
type uncheckedKey struct{}

// Unchecked returns ctx marked so that a PutMany whose every put is a dry run skips the guard and runs on the
// store beneath alone: the store's own checks still answer, and nothing is written. A batch with a put that
// writes is guarded as always. The push route plans with it: its plan holds a push's prompt puts without the
// label moves of the same push, so the rules would read a state the push never leaves, and the batch the route
// then sends goes through the guard whole.
func Unchecked(ctx context.Context) context.Context {
	return context.WithValue(ctx, uncheckedKey{}, true)
}

// unchecked reports whether ctx carries Unchecked's mark and every put is a dry run.
func unchecked(ctx context.Context, puts []core.PutObject) bool {
	marked, _ := ctx.Value(uncheckedKey{}).(bool)
	return marked && dryRunOnly(puts)
}

// dryRunOnly reports whether every put is a dry run.
func dryRunOnly(puts []core.PutObject) bool {
	return !slices.ContainsFunc(puts, func(p core.PutObject) bool { return !p.DryRun })
}

// PutMany writes a batch, after the guard when it reads any of its kinds and the batch is not an Unchecked dry run.
// A batch of dry runs answers with the guard's own dry run, so the store beneath runs it once. A batch that mixes
// dry runs and writes goes to the store beneath, which refuses it.
func (w *store) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	if !guarded(puts) || unchecked(ctx, puts) {
		return w.Store.PutMany(ctx, puts)
	}
	puts = slices.Clone(puts) // the guard pins its own copy; the caller's slice stays as it was
	dry, err := w.guard(ctx, puts)
	if err != nil {
		return nil, nil, err
	}
	if dryRunOnly(puts) {
		return dry.putMany()
	}
	return w.Store.PutMany(ctx, puts)
}

// LoadSnapshot is the wrapped store's snapshot with the project's prompts filled in: Prompts, PromptLatest and
// PromptLabels. Nothing else in it changes.
//
// The prompts are read after the snapshot beneath, outside its transaction. A write that lands in between can leave
// them out of step with its bindings for one poll (a label past the newest version is dropped): the write's change
// id is above the snapshot's LastChangeID, so the next poll loads the project again.
func (w *store) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	snap, err := w.Store.LoadSnapshot(ctx, project)
	if err != nil {
		return nil, err
	}
	s, err := loadState(ctx, w.Store, project, nil)
	if err != nil {
		return nil, err
	}
	s.fill(snap, w.log)
	return snap, nil
}
