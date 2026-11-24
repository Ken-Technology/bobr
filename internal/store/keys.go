// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

const keyColumns = `id, project, name, role, prefix, created_at, revoked_at`

func scanKey(row pgx.Row) (core.APIKey, error) {
	var k core.APIKey
	var role string
	err := row.Scan(&k.ID, &k.Project, &k.Name, &role, &k.Prefix, &k.CreatedAt, &k.RevokedAt)
	k.Role = core.Role4Key(role)
	k.CreatedAt = k.CreatedAt.UTC()
	if k.RevokedAt != nil {
		t := k.RevokedAt.UTC()
		k.RevokedAt = &t
	}
	return k, err
}

// keyJSON is what a key's change row holds: its name and role, never the key.
func keyJSON(name string, role core.Role4Key) []byte {
	b, _ := json.Marshal(struct {
		Name string        `json:"name"`
		Role core.Role4Key `json:"role"`
	}{name, role})
	return b
}

// secretJSON is what a secret's change row holds: its name, never the value.
func secretJSON(name string) []byte {
	b, _ := json.Marshal(struct {
		Name string `json:"name"`
	}{name})
	return b
}

func checkAudit(a core.Audit) error {
	switch {
	case a.Reason == "":
		return core.Errorf(core.ErrInvalid, "a write needs a reason")
	case a.Actor == "":
		return core.Errorf(core.ErrInvalid, "a write needs an actor")
	case !validActorKind(a.ActorKind):
		return core.Errorf(core.ErrInvalid, "actor kind must be key, user or system, not %q", a.ActorKind)
	}
	return nil
}

// validActorKind reports whether k may make a write: a key, a signed-in user, or bobr itself ("system").
// "bootstrap" is written only by CreateProject.
func validActorKind(k string) bool {
	return k == "key" || k == "user" || k == "system"
}

func validRole(r core.Role4Key) bool {
	switch r {
	case core.RoleCall, core.RoleRead, core.RoleChange, core.RoleAdmin:
		return true
	}
	return false
}

// auditedChange writes the change row of a key or secret write. Its version
// counts the change rows of that kind and name, this one included; the key or
// secret row written before it in tx orders two concurrent writers.
func auditedChange(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, name string, before, after []byte, a core.Audit) (*core.Change, error) {
	var n int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM registry_changes WHERE project = $1 AND kind = $2 AND name = $3`,
		project, string(kind), name).Scan(&n); err != nil {
		return nil, err
	}
	return insertChange(ctx, tx, core.Change{
		Project: project, Kind: kind, Name: name, Version: n + 1, Before: before, After: after,
		Reason: a.Reason, Actor: a.Actor, ActorKind: a.ActorKind, OnBehalfOf: a.OnBehalfOf,
	})
}

func insertKey(ctx context.Context, tx pgx.Tx, key core.APIKey, sha256Hex string) error {
	_, err := tx.Exec(ctx, `INSERT INTO api_keys (id, project, name, role, sha256, prefix) VALUES ($1, $2, $3, $4, $5, $6)`,
		key.ID, key.Project, key.Name, string(key.Role), sha256Hex, key.Prefix)
	return pgError(err, "", fmt.Sprintf("key %s already exists", key.Name))
}

// CreateKey stores a new key and its change row.
func (s *PG) CreateKey(ctx context.Context, key core.APIKey, sha256Hex string, a core.Audit) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	if key.Name == "" {
		return nil, core.Errorf(core.ErrInvalid, "a key needs a name")
	}
	if !validRole(key.Role) {
		return nil, core.Errorf(core.ErrInvalid, "role must be call, read, change or admin, not %q", key.Role)
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{key.Project}, func(tx pgx.Tx) error {
		if err := insertKey(ctx, tx, key, sha256Hex); err != nil {
			return err
		}
		var err error
		ch, err = auditedChange(ctx, tx, key.Project, core.KindKey, key.Name, nil, keyJSON(key.Name, key.Role), a)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// FindKey returns the key with this hash, revoked or not.
func (s *PG) FindKey(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
	k, err := scanKey(s.pool.QueryRow(ctx, `SELECT `+keyColumns+` FROM api_keys WHERE sha256 = $1`, sha256Hex))
	if err != nil {
		return nil, pgError(err, "no such key", "")
	}
	return &k, nil
}

// ListKeys returns every key of the project, revoked ones included, oldest first.
func (s *PG) ListKeys(ctx context.Context, project string) ([]core.APIKey, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+keyColumns+` FROM api_keys WHERE project = $1 ORDER BY created_at, id`, project)
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.APIKey, error) { return scanKey(row) })
	if err != nil {
		return nil, err
	}
	if keys == nil {
		keys = []core.APIKey{}
	}
	return keys, nil
}

// RevokeKey revokes a key and writes its change row. A key already revoked is returned as it is, with no change.
// The project's last live admin key is not revoked: the error wraps core.ErrConflict. The count is taken
// under the project's write lock, so two revokes at once cannot leave the project without an admin key.
func (s *PG) RevokeKey(ctx context.Context, project, id string, a core.Audit) (*core.APIKey, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	var key core.APIKey
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		var err error
		key, err = scanKey(tx.QueryRow(ctx, `UPDATE api_keys SET revoked_at = now()
			WHERE project = $1 AND id = $2 AND revoked_at IS NULL RETURNING `+keyColumns, project, id))
		if errors.Is(err, pgx.ErrNoRows) {
			key, err = scanKey(tx.QueryRow(ctx, `SELECT `+keyColumns+` FROM api_keys WHERE project = $1 AND id = $2`, project, id))
			return pgError(err, fmt.Sprintf("key %s does not exist", id), "")
		}
		if err != nil {
			return err
		}
		if key.Role == core.RoleAdmin {
			var live int64
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM api_keys WHERE project = $1 AND role = 'admin' AND revoked_at IS NULL`,
				project).Scan(&live); err != nil {
				return err
			}
			if live == 0 {
				return core.Errorf(core.ErrConflict, "this is the project's last admin key")
			}
		}
		ch, err = auditedChange(ctx, tx, project, core.KindKey, key.Name, keyJSON(key.Name, key.Role), nil, a)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return &key, ch, nil
}

// PutSecret creates or replaces a secret and writes its change row.
func (s *PG) PutSecret(ctx context.Context, project, name string, ciphertext []byte, a core.Audit) (*core.Change, error) {
	if !core.ValidName(name) {
		return nil, invalidName("secret", name)
	}
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		var created bool
		err := tx.QueryRow(ctx, `INSERT INTO secrets (project, name, ciphertext) VALUES ($1, $2, $3)
			ON CONFLICT (project, name) DO UPDATE SET ciphertext = excluded.ciphertext, updated_at = now()
			RETURNING (xmax = 0)`, project, name, ciphertext).Scan(&created)
		if err != nil {
			return pgError(err, "", "")
		}
		var before []byte
		if !created {
			before = secretJSON(name)
		}
		ch, err = auditedChange(ctx, tx, project, core.KindSecret, name, before, secretJSON(name), a)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// GetSecret returns a secret's ciphertext.
func (s *PG) GetSecret(ctx context.Context, project, name string) ([]byte, error) {
	var b []byte
	if err := s.pool.QueryRow(ctx, `SELECT ciphertext FROM secrets WHERE project = $1 AND name = $2`, project, name).Scan(&b); err != nil {
		return nil, pgError(err, fmt.Sprintf("secret %s does not exist", name), "")
	}
	return b, nil
}

// ListSecrets returns the project's secrets by name: names and times, never the ciphertext.
func (s *PG) ListSecrets(ctx context.Context, project string) ([]core.SecretInfo, error) {
	rows, _ := s.pool.Query(ctx, `SELECT name, updated_at FROM secrets WHERE project = $1 ORDER BY name COLLATE "C"`, project)
	secrets, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.SecretInfo, error) {
		var si core.SecretInfo
		err := row.Scan(&si.Name, &si.UpdatedAt)
		si.UpdatedAt = si.UpdatedAt.UTC()
		return si, err
	})
	if err != nil {
		return nil, err
	}
	if secrets == nil {
		secrets = []core.SecretInfo{}
	}
	return secrets, nil
}

// SecretUsers names the live objects that name the secret: vendors by key_ref, then the settings by
// webhook_secret_ref. DeleteSecret refuses a secret that has any.
func (s *PG) SecretUsers(ctx context.Context, project, name string) ([]string, error) {
	return secretUsers(ctx, s.pool, project, name)
}

// secretUsers is SecretUsers on q: the pool, or the transaction of a delete. It reads the specs as JSON, not
// decoded, so an object this binary cannot decode still counts.
func secretUsers(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, project, name string) ([]string, error) {
	rows, _ := q.Query(ctx, `SELECT kind || ' ' || name || CASE WHEN kind = 'vendor' THEN ' (key_ref)' ELSE ' (webhook_secret_ref)' END
		FROM registry_objects WHERE project = $1 AND NOT deleted AND
			((kind = 'vendor' AND spec->>'key_ref' = $2) OR (kind = 'settings' AND spec->>'webhook_secret_ref' = $2))
		ORDER BY kind = 'settings', name COLLATE "C"`, project, name)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// DeleteSecret deletes a secret and writes its change row. It refuses a secret that a live vendor's key_ref or the
// settings' webhook_secret_ref names, read under the project's write lock, so no registry write can start using it
// in between.
func (s *PG) DeleteSecret(ctx context.Context, project, name string, a core.Audit) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		users, err := secretUsers(ctx, tx, project, name)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM secrets WHERE project = $1 AND name = $2`, project, name)
		switch {
		case err != nil:
			return err
		case tag.RowsAffected() == 0:
			return core.Errorf(core.ErrNotFound, "secret %s does not exist", name)
		case len(users) > 0:
			return core.Errorf(core.ErrConflict, "secret %s is still used by %s", name, strings.Join(users, ", "))
		}
		ch, err = auditedChange(ctx, tx, project, core.KindSecret, name, secretJSON(name), nil, a)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}
