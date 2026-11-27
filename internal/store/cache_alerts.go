// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 22: the cache_alerts table. Each event is kept once per (project, type, operation, variant, vendor, day).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cacheAlertDefaultLimit is the most events ListCacheAlerts reads when the limit is 0 or less.
const cacheAlertDefaultLimit = 100

// ClaimCacheAlert inserts ev unless its (project, type, operation, variant, vendor, day) exists. The day is ev.Day's
// UTC date, so the server's time zone never shifts it; a nil or empty body is stored as {}. claimed is false,
// and id 0, when the event existed: its first body stays.
func (s *PG) ClaimCacheAlert(ctx context.Context, ev core.CacheAlert) (id int64, claimed bool, err error) {
	body := []byte(ev.Body)
	if len(body) == 0 {
		body = []byte("{}")
	}
	err = s.pool.QueryRow(ctx, `
		INSERT INTO cache_alerts (project, type, operation, variant, vendor, day, body, created_at)
		VALUES ($1, $2, $3, $4, $5, $6::date, $7, $8)
		ON CONFLICT (project, type, operation, variant, vendor, day) DO NOTHING
		RETURNING id`,
		ev.Project, string(ev.Type), ev.Operation, ev.Variant, ev.Vendor, ev.Day.UTC().Format(time.DateOnly), string(body),
		ev.CreatedAt).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, pgError(err, "", "")
	}
	return id, true, nil
}

// SetCacheAlertDelivered stores what each channel answered on the event; nil is stored as {}. An unknown id is
// core.ErrNotFound.
func (s *PG) SetCacheAlertDelivered(ctx context.Context, id int64, delivered map[string]core.CacheAlertDelivery) error {
	if delivered == nil {
		delivered = map[string]core.CacheAlertDelivery{}
	}
	b, err := json.Marshal(delivered)
	if err != nil {
		return fmt.Errorf("cache alert %d: encode the deliveries: %w", id, err)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE cache_alerts SET delivered = $2 WHERE id = $1`, id, string(b))
	if err != nil {
		return pgError(err, "", "")
	}
	if tag.RowsAffected() == 0 {
		return core.Errorf(core.ErrNotFound, "cache alert %d not found", id)
	}
	return nil
}

// ListCacheAlerts reads a project's events, newest first, filtered by operation when set and by created_at at or
// after since when since is not zero. A limit of 0 or less reads 100. No event is an empty slice, and an event
// with no answer stored has an empty Delivered map.
func (s *PG) ListCacheAlerts(ctx context.Context, project, operation string, since time.Time, limit int) ([]core.CacheAlert, error) {
	if limit <= 0 {
		limit = cacheAlertDefaultLimit
	}
	args := []any{project}
	where := ""
	if operation != "" {
		args = append(args, operation)
		where += fmt.Sprintf(" AND operation = $%d", len(args))
	}
	if !since.IsZero() {
		args = append(args, since)
		where += fmt.Sprintf(" AND created_at >= $%d", len(args))
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, `
		SELECT id, project, type, operation, variant, vendor, to_char(day, 'YYYY-MM-DD'), body::text, created_at, delivered::text
		FROM cache_alerts
		WHERE project = $1`+where+`
		ORDER BY created_at DESC, id DESC
		LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.CacheAlert{}
	for rows.Next() {
		var a core.CacheAlert
		var typ, day, body, delivered string
		if err := rows.Scan(&a.ID, &a.Project, &typ, &a.Operation, &a.Variant, &a.Vendor, &day, &body, &a.CreatedAt, &delivered); err != nil {
			return nil, pgError(err, "", "")
		}
		if a.Day, err = time.Parse(time.DateOnly, day); err != nil {
			return nil, fmt.Errorf("cache alert %d: day %q: %w", a.ID, day, err)
		}
		a.Delivered = map[string]core.CacheAlertDelivery{}
		if err := json.Unmarshal([]byte(delivered), &a.Delivered); err != nil {
			return nil, fmt.Errorf("cache alert %d: delivered: %w", a.ID, err)
		}
		if a.Delivered == nil { // a stored JSON null
			a.Delivered = map[string]core.CacheAlertDelivery{}
		}
		a.Type, a.Body, a.CreatedAt = core.CacheAlertType(typ), json.RawMessage(body), a.CreatedAt.UTC()
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}
