// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// The call_prefixes table: one prompt fingerprint per chat call that reached a vendor (cache task 07).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// defaultPrefixLimit is PrefixQuery.Limit 0: the simulator's cap of vendor calls per variant.
const defaultPrefixLimit = 50000

// errPrefixRow is a stored fingerprint whose marks, parts or breakpoints do not decode: the readers skip it.
var errPrefixRow = errors.New("call_prefixes: the row does not decode")

// encodeMarks is the marks column: core.MarksBytes, refusing an offset it cannot hold.
func encodeMarks(m []core.Mark) ([]byte, error) {
	for _, k := range m {
		if k.Offset < 0 || int64(k.Offset) > math.MaxUint32 {
			return nil, core.Errorf(core.ErrInvalid, "a mark offset must be 0 to %d, got %d", uint32(math.MaxUint32), k.Offset)
		}
	}
	return core.MarksBytes(m), nil
}

// decodeMarks reads the marks column.
func decodeMarks(b []byte) ([]core.Mark, error) { return core.ParseMarks(b) }

// prefixCallColumns is the select list scanPrefixCall reads: the fingerprint (p), then the last attempt (c).
const prefixCallColumns = `p.call_id::text, p.project, p.operation, p.variant, p.started_at, p.prompt_bytes, p.signature, p.affinity,
	p.breakpoints, p.key_parts, p.marks,
	c.started_at, c.vendor, c.vendor_model, c.lane, c.status, c.latency_ms, c.ttft_ms,
	c.input_tokens, c.cache_read_tokens, c.cache_write_tokens, c.cache_write_long_tokens,
	c.reasoning_tokens, c.output_tokens, c.cache_plan_id, c.tenant, c.entity, c.session_id`

// lastAttempt joins each fingerprint p to its call's last attempt c, which holds what prefixCallColumns reads.
const lastAttempt = `JOIN LATERAL (SELECT c.started_at, c.vendor, c.vendor_model, c.lane, c.status, c.latency_ms, c.ttft_ms,
		c.input_tokens, c.cache_read_tokens, c.cache_write_tokens, c.cache_write_long_tokens,
		c.reasoning_tokens, c.output_tokens, c.cache_plan_id, c.tenant, c.entity, c.session_id
	FROM calls c WHERE c.call_id = p.call_id AND c.project = p.project
	ORDER BY c.attempt DESC LIMIT 1) c ON true`

// scanPrefixCall reads one row of prefixCallColumns. A row whose marks, parts or breakpoints do not decode
// answers an error that wraps errPrefixRow.
func scanPrefixCall(row pgx.Row) (core.PrefixCall, error) {
	var pc core.PrefixCall
	var signature, affinity int64
	var breakpoints, keyParts, marks []byte
	u := &pc.Usage
	if err := row.Scan(&pc.CallID, &pc.Project, &pc.Operation, &pc.Variant, &pc.StartedAt, &pc.PromptBytes, &signature, &affinity,
		&breakpoints, &keyParts, &marks,
		&pc.AttemptAt, &pc.Vendor, &pc.VendorModel, &pc.Lane, &pc.Status, &pc.LatencyMS, &pc.TTFTMS,
		&u.InputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.CacheWriteLongTokens,
		&u.ReasoningTokens, &u.OutputTokens, &pc.CachePlanID, &pc.Tenant, &pc.Entity, &pc.SessionID); err != nil {
		return core.PrefixCall{}, err
	}
	pc.Signature, pc.Affinity = uint64(signature), uint64(affinity)
	var err error
	if pc.Marks, err = decodeMarks(marks); err != nil {
		return core.PrefixCall{}, fmt.Errorf("%w: call %s: marks: %w", errPrefixRow, pc.CallID, err)
	}
	if pc.Parts, err = core.ParseComponentHashes(keyParts); err != nil {
		return core.PrefixCall{}, fmt.Errorf("%w: call %s: key_parts: %w", errPrefixRow, pc.CallID, err)
	}
	if err := json.Unmarshal(breakpoints, &pc.Breakpoints); err != nil {
		return core.PrefixCall{}, fmt.Errorf("%w: call %s: breakpoints: %w", errPrefixRow, pc.CallID, err)
	}
	if len(pc.Breakpoints) == 0 {
		pc.Breakpoints = nil
	}
	return pc, nil
}

// PutFingerprints inserts fingerprints in one statement; a call id already stored is skipped. A fingerprint
// whose call id is not a UUID, or whose marks do not encode, is left out.
func (s *PG) PutFingerprints(ctx context.Context, fps []core.Fingerprint) error {
	n := len(fps)
	callIDs, projects, operations, variants := make([]string, 0, n), make([]string, 0, n), make([]string, 0, n), make([]string, 0, n)
	startedAt, promptBytes := make([]time.Time, 0, n), make([]int32, 0, n)
	signatures, affinities := make([]int64, 0, n), make([]int64, 0, n)
	breakpoints, keyParts, marks := make([]string, 0, n), make([][]byte, 0, n), make([][]byte, 0, n)
	for _, fp := range fps {
		if !core.ValidID(fp.CallID) || fp.PromptBytes < 0 || fp.PromptBytes > math.MaxInt32 {
			continue
		}
		m, err := encodeMarks(fp.Marks)
		if err != nil {
			continue
		}
		bp := []byte("[]")
		if len(fp.Breakpoints) > 0 {
			if bp, err = json.Marshal(fp.Breakpoints); err != nil {
				continue
			}
		}
		callIDs, projects = append(callIDs, fp.CallID), append(projects, fp.Project)
		operations, variants = append(operations, fp.Operation), append(variants, fp.Variant)
		startedAt, promptBytes = append(startedAt, fp.StartedAt), append(promptBytes, int32(fp.PromptBytes))
		signatures, affinities = append(signatures, int64(fp.Signature)), append(affinities, int64(fp.Affinity))
		breakpoints, keyParts, marks = append(breakpoints, string(bp)), append(keyParts, fp.Parts.Bytes()), append(marks, m)
	}
	if len(callIDs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO call_prefixes (call_id, project, operation, variant, started_at, prompt_bytes,
			signature, affinity, breakpoints, key_parts, marks)
		SELECT * FROM unnest($1::uuid[], $2::text[], $3::text[], $4::text[], $5::timestamptz[], $6::int[],
			$7::bigint[], $8::bigint[], $9::jsonb[], $10::bytea[], $11::bytea[])
		ON CONFLICT (call_id) DO NOTHING`,
		callIDs, projects, operations, variants, startedAt, promptBytes, signatures, affinities, breakpoints, keyParts, marks)
	if err != nil {
		return pgError(err, "", "")
	}
	return nil
}

// PrefixCalls reads fingerprinted calls joined to their last attempt, oldest first: the newest q.Limit
// (50000 when 0) of one operation whose fingerprint started in [q.Since, q.Until), a zero bound meaning
// none. A fingerprint with no ledger row yet, or one that does not decode, is left out.
func (s *PG) PrefixCalls(ctx context.Context, q core.PrefixQuery) ([]core.PrefixCall, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = defaultPrefixLimit
	}
	var since, until any // SQL NULL for no bound
	if !q.Since.IsZero() {
		since = q.Since
	}
	if !q.Until.IsZero() {
		until = q.Until
	}
	rows, err := s.pool.Query(ctx, `SELECT `+prefixCallColumns+`
		FROM call_prefixes p `+lastAttempt+`
		WHERE p.project = $1 AND p.operation = $2
		  AND ($3::text = '' OR p.variant = $3) AND ($4::text = '' OR c.vendor = $4)
		  AND ($5::timestamptz IS NULL OR p.started_at >= $5) AND ($6::timestamptz IS NULL OR p.started_at < $6)
		ORDER BY p.started_at DESC, p.call_id DESC
		LIMIT $7`, q.Project, q.Operation, q.Variant, q.Vendor, since, until, limit)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.PrefixCall{}
	for rows.Next() {
		pc, err := scanPrefixCall(rows)
		if errors.Is(err, errPrefixRow) {
			continue
		}
		if err != nil {
			return nil, pgError(err, "", "")
		}
		out = append(out, pc)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	slices.Reverse(out)
	return out, nil
}

// fingerprintDeleteBatch is the rows one statement of DeleteFingerprintsBefore deletes at most.
var fingerprintDeleteBatch int64 = 10000

// DeleteFingerprintsBefore deletes a project's fingerprints started before a time and returns how many. It
// deletes in batches, each committed on its own, until one comes back short or ctx ends, so a busy project's
// cleanup cut short by its deadline still makes progress; then it returns the rows deleted so far and the error.
func (s *PG) DeleteFingerprintsBefore(ctx context.Context, project string, before time.Time) (int64, error) {
	var total int64
	for {
		tag, err := s.pool.Exec(ctx, `DELETE FROM call_prefixes WHERE call_id IN (
			SELECT call_id FROM call_prefixes WHERE project = $1 AND started_at < $2 LIMIT $3)`,
			project, before, fingerprintDeleteBatch)
		if err != nil {
			return total, pgError(err, "", "")
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < fingerprintDeleteBatch {
			return total, nil
		}
	}
}

// PromptTokenRatios sums, per operation and vendor model, the prompt bytes fingerprinted since a time and
// the prompt tokens (input, cache read, cache write and long cache write) the vendor reported for them,
// over calls whose last attempt is ok and reported some. Model holds the vendor model: tokens per byte
// depend on the vendor's tokenizer.
func (s *PG) PromptTokenRatios(ctx context.Context, project string, since time.Time) ([]core.PromptTokenRatio, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.operation, c.vendor_model, sum(p.prompt_bytes)::bigint,
			sum(c.input_tokens + c.cache_read_tokens + c.cache_write_tokens + c.cache_write_long_tokens)::bigint
		FROM call_prefixes p `+lastAttempt+`
		WHERE p.project = $1 AND p.started_at >= $2 AND c.status = 'ok'
		  AND c.input_tokens + c.cache_read_tokens + c.cache_write_tokens + c.cache_write_long_tokens > 0
		GROUP BY p.operation, c.vendor_model
		ORDER BY p.operation, c.vendor_model`, project, since)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.PromptTokenRatio{}
	for rows.Next() {
		var r core.PromptTokenRatio
		if err := rows.Scan(&r.Operation, &r.Model, &r.PromptBytes, &r.PromptTokens); err != nil {
			return nil, pgError(err, "", "")
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}
