// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// batch is one guarded batch of one project, as the rules see it.
type batch struct {
	project string
	puts    []core.PutObject                     // the batch's puts of this project
	changes []core.Change                        // the dry run's changes of this project
	before  map[core.Kind]map[string]core.Object // the live objects before the batch
	after   *state                               // the state after the batch
	marked  bool                                 // the context carries CheckMove's mark
}

// move is one label that the batch points at a new version.
type move struct {
	put      core.PutObject // the prompt_labels put that moves it
	name     string
	label    string
	from, to int64 // from 0 for a new label
}

// rules runs every rule in order and returns the first refusal: the 403 rule, then the 400 rules, then the 409
// rules, then includerRule (400). The checks run after them.
func (b *batch) rules() error {
	for _, rule := range []func() error{b.lockRule, b.labelRule, b.bindingRule, b.includeRule, b.deleteRule, b.labelRemovalRule, b.includerRule} {
		if err := rule(); err != nil {
			return err
		}
	}
	return nil
}

// lockRule refuses a write below admin that changes a locked prompt or its labels; a rename when its old or its new
// name is locked. CheckMove's write skips it, and so does a write that is neither a delete nor a revert by a key
// whose prompts grant covers the prompt (core.PromptsGrantCovers on the put's ActorGrants, which only the routes a
// prompts grant opens set).
func (b *batch) lockRule() error {
	if b.marked {
		return nil
	}
	var msgs []string
	for _, p := range b.puts {
		if p.Kind != core.KindPrompt && p.Kind != core.KindPromptLabels || p.ActorRole == core.RoleAdmin || b.change(p.Kind, p.Name) == nil {
			continue
		}
		if !p.Delete && p.RevertOf == nil && core.PromptsGrantCovers(p.ActorGrants, p.Name) {
			continue // prompts: a prompts:<entry> grant writes the prompts it covers, locked or not
		}
		// A rename moves the prompt out of its old name, so a lock on either name holds it.
		for _, name := range []string{p.RenameFrom, p.Name} {
			if name != "" && locked(b.after.settings, name) {
				msgs = append(msgs, fmt.Sprintf("prompt %s is locked; only an admin may change it or its labels", name))
				break
			}
		}
	}
	return refusal(core.ErrForbidden, msgs)
}

// labelRule refuses labels of a prompt that does not exist, and a label the batch sets to a version the prompt
// does not have. A version that was a delete is not one the prompt has.
func (b *batch) labelRule() error {
	var msgs []string
	for _, c := range b.changed(core.KindPromptLabels) {
		if absent(c.After) {
			continue
		}
		if _, live := b.after.objects[core.KindPrompt][c.Name]; !live {
			msgs = append(msgs, fmt.Sprintf("labels of prompt %s, which does not exist", c.Name))
			continue
		}
		before, after := b.labelsBefore(c.Name), labelsOf(c.After)
		for _, label := range sortedKeys(after) {
			v := after[label]
			if old, ok := before[label]; ok && old == v {
				continue // a label already there is not this batch's
			}
			if !b.after.holds(c.Name, v) {
				msgs = append(msgs, fmt.Sprintf("prompt %s has no version %d, so label %s cannot name it", c.Name, v, label))
			}
		}
	}
	return refusal(core.ErrInvalid, msgs)
}

// bindingRule refuses a binding the batch writes that pins a version the prompt does not have, or that has no
// label (production) on a prompt with no production label. A missing prompt or named label is the store's rule.
func (b *batch) bindingRule() error {
	var msgs []string
	for _, bd := range b.after.bindings {
		ref := bd.ref
		p := b.after.prompts[ref.Name]
		if b.change(bd.kind, bd.name) == nil || p == nil {
			continue
		}
		switch {
		case ref.Version > 0:
			if !b.after.holds(ref.Name, ref.Version) {
				msgs = append(msgs, fmt.Sprintf("%s binds prompt %s@v%d, and %s has no version %d", bd.from, ref.Name, ref.Version, ref.Name, ref.Version))
			}
		case ref.Label == "":
			if _, ok := p.labels[core.DefaultPromptLabel]; !ok {
				msgs = append(msgs, fmt.Sprintf("%s binds prompt %s with no label, which means production, and %s has no label production",
					bd.from, ref.Name, ref.Name))
			}
		}
	}
	return refusal(core.ErrInvalid, msgs)
}

// includeRule refuses a prompt version the batch writes whose includes break the include rules (checkIncludes).
// One refusal is returned as checkIncludes gave it.
func (b *batch) includeRule() error {
	var errs []error
	for _, c := range b.changed(core.KindPrompt) {
		p := b.after.prompts[c.Name]
		if absent(c.After) || p == nil {
			continue
		}
		if err := checkIncludes(b.after, c.Name, p.specs[p.newest]); err != nil {
			if !errors.Is(err, core.ErrInvalid) {
				return err
			}
			errs = append(errs, err)
		}
	}
	if len(errs) == 1 {
		return errs[0]
	}
	msgs := make([]string, len(errs))
	for i, err := range errs {
		msgs[i] = err.Error()
	}
	return refusal(core.ErrInvalid, msgs)
}

// includerRule refuses a batch that leaves a held version unable to expand because it writes or relabels a prompt
// that version includes, or the version itself (checkIncluders). It runs last, so a delete or a label removal that
// an include uses gets the 409 rules' answer.
func (b *batch) includerRule() error {
	var names []string
	for _, c := range b.changes {
		if (c.Kind == core.KindPrompt || c.Kind == core.KindPromptLabels) && !slices.Contains(names, c.Name) {
			names = append(names, c.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return checkIncluders(b.after, names)
}

// deleteRule refuses deleting a prompt that still has labels, or that a held version of a live prompt includes. A
// rename ends its old name, so an include of that name refuses it too, and so do labels left under that name: a
// rename that does not move the prompt's labels with it, as a revert of a rename made before the labels, would
// leave them with no prompt. It reads the includes once, however many prompts the batch deletes.
func (b *batch) deleteRule() error {
	var msgs []string
	deleted := map[string]bool{}
	for _, c := range b.changed(core.KindPrompt) {
		if c.RenamedFrom != "" {
			deleted[c.RenamedFrom] = true // a rename ends its old name, which an include may still use
			if obj, ok := b.after.objects[core.KindPromptLabels][c.RenamedFrom]; ok && len(labelsOf(obj.Spec)) > 0 {
				msgs = append(msgs, fmt.Sprintf("prompt %s has labels %s, which this write would leave behind; "+
					"rename it with bobr rename prompt %s %s, which moves its labels with it",
					c.RenamedFrom, strings.Join(sortedKeys(labelsOf(obj.Spec)), ", "), c.RenamedFrom, c.Name))
			}
			continue
		}
		if !absent(c.After) {
			continue
		}
		deleted[c.Name] = true
		if obj, ok := b.after.objects[core.KindPromptLabels][c.Name]; ok {
			if l := labelsOf(obj.Spec); len(l) > 0 {
				msgs = append(msgs, fmt.Sprintf("prompt %s still has labels %s; remove them first", c.Name, strings.Join(sortedKeys(l), ", ")))
			}
		}
	}
	if len(deleted) > 0 {
		b.eachInclude(func(user string, version int64, ref core.PromptRef) {
			if deleted[ref.Name] {
				msgs = append(msgs, fmt.Sprintf("prompt %s is still used by %s v%d (an include)", ref.Name, user, version))
			}
		})
	}
	return refusal(core.ErrConflict, msgs)
}

// labelRemovalRule refuses removing a label that a binding with no label (production) or an include uses. A
// binding that names the label is the store's rule. An include with no label uses production, and one at latest
// uses no label. It reads the includes once, however many labels the batch removes.
func (b *batch) labelRemovalRule() error {
	var msgs []string
	type promptLabel struct{ name, label string }
	removed := map[promptLabel]bool{}
	for _, c := range b.changed(core.KindPromptLabels) {
		after := labelsOf(c.After) // nil for a delete: every label goes
		for _, label := range sortedKeys(b.labelsBefore(c.Name)) {
			if _, kept := after[label]; kept {
				continue
			}
			if label == core.DefaultPromptLabel {
				for _, bd := range b.after.bindings {
					if bd.ref.Name == c.Name && bd.ref.Label == "" && bd.ref.Version == 0 {
						msgs = append(msgs, fmt.Sprintf("label production of %s is still used by %s, which binds it with no label", c.Name, bd.from))
					}
				}
			}
			removed[promptLabel{c.Name, label}] = true
		}
	}
	if len(removed) > 0 {
		b.eachInclude(func(user string, version int64, ref core.PromptRef) {
			label := cmp.Or(ref.Label, core.DefaultPromptLabel)
			if ref.Version == 0 && ref.Label != core.LatestLabel && removed[promptLabel{ref.Name, label}] {
				msgs = append(msgs, fmt.Sprintf("label %s of %s is still used by %s v%d (an include)", label, ref.Name, user, version))
			}
		})
	}
	return refusal(core.ErrConflict, msgs)
}

// moves returns every label the batch points at a new version, a new label from 0, sorted by prompt then label.
func (b *batch) moves() []move {
	var out []move
	for _, c := range b.changed(core.KindPromptLabels) {
		if absent(c.After) {
			continue
		}
		before, after := b.labelsBefore(c.Name), labelsOf(c.After)
		for _, label := range sortedKeys(after) {
			if from := before[label]; from != after[label] {
				out = append(out, move{put: b.put(core.KindPromptLabels, c.Name), name: c.Name, label: label, from: from, to: after[label]})
			}
		}
	}
	slices.SortFunc(out, func(x, y move) int { return cmp.Or(strings.Compare(x.name, y.name), strings.Compare(x.label, y.label)) })
	return out
}

// changed returns the dry run's changes of kind, in batch order.
func (b *batch) changed(kind core.Kind) []core.Change {
	var out []core.Change
	for _, c := range b.changes {
		if c.Kind == kind {
			out = append(out, c)
		}
	}
	return out
}

// change returns the dry run's change of one object; nil when the batch leaves it as it was.
func (b *batch) change(kind core.Kind, name string) *core.Change {
	for i := range b.changes {
		if b.changes[i].Kind == kind && b.changes[i].Name == name {
			return &b.changes[i]
		}
	}
	return nil
}

// put returns the batch's put of one object.
func (b *batch) put(kind core.Kind, name string) core.PutObject {
	for _, p := range b.puts {
		if p.Kind == kind && p.Name == name {
			return p
		}
	}
	return core.PutObject{}
}

// labelsBefore returns the labels of prompt name before the batch; nil when it had none. Labels the batch renames
// were the old name's: a rename moves them as they were.
func (b *batch) labelsBefore(name string) map[string]int64 {
	if c := b.change(core.KindPromptLabels, name); c != nil && c.RenamedFrom != "" {
		name = c.RenamedFrom
	}
	if obj, ok := b.before[core.KindPromptLabels][name]; ok {
		return labelsOf(obj.Spec)
	}
	return nil
}

// eachInclude calls fn with every include of every held version of every live prompt after the batch, by prompt
// name, then version.
func (b *batch) eachInclude(fn func(user string, version int64, ref core.PromptRef)) {
	for _, name := range sortedKeys(b.after.prompts) {
		p := b.after.prompts[name]
		for _, v := range sortedKeys(p.specs) {
			for _, ref := range includeTargets(p.specs[v]) {
				fn(name, v, ref)
			}
		}
	}
}

// holds reports whether version of prompt name is held: the prompt is live and the version was read, so it was
// written and was not a delete.
func (s *state) holds(name string, version int64) bool {
	p := s.prompts[name]
	if p == nil {
		return false
	}
	_, ok := p.specs[version]
	return ok
}

// includeTargets returns the includes of spec's template, read with core.ScanTemplate (the text of a text prompt,
// every message's content of a chat prompt), first use first, each once: includeRefs.
func includeTargets(spec core.PromptSpec) []core.PromptRef {
	return includeRefs(spec)
}

// labelsOf decodes a prompt_labels spec; nil when it is absent or does not decode.
func labelsOf(spec json.RawMessage) map[string]int64 {
	if absent(spec) {
		return nil
	}
	l, _ := decode[core.PromptLabelsSpec](core.KindPromptLabels, spec)
	return l.Labels
}

// absent reports whether a change's spec is empty or JSON null: the side of a create or a delete with no object.
func absent(spec json.RawMessage) bool {
	spec = bytes.TrimSpace(spec)
	return len(spec) == 0 || string(spec) == "null"
}

// refusal is one error of kind with every message, sorted, each once, joined with "; "; nil for none.
func refusal(kind error, msgs []string) error {
	if len(msgs) == 0 {
		return nil
	}
	slices.Sort(msgs)
	return core.Errorf(kind, "%s", strings.Join(slices.Compact(msgs), "; "))
}
