// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Tenant keys: the core.TenantKeyStore write and list methods. The handler seals each key and hands the store the
// sealed bytes: the store never sees a key. No method answers the sealed bytes, and no change row holds them.

// tenantKeyColumns never includes sealed: only loadTenancy reads it.
const tenantKeyColumns = `id, project, tenant, vendor, hint, privacy, verified, mode, created_at, created_by, revoked_at`

// scanTenantKey reads one row of tenantKeyColumns. A NULL privacy, or one that does not decode, is nil: no claim.
// Times are in UTC.
func scanTenantKey(row pgx.Row) (core.TenantKey, error) {
	var k core.TenantKey
	var privacy []byte
	var mode string
	err := row.Scan(&k.ID, &k.Project, &k.Tenant, &k.Vendor, &k.Hint, &privacy, &k.Verified, &mode, &k.CreatedAt,
		&k.CreatedBy, &k.RevokedAt)
	if err != nil {
		return core.TenantKey{}, err
	}
	k.Mode = core.TenantKeyMode(mode)
	k.CreatedAt = k.CreatedAt.UTC()
	if k.RevokedAt != nil {
		t := k.RevokedAt.UTC()
		k.RevokedAt = &t
	}
	if privacy != nil {
		var p core.VendorPrivacy
		if json.Unmarshal(privacy, &p) == nil {
			k.Privacy = &p
		}
	}
	return k, nil
}

// tenantKeyName is the name of a tenant key's change rows: tenant + "/" + vendor.
func tenantKeyName(tenant, vendor string) string {
	return tenant + "/" + vendor
}

// tenantKeyJSON is what a tenant key's change row holds: never the key or its sealed bytes.
func tenantKeyJSON(k core.TenantKey) []byte {
	b, _ := json.Marshal(struct {
		ID       string              `json:"id"`
		Tenant   string              `json:"tenant"`
		Vendor   string              `json:"vendor"`
		Hint     string              `json:"hint"`
		Verified string              `json:"verified"`
		Mode     core.TenantKeyMode  `json:"mode"`
		Privacy  *core.VendorPrivacy `json:"privacy,omitempty"`
	}{k.ID, k.Tenant, k.Vendor, k.Hint, k.Verified, k.Mode, k.Privacy})
	return b
}

// checkKeyMode refuses a mode other than fallback and exclusive (and "" unless allowEmpty).
func checkKeyMode(m core.TenantKeyMode, allowEmpty bool) error {
	if m == core.KeyModeFallback || m == core.KeyModeExclusive || (allowEmpty && m == "") {
		return nil
	}
	return core.Errorf(core.ErrInvalid, "mode must be fallback or exclusive, not %q", m)
}

// validTenant reports whether t is a tenant as calls send it: 1 to 256 bytes of valid UTF-8 with no control character.
func validTenant(t string) bool {
	return t != "" && len(t) <= 256 && utf8.ValidString(t) &&
		!strings.ContainsFunc(t, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// checkTenantKey refuses a key PutTenantKey cannot store. It never quotes the tenant: ids, names and numbers only.
func checkTenantKey(k core.TenantKey) error {
	switch {
	case !strings.HasPrefix(k.ID, "tk_") || len(k.ID) != 29:
		return core.Errorf(core.ErrInvalid, "a tenant key id is tk_ and 26 characters")
	case !validTenant(k.Tenant):
		return core.Errorf(core.ErrInvalid, "tenant must be 1 to 256 bytes of plain text")
	case !core.ValidName(k.Vendor):
		return invalidName("vendor", k.Vendor)
	case len(k.Sealed) == 0:
		return core.Errorf(core.ErrInvalid, "a tenant key needs its sealed value")
	case k.Verified != "ok" && k.Verified != "unverified":
		return core.Errorf(core.ErrInvalid, "verified must be ok or unverified, not %q", k.Verified)
	case utf8.RuneCountInString(k.Hint) > 4:
		return core.Errorf(core.ErrInvalid, "a hint is at most 4 characters")
	}
	return checkKeyMode(k.Mode, true)
}

// liveTenantKey reads the live key of (project, tenant, vendor) in tx; nil when there is none.
func liveTenantKey(ctx context.Context, tx pgx.Tx, project, tenant, vendor string) (*core.TenantKey, error) {
	k, err := scanTenantKey(tx.QueryRow(ctx, `SELECT `+tenantKeyColumns+` FROM tenant_keys
		WHERE project = $1 AND tenant = $2 AND vendor = $3 AND revoked_at IS NULL`, project, tenant, vendor))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &k, nil
}

// noLiveKey is the error of a mode change or revoke with no live key. The tenant stays out of it.
func noLiveKey(vendor string) error {
	return core.Errorf(core.ErrNotFound, "this tenant has no live key for %s", vendor)
}

// PutTenantKey stores k as the live key of (k.Project, k.Tenant, k.Vendor), revoking and shredding the live key it
// replaces, with one change row of kind tenant_key. k.Mode "" takes the mode of the key it replaces, else fallback.
// created_by is a.Actor; k.CreatedBy is ignored. A new key over MaxTenantKeys live keys is ErrConflict; a replace
// is not, since the count does not grow. The project's write lock holds the count and the replace; the partial
// unique index tenant_keys_live is the backstop.
func (s *PG) PutTenantKey(ctx context.Context, k core.TenantKey, a core.Audit) (*core.TenantKey, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	if err := checkTenantKey(k); err != nil {
		return nil, nil, err
	}
	var privacy []byte
	if k.Privacy != nil {
		var err error
		if privacy, err = json.Marshal(k.Privacy); err != nil {
			return nil, nil, core.Errorf(core.ErrInvalid, "the privacy claims do not encode: %v", err)
		}
	}
	var stored core.TenantKey
	var ch *core.Change
	err := s.writeTx(ctx, []string{k.Project}, func(tx pgx.Tx) error {
		old, err := liveTenantKey(ctx, tx, k.Project, k.Tenant, k.Vendor)
		if err != nil {
			return err
		}
		mode := k.Mode
		if old == nil {
			var live int64
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_keys WHERE project = $1 AND revoked_at IS NULL`,
				k.Project).Scan(&live); err != nil {
				return err
			}
			if live >= core.MaxTenantKeys {
				return core.Errorf(core.ErrConflict, "the project has %d live tenant keys, the most it may have", core.MaxTenantKeys)
			}
		} else {
			if _, err := tx.Exec(ctx, `UPDATE tenant_keys SET revoked_at = now(), revoked_by = $2, sealed = NULL WHERE id = $1`,
				old.ID, a.Actor); err != nil {
				return err
			}
			if mode == "" {
				mode = old.Mode
			}
		}
		if mode == "" {
			mode = core.KeyModeFallback
		}
		stored, err = scanTenantKey(tx.QueryRow(ctx, `INSERT INTO tenant_keys
			(id, project, tenant, vendor, sealed, hint, privacy, verified, mode, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING `+tenantKeyColumns,
			k.ID, k.Project, k.Tenant, k.Vendor, k.Sealed, k.Hint, jsonArg(privacy), k.Verified, string(mode), a.Actor))
		if err != nil {
			return pgError(err, "", fmt.Sprintf("tenant key %s or a live key for %s already exists", k.ID, k.Vendor))
		}
		var before []byte
		if old != nil {
			before = tenantKeyJSON(*old)
		}
		ch, err = auditedChange(ctx, tx, k.Project, core.KindTenantKey, tenantKeyName(k.Tenant, k.Vendor), before, tenantKeyJSON(stored), a)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return &stored, ch, nil
}

// SetTenantKeyMode changes the mode of the live key of (project, tenant, vendor) in place: the same id and the
// same sealed value, with one change row. An unchanged mode writes nothing and answers a nil change.
func (s *PG) SetTenantKeyMode(ctx context.Context, project, tenant, vendor string, mode core.TenantKeyMode, a core.Audit) (*core.TenantKey, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	if err := checkKeyMode(mode, false); err != nil {
		return nil, nil, err
	}
	var key core.TenantKey
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		old, err := liveTenantKey(ctx, tx, project, tenant, vendor)
		switch {
		case err != nil:
			return err
		case old == nil:
			return noLiveKey(vendor)
		case old.Mode == mode:
			key = *old
			return nil
		}
		key, err = scanTenantKey(tx.QueryRow(ctx, `UPDATE tenant_keys SET mode = $2 WHERE id = $1 RETURNING `+tenantKeyColumns,
			old.ID, string(mode)))
		if err != nil {
			return err
		}
		ch, err = auditedChange(ctx, tx, project, core.KindTenantKey, tenantKeyName(tenant, vendor), tenantKeyJSON(*old), tenantKeyJSON(key), a)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return &key, ch, nil
}

// RevokeTenantKey revokes the live key of (project, tenant, vendor) and shreds its sealed value, with one change
// row. With no live key it is ErrNotFound.
func (s *PG) RevokeTenantKey(ctx context.Context, project, tenant, vendor string, a core.Audit) (*core.TenantKey, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	var key core.TenantKey
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		var err error
		key, err = scanTenantKey(tx.QueryRow(ctx, `UPDATE tenant_keys SET revoked_at = now(), revoked_by = $4, sealed = NULL
			WHERE project = $1 AND tenant = $2 AND vendor = $3 AND revoked_at IS NULL RETURNING `+tenantKeyColumns,
			project, tenant, vendor, a.Actor))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return noLiveKey(vendor)
		case err != nil:
			return err
		}
		ch, err = auditedChange(ctx, tx, project, core.KindTenantKey, tenantKeyName(tenant, vendor), tenantKeyJSON(key), nil, a)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return &key, ch, nil
}

// ListTenantKeys answers one page of the project's live keys, by tenant then vendor (bytewise), never their sealed
// bytes; tenant and vendor "" do not filter. limit 0 is 100, and at most 500. The cursor is the base64url of the
// page's last tenant + "\x00" + vendor; the next cursor is "" on the last page.
func (s *PG) ListTenantKeys(ctx context.Context, project, tenant, vendor string, limit int, cursor string) ([]core.TenantKey, string, error) {
	switch {
	case limit == 0:
		limit = 100
	case limit < 0 || limit > 500:
		return nil, "", core.Errorf(core.ErrInvalid, "limit must be from 1 to 500, not %d", limit)
	}
	q := `SELECT ` + tenantKeyColumns + ` FROM tenant_keys WHERE project = $1 AND revoked_at IS NULL`
	args := []any{project}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if tenant != "" {
		q += ` AND tenant = ` + arg(tenant)
	}
	if vendor != "" {
		q += ` AND vendor = ` + arg(vendor)
	}
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		parts := strings.Split(string(raw), "\x00")
		if err != nil || len(parts) != 2 {
			return nil, "", core.Errorf(core.ErrInvalid, "the cursor is not one this route gave")
		}
		x, y := arg(parts[0]), arg(parts[1])
		q += ` AND (tenant COLLATE "C" > ` + x + ` OR (tenant = ` + x + ` AND vendor COLLATE "C" > ` + y + `))`
	}
	q += ` ORDER BY tenant COLLATE "C", vendor COLLATE "C" LIMIT ` + arg(limit+1)
	rows, _ := s.pool.Query(ctx, q, args...)
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.TenantKey, error) { return scanTenantKey(row) })
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(keys) > limit {
		keys = keys[:limit]
		last := keys[limit-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(last.Tenant + "\x00" + last.Vendor))
	}
	if keys == nil {
		keys = []core.TenantKey{}
	}
	return keys, next, nil
}
