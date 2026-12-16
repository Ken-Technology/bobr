// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The ledger: one row per vendor attempt, or per call refused before any attempt.

// callColumns is the column list of the ledger insert, in the order of callArgs; selectCallColumns reads them
// in the order of scanCall.
const callColumns = `id, call_id, attempt, project, started_at, operation, grp, variant, type, model, model_version,
	vendor, vendor_model, status, error_kind, error_message, http_status, finish_reason, tier, fell_back, stream,
	input_tokens, cache_read_tokens, cache_write_tokens, cache_write_long_tokens, reasoning_tokens, output_tokens, units, usage_raw,
	vendor_cost_usd, cost_usd, cost_source, latency_ms, ttft_ms, cache_status, thinking_asked, thinking_sent,
	prompt_name, prompt_version, tenant, entity, unit_key, config_hash, trusted, source, external_id, sensitive, has_capture,
	cache_reason, cache_hit_of, saved_usd, cache_plan_id, budget_action, budget_name, lane, job_id,
	run, variant_forced, experiment, family, catalog_model, trace_id, parent_span_id, session_id, caller,
	payer, tenant_key_id, privacy, privacy_met, picked, unit_kind, dimensions, schema_mode, thinking_caller,
	facts, units_counted, audio_input_tokens, image_input_tokens, audio_output_tokens, image_output_tokens, left_out`

// hasCaptureRead is has_capture as every query reads it: true only while the capture can be read. The
// pipeline sets has_capture when it queues a capture, which may then fail to be stored, and a capture is
// removed when it expires: either way the row then reads false, as GetCapture answers not found.
const hasCaptureRead = `(has_capture AND EXISTS (SELECT 1 FROM captures c ` +
	`WHERE c.call_id = calls.call_id AND c.project = calls.project AND c.expires_at > now()))`

// selectCallColumns is callColumns as a SELECT on calls reads them, has_capture as hasCaptureRead.
var selectCallColumns = strings.Replace(callColumns, "has_capture", hasCaptureRead, 1)

var insertCall = `INSERT INTO calls (` + callColumns + `) VALUES (` +
	placeholders(strings.Count(callColumns, ",")+1) + `) ON CONFLICT DO NOTHING`

// placeholders is "$1, $2, ..., $n".
func placeholders(n int) string {
	ps := make([]string, n)
	for i := range ps {
		ps[i] = fmt.Sprintf("$%d", i+1)
	}
	return strings.Join(ps, ", ")
}

// callArgs is a row as insertCall's arguments. Postgres refuses text that is not valid UTF-8 or holds
// NUL, and a row must never fail on what a caller or a vendor sent, nor make its batch fail: every text
// column is cleaned (invalid bytes become U+FFFD, NULs are dropped), the vendor's usage object is
// left out unless Postgres can store it as it is, the text columns an index holds are cut to
// maxIndexedText bytes (a btree refuses an entry over about 2.7 KB), and dimensions outside an
// integer column's range are written as 0.
func callArgs(r core.CallRow) []any {
	text := cleanText
	indexed := func(s string) string { return cutText(text(s), maxIndexedText) }
	dimensions := r.Dimensions
	if dimensions < 0 || dimensions > math.MaxInt32 {
		dimensions = 0
	}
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
		vendorCost, r.CostUSD, text(string(r.CostSource)), r.LatencyMS, r.TTFTMS, text(string(cmp.Or(r.CacheStatus, core.CacheOff))),
		text(string(r.ThinkingAsked)), text(string(r.ThinkingSent)), text(r.PromptName), r.PromptVersion,
		text(r.Tenant), text(r.Entity), text(r.UnitKey), text(r.ConfigHash), r.Trusted, text(r.Source), externalID, r.Sensitive, r.HasCapture,
		text(r.CacheReason), text(r.CacheHitOf), r.SavedUSD, r.CachePlanID, text(r.BudgetAction), text(r.BudgetName),
		text(cmp.Or(r.Lane, core.LaneSync)), indexed(r.JobID), indexed(r.Run), r.VariantForced, indexed(r.Experiment), text(r.Family),
		text(r.CatalogModel), indexed(r.TraceID), text(r.ParentSpanID), text(r.SessionID), text(r.Caller),
		text(cmp.Or(r.Payer, core.PayerOperator)), indexed(r.TenantKeyID), text(r.Privacy), r.PrivacyMet, text(r.Picked),
		text(u.UnitKind), dimensions, text(r.SchemaMode), text(string(r.ThinkingCaller)),
		factsJSON(u.Facts, text), u.UnitsCounted, u.AudioInputTokens, u.ImageInputTokens, u.AudioOutputTokens, u.ImageOutputTokens,
		text(r.LeftOut)}
}

// cleanText is s as a text column of a ledger row stores it: invalid bytes become U+FFFD, and NULs are dropped.
func cleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// factsJSON is a usage's facts as the facts column stores them: each key and value cleaned like the other text
// columns, and {} for no facts. Facts that fail core.ValidFacts are written as {}, so a row never fails on them.
func factsJSON(f map[string]string, text func(string) string) []byte {
	if len(f) == 0 || core.ValidFacts(f) != nil {
		return []byte("{}")
	}
	clean := make(map[string]string, len(f))
	for k, v := range f {
		clean[text(k)] = text(v)
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// maxIndexedText is the most bytes callArgs writes to a text column an index holds: job_id, run,
// experiment, trace_id and tenant_key_id.
const maxIndexedText = 256

// cutText is s cut to at most n bytes, on a rune boundary.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func scanCall(row pgx.Row) (core.CallRow, error) {
	var r core.CallRow
	var typ, errorKind, costSource, cacheStatus, asked, sent, caller string
	var externalID *string
	var usageRaw []byte
	var facts map[string]string // nil for the column's {}, so the row's JSON leaves facts out
	u := &r.Usage
	err := row.Scan(&r.ID, &r.CallID, &r.Attempt, &r.Project, &r.StartedAt, &r.Operation, &r.Group, &r.Variant, &typ, &r.Model, &r.ModelVersion,
		&r.Vendor, &r.VendorModel, &r.Status, &errorKind, &r.ErrorMessage, &r.HTTPStatus, &r.FinishReason, &r.Tier, &r.FellBack, &r.Stream,
		&u.InputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.CacheWriteLongTokens, &u.ReasoningTokens, &u.OutputTokens, &u.Units, &usageRaw,
		&u.VendorCostUSD, &r.CostUSD, &costSource, &r.LatencyMS, &r.TTFTMS, &cacheStatus, &asked, &sent,
		&r.PromptName, &r.PromptVersion, &r.Tenant, &r.Entity, &r.UnitKey, &r.ConfigHash, &r.Trusted, &r.Source, &externalID, &r.Sensitive, &r.HasCapture,
		&r.CacheReason, &r.CacheHitOf, &r.SavedUSD, &r.CachePlanID, &r.BudgetAction, &r.BudgetName, &r.Lane, &r.JobID,
		&r.Run, &r.VariantForced, &r.Experiment, &r.Family, &r.CatalogModel, &r.TraceID, &r.ParentSpanID, &r.SessionID, &r.Caller,
		&r.Payer, &r.TenantKeyID, &r.Privacy, &r.PrivacyMet, &r.Picked, &u.UnitKind, &r.Dimensions, &r.SchemaMode, &caller,
		&facts, &u.UnitsCounted, &u.AudioInputTokens, &u.ImageInputTokens, &u.AudioOutputTokens, &u.ImageOutputTokens, &r.LeftOut)
	r.Type, r.ErrorKind, r.CostSource = core.OperationType(typ), core.ErrorKind(errorKind), core.CostSource(costSource)
	r.CacheStatus = core.CacheStatus(cacheStatus)
	r.ThinkingAsked, r.ThinkingSent, r.ThinkingCaller = core.ThinkingLevel(asked), core.ThinkingLevel(sent), core.ThinkingLevel(caller)
	r.StartedAt = r.StartedAt.UTC()
	if len(usageRaw) > 0 {
		u.Raw = usageRaw
	}
	if externalID != nil {
		r.ExternalID = *externalID
	}
	if len(facts) > 0 {
		u.Facts = facts
	}
	return r, err
}

// InsertCalls stores every row in one batch and returns how many it stored.
// A row whose (project, external_id) is taken is skipped and counts 0, except that a trusted row takes the
// place of an untrusted row with its external_id (dropUntrustedTwins). The text of a row whose trace is capture
// off is deleted (captureOffRows).
func (s *PG) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	// Rows go in by project, UTC hour, then id. Each insert marks its hour in calls_hourly_dirty, and adding a
	// mark another open transaction just added waits for it; the same order everywhere means no two batches
	// wait on each other.
	sorted := slices.Clone(rows)
	slices.SortStableFunc(sorted, func(a, b core.CallRow) int {
		return cmp.Or(strings.Compare(a.Project, b.Project),
			a.StartedAt.Truncate(time.Hour).Compare(b.StartedAt.Truncate(time.Hour)), strings.Compare(a.ID, b.ID))
	})
	b := &pgx.Batch{}
	for _, r := range sorted {
		b.Queue(insertCall, callArgs(r)...)
	}
	var n int64
	// budgets: the rows stored count toward their budgets in this transaction, and the count hook gets them
	// after the commit (budget_count.go). The read lock is held until the hook returned.
	var stored []core.CallRow
	s.budgets.mu.RLock()
	defer s.budgets.mu.RUnlock()
	// No project lock: ledger rows write no change row, so they never wait for a registry write.
	// The budgets lock (lockBudgetCounts) is a different key: a shared lock per project, which only a recount waits for.
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if err := lockBudgetCounts(ctx, tx, sorted); err != nil {
			return err
		}
		offText, err := captureOffRows(ctx, tx, sorted)
		if err != nil {
			return err
		}
		if err := dropUntrustedTwins(ctx, tx, sorted); err != nil {
			return err
		}
		br := tx.SendBatch(ctx, b)
		for i := range rows {
			tag, err := br.Exec()
			if err != nil {
				_ = br.Close()
				return err
			}
			n += tag.RowsAffected()
			if tag.RowsAffected() == 1 { // a retried batch never counts twice
				stored = append(stored, sorted[i])
			}
		}
		if err := br.Close(); err != nil {
			return err
		}
		for project, ids := range offText {
			if err := deleteText(ctx, tx, project, ids); err != nil {
				return err
			}
		}
		return s.countRows(ctx, tx, stored)
	})
	if err != nil {
		return 0, err
	}
	s.countedHook(stored)
	return n, nil
}

// captureOffRows answers, by project, the call ids of the rows that queued a capture and whose trace is capture off,
// with the rows' traces locked for a text write (textOff), before the insert as every text write takes them. A
// call's text and its row are queued apart, so the text can be stored first, and a span write that turned the trace
// capture off in between found no row to reach it by: the row's write deletes it.
func captureOffRows(ctx context.Context, tx pgx.Tx, rows []core.CallRow) (map[string][]string, error) {
	traces := map[string][]string{}
	for _, r := range rows {
		if r.HasCapture && r.TraceID != "" {
			traces[r.Project] = append(traces[r.Project], r.TraceID)
		}
	}
	out := map[string][]string{}
	for _, p := range slices.Sorted(maps.Keys(traces)) {
		off, err := textOff(ctx, tx, p, traces[p])
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.Project == p && r.HasCapture && off[r.TraceID] {
				out[p] = append(out[p], r.CallID)
			}
		}
	}
	return out, nil
}

// dropUntrustedTwins deletes the untrusted rows (an app's posted rows) whose (project, external_id) a trusted row
// of rows holds, so the trusted row is stored in their place: the same external_id is the same call, and a
// posted row must never hide an imported one. A trusted row already stored stays, so a posted row that meets it
// is still skipped. Untrusted rows count toward no budget, so no count changes.
//
// When it deleted a row, it marks dirty the hours of the rows it deleted and of rows, taking each hour's shared
// lock first as the insert trigger does, in project and hour order. The trigger then finds each mark it adds
// already there, so the transaction still adds its marks in that one order, as every insert does. It also marks
// the traces of the rows it deleted, whose summaries counted them.
func dropUntrustedTwins(ctx context.Context, tx pgx.Tx, rows []core.CallRow) error {
	var projects, externalIDs []string
	for _, r := range rows {
		if r.Trusted && r.ExternalID != "" { // cleaned as callArgs stores them
			projects = append(projects, cleanText(r.Project))
			externalIDs = append(externalIDs, cleanText(r.ExternalID))
		}
	}
	if len(externalIDs) == 0 {
		return nil
	}
	type twin struct {
		project, traceID string
		at               time.Time
	}
	deleted, _ := tx.Query(ctx, `DELETE FROM calls c USING unnest($1::text[], $2::text[]) AS t(project, external_id)
		WHERE c.project = t.project AND c.external_id = t.external_id AND NOT c.trusted
		RETURNING c.project, c.trace_id, c.started_at`, projects, externalIDs)
	twins, err := pgx.CollectRows(deleted, func(r pgx.CollectableRow) (twin, error) {
		var t twin
		return t, r.Scan(&t.project, &t.traceID, &t.at)
	})
	if err != nil || len(twins) == 0 {
		return err
	}
	var hourProjects, traceProjects, traceIDs []string
	var hourTimes []time.Time
	for _, t := range twins {
		hourProjects, hourTimes = append(hourProjects, t.project), append(hourTimes, t.at)
		if t.traceID != "" {
			traceProjects, traceIDs = append(traceProjects, t.project), append(traceIDs, t.traceID)
		}
	}
	for _, r := range rows {
		hourProjects, hourTimes = append(hourProjects, cleanText(r.Project)), append(hourTimes, r.StartedAt)
	}
	if err := markHoursDirty(ctx, tx, hourProjects, hourTimes); err != nil {
		return err
	}
	if len(traceIDs) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO traces_dirty (project, trace_id)
		SELECT DISTINCT project COLLATE "C", trace_id COLLATE "C" FROM unnest($1::text[], $2::text[]) AS u(project, trace_id)
		ORDER BY 1, 2 ON CONFLICT DO NOTHING`, traceProjects, traceIDs)
	return err
}

// markHoursDirty marks dirty the UTC hour of each time of ats, in the project at the same index of projects, for a
// transaction that deleted ledger rows: it takes each hour's rollup lock shared first, as the insert trigger does,
// then adds the marks in project and hour order.
func markHoursDirty(ctx context.Context, tx pgx.Tx, projects []string, ats []time.Time) error {
	const hours = `SELECT DISTINCT project COLLATE "C" AS project, date_trunc('hour', at, 'UTC') AS hour
		FROM unnest($1::text[], $2::timestamptz[]) AS u(project, at)`
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtext('bobr.rollup'), calls_hour_lock_key(h.project, h.hour))
		FROM (`+hours+`) AS h`, projects, ats); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO calls_hourly_dirty (project, hour) `+hours+`
		ORDER BY 1, 2 ON CONFLICT DO NOTHING`, projects, ats)
	return err
}

// GetCall returns the row whose id is id. A call id finds the call's first attempt.
func (s *PG) GetCall(ctx context.Context, project, id string) (*core.CallRow, error) {
	if !core.ValidID(id) {
		return nil, core.Errorf(core.ErrNotFound, "call %s not found", id)
	}
	r, err := scanCall(s.pool.QueryRow(ctx, `SELECT `+selectCallColumns+` FROM calls WHERE project = $1 AND id = $2`, project, id))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("call %s not found", id), "")
	}
	return &r, nil
}

// errCallListTimeout is what a page of the call list with q answers when the statement timeout cancelled it.
var errCallListTimeout = core.Errorf(core.ErrInvalid, "the call list ran past 15 seconds; narrow the window or the filter")

// ListCalls returns rows newest first, one page at a time. A list with q (f.Where) reads in a read-only
// transaction with the analytics statement timeout (15 seconds).
func (s *PG) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	if f.CallID != "" && !core.ValidID(f.CallID) {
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
	// An operation, group, model or vendor filter also matches the rows written under a former name of it;
	// each row still shows the name it was written with.
	for _, x := range []struct {
		col, v string
		kind   core.Kind
	}{{"operation", f.Operation, core.KindOperation}, {"grp", f.Group, core.KindGroup},
		{"model", f.Model, core.KindModel}, {"vendor", f.Vendor, core.KindVendor}} {
		switch names := core.ExpandFormerNames(f.FormerNames, x.kind, x.v); {
		case x.v == "":
		case len(names) > 1:
			cond(x.col+" = ANY($%d)", names)
		default:
			cond(eqSQL(x.col), x.v)
		}
	}
	for _, eq := range []struct{ col, v string }{
		{"status", f.Status}, {"tenant", f.Tenant}, {"call_id", f.CallID},
		{"run", f.Run}, {"source", f.Source}, {"experiment", f.Experiment}, {"lane", f.Lane},
		{"job_id", f.JobID}, {"trace_id", f.TraceID},
		{"external_id", f.ExternalID},
		{"payer", f.Payer},
	} {
		if eq.v != "" {
			cond(eqSQL(eq.col), eq.v)
		}
	}
	if f.IDs != nil {
		// No row has an id that is not a UUID.
		ids := slices.DeleteFunc(slices.Clone(f.IDs), func(id string) bool { return !core.ValidID(id) })
		if len(ids) == 0 {
			return []core.CallRow{}, "", nil
		}
		cond("id = ANY($%d::uuid[])", ids)
	}
	if f.Tier != nil {
		cond("tier = $%d", *f.Tier)
	}
	if f.Tagged != nil {
		where = append(where, taggedSQL(*f.Tagged))
	}
	if !f.Since.IsZero() {
		cond("started_at >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		cond("started_at < $%d", f.Until)
	}
	// observability: the filter grammar (q on the call list), ANDed with the fields above and before the cursor,
	// so paging with it works. WhereSQL numbers its parameters after the ones in args.
	if len(f.Where) > 0 {
		sql, err := analytics.WhereSQL("", f.Where, &args)
		if err != nil {
			return nil, "", err
		}
		where = append(where, "("+sql+")")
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
	sql := `SELECT ` + selectCallColumns + ` FROM calls WHERE ` + strings.Join(where, " AND ") +
		fmt.Sprintf(` ORDER BY started_at DESC, id DESC LIMIT $%d`, len(args))
	var out []core.CallRow
	read := func(q querier) error {
		rows, _ := q.Query(ctx, sql, args...)
		var err error
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CallRow, error) { return scanCall(row) })
		return err
	}
	var err error
	if len(f.Where) > 0 {
		// q can filter on what no index covers (a prefix, a NOT, tokens, cost), so one page may read every row of
		// the project: it reads under the analytics statement timeout, as the trace list does.
		err = s.inReadTx(ctx, queryTimeout, errCallListTimeout, func(tx pgx.Tx) error { return read(tx) })
	} else {
		err = read(s.pool)
	}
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

// eqSQL is the condition of an equality filter on col, with one placeholder: "col = $%d". A column whose
// index holds only the rows where it is not empty (run, experiment, job_id, tenant) also gets a test that it
// is not empty. That keeps the same rows, since a filter's value is never empty, but a reused (generic) plan
// cannot see the value: without the test it could not prove the partial index covers the filter, and would
// read every row of the project.
func eqSQL(col string) string {
	switch col {
	case "run", "experiment", "job_id", "tenant":
		return col + " = $%d AND " + col + " <> ''"
	}
	return col + " = $%d"
}

// taggedSQL is the condition of a Tagged filter: rows with a run tag, or rows without one.
func taggedSQL(tagged bool) string {
	if tagged {
		return "run <> ''"
	}
	return "run = ''"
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
	if !ok || err != nil || !core.ValidID(id) {
		return time.Time{}, "", bad
	}
	return at, id, nil
}
