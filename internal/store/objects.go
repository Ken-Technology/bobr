// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

const objectColumns = `project, kind, name, version, spec, deleted, updated_at, updated_by`

// scanObject reads one row of objectColumns. Its spec comes back in Go struct
// order, re-marshaled through the struct DecodeSpec returns for its kind. A
// spec this binary cannot decode, such as one a newer version wrote, comes
// back as stored, so it can still be read, exported and fixed: a write decodes
// strictly and refuses it until the unknown parts are gone.
func scanObject(row pgx.Row) (core.Object, error) {
	var o core.Object
	var kind string
	var spec []byte
	if err := row.Scan(&o.Project, &kind, &o.Name, &o.Version, &spec, &o.Deleted, &o.UpdatedAt, &o.UpdatedBy); err != nil {
		return o, err
	}
	o.Kind = core.Kind(kind)
	o.UpdatedAt = o.UpdatedAt.UTC()
	o.Spec = spec
	if canon, err := canonical(o.Kind, spec); err == nil {
		o.Spec = canon
	}
	return o, nil
}

// canonical decodes a spec for its kind and marshals it again, so its keys come in Go struct order.
func canonical(kind core.Kind, spec []byte) (json.RawMessage, error) {
	decoded, err := core.DecodeSpec(kind, spec)
	if err != nil {
		return nil, err
	}
	return json.Marshal(decoded)
}

// GetObject returns one live object.
func (s *PG) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	o, err := scanObject(s.pool.QueryRow(ctx, `SELECT `+objectColumns+` FROM registry_objects
		WHERE project = $1 AND kind = $2 AND name = $3 AND NOT deleted`, project, string(kind), name))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("%s %s does not exist", kind, name), "")
	}
	return &o, nil
}

// ListObjects returns the live objects of one kind, by name.
func (s *PG) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+objectColumns+` FROM registry_objects
		WHERE project = $1 AND kind = $2 AND NOT deleted ORDER BY name COLLATE "C"`, project, string(kind))
	objs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Object, error) { return scanObject(row) })
	if err != nil {
		return nil, err
	}
	if objs == nil {
		objs = []core.Object{}
	}
	return objs, nil
}

// Put writes one object and its change row in one transaction.
func (s *PG) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	var obj *core.Object
	var ch *core.Change
	err := s.writeTx(ctx, []string{in.Project}, func(tx pgx.Tx) error {
		var err error
		obj, ch, err = s.put(ctx, tx, in)
		if err == nil && in.DryRun {
			return errDryRun
		}
		return err
	})
	switch {
	case errors.Is(err, core.ErrNoChange):
		return obj, nil, err // the current object
	case err != nil:
		return nil, nil, err
	}
	return obj, ch, nil
}

// PutMany writes every put in one transaction: all of them or none. It checks
// every put before it writes the first, so a batch that a check refuses
// writes nothing at all.
func (s *PG) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	objs, changes := []core.Object{}, []core.Change{}
	if len(puts) == 0 {
		return objs, changes, nil
	}
	type id struct {
		project string
		kind    core.Kind
		name    string
	}
	seen := map[id]bool{}
	for _, p := range puts {
		if p.DryRun != puts[0].DryRun {
			return nil, nil, core.Errorf(core.ErrInvalid, "every write of a batch must be a dry run, or none")
		}
		// A rename writes two names: the one it leaves and the one it takes.
		names := []string{p.Name}
		if p.RenameFrom != "" && p.RenameFrom != p.Name {
			names = append(names, p.RenameFrom)
		}
		for _, name := range names {
			k := id{p.Project, p.Kind, name}
			if seen[k] {
				return nil, nil, core.Errorf(core.ErrInvalid, "%s %s is written twice in one batch", p.Kind, name)
			}
			seen[k] = true
		}
	}

	// A change set is one bulk edit of one project, bounded so its transaction holds the project's lock briefly.
	setIn, setOut, inSet := core.ChangeSetOf(ctx)
	if inSet {
		if len(puts) > core.MaxChangeSetWrites {
			return nil, nil, core.Errorf(core.ErrInvalid, "a change set holds at most %d writes, not %d", core.MaxChangeSetWrites, len(puts))
		}
		for _, p := range puts {
			if p.Project != puts[0].Project {
				return nil, nil, core.Errorf(core.ErrInvalid, "a change set belongs to one project, not %s and %s", puts[0].Project, p.Project)
			}
		}
	}

	projects := make([]string, len(puts))
	for i, p := range puts {
		projects[i] = p.Project
	}
	// The batch as every batch check reads it: a rename also ends its old name.
	ended := withRenameDeletes(puts)
	err := s.writeTx(ctx, projects, func(tx pgx.Tx) error {
		// Each put is about its own object, so checking them all first sees what
		// running them one after the other would see.
		var plans []*planned
		var changed []core.PutObject
		for _, p := range puts {
			pl, err := s.check(ctx, tx, p)
			if errors.Is(err, core.ErrNoChange) {
				continue
			}
			if err == nil {
				err = s.checkVendors(ctx, tx, p, ended)
			}
			if err == nil {
				err = s.checkNameShared(ctx, tx, p, ended)
			}
			if err != nil {
				return namedPut(p, err)
			}
			plans = append(plans, pl)
			changed = append(changed, p)
		}
		// The names the whole batch leaves: an operation may come before its group. Its error names its own objects.
		if err := s.checkRefs(ctx, tx, withRenameDeletes(changed)); err != nil {
			return err
		}
		if err := s.checkBudgetCap(ctx, tx, ended); err != nil {
			return err
		}
		if err := s.checkRateLimitCap(ctx, tx, ended); err != nil {
			return err
		}
		if err := s.checkTenancy(ctx, tx, withRenameDeletes(changed)); err != nil {
			return err
		}
		if err := s.checkThinking(ctx, tx, withRenameDeletes(changed)); err != nil {
			return err
		}
		if inSet {
			if err := s.stampChangeSet(ctx, tx, puts[0], setIn, setOut, plans); err != nil {
				return err
			}
		}
		for _, pl := range plans {
			obj, ch, err := s.write(ctx, tx, pl)
			if err != nil {
				return named(pl.obj.Kind, pl.obj.Name, err)
			}
			objs = append(objs, *obj)
			changes = append(changes, *ch)
		}
		if puts[0].DryRun {
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return objs, changes, nil
}

// named puts "<kind> <name>: " before an error of a batch, unless its message already starts with that
// object, as "<kind> <name> " or "<kind> <name>:".
func named(kind core.Kind, name string, err error) error {
	if obj := string(kind) + " " + name; strings.HasPrefix(err.Error(), obj+" ") || strings.HasPrefix(err.Error(), obj+":") {
		return err
	}
	return fmt.Errorf("%s %s: %w", kind, name, err)
}

// put is one registry write inside tx: check, then write.
func (s *PG) put(ctx context.Context, tx pgx.Tx, in core.PutObject) (*core.Object, *core.Change, error) {
	pl, err := s.check(ctx, tx, in)
	if err != nil {
		if pl != nil {
			return &pl.obj, nil, err // ErrNoChange: the current object
		}
		return nil, nil, err
	}
	// A rename is read as two writes by the checks that take a batch: the new name, and the end of the old one.
	batch := withRenameDeletes([]core.PutObject{in})
	var others []core.PutObject // nil unless a rename: the per-put checks then read the table, as before
	if in.RenameFrom != "" {
		others = batch
	}
	if err := s.checkVendors(ctx, tx, in, others); err != nil {
		return nil, nil, err
	}
	if err := s.checkNameShared(ctx, tx, in, others); err != nil {
		return nil, nil, err
	}
	if err := s.checkRefs(ctx, tx, batch); err != nil {
		return nil, nil, err
	}
	if err := s.checkBudgetCap(ctx, tx, batch); err != nil {
		return nil, nil, err
	}
	if err := s.checkRateLimitCap(ctx, tx, batch); err != nil {
		return nil, nil, err
	}
	if err := s.checkTenancy(ctx, tx, batch); err != nil {
		return nil, nil, err
	}
	if err := s.checkThinking(ctx, tx, batch); err != nil {
		return nil, nil, err
	}
	return s.write(ctx, tx, pl)
}

// namedPut is named for one put of a batch. A rename's error may name the object it moves, by its old name; that
// error is already named.
func namedPut(p core.PutObject, err error) error {
	if old := string(p.Kind) + " " + p.RenameFrom; p.RenameFrom != "" &&
		(strings.HasPrefix(err.Error(), old+" ") || strings.HasPrefix(err.Error(), old+":")) {
		return err
	}
	return named(p.Kind, p.Name, err)
}

// checkNameShared refuses a write that would leave a model and a family with one live name in a project.
// Objects are read as the batch will leave them.
func (s *PG) checkNameShared(ctx context.Context, tx pgx.Tx, in core.PutObject, batch []core.PutObject) error {
	other := core.KindFamily
	switch {
	case in.Delete:
		return nil
	case in.Kind == core.KindFamily:
		other = core.KindModel
	case in.Kind != core.KindModel:
		return nil
	}
	spec, err := s.specAfter(ctx, tx, in.Project, other, in.Name, batch)
	if err != nil {
		return err
	}
	if spec != nil {
		return core.Errorf(core.ErrConflict, "%s %s: a %s named %s exists; a model and a family cannot share a name", in.Kind, in.Name, other, in.Name)
	}
	return nil
}

// planned is a checked write: the object and change it makes.
type planned struct {
	exists     bool // a row exists, live or deleted
	dryRun     bool
	renameFrom string // a rename: the name the object leaves (moveObject)
	obj        core.Object
	change     core.Change
}

// check validates one put and reads its object row FOR UPDATE. It writes
// nothing. When the spec equals the stored one it returns the current object
// in the plan, with ErrNoChange.
func (s *PG) check(ctx context.Context, tx pgx.Tx, in core.PutObject) (*planned, error) {
	switch {
	case !slices.Contains(core.AllKinds, in.Kind):
		return nil, core.Errorf(core.ErrInvalid, "unknown kind %q", in.Kind)
	case !core.ValidObjectName(in.Kind, in.Name):
		return nil, invalidObjectName(in.Kind, in.Name)
	case in.Kind == core.KindSettings && in.Name != "project":
		return nil, core.Errorf(core.ErrInvalid, "the settings object is named project, not %q", in.Name)
	case in.Actor == "":
		return nil, core.Errorf(core.ErrInvalid, "a write needs an actor")
	case !validActorKind(in.ActorKind):
		return nil, core.Errorf(core.ErrInvalid, "actor kind must be key, user or system, not %q", in.ActorKind)
	}
	var canon json.RawMessage
	if !in.Delete {
		var err error
		if canon, err = canonical(in.Kind, in.Spec); err != nil {
			return nil, core.Errorf(core.ErrInvalid, "%s", err.Error())
		}
	}
	if in.RenameFrom != "" {
		return s.checkRename(ctx, tx, in, canon)
	}

	var (
		cur       int64
		stored    []byte
		deleted   bool
		updatedAt time.Time
		updatedBy string
	)
	err := tx.QueryRow(ctx, `SELECT version, spec, deleted, updated_at, updated_by FROM registry_objects
		WHERE project = $1 AND kind = $2 AND name = $3 FOR UPDATE`, in.Project, string(in.Kind), in.Name,
	).Scan(&cur, &stored, &deleted, &updatedAt, &updatedBy)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	live := exists && !deleted

	if in.ExpectedVersion != nil {
		want := int64(0)
		if live {
			want = cur
		}
		if *in.ExpectedVersion != want {
			state := fmt.Sprintf("is at version %d", cur)
			switch {
			case live && *in.ExpectedVersion == 0:
				state = fmt.Sprintf("already exists, at version %d", cur)
			case !live && cur > 0:
				state = fmt.Sprintf("was deleted at version %d", cur)
			case !live:
				state = "does not exist"
			}
			return nil, core.Errorf(core.ErrVersionConflict, "%s %s %s; the write expected version %d",
				in.Kind, in.Name, state, *in.ExpectedVersion)
		}
	}
	if in.Delete && !live {
		return nil, core.Errorf(core.ErrNotFound, "%s %s does not exist", in.Kind, in.Name)
	}
	if !in.Delete && !live {
		// A create under a former name of a live object would take the calls that name it from that object.
		if ownerKind, owner, ok, err := formerOwner(ctx, tx, in.Project, in.Kind, in.Name); err != nil {
			return nil, err
		} else if ok {
			return nil, formerNameTaken(ownerKind, in.Name, owner)
		}
	}
	if !in.Delete && live && sameJSON(canon, stored) {
		return &planned{obj: core.Object{Project: in.Project, Kind: in.Kind, Name: in.Name, Version: cur, Spec: canon,
			UpdatedAt: updatedAt.UTC(), UpdatedBy: updatedBy}}, core.ErrNoChange
	}

	now := time.Now().UTC()
	pl := &planned{
		exists: exists,
		dryRun: in.DryRun,
		obj: core.Object{Project: in.Project, Kind: in.Kind, Name: in.Name, Version: cur + 1, Spec: canon,
			Deleted: in.Delete, UpdatedAt: now, UpdatedBy: in.Actor},
		change: core.Change{Project: in.Project, Kind: in.Kind, Name: in.Name, Version: cur + 1, After: canon,
			Reason: in.Reason, Actor: in.Actor, ActorKind: in.ActorKind, OnBehalfOf: in.OnBehalfOf, RevertOf: in.RevertOf,
			OriginAt: in.OriginAt, OriginBy: in.OriginBy, CreatedAt: now},
	}
	if live {
		pl.change.Before = stored
	}
	if in.Delete {
		// A deleted object keeps its last spec.
		pl.obj.Spec = stored
		if c, err := canonical(in.Kind, stored); err == nil {
			pl.obj.Spec = c
		}
	}
	return pl, nil
}

// invalidObjectName is the error for a bad name of kind: the prompt name rule for the two prompt kinds,
// invalidName's for every other kind.
func invalidObjectName(kind core.Kind, name string) error {
	if kind == core.KindPrompt || kind == core.KindPromptLabels {
		return core.Errorf(core.ErrInvalid, "%s name %q must be 1-256 characters: segments of a-z, 0-9, '.', '_' and '-', "+
			"each starting with a letter or digit, joined by '/', with no '..'", kind, name)
	}
	return invalidName(string(kind), name)
}

// write upserts the object row and inserts its change row. A write that marks an
// operation sensitive also deletes its stored text (purgeSensitive). A dry run
// writes nothing and returns the plan, with change ID 0.
func (s *PG) write(ctx context.Context, tx pgx.Tx, pl *planned) (*core.Object, *core.Change, error) {
	obj, ch := pl.obj, pl.change
	if pl.dryRun {
		return &obj, &ch, nil
	}
	var err error
	switch {
	case pl.renameFrom != "":
		err = s.moveObject(ctx, tx, pl, &obj.UpdatedAt)
	case pl.exists:
		err = tx.QueryRow(ctx, `UPDATE registry_objects SET version = $4, spec = $5, deleted = $6, updated_at = now(), updated_by = $7
			WHERE project = $1 AND kind = $2 AND name = $3 RETURNING updated_at`,
			obj.Project, string(obj.Kind), obj.Name, obj.Version, []byte(obj.Spec), obj.Deleted, obj.UpdatedBy).Scan(&obj.UpdatedAt)
	default:
		// A plain insert: when another writer created the object first, the
		// unique violation is a version conflict, never an overwrite.
		err = tx.QueryRow(ctx, `INSERT INTO registry_objects (project, kind, name, version, spec, deleted, updated_by)
			VALUES ($1, $2, $3, $4, $5, false, $6) RETURNING updated_at`,
			obj.Project, string(obj.Kind), obj.Name, obj.Version, []byte(obj.Spec), obj.UpdatedBy).Scan(&obj.UpdatedAt)
		err = pgError(err, "", "")
		if errors.Is(err, core.ErrExists) {
			err = core.Errorf(core.ErrVersionConflict, "%s %s was created by another write at the same time", obj.Kind, obj.Name)
		}
	}
	if err != nil {
		return nil, nil, err
	}
	if err := purgeSensitive(ctx, tx, pl); err != nil {
		return nil, nil, err
	}
	obj.UpdatedAt = obj.UpdatedAt.UTC()
	written, err := insertChange(ctx, tx, ch)
	if err != nil {
		return nil, nil, err
	}
	return &obj, written, nil
}

// sameJSON reports whether two JSON texts decode to equal values. jsonb reorders keys, so bytes never decide.
func sameJSON(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

const changeColumns = `id, project, kind, name, version, before, after, reason, actor, actor_kind, on_behalf_of, revert_of, created_at,
	origin_at, origin_by, change_set, renamed_from`

func scanChange(row pgx.Row) (core.Change, error) {
	var c core.Change
	var kind string
	var before, after []byte
	err := row.Scan(&c.ID, &c.Project, &kind, &c.Name, &c.Version, &before, &after,
		&c.Reason, &c.Actor, &c.ActorKind, &c.OnBehalfOf, &c.RevertOf, &c.CreatedAt, &c.OriginAt, &c.OriginBy,
		&c.ChangeSet, &c.RenamedFrom)
	c.Kind = core.Kind(kind)
	c.Before, c.After = before, after
	c.CreatedAt = c.CreatedAt.UTC()
	if c.OriginAt != nil {
		at := c.OriginAt.UTC()
		c.OriginAt = &at
	}
	return c, err
}

// originChange is the after of the change a stamp writes: the change it stamps and the origin it sets.
type originChange struct {
	ChangeID int64     `json:"change_id"`
	Kind     core.Kind `json:"kind"`
	Name     string    `json:"name"`
	Version  int64     `json:"version"`
	OriginAt time.Time `json:"origin_at"`
	OriginBy string    `json:"origin_by"`
}

// SetChangeOrigin sets the original time and author of a change that has none and answers the change. The stamp
// is a write, so it writes one change of kind origin in the same transaction: named by the stamped change's id,
// with a's actor and reason, no before, and an after that holds the stamped change and the origin it sets. A change
// of a kind in core.ChangeOnlyKinds, such as an earlier stamp's origin change, has no version to date: it is
// ErrInvalid.
func (s *PG) SetChangeOrigin(ctx context.Context, project string, id int64, at time.Time, by string, a core.Audit) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	changeOnly := make([]string, len(core.ChangeOnlyKinds))
	for i, k := range core.ChangeOnlyKinds {
		changeOnly[i] = string(k)
	}
	var c core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		var err error
		c, err = scanChange(tx.QueryRow(ctx, `UPDATE registry_changes SET origin_at = $3, origin_by = $4
			WHERE project = $1 AND id = $2 AND origin_at IS NULL AND kind <> ALL($5) RETURNING `+changeColumns,
			project, id, at.UTC(), by, changeOnly))
		if errors.Is(err, pgx.ErrNoRows) {
			var kind string
			err := tx.QueryRow(ctx, `SELECT kind FROM registry_changes WHERE project = $1 AND id = $2`, project, id).Scan(&kind)
			if errors.Is(err, pgx.ErrNoRows) {
				return core.Errorf(core.ErrNotFound, "change %d does not exist", id)
			}
			if err != nil {
				return err
			}
			if slices.Contains(changeOnly, kind) {
				return core.Errorf(core.ErrInvalid, "%s has no origin", core.AKindChange(core.Kind(kind)))
			}
			return core.Errorf(core.ErrConflict, "change %d already has an origin", id)
		}
		if err != nil {
			return err
		}
		after, err := json.Marshal(originChange{ChangeID: c.ID, Kind: c.Kind, Name: c.Name, Version: c.Version,
			OriginAt: *c.OriginAt, OriginBy: c.OriginBy})
		if err != nil {
			return err
		}
		_, err = auditedChange(ctx, tx, project, core.KindOrigin, strconv.FormatInt(id, 10), nil, after, a)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// GetChange returns one change of the project.
func (s *PG) GetChange(ctx context.Context, project string, id int64) (*core.Change, error) {
	c, err := scanChange(s.pool.QueryRow(ctx, `SELECT `+changeColumns+` FROM registry_changes
		WHERE project = $1 AND id = $2`, project, id))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("change %d does not exist", id), "")
	}
	return &c, nil
}

// ListChanges returns changes newest first, a page at a time.
func (s *PG) ListChanges(ctx context.Context, project string, kind core.Kind, name string, beforeID int64, limit int) ([]core.Change, error) {
	return s.ListChangesBy(ctx, project, core.ChangeFilter{Kind: kind, Name: name, BeforeID: beforeID, Limit: limit})
}

// ListChangesBy returns changes newest first, a page at a time. With CollapseSets, a change set appears once, as its
// newest change of the kind and name asked for. The cursor stays out of that newest change, so a later page does not
// bring a set back as an older change of it.
func (s *PG) ListChangesBy(ctx context.Context, project string, f core.ChangeFilter) ([]core.Change, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	rows, _ := s.pool.Query(ctx, `SELECT `+changeColumns+` FROM registry_changes c
		WHERE project = $1 AND ($2::text = '' OR kind = $2) AND ($3::text = '' OR name = $3) AND ($4::bigint = 0 OR id < $4)
		  AND ($6::bigint = 0 OR change_set = $6)
		  AND (NOT $7::boolean OR change_set IS NULL OR id = (SELECT max(m.id) FROM registry_changes m
		        WHERE m.project = c.project AND m.change_set = c.change_set
		          AND ($2::text = '' OR m.kind = $2) AND ($3::text = '' OR m.name = $3)))
		ORDER BY id DESC LIMIT $5`, project, string(f.Kind), f.Name, f.BeforeID, limit, f.ChangeSet, f.CollapseSets)
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Change, error) { return scanChange(row) })
	if err != nil {
		return nil, err
	}
	if changes == nil {
		changes = []core.Change{}
	}
	return changes, nil
}

// LastChangeID returns the highest change id of the project, 0 when it has none.
func (s *PG) LastChangeID(ctx context.Context, project string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(max(id), 0) FROM registry_changes WHERE project = $1`, project).Scan(&id)
	return id, err
}

// LoadSnapshot reads every live object of the project in one consistent read. An object that does not decode is
// left out and named in Skipped and SkippedNames, so one bad object cannot stop the rest of the project, its revoked
// keys included, from loading; a group, override or settings object keeps its privacy requirement in
// SkippedPrivacy. Writes still decode strictly.
func (s *PG) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	snap := &core.Snapshot{
		Project:      project,
		Vendors:      map[string]core.VendorSpec{},
		Models:       map[string]core.ModelSpec{},
		ModelVersion: map[string]int64{},
		Groups:       map[string]core.GroupSpec{},
		Operations:   map[string]core.OperationSpec{},
		Overrides:    []core.OverrideSpec{},
		Experiments:  map[string]core.ExperimentSpec{},
		Secrets:      map[string][]byte{},
		Keys:         map[string]core.APIKey{},

		Families:       map[string]core.FamilySpec{},
		FamilyVersion:  map[string]int64{},
		CatalogSources: map[string]core.CatalogSourceSpec{},

		Budgets: map[string]core.BudgetSpec{},

		RateLimits: map[string]core.RateLimitSpec{},
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE name = $1)`, project).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return core.Errorf(core.ErrNotFound, "project %s does not exist", project)
		}
		if err := tx.QueryRow(ctx, `SELECT COALESCE(max(id), 0) FROM registry_changes WHERE project = $1`, project).Scan(&snap.LastChangeID); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `SELECT kind, name, version, spec FROM registry_objects
			WHERE project = $1 AND NOT deleted ORDER BY kind, name COLLATE "C"`, project)
		defer rows.Close()
		for rows.Next() {
			var kind, name string
			var version int64
			var spec []byte
			if err := rows.Scan(&kind, &name, &version, &spec); err != nil {
				return err
			}
			decoded, err := core.DecodeSpec(core.Kind(kind), spec)
			if err != nil {
				snap.Skipped = append(snap.Skipped, fmt.Sprintf("%s %s: %v", kind, name, err))
				if snap.SkippedNames == nil {
					snap.SkippedNames = map[core.Kind][]string{}
				}
				snap.SkippedNames[core.Kind(kind)] = append(snap.SkippedNames[core.Kind(kind)], name)
				// tenancy: a skipped group, override or settings object keeps its privacy requirement.
				if sp, ok := core.ReadSkippedPrivacy(core.Kind(kind), name, spec); ok {
					snap.SkippedPrivacy = append(snap.SkippedPrivacy, sp)
				}
				continue
			}
			switch v := decoded.(type) {
			case *core.VendorSpec:
				snap.Vendors[name] = *v
			case *core.ModelSpec:
				snap.Models[name] = *v
				snap.ModelVersion[name] = version
			case *core.GroupSpec:
				snap.Groups[name] = *v
			case *core.OperationSpec:
				snap.Operations[name] = *v
			case *core.OverrideSpec:
				snap.Overrides = append(snap.Overrides, *v)
			case *core.SettingsSpec:
				if name == "project" {
					snap.Settings = *v
				}
			case *core.ExperimentSpec:
				snap.Experiments[name] = *v

			// catalog: family, catalog_source
			case *core.FamilySpec:
				snap.Families[name] = *v
				snap.FamilyVersion[name] = version
			case *core.CatalogSourceSpec:
				snap.CatalogSources[name] = *v

			// budgets: budget
			case *core.BudgetSpec:
				snap.Budgets[name] = v.Defaults()

			// rate limits: rate_limit
			case *core.RateLimitSpec:
				snap.RateLimits[name] = v.Defaults()
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		snap.IndexRunning() // ab: the experiment in force on each operation, so a call scans none
		former, err := loadFormerNames(ctx, tx, project)
		if err != nil {
			return err
		}
		snap.FormerNames = former

		// The sealed secrets, so a call reads none from the database, and the live keys, so the key check refuses
		// any other key with no query and serves these while the database does not answer.
		secrets, _ := tx.Query(ctx, `SELECT name, ciphertext FROM secrets WHERE project = $1`, project)
		var name string
		var sealed []byte
		if _, err := pgx.ForEachRow(secrets, []any{&name, &sealed}, func() error {
			snap.Secrets[name] = slices.Clone(sealed)
			return nil
		}); err != nil {
			return err
		}
		keys, _ := tx.Query(ctx, `SELECT sha256, `+keyColumns+` FROM api_keys WHERE project = $1 AND revoked_at IS NULL`, project)
		defer keys.Close()
		for keys.Next() {
			var hash, role, grants string
			var k core.APIKey
			if err := keys.Scan(&hash, &k.ID, &k.Project, &k.Name, &role, &k.Prefix, &k.CreatedAt, &k.RevokedAt,
				&k.Tenant, &grants, &k.Client); err != nil { // the key's tenant, grants and client, in keyColumns' order
				return err
			}
			k.Role, k.CreatedAt, k.Grants = core.Role4Key(role), k.CreatedAt.UTC(), splitGrants(grants)
			snap.Keys[hash] = k
		}
		if err := keys.Err(); err != nil {
			return err
		}
		if err := loadTenancy(ctx, tx, snap); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	snap.IndexModelAliases()
	return snap, nil
}
