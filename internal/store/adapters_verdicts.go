// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The verdicts of evaluation calls: call_verdicts holds one row per (item, question) of a call, and verdict_daily
// sums them per day. Task 21 reads verdict_daily for its drift report (adapters_verdict_drift.go).

// verdictChunk is the most rows one INSERT statement takes: 16,000 parameters for call_verdicts, 12,000 for
// verdict_daily, under Postgres's 65,535.
const verdictChunk = 1000

// verdictRollupDays is how long verdict_daily keeps a day.
const verdictRollupDays = 400

// verdictColumns is the column list of call_verdicts, in the order of verdictArgs and scanVerdict.
const verdictColumns = `call_id, item_id, question_id, project, operation, vendor, vendor_model, kind, value_text,
	value_num, probability, confidence, abstained, probability_source, created_at, expires_at`

// verdictText is s as a verdict column stores it. Item and question ids, choices and levels are the caller's
// strings as sent, and Postgres text refuses NUL and bytes that are not UTF-8: each of those becomes U+FFFD,
// so the row is stored.
func verdictText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "�")
}

// verdictDay is the UTC date of t, as midnight UTC: the day a verdict counts on in verdict_daily.
func verdictDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// verdictKey is the primary key of one verdict_daily row.
type verdictKey struct {
	project, operation, question, kind, vendor, vendorModel string
	day                                                     time.Time
	choice                                                  string
}

func (a verdictKey) compare(b verdictKey) int {
	return cmp.Or(strings.Compare(a.project, b.project), strings.Compare(a.operation, b.operation),
		strings.Compare(a.question, b.question), strings.Compare(a.kind, b.kind), strings.Compare(a.vendor, b.vendor),
		strings.Compare(a.vendorModel, b.vendorModel), a.day.Compare(b.day), strings.Compare(a.choice, b.choice))
}

// verdictSums is what one verdict_daily row adds.
type verdictSums struct {
	n, abstained     int64
	sumNum, sumNumSq float64
}

// InsertVerdicts writes the rows to call_verdicts and adds them to verdict_daily, in one transaction. A row whose
// (call, item, question) is already stored fails the whole transaction: nothing of rows is written. Within rows,
// a row whose key repeats an earlier row's is skipped without an error, whether the two keys were the same as
// sent or became the same once cleaned (two ids that differ only by a NUL and a U+FFFD), so what a caller sent
// never fails the rows of other calls written in the same batch. Test data seeded through it keeps the first of
// two rows with one key.
func (s *PG) InsertVerdicts(ctx context.Context, rows []core.VerdictRow) error {
	if len(rows) == 0 {
		return nil
	}
	type rowKey struct{ call, item, question string }
	seen := make(map[rowKey]bool, len(rows))
	clean := make([]core.VerdictRow, 0, len(rows))
	sums := map[verdictKey]*verdictSums{}
	for _, r := range rows {
		r.ItemID, r.QuestionID, r.ValueText = verdictText(r.ItemID), verdictText(r.QuestionID), verdictText(r.ValueText)
		r.Project, r.Operation, r.Kind = verdictText(r.Project), verdictText(r.Operation), verdictText(r.Kind)
		r.Vendor, r.VendorModel, r.Source = verdictText(r.Vendor), verdictText(r.VendorModel), verdictText(r.Source)
		k := rowKey{strings.ToLower(r.CallID), r.ItemID, r.QuestionID}
		if seen[k] {
			continue
		}
		seen[k] = true
		clean = append(clean, r)

		// The rollup: the day is the UTC date of CreatedAt, computed here and never with an SQL date function.
		key := verdictKey{project: r.Project, operation: r.Operation, question: r.QuestionID, kind: r.Kind,
			vendor: r.Vendor, vendorModel: r.VendorModel, day: verdictDay(r.CreatedAt)}
		if r.Kind == core.EvalChoice && !r.Abstained {
			// The choice is in verdict_daily's primary key, and a btree refuses an entry over about 2.7 KB.
			key.choice = cutText(r.ValueText, maxIndexedText)
		}
		sum := sums[key]
		if sum == nil {
			sum = &verdictSums{}
			sums[key] = sum
		}
		sum.n++
		if r.Abstained {
			sum.abstained++
		}
		if r.ValueNum != nil {
			sum.sumNum += *r.ValueNum
			sum.sumNumSq += *r.ValueNum * *r.ValueNum
		}
	}
	// Two processes add to the same rollup rows in the same order, so neither waits on the other in a cycle.
	keys := make([]verdictKey, 0, len(sums))
	for k := range sums {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, verdictKey.compare)

	// No project lock: verdicts write no change row, so they never wait for a registry write.
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		for part := range slices.Chunk(clean, verdictChunk) {
			args := make([]any, 0, len(part)*16)
			for _, r := range part {
				args = append(args, r.CallID, r.ItemID, r.QuestionID, r.Project, r.Operation, r.Vendor, r.VendorModel,
					r.Kind, r.ValueText, r.ValueNum, r.Probability, r.Confidence, r.Abstained, r.Source,
					r.CreatedAt, r.ExpiresAt)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO call_verdicts (`+verdictColumns+`) VALUES `+valueRows(len(part), 16), args...); err != nil {
				return err
			}
		}
		// Each key once per statement, which ON CONFLICT DO UPDATE requires: the keys are distinct.
		for part := range slices.Chunk(keys, verdictChunk) {
			args := make([]any, 0, len(part)*12)
			for _, k := range part {
				sum := sums[k]
				args = append(args, k.project, k.operation, k.question, k.vendor, k.vendorModel, k.day, k.choice, k.kind,
					sum.n, sum.abstained, sum.sumNum, sum.sumNumSq)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO verdict_daily (project, operation, question_id, vendor, vendor_model, day, choice, kind, n, abstained, sum_num, sum_num_sq)
				VALUES `+valueRows(len(part), 12)+`
				ON CONFLICT (project, operation, question_id, kind, vendor, vendor_model, day, choice) DO UPDATE SET
					n = verdict_daily.n + EXCLUDED.n,
					abstained = verdict_daily.abstained + EXCLUDED.abstained,
					sum_num = verdict_daily.sum_num + EXCLUDED.sum_num,
					sum_num_sq = verdict_daily.sum_num_sq + EXCLUDED.sum_num_sq`, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// valueRows is "($1, ..., $width), ($width+1, ...), ..." for rows rows.
func valueRows(rows, width int) string {
	var b strings.Builder
	for i := range rows {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('(')
		for j := range width {
			if j > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "$%d", i*width+j+1)
		}
		b.WriteByte(')')
	}
	return b.String()
}

// ListVerdicts returns the verdict rows of one call of the project, ordered by item id, then question id. Another
// project's call, an unknown call and an id that is not a UUID give an empty slice, never nil.
func (s *PG) ListVerdicts(ctx context.Context, project, callID string) ([]core.VerdictRow, error) {
	if !core.ValidID(callID) {
		return []core.VerdictRow{}, nil
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+strings.Replace(verdictColumns, "call_id", "call_id::text", 1)+`
		FROM call_verdicts WHERE project = $1 AND call_id = $2 ORDER BY item_id, question_id`, project, callID)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.VerdictRow, error) {
		var r core.VerdictRow
		err := row.Scan(&r.CallID, &r.ItemID, &r.QuestionID, &r.Project, &r.Operation, &r.Vendor, &r.VendorModel,
			&r.Kind, &r.ValueText, &r.ValueNum, &r.Probability, &r.Confidence, &r.Abstained, &r.Source,
			&r.CreatedAt, &r.ExpiresAt)
		r.CreatedAt, r.ExpiresAt = r.CreatedAt.UTC(), r.ExpiresAt.UTC()
		return r, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.VerdictRow{}
	}
	return out, nil
}

// SweepVerdicts deletes the verdict rows whose expires_at is before now and the verdict_daily rows of days more
// than 400 days before now's UTC date, and returns how many rows it deleted in all.
func (s *PG) SweepVerdicts(ctx context.Context, now time.Time) (int64, error) {
	var n int64
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM call_verdicts WHERE expires_at < $1`, now)
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		tag, err = tx.Exec(ctx, `DELETE FROM verdict_daily WHERE day < $1`, verdictDay(now).AddDate(0, 0, -verdictRollupDays))
		n += tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
