// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
)

// Renames. A put with RenameFrom moves the object called RenameFrom to Name: the object row takes the new name at
// the next version, every change row of the old name is relabelled so its versions continue under the new one, the
// old name becomes a former name of the new one (recordRename), and the live side state keyed by the name moves
// with it (renameSideState). The batch checks read a rename as a write of the new name and a delete of the old one
// (withRenameDeletes), so a reference the batch leaves on the old name is refused as a delete's would be.

// sideColumn is a column of a live table that holds an object's name.
type sideColumn struct{ Table, Column string }

// renameSideState is the live state that moves with a renamed object, by kind: for an operation its picks, its
// cache plans and its batch jobs (a job's stored spec keeps the name it was created with; nothing reads it after
// create); for a vendor its learned capacity, billing holds, imported bills, catalog listings, tenant keys, batch
// chunks and cache calibrations; for a budget its counters, leases and fired alerts; for an alert its state and
// events. A batch chunk in flight carries its model to the ledger rows it writes when it ends, so it follows a model
// rename too. History keeps the name each row was written with: calls, calls_hourly, call_verdicts, verdict_daily,
// response_cache, cache_predictions, cache_alerts, review_items and notices, as do spans, captures and eval runs. A
// budget's budget_defs rows are dropped before they move (resetBudgetDefs reads the rename as a delete of the old
// name), so the recount job counts the budget once more from the ledger. Table and column names come only from this
// list, never from a request.
var renameSideState = map[core.Kind][]sideColumn{
	core.KindOperation: {{"picks", "operation"}, {"cache_plans", "operation"}, {"batch_jobs", "operation"}},
	core.KindModel:     {{"picks", "model"}, {"batch_chunks", "model"}},
	core.KindGroup:     {{"picks", "group_name"}},
	core.KindVendor: {{"vendor_capacity", "vendor"}, {"vendor_holds", "vendor"}, {"vendor_bills", "vendor"},
		{"vendor_listings", "vendor"}, {"tenant_keys", "vendor"}, {"batch_chunks", "vendor"}, {"cache_calibrations", "vendor"}},
	core.KindBudget: {{"budget_defs", "budget"}, {"budget_spend", "budget"}, {"budget_leases", "budget"}, {"budget_alerts", "budget"}},
	core.KindAlert:  {{"alert_states", "alert"}, {"alert_events", "alert"}},
}

// renameSideKeys are, for each column of renameSideState that is part of a unique key, the key's other columns
// (project aside). A process that has not read a rename yet can still write rows under the old name: a lease, an
// alert evaluation, a hold. When the object is renamed back to that name, as an undo does, each of its own rows
// takes the place of the stale row it would collide with; a budget's stale spend comes back with its recount, and
// the stale rows that collide with nothing stay. A column in no unique key is not listed, and its rows under both
// names are all kept. A column whose key is partial is in renameSideEnds instead.
var renameSideKeys = map[sideColumn][]string{
	{"picks", "operation"}:        {"group_name", "tenant", "entity"},
	{"picks", "group_name"}:       {"operation", "tenant", "entity"},
	{"vendor_holds", "vendor"}:    {"key_id"},
	{"vendor_bills", "vendor"}:    {"day"},
	{"vendor_listings", "vendor"}: {"vendor_model"},
	{"budget_defs", "budget"}:     {"def_hash"},
	{"budget_spend", "budget"}:    {"def_hash", "window_start", "bucket"},
	{"budget_leases", "budget"}:   {"def_hash", "window_start", "bucket", "node"},
	{"budget_alerts", "budget"}:   {"def_hash", "bucket", "window_start", "kind", "threshold"},
	{"alert_states", "alert"}:     {"series"},
}

// renameSideEnds are, for a column of renameSideState whose table's unique key is partial, the statement that ends
// the stale rows a move would collide with, where renameSideKeys would delete them: only active cache plans are
// unique per operation and variant (cache_plans_one_active), and an ended plan is the planner's history. The renamed
// operation's own active plan of a variant replaces a stale active one under the name it takes, as the planner ends a
// plan it replaces. $1 is the project, $2 the name the object leaves and $3 the name it takes.
var renameSideEnds = map[sideColumn]string{
	{"cache_plans", "operation"}: `UPDATE cache_plans n SET active = false, ended_at = now(), end_reason = 'replaced'
		WHERE n.project = $1 AND n.operation = $3 AND n.active
		AND EXISTS (SELECT 1 FROM cache_plans o WHERE o.project = $1 AND o.operation = $2 AND o.active AND o.variant = n.variant)`,
}

// renameGuards refuse a rename whose live state cannot follow it, by kind. They run in checkRename, so a dry run
// reports them too.
var renameGuards = map[core.Kind]func(ctx context.Context, tx pgx.Tx, project, from string) error{
	core.KindVendor: vendorRenameGuard,
}

// vendorRenameGuard refuses a vendor with tenant keys that are not revoked: each is sealed with its vendor's name
// (secretbox.TenantKeyAAD), and the store holds no box to seal it again under the new one. A revoked key holds
// nothing sealed, so its row moves.
func vendorRenameGuard(ctx context.Context, tx pgx.Tx, project, from string) error {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_keys WHERE project = $1 AND vendor = $2 AND sealed IS NOT NULL`,
		project, from).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	keys := "tenant keys"
	if n == 1 {
		keys = "tenant key"
	}
	return core.Errorf(core.ErrConflict, "vendor %s holds %d %s, each sealed to the vendor's name; revoke them, rename the vendor, "+
		"then add them again under the new name", from, n, keys)
}

// withRenameDeletes is puts with, after each rename, a delete of the name it leaves: what every batch check reads
// as the batch's end state. It is never written.
func withRenameDeletes(puts []core.PutObject) []core.PutObject {
	out := make([]core.PutObject, 0, len(puts))
	for _, p := range puts {
		out = append(out, p)
		if p.RenameFrom != "" && p.RenameFrom != p.Name {
			d := p
			d.Name, d.RenameFrom, d.Delete, d.Spec = p.RenameFrom, "", true, nil
			out = append(out, d)
		}
	}
	return out
}

// movedBefore is before with each rename of puts applied as a pure move: the object under its new name, and every
// field of an object that named the old name (refs.Find) naming the new one. A check that compares the state before
// a batch with the state after it by name then reads a renamed object as the same object, not as a delete and a
// create: a rename loosens no privacy, lowers no eval gate and adds no problem the object already had. It returns
// before itself when puts hold no rename, and never changes before.
func movedBefore(before map[objKey]json.RawMessage, puts []core.PutObject) map[objKey]json.RawMessage {
	if !slices.ContainsFunc(puts, func(p core.PutObject) bool { return p.RenameFrom != "" }) {
		return before
	}
	objs := refs.Objects{}
	for k, spec := range before {
		if objs[k.Kind] == nil {
			objs[k.Kind] = map[string]json.RawMessage{}
		}
		objs[k.Kind][k.Name] = spec
	}
	for _, p := range puts {
		if _, ok := objs[p.Kind][p.RenameFrom]; !ok || p.RenameFrom == "" {
			continue
		}
		for _, ref := range refs.Find(objs, p.Kind, p.RenameFrom) {
			if spec, err := refs.Rewrite(objs[ref.Kind][ref.Name], ref.Path, p.Name); err == nil {
				objs[ref.Kind][ref.Name] = spec
			}
		}
		objs[p.Kind][p.Name] = objs[p.Kind][p.RenameFrom]
		delete(objs[p.Kind], p.RenameFrom)
	}
	out := make(map[objKey]json.RawMessage, len(before))
	for kind, m := range objs {
		for name, spec := range m {
			out[objKey{kind, name}] = spec
		}
	}
	return out
}

// formerOf is the live object of kind that name is a former name of. A former name whose object is gone is no one's.
func formerOf(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, name string) (string, bool, error) {
	var cur string
	err := tx.QueryRow(ctx, `SELECT f.name FROM registry_former_names f
		JOIN registry_objects o ON o.project = f.project AND o.kind = f.kind AND o.name = f.name AND NOT o.deleted
		WHERE f.project = $1 AND f.kind = $2 AND f.former = $3`, project, string(kind), name).Scan(&cur)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return cur, err == nil, err
}

// nameKinds are the kinds whose objects answer to one shared name with kind's: a call's model names a model or a
// family alike.
func nameKinds(kind core.Kind) []core.Kind {
	if kind == core.KindModel || kind == core.KindFamily {
		return []core.Kind{core.KindModel, core.KindFamily}
	}
	return []core.Kind{kind}
}

// formerOwner is the live object, of kind or a kind that shares its names (nameKinds), that name is a former name of.
func formerOwner(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, name string) (core.Kind, string, bool, error) {
	for _, k := range nameKinds(kind) {
		if owner, ok, err := formerOf(ctx, tx, project, k, name); err != nil || ok {
			return k, owner, ok, err
		}
	}
	return "", "", false, nil
}

// formerNameTaken is the refusal of a write that would give name, a former name of the live object owner of kind,
// to another object: calls that name it run on owner.
func formerNameTaken(kind core.Kind, name, owner string) error {
	return core.Errorf(core.ErrConflict, "%s %s is a former name of %s %s, and calls to it run there; pick another name",
		kind, name, kind, owner)
}

// checkRename checks a put that moves the object called in.RenameFrom to in.Name, and plans it: the moved object at
// the next version of the old one, its change with renamed_from. It reads both rows FOR UPDATE. A rename back to a
// former name of the same object is allowed; any other name with a row, live or deleted, or that is a former name of
// another live object, is refused.
func (s *PG) checkRename(ctx context.Context, tx pgx.Tx, in core.PutObject, canon json.RawMessage) (*planned, error) {
	from, to := in.RenameFrom, in.Name
	switch {
	case in.Delete:
		return nil, core.Errorf(core.ErrInvalid, "a rename cannot delete %s %s", in.Kind, from)
	case from == to:
		return nil, core.Errorf(core.ErrInvalid, "%s %s is already named %s", in.Kind, from, to)
	}
	var cur int64
	var stored []byte
	var deleted bool
	err := tx.QueryRow(ctx, `SELECT version, spec, deleted FROM registry_objects
		WHERE project = $1 AND kind = $2 AND name = $3 FOR UPDATE`, in.Project, string(in.Kind), from).Scan(&cur, &stored, &deleted)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && deleted {
		return nil, core.Errorf(core.ErrNotFound, "%s %s does not exist", in.Kind, from)
	}
	if err != nil {
		return nil, err
	}
	if in.ExpectedVersion != nil && *in.ExpectedVersion != cur {
		return nil, core.Errorf(core.ErrVersionConflict, "%s %s is at version %d; the write expected version %d",
			in.Kind, from, cur, *in.ExpectedVersion)
	}
	var toDeleted bool
	switch err := tx.QueryRow(ctx, `SELECT deleted FROM registry_objects WHERE project = $1 AND kind = $2 AND name = $3 FOR UPDATE`,
		in.Project, string(in.Kind), to).Scan(&toDeleted); {
	case err == nil && !toDeleted:
		return nil, core.Errorf(core.ErrConflict, "%s %s already exists", in.Kind, to)
	case err == nil:
		return nil, core.Errorf(core.ErrConflict, "%s %s was deleted, and its history keeps the name; pick another name", in.Kind, to)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	if ownerKind, owner, ok, err := formerOwner(ctx, tx, in.Project, in.Kind, to); err != nil {
		return nil, err
	} else if ok && (ownerKind != in.Kind || owner != from) {
		return nil, formerNameTaken(ownerKind, to, owner)
	}
	if guard := renameGuards[in.Kind]; guard != nil {
		if err := guard(ctx, tx, in.Project, from); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	return &planned{exists: true, dryRun: in.DryRun, renameFrom: from,
		obj: core.Object{Project: in.Project, Kind: in.Kind, Name: to, Version: cur + 1, Spec: canon, UpdatedAt: now, UpdatedBy: in.Actor},
		change: core.Change{Project: in.Project, Kind: in.Kind, Name: to, Version: cur + 1, Before: stored, After: canon,
			Reason: in.Reason, Actor: in.Actor, ActorKind: in.ActorKind, OnBehalfOf: in.OnBehalfOf, RevertOf: in.RevertOf,
			RenamedFrom: from, CreatedAt: now}}, nil
}

// moveObject renames the object row, relabels its history, records the former name and moves the live side state,
// in tx. It sets *updatedAt to the row's new time. The rename's own change row is inserted after it, by write.
func (s *PG) moveObject(ctx context.Context, tx pgx.Tx, pl *planned, updatedAt *time.Time) error {
	o, from := pl.obj, pl.renameFrom
	if err := tx.QueryRow(ctx, `UPDATE registry_objects SET name = $4, version = $5, spec = $6, deleted = false, updated_at = now(), updated_by = $7
		WHERE project = $1 AND kind = $2 AND name = $3 RETURNING updated_at`,
		o.Project, string(o.Kind), from, o.Name, o.Version, []byte(o.Spec), o.UpdatedBy).Scan(updatedAt); err != nil {
		// checkRename found the new name free: a writer that took it since is a version conflict, as for an insert.
		if err = pgError(err, "", ""); errors.Is(err, core.ErrExists) {
			err = core.Errorf(core.ErrVersionConflict, "%s %s was created by another write at the same time", o.Kind, o.Name)
		}
		return err
	}
	// The change webhook sends only ids above its cursor, so these rows are not sent again under the new name.
	if _, err := tx.Exec(ctx, `UPDATE registry_changes SET name = $4 WHERE project = $1 AND kind = $2 AND name = $3`,
		o.Project, string(o.Kind), from, o.Name); err != nil {
		return err
	}
	if err := recordRename(ctx, tx, o.Project, o.Kind, from, o.Name); err != nil {
		return err
	}
	for _, c := range renameSideState[o.Kind] {
		if q := renameSideEnds[c]; q != "" {
			if _, err := tx.Exec(ctx, q, o.Project, from, o.Name); err != nil {
				return fmt.Errorf("end %s.%s: %w", c.Table, c.Column, err)
			}
		}
		if key := renameSideKeys[c]; len(key) > 0 {
			same := make([]string, len(key))
			for i, k := range key {
				same[i] = fmt.Sprintf("o.%s = n.%s", k, k)
			}
			if _, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s n WHERE n.project = $1 AND n.%s = $3
				AND EXISTS (SELECT 1 FROM %s o WHERE o.project = $1 AND o.%s = $2 AND %s)`,
				c.Table, c.Column, c.Table, c.Column, strings.Join(same, " AND ")), o.Project, from, o.Name); err != nil {
				return fmt.Errorf("clear %s.%s: %w", c.Table, c.Column, err)
			}
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET %s = $3 WHERE project = $1 AND %s = $2`, c.Table, c.Column, c.Column),
			o.Project, from, o.Name); err != nil {
			return fmt.Errorf("move %s.%s: %w", c.Table, c.Column, err)
		}
	}
	if err := dropRenamedInbox(ctx, tx, o.Project, o.Kind, from, o.Name); err != nil {
		return err
	}
	return moveRenamedEvals(ctx, tx, pl)
}
