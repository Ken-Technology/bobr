// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// The server's inbox actions. Each fills an empty note with a sentence of its own, so a write from the inbox
// always says what it did.
func init() {
	open := []string{core.InboxOpen}
	addAction(core.InboxActApplyPrice, open, core.InboxApplied, applyPrice)
	addAction(core.InboxActFollowPrice, open, core.InboxApplied, followPrice)
	addAction(core.InboxActAddModel, open, core.InboxApplied, addModel)
	addAction(core.InboxActUndo, []string{core.InboxAutoApplied, core.InboxApplied}, core.InboxUndone, undo)
}

// applyPrice writes the item's new price as what calls at its vendor bill, keeping the source the vendor's price
// has now: a price a person set stays marked as set by a person.
func applyPrice(ctx context.Context, d Deps, it core.InboxItem, in ActInput) (ActDone, error) {
	return writePrice(ctx, d, it, in, false)
}

// followPrice writes the item's new price marked catalog, so the catalog keeps it current from now on.
func followPrice(ctx context.Context, d Deps, it core.InboxItem, in ActInput) (ActDone, error) {
	return writePrice(ctx, d, it, in, true)
}

func writePrice(ctx context.Context, d Deps, it core.InboxItem, in ActInput, follow bool) (ActDone, error) {
	if it.Model == "" || it.Vendor == "" || it.PriceAfter == nil {
		return ActDone{}, core.Errorf(core.ErrConflict, "inbox item %q names no model, vendor and new price", it.ID)
	}
	obj, err := d.Store.GetObject(ctx, in.Project, core.KindModel, it.Model)
	if errors.Is(err, core.ErrNotFound) {
		return ActDone{}, core.Errorf(core.ErrConflict, "model %s no longer exists; dismiss the item instead", it.Model)
	}
	if err != nil {
		return ActDone{}, err
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return ActDone{}, core.Errorf(core.ErrUnreadable, "model %s does not decode: %v", it.Model, err)
	}
	current, ok := modelcat.PriceAt(spec, it.Vendor)
	if !ok {
		return ActDone{}, core.Errorf(core.ErrConflict, "model %s no longer routes to %s; dismiss the item instead", it.Model, it.Vendor)
	}
	p := *it.PriceAfter
	p.Source = current.Source
	note := fmt.Sprintf("apply the new %s price to %s (from the inbox)", it.Vendor, it.Model)
	if follow {
		p.Source = "catalog"
		note = fmt.Sprintf("follow the %s price of %s (from the inbox)", it.Vendor, it.Model)
	}
	next, changed := modelcat.WithPrice(spec, it.Vendor, p)
	if !changed {
		return ActDone{}, nil // the model bills the new price already: the item is applied with no change
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return ActDone{}, err
	}
	chs, err := write(ctx, d, in, core.PutObject{Kind: core.KindModel, Name: it.Model, Spec: raw, Reason: cmp.Or(in.Reason, note)}, obj)
	return ActDone{Changes: chs}, err
}

// addModel creates the model the vendor lists, named as ModelFromListing names it: a new_version copies the item's
// model, a new_model is built from the catalog. The write is create only: a model created under that name in
// between answers conflict. A listing gone, or a model to copy gone, is a conflict too: what the item names changed.
// An id a model already sends at the vendor is a conflict too.
func addModel(ctx context.Context, d Deps, it core.InboxItem, in ActInput) (ActDone, error) {
	if d.Catalog == nil {
		return ActDone{}, core.Errorf(core.ErrConflict, "the catalog is not built on this server")
	}
	if it.Vendor == "" || it.VendorModel == "" {
		return ActDone{}, core.Errorf(core.ErrConflict, "inbox item %q names no vendor and vendor model", it.ID)
	}
	// A model that sends the id already makes the item moot: a second one would send the same id twice.
	if d.Registry != nil {
		snap, err := d.Registry.Snapshot(in.Project)
		if err != nil {
			return ActDone{}, err
		}
		if name := modelcat.RoutedAt(snap, it.Vendor, it.VendorModel); name != "" {
			return ActDone{}, core.Errorf(core.ErrConflict, "model %s already sends %s at %s: dismiss this item", name, it.VendorModel, it.Vendor)
		}
	}
	from := ""
	if it.Kind == core.InboxNewVersion {
		from = it.Model
	}
	b, err := d.Catalog.ModelFromListing(ctx, in.Project, modelcat.ListingModel{Vendor: it.Vendor, VendorModel: it.VendorModel, From: from})
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid) {
		// The item is fine; what it names changed (the listing or the model to copy is gone).
		return ActDone{}, core.Errorf(core.ErrConflict, "%s", err.Error())
	}
	if err != nil {
		return ActDone{}, err
	}
	raw, err := json.Marshal(b.Spec)
	if err != nil {
		return ActDone{}, err
	}
	chs, err := write(ctx, d, in, core.PutObject{Kind: core.KindModel, Name: b.Name, Spec: raw,
		Reason: cmp.Or(in.Reason, fmt.Sprintf("add %s from %s (from the inbox)", b.Name, it.Vendor))}, nil)
	if err != nil {
		return ActDone{}, err
	}
	confirmed := b.PriceConfirmed
	return ActDone{Changes: chs, NewModel: b.Name, PriceConfirmed: &confirmed}, nil
}

// undo reverts the item's changes, newest first: each change's before is written back, or the object deleted when
// before is null, marked as a revert of it. A change already reverted refuses the whole undo before anything is
// written. So does an object changed after the item's last change to it and not put back (changedSince): writing back
// what the change replaced would undo that later change too. Each object's first write pins to the version that
// check read, so a write in between answers conflict. The other stored items that hold one of these changes come
// back in Also, so they read undone too. A family_move item undoes through the family's revert.
func undo(ctx context.Context, d Deps, it core.InboxItem, in ActInput) (ActDone, error) {
	ids := slices.Clone(it.ChangeIDs)
	slices.Sort(ids)
	slices.Reverse(ids)
	changes := make([]*core.Change, 0, len(ids))
	for _, id := range ids {
		ch, err := d.Store.GetChange(ctx, in.Project, id)
		if err != nil {
			return ActDone{}, err
		}
		gone, err := reverted(ctx, d, in.Project, ch)
		if err != nil {
			return ActDone{}, err
		}
		if gone {
			return ActDone{}, core.Errorf(core.ErrConflict, "change %d of inbox item %q was already reverted; there is nothing to undo", id, it.ID)
		}
		changes = append(changes, ch)
	}
	also, err := holders(ctx, d, in.Project, it)
	if err != nil {
		return ActDone{}, err
	}
	note := cmp.Or(in.Reason, fmt.Sprintf("undo %s (from the inbox)", strings.TrimSuffix(it.Title, ".")))
	if it.Kind == core.InboxFamilyMove {
		done, err := undoMove(ctx, d, it, in, note)
		done.Also = also
		return done, err
	}
	// Something changed an object after the item's last change to it and was not put back: writing back what the
	// change replaced would undo that too. Refuse before anything is written, as a change set's undo does. checked
	// keeps each object as the check read it: its first write pins to that version, so a write in between answers
	// conflict too.
	checked := map[string]*core.Object{}
	for _, ch := range changes { // newest first: an object's first change here is the item's last one to it
		key := string(ch.Kind) + "/" + ch.Name
		if _, ok := checked[key]; ok {
			continue
		}
		live, why, err := changedSince(ctx, d, in.Project, ch)
		if err != nil {
			return ActDone{}, err
		}
		if why != "" {
			return ActDone{}, core.Errorf(core.ErrConflict, "%s: undoing inbox item %q would undo that too; revert change %d from History to undo both",
				why, it.ID, ch.ID)
		}
		checked[key] = live
	}
	var out []core.Change
	for _, ch := range changes {
		id := ch.ID
		key := string(ch.Kind) + "/" + ch.Name
		live, ok := checked[key]
		delete(checked, key)
		if !ok { // an earlier change of an object this undo already wrote: read what it wrote
			var err error
			if live, err = liveObject(ctx, d, in.Project, ch.Kind, ch.Name); err != nil {
				return ActDone{}, err
			}
		}
		put := core.PutObject{Kind: ch.Kind, Name: ch.Name, Reason: note, RevertOf: &id}
		if isNull(ch.Before) {
			if live == nil {
				continue // already gone
			}
			put.Delete = true
		} else {
			put.Spec = ch.Before
		}
		chs, err := write(ctx, d, in, put, live)
		if err != nil {
			return ActDone{}, err
		}
		out = append(out, chs...)
	}
	return ActDone{Changes: out, Also: also}, nil
}

// reverted reports whether a later change of ch's object reverts ch. ListChanges answers the newest 500 at most,
// so a revert more than 500 changes later is not seen.
func reverted(ctx context.Context, d Deps, project string, ch *core.Change) (bool, error) {
	later, err := d.Store.ListChanges(ctx, project, ch.Kind, ch.Name, 0, 500)
	if err != nil {
		return false, err
	}
	for _, c := range later { // newest first
		if c.ID <= ch.ID {
			break
		}
		if c.RevertOf != nil && *c.RevertOf == ch.ID {
			return true, nil
		}
	}
	return false, nil
}

// changedSince reads ch's object (nil when it is deleted or was never there) and says what changed it after ch, when
// it is no longer what ch left: "model small-1 changed after change 50 (change 60 is newer)". "" when it is what ch
// left, or when ch created it and it was deleted since (the undo then has nothing to write there). A later change
// that was itself reverted leaves the object as ch left it, so it does not count.
func changedSince(ctx context.Context, d Deps, project string, ch *core.Change) (*core.Object, string, error) {
	live, err := liveObject(ctx, d, project, ch.Kind, ch.Name)
	if err != nil {
		return nil, "", err
	}
	switch {
	case live == nil && (isNull(ch.After) || isNull(ch.Before)):
		return live, "", nil
	case live != nil && !isNull(ch.After) && sameSpec(live.Spec, ch.After):
		return live, "", nil
	}
	newest, err := d.Store.ListChanges(ctx, project, ch.Kind, ch.Name, 0, 1)
	if err != nil {
		return nil, "", err
	}
	if len(newest) == 0 || newest[0].ID == ch.ID {
		return live, fmt.Sprintf("%s %s is no longer what change %d left", ch.Kind, ch.Name, ch.ID), nil
	}
	return live, fmt.Sprintf("%s %s changed after change %d (change %d is newer)", ch.Kind, ch.Name, ch.ID, newest[0].ID), nil
}

// liveObject is the object as it is now; nil when it is deleted, or was never there.
func liveObject(ctx context.Context, d Deps, project string, kind core.Kind, name string) (*core.Object, error) {
	live, err := d.Store.GetObject(ctx, project, kind, name)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	return live, err
}

// isNull reports whether a change's before or after is empty or JSON null: no object.
func isNull(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || string(t) == "null"
}

// sameSpec reports whether two specs are the same JSON, whatever their key order and spacing.
func sameSpec(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// holders lists the other stored items, applied or applied automatically, that hold one of it.ChangeIDs: an
// automatic price write makes one change per model, so the items of two vendors of one model share it. It reads
// the newest 1000 such items.
func holders(ctx context.Context, d Deps, project string, it core.InboxItem) ([]string, error) {
	if len(it.ChangeIDs) == 0 {
		return nil, nil
	}
	rows, err := d.Store.ListInboxItems(ctx, core.InboxQuery{Project: project, States: []string{core.InboxAutoApplied, core.InboxApplied}})
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, r := range rows {
		if r.ID != it.ID && slices.ContainsFunc(r.ChangeIDs, func(id int64) bool { return slices.Contains(it.ChangeIDs, id) }) {
			keys = append(keys, r.ID)
		}
	}
	return keys, nil
}

// undoMove reverts the family move the item names, refusing a locked family below admin as the family routes do:
// a revert writes only current, so the stored spec decides the lock.
func undoMove(ctx context.Context, d Deps, it core.InboxItem, in ActInput, note string) (ActDone, error) {
	if d.Catalog == nil {
		return ActDone{}, core.Errorf(core.ErrConflict, "the catalog is not built on this server")
	}
	move, err := strconv.ParseInt(strings.TrimPrefix(it.ID, core.InboxFamilyMove+":"), 10, 64)
	if err != nil || move < 1 {
		return ActDone{}, core.Errorf(core.ErrConflict, "inbox item %q names no family move", it.ID)
	}
	family := it.Subject.Name
	obj, err := d.Store.GetObject(ctx, in.Project, core.KindFamily, family)
	if errors.Is(err, core.ErrNotFound) {
		return ActDone{}, core.Errorf(core.ErrConflict, "family %s no longer exists; there is nothing to undo", family)
	}
	if err != nil {
		return ActDone{}, err
	}
	if in.ActorRole != core.RoleAdmin && core.NeedsAdmin(core.KindFamily, obj.Spec, obj.Spec) {
		return ActDone{}, core.Errorf(core.ErrForbidden, "this change to family %s needs the admin role", family)
	}
	res, err := d.Catalog.Revert(ctx, modelcat.RevertRequest{Project: in.Project, Family: family, Version: obj.Version, ExpectedMove: move,
		Reason: note, Actor: in.Actor, ActorKind: in.ActorKind, OnBehalfOf: in.OnBehalfOf, ActorRole: in.ActorRole, DryRun: in.DryRun})
	if err != nil || res.Change == nil {
		return ActDone{}, err
	}
	return ActDone{Changes: []core.Change{*res.Change}}, nil
}

// write runs one audited registry write for an action: the audit fields from in, the version pinned to before
// (nil: create only), and the role rule the object routes apply. It answers the change; none when the spec equals
// the stored one. With in.plan set it writes nothing: it appends the finished put there and answers no change.
func write(ctx context.Context, d Deps, in ActInput, put core.PutObject, before *core.Object) ([]core.Change, error) {
	put.Project, put.Actor, put.ActorKind, put.ActorRole = in.Project, in.Actor, in.ActorKind, in.ActorRole
	put.OnBehalfOf, put.DryRun = in.OnBehalfOf, in.DryRun
	var version int64
	var old, after json.RawMessage
	if before != nil {
		version, old = before.Version, before.Spec
	}
	put.ExpectedVersion = &version
	if !put.Delete {
		after = put.Spec
	}
	if in.ActorRole != core.RoleAdmin && core.NeedsAdmin(put.Kind, old, after) {
		return nil, core.Errorf(core.ErrForbidden, "this change to %s %s needs the admin role", put.Kind, put.Name)
	}
	if in.plan != nil {
		*in.plan = append(*in.plan, put)
		return nil, nil
	}
	_, ch, err := d.Store.Put(ctx, put)
	if errors.Is(err, core.ErrNoChange) {
		return nil, nil
	}
	if err != nil || ch == nil {
		return nil, err
	}
	return []core.Change{*ch}, nil
}
