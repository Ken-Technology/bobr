// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// canonicalNames turns the call's operation into its current name (currentOperation), and its model and pick into
// model names: an alias or a former name becomes its model, and an "@<level>" suffix sets the request's thinking
// level when the request names none (the model's suffix first, then the pick's). Each former name it turned is
// noted in in.renamed, for X-Bobr-Renamed. in.Request is copied, never changed. A name nothing holds stays as it
// is. The model is rewritten before the pick is read, so a refused row still records the model when only the pick
// is bad.
func canonicalNames(snap *core.Snapshot, in *CallInput) error {
	currentOperation(snap, in)
	var levels [2]core.ThinkingLevel
	for i, name := range []*string{&in.Model, &in.Pick} {
		if *name == "" {
			continue
		}
		model, level, err := snap.CanonicalModel(*name)
		if err != nil {
			return err
		}
		if bare, _, err := core.SplitModelRef(*name); err == nil && bare != model {
			if cur, ok := snap.FormerNames.Current(core.KindModel, bare); ok && cur == model {
				in.noteRenamed(core.RenamedNote(core.KindModel, bare, model))
			}
		}
		*name, levels[i] = model, level
	}
	if level := cmp.Or(levels[0], levels[1]); level != core.ThinkingUnset && in.Request != nil && in.Request.Thinking == core.ThinkingUnset {
		r := *in.Request
		r.Thinking = level
		in.Request = &r
	}
	return nil
}

// currentOperation turns a former name of a renamed operation into the operation's current name, so the
// resolution, the rows, the budgets and the cache all see the current one, and notes it in in.renamed.
func currentOperation(snap *core.Snapshot, in *CallInput) {
	if cur, renamed := snap.CurrentName(core.KindOperation, in.Operation); renamed {
		in.noteRenamed(core.RenamedNote(core.KindOperation, in.Operation, cur))
		in.Operation = cur
	}
}

// noteRenamed adds note to in.renamed once: a model and a pick that name the same former name make one note.
func (in *CallInput) noteRenamed(note string) {
	if !slices.Contains(in.renamed, note) {
		in.renamed = append(in.renamed, note)
	}
}
