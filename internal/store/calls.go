// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The ledger: one row per vendor attempt, or per call refused before any attempt.

// callColumns is the column list of every ledger query, in the order of callArgs and scanCall.
const callColumns = `id, call_id, attempt, project, started_at, operation, grp, variant, type, model, model_version,
	vendor, vendor_model, status, error_kind, error_message, http_status, finish_reason, tier, fell_back, stream,
	input_tokens, cache_read_tokens, cache_write_tokens, cache_write_long_tokens, reasoning_tokens, output_tokens, units, usage_raw,
	vendor_cost_usd, cost_usd, cost_source, latency_ms, ttft_ms, cache_status, thinking_asked, thinking_sent,
	prompt_name, prompt_version, tenant, entity, unit_key, config_hash, trusted, source, external_id, sensitive, has_capture`

const insertCall = `INSERT INTO calls (` + callColumns + `) VALUES (
	$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
	$23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, $39, $40, $41, $42, $43, $44,
	$45, $46, $47, $48)
	ON CONFLICT DO NOTHING`

// callArgs is a row as insertCall's arguments. Postgres refuses text that is not valid UTF-8 or holds
// NUL, and a row must never fail on what a caller or a vendor sent, nor make its batch fail: every text
// column is cleaned (invalid bytes become U+FFFD, NULs are dropped), and the vendor's usage object is
// left out unless Postgres can store it as it is.
func callArgs(r core.CallRow) []any {
	text := func(s string) string { return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "") }
	var vendorCost, externalID any // SQL NULL unless set
	if r.Usage.VendorCostUSD != nil {
		vendorCost = *r.Usage.VendorCostUSD
	}
	if r.ExternalID != "" {
		externalID = text(r.ExternalID)
	}
	u := r.Usage
	var usageRaw any // SQL NULL unless the vendor's usage object was kept
	// A usage object needs no escapes; one with any may hold \u0000 or a lone surrogate, which jsonb refuses.
	if len(u.Raw) > 0 && utf8.Valid(u.Raw) && !bytes.Contains(u.Raw, []byte(`\u`)) {
		usageRaw = []byte(u.Raw)
	}
	return []any{r.ID, r.CallID, r.Attempt, text(r.Project), r.StartedAt, text(r.Operation), text(r.Group), text(r.Variant),
		text(string(r.Type)), text(r.Model), r.ModelVersion, text(r.Vendor), text(r.VendorModel), text(r.Status),
		text(string(r.ErrorKind)), text(r.ErrorMessage), r.HTTPStatus, text(r.FinishReason), r.Tier, r.FellBack, r.Stream,
		u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWriteLongTokens, u.ReasoningTokens, u.OutputTokens, u.Units, usageRaw,
		vendorCost, r.CostUSD, text(string(r.CostSource)), r.LatencyMS, r.TTFTMS, text(r.CacheStatus),
		text(string(r.ThinkingAsked)), text(string(r.ThinkingSent)), text(r.PromptName), r.PromptVersion,
		text(r.Tenant), text(r.Entity), text(r.UnitKey), text(r.ConfigHash), r.Trusted, text(r.Source), externalID, r.Sensitive, r.HasCapture}
}

func scanCall(row pgx.Row) (core.CallRow, error) {
	var r core.CallRow
	var typ, errorKind, costSource, asked, sent string
	var externalID *string
	var usageRaw []byte
	u := &r.Usage
	err := row.Scan(&r.ID, &r.CallID, &r.Attempt, &r.Project, &r.StartedAt, &r.Operation, &r.Group, &r.Variant, &typ, &r.Model, &r.ModelVersion,
		&r.Vendor, &r.VendorModel, &r.Status, &errorKind, &r.ErrorMessage, &r.HTTPStatus, &r.FinishReason, &r.Tier, &r.FellBack, &r.Stream,
		&u.InputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.CacheWriteLongTokens, &u.ReasoningTokens, &u.OutputTokens, &u.Units, &usageRaw,
		&u.VendorCostUSD, &r.CostUSD, &costSource, &r.LatencyMS, &r.TTFTMS, &r.CacheStatus, &asked, &sent,
		&r.PromptName, &r.PromptVersion, &r.Tenant, &r.Entity, &r.UnitKey, &r.ConfigHash, &r.Trusted, &r.Source, &externalID, &r.Sensitive, &r.HasCapture)
	r.Type, r.ErrorKind, r.CostSource = core.OperationType(typ), core.ErrorKind(errorKind), core.CostSource(costSource)
	r.ThinkingAsked, r.ThinkingSent = core.ThinkingLevel(asked), core.ThinkingLevel(sent)
	r.StartedAt = r.StartedAt.UTC()
	if len(usageRaw) > 0 {
		u.Raw = usageRaw
	}
	if externalID != nil {
		r.ExternalID = *externalID
	}
	return r, err
}

// InsertCalls stores every row in one batch and returns how many it stored.
// A row whose (project, external_id) is taken is skipped and counts 0.
func (s *PG) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	b := &pgx.Batch{}
	for _, r := range rows {
		b.Queue(insertCall, callArgs(r)...)
	}
	var n int64
	// No project lock: ledger rows write no change row, so they never wait for a registry write.
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		br := tx.SendBatch(ctx, b)
		for range rows {
			tag, err := br.Exec()
			if err != nil {
				_ = br.Close()
				return err
			}
			n += tag.RowsAffected()
		}
		return br.Close()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// GetCall returns the row whose id is id. A call id finds the call's first attempt.
func (s *PG) GetCall(ctx context.Context, project, id string) (*core.CallRow, error) {
	if !isUUID(id) {
		return nil, core.Errorf(core.ErrNotFound, "call %s not found", id)
	}
	r, err := scanCall(s.pool.QueryRow(ctx, `SELECT `+callColumns+` FROM calls WHERE project = $1 AND id = $2`, project, id))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("call %s not found", id), "")
	}
	return &r, nil
}

// ListCalls returns rows newest first, one page at a time.
func (s *PG) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	if f.CallID != "" && !isUUID(f.CallID) {
		return []core.CallRow{}, "", nil
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	where, args := []string{"project = $1"}, []any{project}
	cond := func(sql string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(sql, len(args)))
	}
	for _, eq := range []struct{ col, v string }{
		{"operation", f.Operation}, {"grp", f.Group}, {"model", f.Model}, {"vendor", f.Vendor},
		{"status", f.Status}, {"tenant", f.Tenant}, {"call_id", f.CallID},
	} {
		if eq.v != "" {
			cond(eq.col+" = $%d", eq.v)
		}
	}
	if f.Tier != nil {
		cond("tier = $%d", *f.Tier)
	}
	if !f.Since.IsZero() {
		cond("started_at >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		cond("started_at < $%d", f.Until)
	}
	if f.Cursor != "" {
		at, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return nil, "", err
		}
		args = append(args, at, id)
		where = append(where, fmt.Sprintf("(started_at, id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	rows, _ := s.pool.Query(ctx, `SELECT `+callColumns+` FROM calls WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY started_at DESC, id DESC LIMIT $%d`, len(args)), args...)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CallRow, error) { return scanCall(row) })
	if err != nil {
		return nil, "", err
	}
	if out == nil {
		out = []core.CallRow{}
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(last.StartedAt.Format(time.RFC3339Nano) + "|" + last.ID))
	}
	return out, next, nil
}

// decodeCursor reads a cursor ListCalls returned: base64url of "<started_at RFC 3339 with nanoseconds>|<id>".
func decodeCursor(c string) (time.Time, string, error) {
	bad := core.Errorf(core.ErrInvalid, "the cursor is not one this server returned")
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", bad
	}
	ts, id, ok := strings.Cut(string(b), "|")
	at, err := time.Parse(time.RFC3339Nano, ts)
	if !ok || err != nil || !isUUID(id) {
		return time.Time{}, "", bad
	}
	return at, id, nil
}

// isUUID reports whether s is a UUID in its canonical form: 8-4-4-4-12 hex digits.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
				return false
			}
		}
	}
	return true
}
