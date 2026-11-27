// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Process nodes and learned capacity. Each bobr process keeps a row in budget_nodes while it runs, and
// saves what it learned of each vendor credential and vendor model to vendor_capacity, one row per
// process. The rows outlive the process, so a restart starts from what was learned.

// Heartbeat inserts the process's row, or moves its last_seen to now() and sets its version. Then it
// deletes node rows silent for an hour, and vendor_capacity rows older than 7 days that are not the
// newest row of their (credential, vendor model). The row is written first, on its own, so a failed
// cleanup (a lock wait, a timeout) still keeps the process live; the cleanup's error is returned.
func (s *PG) Heartbeat(ctx context.Context, n core.NodeInfo) error {
	if _, err := s.pool.Exec(ctx, `INSERT INTO budget_nodes (id, started_at, last_seen, version) VALUES ($1, now(), now(), $2)
		ON CONFLICT (id) DO UPDATE SET last_seen = now(), version = EXCLUDED.version`, n.ID, n.Version); err != nil {
		return err
	}
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM budget_nodes WHERE last_seen < now() - interval '1 hour'`)
	b.Queue(`DELETE FROM vendor_capacity c WHERE c.updated_at < now() - interval '7 days'
		AND EXISTS (SELECT 1 FROM vendor_capacity n
			WHERE n.credential = c.credential AND n.vendor_model = c.vendor_model AND n.updated_at > c.updated_at)`)
	return s.pool.SendBatch(ctx, b).Close()
}

// LeaveNode deletes the process's row. Unknown ids are not an error. The capacity it saved stays, so a
// restart keeps what was learned. The budget service's Close calls it.
func (s *PG) LeaveNode(ctx context.Context, node string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM budget_nodes WHERE id = $1`, node)
	return err
}

// LiveNodes answers the processes whose last_seen is within 30 s of the database's now(), sorted by id.
func (s *PG) LiveNodes(ctx context.Context) ([]core.NodeInfo, error) {
	rows, _ := s.pool.Query(ctx, `SELECT id, started_at, last_seen, version FROM budget_nodes
		WHERE last_seen > now() - interval '30 seconds' ORDER BY id COLLATE "C"`)
	nodes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.NodeInfo, error) {
		var n core.NodeInfo
		err := row.Scan(&n.ID, &n.StartedAt, &n.LastSeen, &n.Version)
		n.StartedAt, n.LastSeen = n.StartedAt.UTC(), n.LastSeen.UTC()
		return n, err
	})
	if err != nil {
		return nil, err
	}
	if nodes == nil {
		nodes = []core.NodeInfo{}
	}
	return nodes, nil
}

// SaveCapacity upserts one row per (credential, vendor model) for node, with updated_at = now(). A row's
// own Node is ignored. The node's rows it is not given stay as they are.
func (s *PG) SaveCapacity(ctx context.Context, node string, rows []core.VendorCapacity) error {
	if len(rows) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, r := range rows {
		var lastRateLimit *time.Time
		if r.LastRateLimitAt != nil {
			t := r.LastRateLimitAt.UTC()
			lastRateLimit = &t
		}
		b.Queue(`INSERT INTO vendor_capacity (credential, vendor_model, node, project, vendor, concurrency, rpm, tpm,
				in_flight, limits_source, last_rate_limit_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())
			ON CONFLICT (credential, vendor_model, node) DO UPDATE SET project = EXCLUDED.project, vendor = EXCLUDED.vendor,
				concurrency = EXCLUDED.concurrency, rpm = EXCLUDED.rpm, tpm = EXCLUDED.tpm, in_flight = EXCLUDED.in_flight,
				limits_source = EXCLUDED.limits_source, last_rate_limit_at = EXCLUDED.last_rate_limit_at, updated_at = now()`,
			r.Credential, r.VendorModel, node, r.Project, r.Vendor, r.Concurrency, r.RPM, r.TPM,
			r.InFlight, r.LimitsSource, lastRateLimit)
	}
	return s.pool.SendBatch(ctx, b).Close()
}

// capacityColumns are the columns scanCapacity reads, in order.
const capacityColumns = `credential, vendor_model, node, project, vendor, concurrency, rpm, tpm, in_flight,
	limits_source, last_rate_limit_at, updated_at`

// collectCapacity reads every row of capacityColumns, with times in UTC; none is an empty list.
func collectCapacity(rows pgx.Rows) ([]core.VendorCapacity, error) {
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.VendorCapacity, error) {
		var c core.VendorCapacity
		err := row.Scan(&c.Credential, &c.VendorModel, &c.Node, &c.Project, &c.Vendor, &c.Concurrency, &c.RPM, &c.TPM,
			&c.InFlight, &c.LimitsSource, &c.LastRateLimitAt, &c.UpdatedAt)
		c.UpdatedAt = c.UpdatedAt.UTC()
		if c.LastRateLimitAt != nil {
			t := c.LastRateLimitAt.UTC()
			c.LastRateLimitAt = &t
		}
		return c, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.VendorCapacity{}
	}
	return out, nil
}

// LoadCapacity answers every saved row, sorted by credential, vendor model and node.
func (s *PG) LoadCapacity(ctx context.Context) ([]core.VendorCapacity, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+capacityColumns+` FROM vendor_capacity
		ORDER BY credential COLLATE "C", vendor_model COLLATE "C", node COLLATE "C"`)
	return collectCapacity(rows)
}

// ListCapacity answers every process's rows of each (credential, vendor model) the project saved a row
// of, filtered by vendor and vendor model ("" for all), each row's Project and Vendor set to the
// project's and its vendor name there (the one on the project's newest row of that pair). One vendor
// account used by two projects is one credential, so each project sees the other's rows of it too.
func (s *PG) ListCapacity(ctx context.Context, project, vendor, vendorModel string) ([]core.VendorCapacity, error) {
	rows, _ := s.pool.Query(ctx, `
		WITH mine AS (
			SELECT DISTINCT ON (credential, vendor_model) credential, vendor_model, vendor
			FROM vendor_capacity
			WHERE project = $1 AND ($2::text = '' OR vendor = $2) AND ($3::text = '' OR vendor_model = $3)
			ORDER BY credential, vendor_model, updated_at DESC)
		SELECT c.credential, c.vendor_model, c.node, $1::text, m.vendor, c.concurrency, c.rpm, c.tpm, c.in_flight,
			c.limits_source, c.last_rate_limit_at, c.updated_at
		FROM vendor_capacity c JOIN mine m USING (credential, vendor_model)
		ORDER BY m.vendor COLLATE "C", c.vendor_model COLLATE "C", c.credential COLLATE "C", c.node COLLATE "C"`,
		project, vendor, vendorModel)
	return collectCapacity(rows)
}

// resetRow is what a capacity change's Before holds of each row a reset deleted: no key, only the
// credential's hash, the process and the numbers.
type resetRow struct {
	Credential   string  `json:"credential"`
	VendorModel  string  `json:"vendor_model"`
	Node         string  `json:"node"`
	Concurrency  float64 `json:"concurrency"`
	RPM          int     `json:"rpm"`
	TPM          int64   `json:"tpm"`
	InFlight     int     `json:"in_flight"`
	LimitsSource string  `json:"limits_source"`
}

// ResetCapacity deletes every process's rows of each (credential, vendor model) the project saved under
// r.Vendor (and r.VendorModel when set), with one change row of kind capacity named after the vendor,
// in one transaction. Nothing to delete is ErrNotFound. A dry run answers the change with ID 0 and
// deletes nothing. A pool that saved a member and finds no row of its own for it at its next load
// forgets that member's learned limit.
func (s *PG) ResetCapacity(ctx context.Context, project string, r core.CapacityReset, a core.Audit, dryRun bool) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	if r.Vendor == "" {
		return nil, core.Errorf(core.ErrInvalid, "a capacity reset needs a vendor")
	}
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `
			DELETE FROM vendor_capacity WHERE (credential, vendor_model) IN (
				SELECT credential, vendor_model FROM vendor_capacity
				WHERE project = $1 AND vendor = $2 AND ($3::text = '' OR vendor_model = $3))
			RETURNING credential, vendor_model, node, concurrency, rpm, tpm, in_flight, limits_source`,
			project, r.Vendor, r.VendorModel)
		deleted, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (resetRow, error) {
			var d resetRow
			err := row.Scan(&d.Credential, &d.VendorModel, &d.Node, &d.Concurrency, &d.RPM, &d.TPM, &d.InFlight, &d.LimitsSource)
			return d, err
		})
		if err != nil {
			return err
		}
		if len(deleted) == 0 {
			if r.VendorModel != "" {
				return core.Errorf(core.ErrNotFound, "vendor %s has no saved capacity for vendor model %s", r.Vendor, r.VendorModel)
			}
			return core.Errorf(core.ErrNotFound, "vendor %s has no saved capacity", r.Vendor)
		}
		slices.SortFunc(deleted, func(x, y resetRow) int {
			return cmp.Or(cmp.Compare(x.Credential, y.Credential), cmp.Compare(x.VendorModel, y.VendorModel), cmp.Compare(x.Node, y.Node))
		})
		before, err := json.Marshal(deleted)
		if err != nil {
			return err
		}
		if ch, err = auditedChange(ctx, tx, project, core.KindCapacity, r.Vendor, before, nil, a); err != nil {
			return err
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if dryRun {
		ch.ID = 0
	}
	return ch, nil
}

// CapacityUsage counts the project's ledger rows started at or after since, per model, vendor and
// vendor model: every try, and the tries that failed with error kind rate_limit. A try is a trusted row
// sent to the vendor: not an imported or otel row, status ok, or error with an error kind other than
// bobr's own refusals (limited, circuit_open, budget and privacy). Nothing found is an empty list.
func (s *PG) CapacityUsage(ctx context.Context, project string, since time.Time) ([]core.CapacityUsage, error) {
	// error_kind is NOT NULL DEFAULT '', so an ok row's '' passes the NOT IN.
	rows, _ := s.pool.Query(ctx, `
		SELECT model, vendor, vendor_model, count(*), count(*) FILTER (WHERE error_kind = 'rate_limit')
		FROM calls
		WHERE project = $1 AND started_at >= $2 AND trusted AND source NOT IN ('import', 'otel')
			AND status IN ('ok', 'error') AND error_kind NOT IN ('limited', 'circuit_open', 'budget', 'privacy')
		GROUP BY model, vendor, vendor_model
		ORDER BY model COLLATE "C", vendor COLLATE "C", vendor_model COLLATE "C"`, project, since.UTC())
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CapacityUsage, error) {
		var u core.CapacityUsage
		err := row.Scan(&u.Model, &u.Vendor, &u.VendorModel, &u.Tries, &u.RateLimits)
		return u, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.CapacityUsage{}
	}
	return out, nil
}
