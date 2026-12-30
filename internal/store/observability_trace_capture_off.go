// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Capture off for a whole trace, decided where it is written. An SDK sends a span when it ends, so the span that turns
// capture off for its trace (an agent span that names the tenant) often comes after the spans inside it, which were
// stored while capture looked on, and two requests of one trace can run at once. So PutSpans decides capture off again
// under the trace's lock and records the trace in capture_off_traces (migration 1105), and every write of a trace's
// text, media or a score's reason takes the same lock shared and reads that record before it writes (textOff): it
// waits for a span write of the trace in progress, and a span write that starts later waits for it and then cleans
// what it wrote.
//
// What the trace stored before it turned capture off is cleaned in transactions of at most 1,000 spans and 1,000
// captures each (captureOffBatch), never in one: a trace may hold 100,000 spans, and a transaction that rewrote them
// all would outlast the request, roll back, and start over on every retry. The record stays pending until the last
// of them; the write that turned the trace capture off runs them for up to a second (captureOffRequestBudget), and
// the job observability.capture_off finishes the rest. Meanwhile every later write already finds the trace capture
// off. A span stored without capture_off on a recorded trace, which only a process of an older version writes, makes
// its record pending again (migration 1105's spans trigger), so the job cleans that too. That trigger also takes the
// lock of each trace whose span an older process writes, which takes none itself, so such a write and a cleanup or a
// deletion of the trace wait for each other as this version's writes do.

// cleanBatch is the most spans, and the most captures of the trace's calls, one cleanup transaction takes.
const cleanBatch = 1000

// capturedTraces selects which of the traces $2 of project $1 have a cleanup to run: the record of the trace is
// pending, or the trace keeps what capture off does not keep: a span stored without capture_off, a capture of a call of
// the trace, a media item, or a score's reason or comment or a result's output, on the trace or on a call of it. A
// result over a call has the call id as its case id too (core.EvalResult), so eval_results_reuse finds it.
const capturedTraces = `SELECT t FROM unnest($2::text[]) AS t
	WHERE EXISTS (SELECT 1 FROM capture_off_traces o WHERE o.project = $1 AND o.trace_id = t AND o.pending)
	OR EXISTS (SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = t AND NOT s.capture_off)
	OR EXISTS (SELECT 1 FROM calls c JOIN captures k ON k.call_id = c.call_id
		WHERE c.project = $1 AND c.trace_id = t AND k.project = $1)
	OR EXISTS (SELECT 1 FROM trace_media m WHERE m.project = $1 AND m.trace_id = t)
	OR EXISTS (SELECT 1 FROM eval_scores e WHERE e.project = $1 AND e.trace_id = t AND (e.reason IS NOT NULL OR e.comment IS NOT NULL))
	OR EXISTS (SELECT 1 FROM eval_results r WHERE r.project = $1 AND r.trace_id = t AND r.output IS NOT NULL)
	OR EXISTS (SELECT 1 FROM calls c JOIN eval_scores e ON e.project = c.project AND e.call_id = c.call_id
		WHERE c.project = $1 AND c.trace_id = t AND (e.reason IS NOT NULL OR e.comment IS NOT NULL))
	OR EXISTS (SELECT 1 FROM calls c JOIN eval_results r ON r.project = c.project AND r.case_id = c.call_id::text
		AND r.call_id = c.call_id WHERE c.project = $1 AND c.trace_id = t AND r.output IS NOT NULL)
	ORDER BY t`

// updateCaptureOff stores back what capture off keeps of the spans $1 (spanRow JSON) and marks them capture off.
const updateCaptureOff = `UPDATE spans s SET name = r.name, tool = r.tool, agent = r.agent, trace_name = r.trace_name,
  tags = ARRAY(SELECT jsonb_array_elements_text(r.tags)), trace_metadata = r.trace_metadata, attributes = r.attributes,
  events = r.events, dropped_attributes = r.dropped_attributes, capture_off = true, has_text = false
FROM jsonb_to_recordset($1::jsonb) AS r(project text, trace_id text, span_id text, name text, tool text, agent text,
  trace_name text, tags jsonb, trace_metadata jsonb, attributes jsonb, events jsonb, dropped_attributes integer)
WHERE s.project = r.project AND s.trace_id = r.trace_id AND s.span_id = r.span_id`

// offTrace is a SQL condition: trace t of project p is capture off. p and t are SQL expressions. capture_off_traces
// holds the trace; or, while the job has not read the spans stored before migration 1105 into that table
// (capture_off_scan holds its place), a stored span of the trace has capture_off.
func offTrace(p, t string) string {
	return `(EXISTS (SELECT 1 FROM capture_off_traces o WHERE o.project = ` + p + ` AND o.trace_id = ` + t + `)
		OR (EXISTS (SELECT 1 FROM capture_off_scan)
			AND EXISTS (SELECT 1 FROM spans s WHERE s.project = ` + p + ` AND s.trace_id = ` + t + ` AND s.capture_off)))`
}

// traceLockKey is the SQL key of the capture lock of trace t of project p, SQL expressions: a 64-bit hash of the
// project and the trace id, so different traces do not wait on each other.
func traceLockKey(p, t string) string {
	return `hashtextextended('bobr.trace/' || ` + p + ` || '/' || ` + t + `, 0)`
}

// lockTraces takes the capture lock of each of traceIDs of project in tx, sorted and once each, until tx ends:
// exclusive for a write that decides capture off for the trace (PutSpans, a cleanup batch), shared for a write of its
// text, media or a score's reason (textOff).
func lockTraces(ctx context.Context, tx pgx.Tx, project string, traceIDs []string, shared bool) error {
	ids := slices.Clone(traceIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > 0 && ids[0] == "" {
		ids = ids[1:]
	}
	if len(ids) == 0 {
		return nil
	}
	lock := "pg_advisory_xact_lock"
	if shared {
		lock = "pg_advisory_xact_lock_shared"
	}
	_, err := tx.Exec(ctx, `SELECT `+lock+`(`+traceLockKey("$1", "u.t")+`)
		FROM unnest($2::text[]) WITH ORDINALITY AS u(t, n) ORDER BY u.n`, project, ids)
	return err
}

// textOff takes the locks of traceIDs of project shared, for a write of their text, media or a score's reason, and
// answers which of them are capture off (captureOffIn).
func textOff(ctx context.Context, tx pgx.Tx, project string, traceIDs []string) (map[string]bool, error) {
	if err := lockTraces(ctx, tx, project, traceIDs, true); err != nil {
		return nil, err
	}
	return captureOffIn(ctx, tx, project, traceIDs)
}

// captureOffIn answers which of traceIDs of project are capture off (offTrace): true for each; every other id is
// absent. q is the pool, or the transaction of a write that holds the traces' locks (lockTraces).
func captureOffIn(ctx context.Context, q querier, project string, traceIDs []string) (map[string]bool, error) {
	states, err := captureOffStates(ctx, q, project, traceIDs)
	for t := range states {
		states[t] = true
	}
	return states, err
}

// captureOffStates answers which of traceIDs of project are capture off (offTrace), each with whether its cleanup is
// still to run: its record is pending, or there is none yet (a span stored before migration 1105 has capture_off).
func captureOffStates(ctx context.Context, q querier, project string, traceIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(traceIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT u.t, coalesce((SELECT o.pending FROM capture_off_traces o
			WHERE o.project = $1 AND o.trace_id = u.t), true)
		FROM (SELECT DISTINCT t FROM unnest($2::text[]) AS t) AS u(t) WHERE `+offTrace("$1", "u.t"), project, traceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var pending bool
		if err := rows.Scan(&id, &pending); err != nil {
			return nil, err
		}
		out[id] = pending
	}
	return out, rows.Err()
}

// textTarget is what a score or a result is on, by project: a trace, a session or a call, any of them "".
type textTarget struct{ project, trace, session, call string }

// offTargets is what textOffTargets answers: the traces, sessions and calls, by project, whose scores and results keep
// no text.
type offTargets map[[2]string]bool // {project, "t:" + trace id}, {project, "s:" + session id}, {project, "c:" + call id}

// holds reports whether a score or result on t keeps no text.
func (o offTargets) holds(t textTarget) bool {
	return (t.trace != "" && o[[2]string{t.project, "t:" + t.trace}]) ||
		(t.session != "" && o[[2]string{t.project, "s:" + t.session}]) ||
		(t.call != "" && o[[2]string{t.project, "c:" + strings.ToLower(t.call)}])
}

// textOffTargets answers which of the targets keep no reason, comment or output: a trace that is capture off, after
// textOff took its lock; a call of such a trace, whose text is the trace's text, with the call's trace locked the same
// way; and a session with a trace that is capture off, by the trace summaries. Targets with none are not read.
func textOffTargets(ctx context.Context, tx pgx.Tx, targets []textTarget) (offTargets, error) {
	traces, sessions, calls := map[string][]string{}, map[string][]string{}, map[string][]string{}
	for _, t := range targets {
		if t.trace != "" {
			traces[t.project] = append(traces[t.project], t.trace)
		}
		if t.session != "" {
			sessions[t.project] = append(sessions[t.project], t.session)
		}
		if core.ValidID(t.call) {
			calls[t.project] = append(calls[t.project], strings.ToLower(t.call))
		}
	}
	// A call's trace, by its ledger rows: a result or score over a call names no trace.
	callTraces := map[[2]string][]string{} // {project, call id} → the call's traces
	for p, ids := range calls {
		rows, _ := tx.Query(ctx, `SELECT DISTINCT call_id::text, trace_id FROM calls
			WHERE project = $1 AND call_id = ANY($2::uuid[]) AND trace_id <> ''`, p, ids)
		var call, trace string
		if _, err := pgx.ForEachRow(rows, []any{&call, &trace}, func() error {
			callTraces[[2]string{p, call}] = append(callTraces[[2]string{p, call}], trace)
			traces[p] = append(traces[p], trace)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	out := offTargets{}
	for _, p := range slices.Sorted(maps.Keys(traces)) { // the locks go project by project, in one order
		off, err := textOff(ctx, tx, p, traces[p])
		if err != nil {
			return nil, err
		}
		for t := range off {
			out[[2]string{p, "t:" + t}] = true
		}
	}
	for k, ts := range callTraces {
		for _, t := range ts {
			if out[[2]string{k[0], "t:" + t}] {
				out[[2]string{k[0], "c:" + k[1]}] = true
			}
		}
	}
	for p, ids := range sessions {
		rows, _ := tx.Query(ctx, `SELECT DISTINCT t.session_id FROM traces t
			WHERE t.project = $1 AND t.session_id = ANY($2::text[]) AND `+offTrace("t.project", "t.trace_id"), p, ids)
		off, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for _, s := range off {
			out[[2]string{p, "s:" + s}] = true
		}
	}
	return out, nil
}

// decideCaptureOff is PutSpans' capture decision, in tx, for spans sorted by project and trace id: it locks each of
// their traces and reads which are capture off, with one read per project. A trace is capture off when it is recorded
// so (offTrace) or one of spans has capture off. Each span of such a trace that came with capture on goes through
// filter and is marked capture off with no text, and its text and the text of the model call it stands for are
// deleted: its request decided capture before another request stored the capture-off span, and its text may be
// stored already. A trace this request turns capture off is recorded, pending, before the spans are written. It
// answers, by project, the traces whose cleanup PutSpans runs once tx commits: those it recorded and those whose
// record is pending. A trace recorded with nothing pending costs no more than the read.
func decideCaptureOff(ctx context.Context, tx pgx.Tx, spans []core.SpanRecord, filter func(*core.SpanRecord)) (map[string][]string, error) {
	clean := map[string][]string{}
	for start := 0; start < len(spans); {
		project := spans[start].Project
		end := start
		var ids []string
		for end < len(spans) && spans[end].Project == project {
			ids = append(ids, spans[end].TraceID)
			end++
		}
		group := spans[start:end]
		start = end
		if err := lockTraces(ctx, tx, project, ids, false); err != nil {
			return nil, err
		}
		off, err := captureOffStates(ctx, tx, project, ids) // trace → its cleanup is to run
		if err != nil {
			return nil, err
		}
		for _, r := range group {
			if _, known := off[r.TraceID]; r.CaptureOff && !known {
				off[r.TraceID] = true // this request turns it capture off
			}
		}
		if len(off) == 0 {
			continue
		}
		var drop []string // the text of spans that came with capture on
		for i := range group {
			r := &group[i]
			if _, isOff := off[r.TraceID]; isOff && !r.CaptureOff {
				filter(r)
				r.CaptureOff, r.HasText = true, false
				drop = append(drop, r.ID)
				if r.CallID != "" {
					drop = append(drop, r.CallID)
				}
			}
		}
		if err := deleteText(ctx, tx, project, drop); err != nil {
			return nil, err
		}
		var run []string
		for t, pending := range off {
			if pending {
				run = append(run, t)
			}
		}
		if len(run) == 0 {
			continue
		}
		slices.Sort(run)
		if err := recordCaptureOff(ctx, tx, slices.Repeat([]string{project}, len(run)), run); err != nil {
			return nil, err
		}
		clean[project] = run
	}
	return clean, nil
}

// recordCaptureOff records each trace traceIDs[i] of project projects[i] capture off, pending; a trace already
// recorded keeps its record. Like the spans trigger, it adds them in byte order of project, then trace id, so two
// writes never wait on each other in a cycle.
func recordCaptureOff(ctx context.Context, tx pgx.Tx, projects, traceIDs []string) error {
	_, err := tx.Exec(ctx, `INSERT INTO capture_off_traces (project, trace_id)
		SELECT p, t FROM unnest($1::text[], $2::text[]) AS u(p, t)
		ORDER BY p COLLATE "C", t COLLATE "C" ON CONFLICT DO NOTHING`, projects, traceIDs)
	return err
}

// deleteText deletes the captures of ids of project, with their search index rows, and the index's marks of them.
func deleteText(ctx context.Context, tx pgx.Tx, project string, ids []string) error {
	_, err := deleteTextCount(ctx, tx, project, ids)
	return err
}

// deleteTextCount is deleteText, answering the captures it deleted.
func deleteTextCount(ctx context.Context, tx pgx.Tx, project string, ids []string) (int64, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if core.ValidID(id) {
			valid = append(valid, id)
		}
	}
	if len(valid) == 0 {
		return 0, nil
	}
	n, err := deleteCaptures(ctx, tx, project, valid)
	if err != nil {
		return n, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM trace_text_dirty WHERE capture_id = ANY($1::uuid[]) AND project = $2`, valid, project)
	return n, err
}

// keepNoFreeText is PutSpans' filter when its caller gives none: a span of a capture-off trace keeps none of the
// fields an app can write free text into, and its name becomes its type. Each value dropped counts in
// DroppedAttributes.
func keepNoFreeText(r *core.SpanRecord) {
	n := len(r.Tags) + len(r.TraceMetadata) + len(r.Attributes)
	for _, v := range []string{r.Tool, r.Agent, r.TraceName} {
		if v != "" {
			n++
		}
	}
	if r.Name != r.Type {
		n++
	}
	for i := range r.Events {
		if r.Events[i].Name != "" {
			n++
		}
		n += len(r.Events[i].Attributes)
		r.Events[i].Name, r.Events[i].Attributes = "", nil
	}
	r.Name, r.Tool, r.Agent, r.TraceName = r.Type, "", "", ""
	r.Tags, r.TraceMetadata, r.Attributes = nil, nil, nil
	r.DroppedAttributes += n
}

// ApplyCaptureOff implements core.TraceStore: one read for the traces that have a cleanup to run (capturedTraces),
// then the cleanup of each of them (finishCaptureOff).
func (s *PG) ApplyCaptureOff(ctx context.Context, project string, traceIDs []string, filter func(*core.SpanRecord)) (int, int64, error) {
	if len(traceIDs) == 0 {
		return 0, 0, nil
	}
	if filter == nil {
		filter = keepNoFreeText
	}
	rows, _ := s.pool.Query(ctx, capturedTraces, project, traceIDs)
	open, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	spans, captures := 0, int64(0)
	for _, t := range open {
		n, c, err := s.finishCaptureOff(ctx, project, t, filter)
		spans, captures = spans+n, captures+c
		if err != nil {
			return spans, captures, err
		}
	}
	return spans, captures, nil
}

// PendingCaptureOff implements core.TraceStore: up to limit traces whose record is pending, by project.
func (s *PG) PendingCaptureOff(ctx context.Context, limit int) (map[string][]string, error) {
	rows, _ := s.pool.Query(ctx, `SELECT project, trace_id FROM capture_off_traces WHERE pending
		ORDER BY project, trace_id LIMIT $1`, limit)
	out := map[string][]string{}
	var project, trace string
	_, err := pgx.ForEachRow(rows, []any{&project, &trace}, func() error {
		out[project] = append(out[project], trace)
		return nil
	})
	return out, err
}

// ScanCaptureOff implements core.TraceStore: it reads the next limit spans stored before migration 1105, in key order
// after the key capture_off_scan holds, records the trace of each that has capture_off (pending: what an earlier version
// left of it is cleaned like any trace's), and moves the key past them, all in one transaction. When fewer than limit
// are left it deletes the key, and it answers done once there is none.
func (s *PG) ScanCaptureOff(ctx context.Context, limit int) (bool, error) {
	done := false
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var key [3]string
		err := tx.QueryRow(ctx, `SELECT project, trace_id, span_id FROM capture_off_scan LIMIT 1 FOR UPDATE`).
			Scan(&key[0], &key[1], &key[2])
		if errors.Is(err, pgx.ErrNoRows) {
			done = true
			return nil
		}
		if err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `SELECT project, trace_id, span_id, capture_off FROM spans
			WHERE (project, trace_id, span_id) > ($1, $2, $3) ORDER BY project, trace_id, span_id LIMIT $4`,
			key[0], key[1], key[2], limit)
		var projects, traces []string
		var off bool
		n := 0
		if _, err := pgx.ForEachRow(rows, []any{&key[0], &key[1], &key[2], &off}, func() error {
			n++
			if off && (len(traces) == 0 || traces[len(traces)-1] != key[1] || projects[len(projects)-1] != key[0]) {
				projects, traces = append(projects, key[0]), append(traces, key[1])
			}
			return nil
		}); err != nil {
			return err
		}
		if err := recordCaptureOff(ctx, tx, projects, traces); err != nil {
			return err
		}
		if n < limit {
			done = true
			_, err = tx.Exec(ctx, `DELETE FROM capture_off_scan`)
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE capture_off_scan SET project = $1, trace_id = $2, span_id = $3`, key[0], key[1], key[2])
		return err
	})
	return done, err
}

// finishCaptureOff runs the cleanup of one capture-off trace, a captureOffBatch transaction at a time, until a batch
// finishes it or one fails, and answers the spans it changed and the captures it deleted. Each batch commits on its
// own, so what one did stays when a later one runs out of time: the next call goes on from there.
func (s *PG) finishCaptureOff(ctx context.Context, project, traceID string, filter func(*core.SpanRecord)) (int, int64, error) {
	spans, captures := 0, int64(0)
	for {
		var n int
		var c int64
		var done bool
		err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
			var err error
			n, c, done, err = captureOffBatch(ctx, tx, project, traceID, filter)
			return err
		})
		if err != nil {
			return spans, captures, err
		}
		spans, captures = spans+n, captures+c
		if done {
			return spans, captures, nil
		}
	}
}

// captureOffBatch is one transaction of a capture-off trace's cleanup, under the trace's lock. It gives at most 1,000
// of the spans stored without capture_off what capture off keeps (filter), stored back with capture_off and no text,
// and deletes their captures; and it deletes at most 1,000 captures of the trace's calls; each with its search index
// rows and the index's marks. When a span changed, it takes the names, tags and metadata out of the trace's summary
// and marks it for rebuild: the summary may hold a span's name from before. capture_off on the spans and the captures
// already gone are its progress, so a batch that rolls back loses only its own work.
//
// When both are under 1,000 it is the last batch: it also deletes any index row of the trace left and the trace's
// media, clears the reasons and comments of the scores and the outputs of the results on the trace, on a session of
// it or on a call of it (a judge's reason or a recorded answer may quote the user), and the trace's record is no longer
// pending. It answers the spans it changed, the captures it deleted and whether it was the last.
func captureOffBatch(ctx context.Context, tx pgx.Tx, project, traceID string, filter func(*core.SpanRecord)) (int, int64, bool, error) {
	if err := lockTraces(ctx, tx, project, []string{traceID}, false); err != nil {
		return 0, 0, false, err
	}
	recs, err := querySpans(ctx, tx, `WHERE project = $1 AND trace_id = $2 AND NOT capture_off
		ORDER BY span_id LIMIT `+strconv.Itoa(cleanBatch)+` FOR UPDATE`, project, traceID)
	if err != nil {
		return 0, 0, false, err
	}
	ids := make([]string, 0, len(recs)) // the capture ids: the changed spans', then the calls'
	if len(recs) > 0 {
		rows := make([]spanRow, len(recs))
		for i := range recs {
			filter(&recs[i])
			rows[i], ids = toSpanRow(recs[i]), append(ids, recs[i].ID)
		}
		body, err := json.Marshal(rows)
		if err != nil {
			return 0, 0, false, err
		}
		if _, err := tx.Exec(ctx, updateCaptureOff, string(body)); err != nil {
			return 0, 0, false, err
		}
		for _, q := range []string{
			`UPDATE traces SET name = '', names = '{}', tools = '{}', agents = '{}', failed_steps = '{}', first_failed_step = '',
				tags = '{}', metadata = '{}' WHERE project = $1 AND trace_id = $2`,
			`INSERT INTO traces_dirty (project, trace_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		} {
			if _, err := tx.Exec(ctx, q, project, traceID); err != nil {
				return 0, 0, false, err
			}
		}
	}
	rows, _ := tx.Query(ctx, `SELECT DISTINCT k.call_id::text FROM calls c JOIN captures k ON k.call_id = c.call_id
		WHERE c.project = $1 AND c.trace_id = $2 AND k.project = $1 LIMIT `+strconv.Itoa(cleanBatch), project, traceID)
	calls, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, false, err
	}
	ids = append(ids, calls...) // spans' and calls' ids are uuid columns: every one is a UUID
	deleted, err := deleteTextCount(ctx, tx, project, ids)
	if err != nil {
		return 0, 0, false, err
	}
	if len(recs) == cleanBatch || len(calls) == cleanBatch {
		return len(recs), deleted, false, nil
	}

	rows, _ = tx.Query(ctx, `SELECT DISTINCT session_id FROM spans WHERE project = $1 AND trace_id = $2 AND session_id <> ''`,
		project, traceID)
	sessions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, false, err
	}
	for _, q := range []string{
		`DELETE FROM trace_text_index WHERE project = $1 AND trace_id = $2`,
		`DELETE FROM trace_media WHERE project = $1 AND trace_id = $2`,
		`UPDATE eval_scores SET reason = NULL, comment = NULL
			WHERE project = $1 AND trace_id = $2 AND (reason IS NOT NULL OR comment IS NOT NULL)`,
		`UPDATE eval_results SET output = NULL WHERE project = $1 AND trace_id = $2 AND output IS NOT NULL`,
		// A result or score over a call of the trace names the call, not the trace.
		`UPDATE eval_scores e SET reason = NULL, comment = NULL FROM calls c
			WHERE c.project = $1 AND c.trace_id = $2 AND e.project = $1 AND e.call_id = c.call_id
			AND (e.reason IS NOT NULL OR e.comment IS NOT NULL)`,
		`UPDATE eval_results r SET output = NULL FROM calls c
			WHERE c.project = $1 AND c.trace_id = $2 AND r.project = $1 AND r.case_id = c.call_id::text
			AND r.call_id = c.call_id AND r.output IS NOT NULL`,
		// A span an older process stored without capture_off meanwhile, which this batch did not read, keeps the
		// record pending. One it is still writing holds the trace's lock until it commits, so this batch waited for
		// it, and one it writes after this batch makes the record pending again (the spans trigger of migration 1105).
		`UPDATE capture_off_traces SET pending = false WHERE project = $1 AND trace_id = $2 AND pending
			AND NOT EXISTS (SELECT 1 FROM spans WHERE project = $1 AND trace_id = $2 AND NOT capture_off)`,
	} {
		if _, err := tx.Exec(ctx, q, project, traceID); err != nil {
			return 0, 0, false, err
		}
	}
	if len(sessions) > 0 { // a session's scores and results read the trace too
		for _, q := range []string{
			`UPDATE eval_scores SET reason = NULL, comment = NULL
				WHERE project = $1 AND session_id = ANY($2::text[]) AND (reason IS NOT NULL OR comment IS NOT NULL)`,
			`UPDATE eval_results SET output = NULL WHERE project = $1 AND session_id = ANY($2::text[]) AND output IS NOT NULL`,
		} {
			if _, err := tx.Exec(ctx, q, project, sessions); err != nil {
				return 0, 0, false, err
			}
		}
	}
	return len(recs), deleted, true, nil
}
