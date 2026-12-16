// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ChangeSet is one bulk edit: the changes one write made together, all of them or none. History lists it as one
// entry, and one undo reverts all of it. A write that changes fewer than two objects makes no set; an undo of a set
// always makes one.
type ChangeSet struct {
	ID         int64     `json:"id"`
	Project    string    `json:"project"`
	Title      string    `json:"title"`
	Note       string    `json:"note"`
	Actor      string    `json:"actor"`
	ActorKind  string    `json:"actor_kind"`
	OnBehalfOf string    `json:"on_behalf_of,omitempty"`
	RevertOf   *int64    `json:"revert_of,omitempty"` // the set this one undoes
	Size       int       `json:"size"`                // how many changes it holds
	CreatedAt  time.Time `json:"created_at"`
	// NoUndo is true when the set holds a change only the change log has (ChangeOnlyKinds): its undo is refused.
	NoUndo bool `json:"no_undo,omitempty"`
	// UndoneBy is the newest set whose RevertOf is this one, once a set undid it. The store fills both on every read.
	UndoneBy *int64 `json:"undone_by,omitempty"`
}

// ChangeSetInput is what a caller says about a set it writes. The store fills in the rest.
type ChangeSetInput struct {
	Title      string // "" means DefaultChangeSetTitle of the changes
	Note       string // the note of the request (X-Bobr-Reason); may be ""
	Actor      string
	ActorKind  string
	OnBehalfOf string
	RevertOf   *int64 // the set this one undoes
}

// UndoRefused is whether a set of these changes cannot be undone: it holds a change of a kind only the change log
// has (ChangeOnlyKinds), which the undo refuses.
func UndoRefused(changes []Change) bool {
	return slices.ContainsFunc(changes, func(c Change) bool { return slices.Contains(ChangeOnlyKinds, c.Kind) })
}

// ChangeFilter picks a page of changes, newest first.
type ChangeFilter struct {
	Kind         Kind   // "": every kind
	Name         string // "": every name
	ChangeSet    int64  // 0: any
	CollapseSets bool   // each change set appears once, as its newest change the filter keeps
	BeforeID     int64  // 0: start at the newest change; otherwise only changes with an ID below it
	Limit        int    // 1..500, default 50
}

// ChangeSetFilter picks a page of change sets, newest first.
type ChangeSetFilter struct {
	Actor    string // "": any
	BeforeID int64  // 0: start at the newest set; otherwise only sets with an ID below it
	Limit    int    // 1..500, default 50
}

// MaxChangeSetWrites is the most writes one change set holds: one transaction, one lock, bounded time.
const MaxChangeSetWrites = 1000

type changeSetKey struct{}

type changeSetCtx struct {
	in  ChangeSetInput
	out *ChangeSet
}

// WithChangeSet marks ctx so the next PutMany writes its changes as one change set when two or more objects change
// (one or more for an undo of a set), and fills *out with the set. It travels on the context so every store wrapper
// (the eval gate, the prompts guard, the change webhook) still sees the write.
func WithChangeSet(ctx context.Context, in ChangeSetInput, out *ChangeSet) context.Context {
	return context.WithValue(ctx, changeSetKey{}, changeSetCtx{in, out})
}

// ChangeSetOf is the set ctx asks for, and where to report it.
func ChangeSetOf(ctx context.Context) (ChangeSetInput, *ChangeSet, bool) {
	v, ok := ctx.Value(changeSetKey{}).(changeSetCtx)
	return v.in, v.out, ok
}

// PutSet writes puts through st.PutMany as one change set: all of them or none. It returns the set, or nil when
// fewer than two objects changed; an undo of a set (in.RevertOf) always makes one, even of one change. A dry run
// returns the set it would write, with ID 0.
func PutSet(ctx context.Context, st Store, in ChangeSetInput, puts []PutObject) (*ChangeSet, []Object, []Change, error) {
	if len(puts) > MaxChangeSetWrites {
		return nil, nil, nil, Errorf(ErrInvalid, "a change set holds at most %d writes, not %d", MaxChangeSetWrites, len(puts))
	}
	var out ChangeSet
	objs, changes, err := st.PutMany(WithChangeSet(ctx, in, &out), puts)
	if err != nil {
		return nil, nil, nil, err
	}
	switch {
	case out.Size > 0:
		return &out, objs, changes, nil
	// The change count goes first: a write of nothing (a Replace with no place ticked) has no puts[0].
	case (len(changes) >= 2 || (len(changes) == 1 && in.RevertOf != nil)) && puts[0].DryRun:
		// A guard answered a dry run itself and the store never saw it: the preview set is built here.
		title := in.Title
		if title == "" {
			title = DefaultChangeSetTitle(changes)
		}
		return &ChangeSet{Project: puts[0].Project, Title: title, Note: in.Note, Actor: in.Actor, ActorKind: in.ActorKind,
			OnBehalfOf: in.OnBehalfOf, RevertOf: in.RevertOf, Size: len(changes), CreatedAt: time.Now().UTC(),
			NoUndo: UndoRefused(changes)}, objs, changes, nil
	}
	return nil, objs, changes, nil
}

// DefaultChangeSetTitle names a set by what it does: "Add 3 groups", "Edit 5 operations", "Delete 2 families", or
// "Edit 7 objects" when it changes more than one kind.
func DefaultChangeSetTitle(changes []Change) string {
	if len(changes) == 0 {
		return "Edit nothing"
	}
	kind := changes[0].Kind
	adds, deletes := 0, 0
	for _, c := range changes {
		if c.Kind != kind {
			return fmt.Sprintf("Edit %d objects", len(changes))
		}
		if len(c.Before) == 0 {
			adds++
		}
		if len(c.After) == 0 {
			deletes++
		}
	}
	verb := "Edit"
	switch len(changes) {
	case adds:
		verb = "Add"
	case deletes:
		verb = "Delete"
	}
	return fmt.Sprintf("%s %d %s", verb, len(changes), kindPlural(kind))
}

// kindPlural is a kind as plural words: "rate_limit" -> "rate limits", "family" -> "families".
func kindPlural(k Kind) string {
	w := strings.ReplaceAll(string(k), "_", " ")
	switch {
	case strings.HasSuffix(w, "y"):
		return strings.TrimSuffix(w, "y") + "ies"
	case strings.HasSuffix(w, "s"):
		return w
	}
	return w + "s"
}

// FormerNames is each former name of a project's objects, by kind: former name -> current name. A name renamed back
// is live again and no longer listed. The kind is any kind string, registry or not ("key", "dataset").
type FormerNames map[Kind]map[string]string

// Current is the name the object once called name goes by now; false when name is no former name.
func (f FormerNames) Current(kind Kind, name string) (string, bool) {
	cur, ok := f[kind][name]
	return cur, ok
}

// Of lists the former names of the object now called name, sorted; nil when it has none.
func (f FormerNames) Of(kind Kind, name string) []string {
	var out []string
	for former, cur := range f[kind] {
		if cur == name {
			out = append(out, former)
		}
	}
	slices.Sort(out)
	return out
}

// CurrentName is the live name of kind that name stands for: name itself when a live object of kind holds it or it is
// no former name, else the name it was renamed to. renamed is true only in the last case. The kinds the snapshot
// holds (operation, model, prompt, vendor, group, budget and rate limit) are checked against its live objects, both
// name and the name it was renamed to, so a new object under a former name, or a renamed object since deleted, is
// never read as the renamed one. For every other kind a former name is current whenever FormerNames says so.
func (s *Snapshot) CurrentName(kind Kind, name string) (current string, renamed bool) {
	if s == nil {
		return name, false
	}
	checked := checkedKinds[kind]
	if checked && s.liveName(kind, name) {
		return name, false
	}
	cur, ok := s.FormerNames.Current(kind, name)
	if !ok || checked && !s.liveName(kind, cur) {
		return name, false
	}
	return cur, true
}

// checkedKinds are the kinds whose live objects a snapshot holds by name.
var checkedKinds = map[Kind]bool{KindOperation: true, KindModel: true, KindPrompt: true, KindVendor: true,
	KindGroup: true, KindBudget: true, KindRateLimit: true}

// liveName reports whether a live object of kind, one of checkedKinds, is called name. A snapshot loaded without
// its prompts holds no live prompt.
func (s *Snapshot) liveName(kind Kind, name string) bool {
	var ok bool
	switch kind {
	case KindOperation:
		_, ok = s.Operations[name]
	case KindModel:
		_, ok = s.Models[name]
	case KindPrompt:
		_, ok = s.PromptLatest[name]
	case KindVendor:
		_, ok = s.Vendors[name]
	case KindGroup:
		_, ok = s.Groups[name]
	case KindBudget:
		_, ok = s.Budgets[name]
	case KindRateLimit:
		_, ok = s.RateLimits[name]
	}
	return ok
}

// RenamedNote is the X-Bobr-Renamed value for a name that was renamed: "operation support.reply is now support.answer".
func RenamedNote(kind Kind, old, now string) string {
	return fmt.Sprintf("%s %s is now %s", kind, old, now)
}
