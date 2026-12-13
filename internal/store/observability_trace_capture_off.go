// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Capture off for a whole trace, decided where it is written. An SDK sends a span when it ends, so the span that turns
// capture off for its trace (an agent span that names the tenant) often comes after the spans inside it, which were
// stored while capture looked on, and two requests of one trace can run at once. So PutSpans decides capture off again
// under the trace's lock and cleans what is stored of a capture-off trace (captureOffTrace), and every write of a
// trace's text, media or a score's reason takes the same lock shared and reads the trace's capture off before it
// writes (textOff): it waits for a span write of the trace in progress, and a span write that starts later waits for
// it and then cleans what it wrote.

// capturedTraces selects which of the traces $2 of project $1 keep what capture off does not keep: a span stored
// without capture_off, a capture of a call of the trace, a media item, a score's reason or comment, or a result's
// output.
const capturedTraces = `SELECT t FROM unnest($2::text[]) AS t
	WHERE EXISTS (SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = t AND NOT s.capture_off)
	OR EXISTS (SELECT 1 FROM calls c JOIN captures k ON k.call_id = c.call_id
		WHERE c.project = $1 AND c.trace_id = t AND k.project = $1)
	OR EXISTS (SELECT 1 FROM trace_media m WHERE m.project = $1 AND m.trace_id = t)
	OR EXISTS (SELECT 1 FROM eval_scores e WHERE e.project = $1 AND e.trace_id = t AND (e.reason IS NOT NULL OR e.comment IS NOT NULL))
	OR EXISTS (SELECT 1 FROM eval_results r WHERE r.project = $1 AND r.trace_id = t AND r.output IS NOT NULL)
	ORDER BY t`

// updateCaptureOff stores back what capture off keeps of the spans $1 (spanRow JSON) and marks them capture off.
const updateCaptureOff = `UPDATE spans s SET name = r.name, tool = r.tool, agent = r.agent, trace_name = r.trace_name,
  tags = ARRAY(SELECT jsonb_array_elements_text(r.tags)), trace_metadata = r.trace_metadata, attributes = r.attributes,
  events = r.events, dropped_attributes = r.dropped_attributes, capture_off = true, has_text = false
FROM jsonb_to_recordset($1::jsonb) AS r(project text, trace_id text, span_id text, name text, tool text, agent text,
  trace_name text, tags jsonb, trace_metadata jsonb, attributes jsonb, events jsonb, dropped_attributes integer)
WHERE s.project = r.project AND s.trace_id = r.trace_id AND s.span_id = r.span_id`

// lockTraces takes the capture lock of each of traceIDs of project in tx, sorted and once each, until tx ends:
// exclusive for a write that decides capture off for the trace (PutSpans, ApplyCaptureOff), shared for a write of its
// text, media or a score's reason (textOff). The key is a 64-bit hash of the project and the trace id, so different
// traces do not wait on each other.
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
	_, err := tx.Exec(ctx, `SELECT `+lock+`(hashtextextended('bobr.trace/' || $1 || '/' || u.t, 0))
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

// offTargets is what textOffTargets answers: the traces and sessions, by project, whose scores and results keep no
// text.
type offTargets map[[2]string]bool // {project, "t:" + trace id} and {project, "s:" + session id}

// holds reports whether a score or result on trace or session of project keeps no text.
func (o offTargets) holds(project, traceID, sessionID string) bool {
	return (traceID != "" && o[[2]string{project, "t:" + traceID}]) || (sessionID != "" && o[[2]string{project, "s:" + sessionID}])
}

// textOffTargets answers which of the targets, each {project, trace id, session id}, keep no reason, comment or
// output: a trace that is capture off, after textOff took its lock, and a session with a trace that is capture off,
// by the trace summaries. Targets with neither are not read.
func textOffTargets(ctx context.Context, tx pgx.Tx, targets [][3]string) (offTargets, error) {
	traces, sessions := map[string][]string{}, map[string][]string{}
	for _, t := range targets {
		if t[1] != "" {
			traces[t[0]] = append(traces[t[0]], t[1])
		}
		if t[2] != "" {
			sessions[t[0]] = append(sessions[t[0]], t[2])
		}
	}
	out := offTargets{}
	projects := make([]string, 0, len(traces))
	for p := range traces {
		projects = append(projects, p)
	}
	slices.Sort(projects) // the locks go project by project, in one order
	for _, p := range projects {
		off, err := textOff(ctx, tx, p, traces[p])
		if err != nil {
			return nil, err
		}
		for t := range off {
			out[[2]string{p, "t:" + t}] = true
		}
	}
	for p, ids := range sessions {
		rows, _ := tx.Query(ctx, `SELECT DISTINCT t.session_id FROM traces t
			WHERE t.project = $1 AND t.session_id = ANY($2::text[])
			AND EXISTS (SELECT 1 FROM spans s WHERE s.project = t.project AND s.trace_id = t.trace_id AND s.capture_off)`, p, ids)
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
// their traces and reads which are capture off, with one read per project. A trace is capture off when a span of it
// is stored with capture_off or one of spans has it. Each span of such a trace that came with capture on goes through
// filter and is marked capture off with no text, and its text and the text of the model call it stands for are
// deleted: its request decided capture before another request stored the capture-off span, and its text may be
// stored already. What is stored of such a trace without capture off then goes through captureOffTrace.
func decideCaptureOff(ctx context.Context, tx pgx.Tx, spans []core.SpanRecord, filter func(*core.SpanRecord)) error {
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
			return err
		}
		off := map[string]bool{}
		var ask []string // the traces no span of the request has capture off for
		for _, r := range group {
			if r.CaptureOff {
				off[r.TraceID] = true
			}
		}
		for _, t := range ids {
			if !off[t] && (len(ask) == 0 || ask[len(ask)-1] != t) { // ids are sorted
				ask = append(ask, t)
			}
		}
		stored, err := captureOffIn(ctx, tx, project, ask)
		if err != nil {
			return err
		}
		maps.Copy(off, stored)
		if len(off) == 0 {
			continue
		}
		var drop []string // the text of spans that came with capture on
		for i := range group {
			if r := &group[i]; off[r.TraceID] && !r.CaptureOff {
				filter(r)
				r.CaptureOff, r.HasText = true, false
				drop = append(drop, r.ID)
				if r.CallID != "" {
					drop = append(drop, r.CallID)
				}
			}
		}
		if err := deleteText(ctx, tx, project, drop); err != nil {
			return err
		}
		offIDs := make([]string, 0, len(off))
		for t := range off {
			offIDs = append(offIDs, t)
		}
		rows, _ := tx.Query(ctx, capturedTraces, project, offIDs)
		open, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, t := range open {
			if _, _, err := captureOffTrace(ctx, tx, project, t, filter); err != nil {
				return err
			}
		}
	}
	return nil
}

// deleteText deletes the captures of ids of project, with their search index rows, and the index's marks of them.
func deleteText(ctx context.Context, tx pgx.Tx, project string, ids []string) error {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if core.ValidID(id) {
			valid = append(valid, id)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	if _, err := deleteCaptures(ctx, tx, project, valid); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM trace_text_dirty WHERE capture_id = ANY($1::uuid[]) AND project = $2`, valid, project)
	return err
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

// ApplyCaptureOff implements core.TraceStore: one read for the traces that keep anything capture off does not keep,
// then one transaction for each of them, which holds the trace's lock.
func (s *PG) ApplyCaptureOff(ctx context.Context, project string, traceIDs []string, filter func(*core.SpanRecord)) (int, int64, error) {
	if len(traceIDs) == 0 {
		return 0, 0, nil
	}
	rows, _ := s.pool.Query(ctx, capturedTraces, project, traceIDs)
	open, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	spans, captures := 0, int64(0)
	for _, t := range open {
		var n int
		var c int64
		err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
			if err := lockTraces(ctx, tx, project, []string{t}, false); err != nil {
				return err
			}
			var err error
			n, c, err = captureOffTrace(ctx, tx, project, t, filter)
			return err
		})
		if err != nil {
			return spans, captures, err
		}
		spans, captures = spans+n, captures+c
	}
	return spans, captures, nil
}

// captureOffTrace gives one trace capture off in tx, which holds the trace's lock. It takes the spans stored without
// capture_off 1,000 at a time, locked, until none is left, so it holds at most 1,000 in memory. Then it deletes the
// captures of those spans and of the trace's calls (their search index rows go with them), the index's marks of those
// captures, any index row of the trace left and the trace's media, and it clears the reasons and comments of the
// scores on the trace or on a session of it and the outputs of the results on them: a judge's reason or a recorded
// answer may quote the user. When a span changed, it also takes the names, tags and metadata out of the trace's
// summary and marks the summary for rebuild: the summary may hold a span's name from before.
func captureOffTrace(ctx context.Context, tx pgx.Tx, project, traceID string, filter func(*core.SpanRecord)) (changed int, deleted int64, err error) {
	var ids []string // the capture ids: the changed spans', then the calls'
	for {
		recs, err := querySpans(ctx, tx, `WHERE project = $1 AND trace_id = $2 AND NOT capture_off
			ORDER BY span_id LIMIT `+strconv.Itoa(putSpansChunk)+` FOR UPDATE`, project, traceID)
		if err != nil {
			return 0, 0, err
		}
		if len(recs) == 0 {
			break
		}
		rows := make([]spanRow, len(recs))
		for i := range recs {
			filter(&recs[i])
			rows[i], ids = toSpanRow(recs[i]), append(ids, recs[i].ID)
		}
		body, err := json.Marshal(rows)
		if err != nil {
			return 0, 0, err
		}
		if _, err := tx.Exec(ctx, updateCaptureOff, string(body)); err != nil {
			return 0, 0, err
		}
		changed += len(recs)
	}
	rows, _ := tx.Query(ctx, `SELECT DISTINCT call_id::text FROM calls WHERE project = $1 AND trace_id = $2`, project, traceID)
	calls, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	ids = append(ids, calls...) // spans' and calls' ids are uuid columns: every one is a UUID
	if deleted, err = deleteCaptures(ctx, tx, project, ids); err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM trace_text_dirty WHERE capture_id = ANY($1::uuid[]) AND project = $2`, ids, project); err != nil {
		return 0, 0, err
	}
	rows, _ = tx.Query(ctx, `SELECT DISTINCT session_id FROM spans WHERE project = $1 AND trace_id = $2 AND session_id <> ''`,
		project, traceID)
	sessions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	stmts := []string{
		`DELETE FROM trace_text_index WHERE project = $1 AND trace_id = $2`,
		`DELETE FROM trace_media WHERE project = $1 AND trace_id = $2`,
		`UPDATE eval_scores SET reason = NULL, comment = NULL
			WHERE project = $1 AND trace_id = $2 AND (reason IS NOT NULL OR comment IS NOT NULL)`,
		`UPDATE eval_results SET output = NULL WHERE project = $1 AND trace_id = $2 AND output IS NOT NULL`,
	}
	if changed > 0 {
		stmts = append(stmts,
			`UPDATE traces SET name = '', names = '{}', tools = '{}', agents = '{}', failed_steps = '{}', tags = '{}',
				metadata = '{}' WHERE project = $1 AND trace_id = $2`,
			`INSERT INTO traces_dirty (project, trace_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`)
	}
	for _, q := range stmts {
		if _, err := tx.Exec(ctx, q, project, traceID); err != nil {
			return 0, 0, err
		}
	}
	if len(sessions) > 0 { // a session's scores and results read the trace too
		for _, q := range []string{
			`UPDATE eval_scores SET reason = NULL, comment = NULL
				WHERE project = $1 AND session_id = ANY($2::text[]) AND (reason IS NOT NULL OR comment IS NOT NULL)`,
			`UPDATE eval_results SET output = NULL WHERE project = $1 AND session_id = ANY($2::text[]) AND output IS NOT NULL`,
		} {
			if _, err := tx.Exec(ctx, q, project, sessions); err != nil {
				return 0, 0, err
			}
		}
	}
	return changed, deleted, nil
}
