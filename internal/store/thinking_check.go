// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// levelKinds are the kinds the thinking level rules read; checkThinking decodes no other, and a write of no other
// kind can change no level.
var levelKinds = []core.Kind{core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride, core.KindModel, core.KindFamily}

// checkThinking refuses a write that makes a setting ask for a thinking level its own model lacks, and warns about
// every other setting the write leaves asking for one. For each project of puts it reads the live objects in tx,
// applies the puts in memory and compares thinking.Mismatches before and after, by Key: a mismatch already stored
// never blocks a write and is never warned about again. A new one is refused when the write puts its object (not
// a revert, not bobr's own write) and the object sets the level where it names the model (refusable); every other
// new one is a thinking_level warning on the write's answer. The refusal names every refused setting, in
// Mismatches order, once for the variants of an operation that ask the same (thinking.Refusals), and one refused
// put refuses the whole write. puts holds only the puts that change something,
// with the end of each rename's old name (withRenameDeletes): a rename moves its object's stored mismatches, and
// those of every object that follows it to its new name, to the new name (movedBefore), so they stay known.
func (s *PG) checkThinking(ctx context.Context, tx pgx.Tx, puts []core.PutObject) error {
	var projects []string
	for _, p := range puts {
		if slices.Contains(levelKinds, p.Kind) && !slices.Contains(projects, p.Project) {
			projects = append(projects, p.Project)
		}
	}
	var warned []core.CheckResult
	for _, project := range projects {
		before, err := liveObjects(ctx, tx, project)
		if err != nil {
			return err
		}
		after := maps.Clone(before)
		written := map[objKey]core.PutObject{}
		var mine []core.PutObject
		for _, p := range puts {
			if p.Project != project {
				continue
			}
			mine = append(mine, p)
			k := objKey{p.Kind, p.Name}
			if p.Delete {
				delete(after, k)
				continue
			}
			after[k] = p.Spec
			written[k] = p
		}
		known := map[string]bool{}
		for _, m := range thinking.Mismatches(thinking.FromObjects(levelObjects(before))) {
			known[m.Key()] = true
		}
		if slices.ContainsFunc(mine, func(p core.PutObject) bool { return p.RenameFrom != "" }) {
			for _, m := range thinking.Mismatches(thinking.FromObjects(levelObjects(movedBefore(before, mine)))) {
				known[m.Key()] = true
			}
		}
		reg := thinking.FromObjects(levelObjects(after))
		var refused []thinking.Mismatch
		for _, m := range thinking.Mismatches(reg) {
			if known[m.Key()] {
				continue
			}
			p, ok := written[objKey{m.Kind, m.Name}]
			if ok && p.RevertOf == nil && p.ActorKind != "system" && refusable(reg, m.Run) {
				refused = append(refused, m)
				continue
			}
			warned = append(warned, core.CheckResult{Name: "thinking_level", OK: false, Message: m.Warning(), Advisory: true})
		}
		if len(refused) > 0 {
			return core.Errorf(core.ErrInvalid, "%s", thinking.Refusals(reg, refused))
		}
	}
	core.AddWarnings(ctx, warned...)
	return nil
}

// refusable reports whether r's level is set where its model is named: an operation's own level (on the operation
// or the variant), except a variant that names its own model and takes the operation's level, which was not chosen
// for that model; an override's own level only when it names its own model too.
func refusable(reg thinking.Registry, r thinking.Run) bool {
	if !r.OwnLevel {
		return false
	}
	switch r.Kind {
	case core.KindOverride:
		return r.OwnModel
	case core.KindOperation:
		for _, v := range reg.Operations[r.Name].Variants {
			if v.Name == r.Variant {
				return v.Settings.Model == "" || v.Settings.Thinking != core.ThinkingUnset
			}
		}
		return true // the operation's own run: it has no variants
	}
	return false
}

// levelObjects is the objects of levelKinds in objs, as thinking.FromObjects reads them.
func levelObjects(objs map[objKey]json.RawMessage) []core.Object {
	out := make([]core.Object, 0, len(objs))
	for k, spec := range objs {
		if slices.Contains(levelKinds, k.Kind) {
			out = append(out, core.Object{Kind: k.Kind, Name: k.Name, Spec: spec})
		}
	}
	return out
}
