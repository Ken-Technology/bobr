// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

const keyColumns = `id, project, name, role, prefix, created_at, revoked_at, tenant, grants, client`

// scanKey scans a row of keyColumns, then the columns after them into more.
func scanKey(row pgx.Row, more ...any) (core.APIKey, error) {
	var k core.APIKey
	var role, grants string
	err := row.Scan(append([]any{&k.ID, &k.Project, &k.Name, &role, &k.Prefix, &k.CreatedAt, &k.RevokedAt, &k.Tenant, &grants, &k.Client}, more...)...)
	k.Role, k.Grants = core.Role4Key(role), splitGrants(grants)
	k.CreatedAt = k.CreatedAt.UTC()
	if k.RevokedAt != nil {
		t := k.RevokedAt.UTC()
		k.RevokedAt = &t
	}
	return k, err
}

// splitGrants reads the grants column: comma-separated, empty parts dropped, nil for none.
func splitGrants(s string) []string {
	var grants []string
	for g := range strings.SplitSeq(s, ",") {
		if g != "" {
			grants = append(grants, g)
		}
	}
	return grants
}

// keyJSON is what a key's change row holds: its name and role, and its client, tenant and grants when it has them,
// never the key. A key with none of them holds exactly {"name","role"}, as it always has.
func keyJSON(k core.APIKey) []byte {
	b, _ := json.Marshal(struct {
		Name   string        `json:"name"`
		Role   core.Role4Key `json:"role"`
		Client string        `json:"client,omitempty"`
		Tenant string        `json:"tenant,omitempty"`
		Grants []string      `json:"grants,omitempty"`
	}{k.Name, k.Role, k.Client, k.Tenant, k.Grants})
	return b
}

// checkKeyBinding refuses a client, a tenant or grants the key may not carry: a client out of core.KeyClientPattern;
// a tenant no call can carry (core.ValidTenant); a grant that is not core.ValidGrant, or one given twice; a tenant
// or grants on a role other than call or change; tenant_data on a key bound to a tenant. The API checks the same
// rules with the same messages.
func checkKeyBinding(key core.APIKey) error {
	if !core.ValidKeyClient(key.Client) {
		return core.Errorf(core.ErrInvalid, "%s", core.KeyClientRule)
	}
	if !core.ValidTenant(key.Tenant) {
		return core.Errorf(core.ErrInvalid, "tenant must be at most 256 bytes of plain text, with no space at either end")
	}
	for i, g := range key.Grants {
		if !core.ValidGrant(g) {
			return core.Errorf(core.ErrInvalid, "grant must be tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> or prompts:<prompt or prefix/>, not %q", g)
		}
		if slices.Contains(key.Grants[:i], g) {
			return core.Errorf(core.ErrInvalid, "grant %s is given twice", g)
		}
	}
	if (key.Tenant != "" || len(key.Grants) > 0) && key.Role != core.RoleCall && key.Role != core.RoleChange {
		return core.Errorf(core.ErrInvalid, "tenant and grants are allowed only on call and change keys")
	}
	if key.Tenant != "" && slices.Contains(key.Grants, core.GrantTenantData) {
		return core.Errorf(core.ErrInvalid, "a key bound to a tenant cannot carry tenant_data")
	}
	return nil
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

// insertKey writes a key's row. A key with no tenant, no grants and no client names only the columns of 0001, as it
// always did, so a project is still created on a schema an older release left (the later columns default to empty).
func insertKey(ctx context.Context, tx pgx.Tx, key core.APIKey, sha256Hex string) error {
	cols := []string{"id", "project", "name", "role", "sha256", "prefix"}
	args := []any{key.ID, key.Project, key.Name, string(key.Role), sha256Hex, key.Prefix}
	if key.Tenant != "" || len(key.Grants) > 0 {
		cols = append(cols, "tenant", "grants")
		args = append(args, key.Tenant, strings.Join(key.Grants, ","))
	}
	if key.Client != "" {
		cols = append(cols, "client")
		args = append(args, key.Client)
	}
	marks := make([]string, len(args))
	for i := range marks {
		marks[i] = fmt.Sprintf("$%d", i+1)
	}
	_, err := tx.Exec(ctx, `INSERT INTO api_keys (`+strings.Join(cols, ", ")+`) VALUES (`+strings.Join(marks, ", ")+`)`, args...)
	return pgError(err, "", fmt.Sprintf("key %s already exists", key.Name))
}

// CreateKey stores a new key and its change row. It refuses a client, a tenant or grants the key may not carry
// (checkKeyBinding), and a former name of a renamed key.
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
	if err := checkKeyBinding(key); err != nil {
		return nil, err
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{key.Project}, func(tx pgx.Tx) error {
		// A renamed key's budgets count the calls made under its former names, so no other key may take one.
		if err := formerKeyName(ctx, tx, key.Project, key.Name, ""); err != nil {
			return err
		}
		if err := insertKey(ctx, tx, key, sha256Hex); err != nil {
			return err
		}
		var err error
		ch, err = auditedChange(ctx, tx, key.Project, core.KindKey, key.Name, nil, keyJSON(key), a)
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

// FindKeys returns the keys with these hashes by hash, revoked or not; a hash no key has is not in the map. It is
// one query on the unique index of api_keys.sha256, on the key check's own connections (keyCheckConns), never the
// pool's, so a busy pool does not delay a request's key check.
func (s *PG) FindKeys(ctx context.Context, sha256Hexes []string) (map[string]core.APIKey, error) {
	rows, _ := s.keys.Query(ctx, `SELECT `+keyColumns+`, sha256 FROM api_keys WHERE sha256 = ANY($1)`, sha256Hexes)
	defer rows.Close()
	found := make(map[string]core.APIKey, len(sha256Hexes))
	for rows.Next() {
		var sum string
		k, err := scanKey(rows, &sum)
		if err != nil {
			return nil, err
		}
		found[sum] = k
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return found, nil
}

// ListKeys returns every key of the project, revoked ones included, oldest first, each with its last use.
func (s *PG) ListKeys(ctx context.Context, project string) ([]core.APIKey, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+keyColumns+`, last_used_at FROM api_keys WHERE project = $1 ORDER BY created_at, id`, project)
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.APIKey, error) {
		var used *time.Time
		k, err := scanKey(row, &used)
		if used != nil {
			t := used.UTC()
			k.LastUsedAt = &t
		}
		return k, err
	})
	if err != nil {
		return nil, err
	}
	if keys == nil {
		keys = []core.APIKey{}
	}
	return keys, nil
}

// TouchKeys sets each key's last_used_at to the later of the stored time and the given one. An id no key has is
// skipped. GREATEST ignores a NULL, so a key's first use sets it. It locks the rows in id order first, as lockKeys
// does, so it never deadlocks with a bulk key write or another TouchKeys: it waits for one instead, rather than
// skip a locked key and drop its minute of last use.
func (s *PG) TouchKeys(ctx context.Context, used map[string]time.Time) error {
	if len(used) == 0 {
		return nil
	}
	ids := slices.Sorted(maps.Keys(used))
	ats := make([]time.Time, len(ids))
	for i, id := range ids {
		ats[i] = used[id]
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM api_keys WHERE id = ANY($1) ORDER BY id FOR UPDATE`, ids); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE api_keys AS k SET last_used_at = GREATEST(k.last_used_at, u.at)
			FROM unnest($1::text[], $2::timestamptz[]) AS u(id, at) WHERE k.id = u.id`, ids, ats)
		return err
	})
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
		ch, err = auditedChange(ctx, tx, project, core.KindKey, key.Name, keyJSON(key), nil, a)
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

// SecretUsers names the live objects that name the secret: each user a rule of secretUseRules names, in rule
// order. DeleteSecret refuses a secret that has any.
func (s *PG) SecretUsers(ctx context.Context, project, name string) ([]string, error) {
	return secretUsers(ctx, s.pool, project, name)
}

// secretUsers is SecretUsers on q: the pool, or the transaction of a delete. It reads the project's live objects as
// checkRefs does, as JSON, not decoded, so an object this binary cannot decode still counts, and asks every rule of
// secretUseRules in order.
func secretUsers(ctx context.Context, q querier, project, name string) ([]string, error) {
	objs, err := liveObjects(ctx, q, project)
	if err != nil {
		return nil, err
	}
	var users []string
	for _, rule := range secretUseRules {
		users = append(users, rule(objs, name)...)
	}
	return users, nil
}

// secretUseRule names each of a project's live objects that uses the secret, as "<kind> <name> (<field>)".
type secretUseRule func(objs map[objKey]json.RawMessage, secret string) []string

// secretUseRules are the rules of what still uses a secret, one per line, asked in this order. DeleteSecret refuses
// a secret any of them names. Each workstream adds its rule under its own slot comment.
var secretUseRules = []secretUseRule{
	vendorKeyRefUse,
	settingsWebhookUse,

	// A kind whose objects name a secret adds a rule here, from its own file, so its secret is not deleted under it.

	// observability: an exporter or a channel that names the secret
	secretRefsRule,
}

// vendorKeyRefUse names each live vendor whose key_ref is the secret, by name.
func vendorKeyRefUse(objs map[objKey]json.RawMessage, secret string) []string {
	return secretFieldUsers(objs, core.KindVendor, "key_ref", secret)
}

// settingsWebhookUse names the settings when its webhook_secret_ref is the secret.
func settingsWebhookUse(objs map[objKey]json.RawMessage, secret string) []string {
	return secretFieldUsers(objs, core.KindSettings, "webhook_secret_ref", secret)
}

// secretFieldUsers names each live object of kind whose top-level string field is the secret, by name, as
// "<kind> <name> (<field>)". It reads the field from the JSON, so an object that does not decode still counts.
func secretFieldUsers(objs map[objKey]json.RawMessage, kind core.Kind, field, secret string) []string {
	var users []string
	for k, spec := range objs {
		var fields map[string]json.RawMessage
		var value string
		if k.Kind == kind && json.Unmarshal(spec, &fields) == nil && json.Unmarshal(fields[field], &value) == nil && value == secret {
			users = append(users, fmt.Sprintf("%s (%s)", k, field))
		}
	}
	slices.Sort(users)
	return users
}

// DeleteSecret deletes a secret and writes its change row. It refuses a secret that has a user (secretUsers: each
// user a rule of secretUseRules names), read under the project's write lock, so no registry write can start using
// it in between.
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
