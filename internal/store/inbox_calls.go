// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// vendorAuthFailuresSQL reads one vendor at a time, through calls_project_vendor_time: the vendor's last ok call
// with bobr's key, then its auth failures after it. The bound after the last ok call is an index condition (a
// coalesce, never an OR), so a healthy vendor's range is empty: an OR left it a filter, and the read went through
// all of a healthy vendor's calls since $2, or the whole table by a sequential scan. $1 project, $2 since, $3 the
// auth error kind, $4 the operator payer, $5 the gateway source.
const vendorAuthFailuresSQL = `
SELECT v.name, f.first, f.last, f.calls, f.http_status
FROM registry_objects v
CROSS JOIN LATERAL (
	SELECT max(c.started_at) AS at FROM calls c
	WHERE c.project = $1 AND c.vendor = v.name AND c.started_at >= $2
		AND c.status = 'ok' AND c.payer = $4 AND c.source = $5
) ok
CROSS JOIN LATERAL (
	SELECT min(c.started_at) AS first, max(c.started_at) AS last, count(*) AS calls,
		(array_agg(c.http_status ORDER BY c.started_at DESC))[1] AS http_status
	FROM calls c
	WHERE c.project = $1 AND c.vendor = v.name AND c.started_at >= $2 AND c.started_at > coalesce(ok.at, '-infinity')
		AND c.error_kind = $3 AND c.payer = $4 AND c.source = $5
) f
WHERE v.project = $1 AND v.kind = 'vendor' AND NOT v.deleted AND f.calls > 0
ORDER BY v.name COLLATE "C"`

// VendorAuthFailures answers the vendors whose calls with bobr's own key fail with error kind auth: see
// core.VendorKeyStore.
func (s *PG) VendorAuthFailures(ctx context.Context, project string, since time.Time) ([]core.VendorAuthFailure, error) {
	rows, _ := s.pool.Query(ctx, vendorAuthFailuresSQL, project, since, string(core.ErrAuth), core.PayerOperator, core.SourceGateway)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.VendorAuthFailure, error) {
		var f core.VendorAuthFailure
		err := row.Scan(&f.Vendor, &f.First, &f.Last, &f.Calls, &f.HTTPStatus)
		f.First, f.Last = f.First.UTC(), f.Last.UTC()
		return f, err
	})
}
