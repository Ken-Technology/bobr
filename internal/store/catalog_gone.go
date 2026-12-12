// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Gone models: the ledger read that finds a vendor answering "model not found" again and again, and the mark it
// leaves on the vendor's listing.

// goneStreakSQL keeps, per vendor and vendor model, the newest attempts up to the first one that was sent and
// was not unavailable: that is the run in a row. Rows that were never sent (a refusal, an adapter's included, the
// breaker open, bobr's own limit, a spend cap, the privacy rule, the caller gone) say nothing about the vendor, so
// they are left out before the window counts: they neither count in a run nor break it. So is a vendor's answer
// that it does not take a field the caller set (the fact declined): the caller's request chose it. Only rows bobr
// wrote itself count. A run counts when it has five attempts at least, across two calls at least and ten minutes from
// the first to the last.
const goneStreakSQL = `WITH a AS (
    SELECT vendor, vendor_model, call_id, started_at,
           count(*) FILTER (WHERE error_kind IS DISTINCT FROM 'unavailable')
               OVER (PARTITION BY vendor, vendor_model ORDER BY started_at DESC, id DESC
                     ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS broken
    FROM calls
    WHERE project = $1 AND started_at >= $2
      AND trusted AND vendor <> '' AND vendor_model <> ''
      AND status <> 'refused' AND NOT facts ? 'declined'
      AND COALESCE(error_kind, '') NOT IN ('circuit_open', 'limited', 'budget', 'privacy', 'canceled')
)
SELECT vendor, vendor_model, count(*), count(DISTINCT call_id), min(started_at), max(started_at)
FROM a WHERE broken = 0
GROUP BY vendor, vendor_model
HAVING count(*) >= 5 AND count(DISTINCT call_id) >= 2
   AND max(started_at) - min(started_at) >= interval '10 minutes'
ORDER BY vendor COLLATE "C", vendor_model COLLATE "C"`

// UnavailableStreaks returns, for each vendor and vendor model of the project, the newest attempts since since
// that all failed with error kind unavailable, when there are at least five of them across at least two calls
// and ten minutes. Only trusted rows (bobr wrote them) count, so an app that posts rows cannot make one.
func (s *PG) UnavailableStreaks(ctx context.Context, project string, since time.Time) ([]core.UnavailableStreak, error) {
	rows, _ := s.pool.Query(ctx, goneStreakSQL, project, since)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.UnavailableStreak, error) {
		var st core.UnavailableStreak
		err := row.Scan(&st.Vendor, &st.VendorModel, &st.Attempts, &st.Calls, &st.First, &st.Last)
		st.First, st.Last = st.First.UTC(), st.Last.UTC()
		return st, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.UnavailableStreak{}
	}
	return out, nil
}

// MarkGone marks one listing of the project gone since at, for reason. It answers true when this call marked
// it, and false when there is no such listing or it is gone already, whatever the reason, so two processes
// that mark one listing at once send one notice. reason is a name of 1 to 32 bytes.
func (s *PG) MarkGone(ctx context.Context, project, vendor, vendorModel, reason string, at time.Time) (bool, error) {
	if reason == "" || len(reason) > 32 || !core.ValidName(reason) {
		return false, core.Errorf(core.ErrInvalid, "gone reason must be a name of 1 to 32 bytes, not %q", reason)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE vendor_listings SET gone_since = $5, gone_reason = $4
		WHERE project = $1 AND vendor = $2 AND vendor_model = $3 AND gone_since IS NULL`,
		project, vendor, vendorModel, reason, at.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ClearLedgerGone clears each of the project's ledger gone marks that a call on its vendor and vendor model has
// answered ok since the mark, and returns the listings it cleared, by vendor, then vendor model. Only rows bobr
// wrote count, and a response cache hit does not, because no vendor answered it. A listing gone by the listing
// rule stays gone: the vendor's next list that has the id again clears it.
func (s *PG) ClearLedgerGone(ctx context.Context, project string) ([]core.Listing, error) {
	rows, _ := s.pool.Query(ctx, `UPDATE vendor_listings l SET gone_since = NULL, gone_reason = ''
		WHERE l.project = $1 AND l.gone_reason = 'ledger' AND l.gone_since IS NOT NULL AND EXISTS (
			SELECT 1 FROM calls c WHERE c.project = l.project AND c.vendor = l.vendor AND c.vendor_model = l.vendor_model
			  AND c.started_at > l.gone_since AND c.trusted AND c.status = 'ok' AND c.cache_status <> 'hit')
		RETURNING `+listingColumns, project)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Listing, error) { return scanListing(row) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.Listing{}
	}
	slices.SortFunc(out, func(a, b core.Listing) int {
		return cmp.Or(strings.Compare(a.Vendor, b.Vendor), strings.Compare(a.VendorModel, b.VendorModel))
	})
	return out, nil
}
