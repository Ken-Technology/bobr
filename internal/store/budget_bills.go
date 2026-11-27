// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Vendor bills: what each vendor billed per day, imported by an admin and compared with the ledger.

// maxBills is the most rows one bills import may hold.
const maxBills = 10000

// billJSON is one bill as a change row shows it: the amount as the 6-decimal text that is stored.
type billJSON struct {
	Vendor    string `json:"vendor"`
	Day       string `json:"day"`
	AmountUSD string `json:"amount_usd"`
	Source    string `json:"source"`
}

// checkBills validates an import and returns its rows sorted by vendor, then day, each with its amount as
// 6-decimal text and its source filled in. now is the time a day may not be more than one day after.
func checkBills(bills []core.VendorBill, now time.Time) ([]billJSON, error) {
	if len(bills) < 1 || len(bills) > maxBills {
		return nil, core.Errorf(core.ErrInvalid, "a bills import has 1 to %d rows, not %d", maxBills, len(bills))
	}
	first := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	y, m, d := now.UTC().Date()
	tomorrow := time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
	seen := make(map[[2]string]bool, len(bills))
	out := make([]billJSON, 0, len(bills))
	for i, b := range bills {
		n := i + 1
		if !core.ValidName(b.Vendor) {
			return nil, core.Errorf(core.ErrInvalid, "bill %d: vendor %q is not a valid name", n, b.Vendor)
		}
		day, err := time.Parse(time.DateOnly, b.Day)
		switch {
		case err != nil:
			return nil, core.Errorf(core.ErrInvalid, "bill %d: day must be YYYY-MM-DD, not %q", n, b.Day)
		case day.Before(first):
			return nil, core.Errorf(core.ErrInvalid, "bill %d: day %s is before 2000-01-01", n, b.Day)
		case day.After(tomorrow):
			return nil, core.Errorf(core.ErrInvalid, "bill %d: day %s is in the future", n, b.Day)
		}
		amount := b.AmountUSD
		if amount == 0 {
			amount = 0 // -0 is stored and compared as 0
		}
		text := strconv.FormatFloat(amount, 'f', 6, 64)
		// numeric(18,6) holds 12 digits before the point: 19 characters with the point and 6 decimals.
		if !(amount >= 0) || math.IsInf(amount, 0) || len(text) > 19 {
			return nil, core.Errorf(core.ErrInvalid, "bill %d: amount_usd must be 0 or more, and less than 1000000000000", n)
		}
		source := b.Source
		if source == "" {
			source = "import"
		}
		if len(source) > 64 || !core.ValidName(source) {
			return nil, core.Errorf(core.ErrInvalid, "bill %d: source %q must be a name of at most 64 characters", n, b.Source)
		}
		key := [2]string{b.Vendor, day.Format(time.DateOnly)}
		if seen[key] {
			return nil, core.Errorf(core.ErrInvalid, "bill %d: vendor %s, day %s appears twice", n, key[0], key[1])
		}
		seen[key] = true
		out = append(out, billJSON{Vendor: key[0], Day: key[1], AmountUSD: text, Source: source})
	}
	slices.SortFunc(out, func(a, b billJSON) int { return cmp.Or(cmp.Compare(a.Vendor, b.Vendor), cmp.Compare(a.Day, b.Day)) })
	return out, nil
}

// PutBills stores what each vendor billed per day, replacing the bill of the same vendor and day, and writes
// one change row of kind bills, name import, for the whole import. A vendor whose imported rows all equal the
// stored ones is left alone; an import that changes nothing writes nothing and returns a nil change. The
// change's before holds the stored rows of the vendors it writes (null when there were none) and its after
// the imported rows of those vendors, each amount as the 6-decimal text that is stored. With dryRun nothing is
// written and the change comes back with ID 0. The vendor need not be in the registry: one may be deleted after
// it billed.
func (s *PG) PutBills(ctx context.Context, project string, bills []core.VendorBill, a core.Audit, dryRun bool) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	rows, err := checkBills(bills, time.Now())
	if err != nil {
		return nil, err
	}
	var ch *core.Change
	err = s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		var before, after []billJSON
		for start := 0; start < len(rows); {
			end := start + 1
			for end < len(rows) && rows[end].Vendor == rows[start].Vendor {
				end++
			}
			vendorRows := rows[start:end]
			start = end
			stored, changed, err := putVendorBills(ctx, tx, project, vendorRows)
			if err != nil {
				return err
			}
			if changed {
				before = append(before, stored...)
				after = append(after, vendorRows...)
			}
		}
		if len(after) == 0 {
			return nil
		}
		var beforeJSON []byte
		if len(before) > 0 {
			if beforeJSON, err = json.Marshal(before); err != nil {
				return err
			}
		}
		afterJSON, err := json.Marshal(after)
		if err != nil {
			return err
		}
		if ch, err = auditedChange(ctx, tx, project, core.KindBills, "import", beforeJSON, afterJSON, a); err != nil {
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
	if dryRun && ch != nil {
		ch.ID = 0 // the insert was rolled back
	}
	return ch, nil
}

// putVendorBills upserts one vendor's rows unless each equals its stored row. It returns the stored rows of
// those days, read before the write, and whether it wrote.
func putVendorBills(ctx context.Context, tx pgx.Tx, project string, rows []billJSON) (stored []billJSON, changed bool, err error) {
	vendor := rows[0].Vendor
	days, amounts, sources := make([]string, len(rows)), make([]string, len(rows)), make([]string, len(rows))
	for i, r := range rows {
		days[i], amounts[i], sources[i] = r.Day, r.AmountUSD, r.Source
	}
	q, _ := tx.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), amount_usd::text, source FROM vendor_bills
		WHERE project = $1 AND vendor = $2 AND day = ANY($3::text[]::date[]) ORDER BY day`, project, vendor, days)
	stored, err = pgx.CollectRows(q, func(row pgx.CollectableRow) (billJSON, error) {
		b := billJSON{Vendor: vendor}
		return b, row.Scan(&b.Day, &b.AmountUSD, &b.Source)
	})
	if err != nil {
		return nil, false, err
	}
	if slices.Equal(stored, rows) {
		return stored, false, nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO vendor_bills (project, vendor, day, amount_usd, source, imported_at)
		SELECT $1, $2, d, a, s, now() FROM unnest($3::text[]::date[], $4::text[]::numeric[], $5::text[]) AS t(d, a, s)
		ON CONFLICT (project, vendor, day) DO UPDATE
		SET amount_usd = excluded.amount_usd, source = excluded.source, imported_at = excluded.imported_at`,
		project, vendor, days, amounts, sources)
	if err != nil {
		return nil, false, pgError(err, "", "")
	}
	return stored, true, nil
}

// ReconcileBills compares each vendor's bill per UTC day with the ledger, for the days in [f.Since, f.Until),
// which are UTC midnights. Only the rows the operator paid count: a call made with a tenant's own vendor key
// (payer tenant) is on the tenant's bill from that vendor, not the operator's. A row comes for each vendor and
// day that has such ledger rows or a bill, by vendor, then by day. The difference is billed - LedgerUSD, the
// cost of every such ledger row, trusted or not, divided by the larger of the two: the vendor bills every call
// made with its key, including the direct calls an SDK makes while the gateway is down, whose rows arrive
// untrusted through /v1/ledger/calls. The trusted cost is shown next to it. A day with no bill has nothing to
// check: no billed amount, a difference of 0 and no flag.
func (s *PG) ReconcileBills(ctx context.Context, f core.BillFilter) ([]core.BillReconcileRow, error) {
	tolerance := f.Tolerance
	if tolerance == 0 {
		tolerance = 0.05
	}
	switch {
	case !f.Until.After(f.Since):
		return nil, core.Errorf(core.ErrInvalid, "until must be after since")
	case f.Until.Sub(f.Since) > 366*24*time.Hour:
		return nil, core.Errorf(core.ErrInvalid, "a reconcile covers at most 366 days")
	case !(tolerance >= 0 && tolerance <= 1):
		return nil, core.Errorf(core.ErrInvalid, "tolerance must be from 0 to 1, not %v", f.Tolerance)
	case f.Vendor != "" && !core.ValidName(f.Vendor):
		return nil, invalidName("vendor", f.Vendor)
	}
	q, _ := s.pool.Query(ctx, `
		WITH ledger AS (
		  SELECT vendor, (started_at AT TIME ZONE 'UTC')::date AS day,
		         COALESCE(SUM(cost_usd) FILTER (WHERE trusted), 0) AS trusted_usd,
		         SUM(cost_usd) AS all_usd
		  FROM calls
		  WHERE project = $1 AND started_at >= $2::timestamptz AND started_at < $3::timestamptz AND vendor <> ''
		    AND ($4::text = '' OR vendor = $4::text) AND `+budgetPayer+` = 'operator'
		  GROUP BY 1, 2
		), bills AS (
		  SELECT vendor, day, amount_usd FROM vendor_bills
		  WHERE project = $1 AND day >= ($2::timestamptz AT TIME ZONE 'UTC')::date
		    AND day < ($3::timestamptz AT TIME ZONE 'UTC')::date
		    AND ($4::text = '' OR vendor = $4::text)
		)
		SELECT COALESCE(l.vendor, b.vendor), to_char(COALESCE(l.day, b.day), 'YYYY-MM-DD'),
		       COALESCE(l.trusted_usd, 0)::float8, COALESCE(l.all_usd, 0)::float8, b.amount_usd::float8
		FROM ledger l FULL JOIN bills b ON b.vendor = l.vendor AND b.day = l.day
		ORDER BY COALESCE(l.vendor, b.vendor) COLLATE "C", COALESCE(l.day, b.day)`, f.Project, f.Since, f.Until, f.Vendor)
	rows, err := pgx.CollectRows(q, func(row pgx.CollectableRow) (core.BillReconcileRow, error) {
		var r core.BillReconcileRow
		if err := row.Scan(&r.Vendor, &r.Day, &r.LedgerTrustedUSD, &r.LedgerUSD, &r.BilledUSD); err != nil {
			return r, err
		}
		if r.BilledUSD == nil {
			return r, nil
		}
		billed := *r.BilledUSD
		// The ledger is taken with 6 decimals, as checkBills stores a bill, and the difference is rounded too, so
		// a bill copied from the ledger's own number differs by 0. A sum of numeric costs is finite, so it parses.
		ledger, _ := strconv.ParseFloat(strconv.FormatFloat(r.LedgerUSD, 'f', 6, 64), 64)
		r.Diff = roundTo(billed-ledger, 1e6)
		if larger := max(billed, ledger); larger > 0 {
			r.DiffPct = roundTo(r.Diff/larger, 1e4)
		}
		r.Flag = math.Abs(r.DiffPct) > tolerance
		return r, nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// roundTo rounds x to 1/scale, and never answers -0.
func roundTo(x, scale float64) float64 {
	if r := math.Round(x*scale) / scale; r != 0 {
		return r
	}
	return 0
}
