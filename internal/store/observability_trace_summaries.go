// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Trace summaries and retention. Observability task 45 fills them.

// settleWait bounds how long RefreshTraces waits for the transactions in flight when it took its marks.
// A span write runs at most 10 seconds (task 08's InsertTimeout). A test shortens it.
var settleWait = 15 * time.Second

// settleHook, when a test sets it, is called each time settle finds transactions still in flight, before it waits.
var settleHook func()

// settleRunning counts the transactions of the snapshot $1 still in progress, leaving out those pg_stat_activity
// shows in another database. The sub-select is an initplan, run once, when the CASE first needs it: before the
// first pg_xact_status, which the CASE reaches only after it. So the other databases' transactions are read before
// any status, and one that ends in between is either among them or no longer in progress, never counted.
const settleRunning = `SELECT count(*) FROM pg_snapshot_xip($1::pg_snapshot) AS x
	WHERE CASE WHEN x::xid = ANY (ARRAY(SELECT backend_xid FROM pg_stat_activity
		WHERE backend_xid IS NOT NULL AND datname <> current_database())) THEN false
	ELSE pg_xact_status(x) = 'in progress' END`

const (
	settlePoll       = 50 * time.Millisecond // how often RefreshTraces checks the writers in flight
	maxTraceRows     = 100_000               // ledger rows one summary reads at most
	maxOldTraces     = 100                   // old traces one DeleteTracesBefore call picks
	mediaBatch       = 10000                 // trace_media rows one DELETE of DeleteExpiredMedia removes
	unclaimedMediaAt = "24 hours"            // how long a media row may wait for its span
)

// traceColumns is the column list of traces, in the order of scanTrace. Tasks 46 and 48 read summaries with both.
const traceColumns = `project, trace_id, name, root_span_id, started_at, ended_at, duration_ms, status, errors, spans,
  calls, cost_usd, input_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, output_tokens, unpriced_calls,
  user_id, session_id, tenant, environment, release, tags, metadata, operations, models, names, tools, agents,
  failed_steps, root_status, first_failed_step, truncated, sensitive, updated_at`

// scanTrace reads one row of traceColumns. Lists and the map are never nil, and times are UTC.
func scanTrace(row pgx.Row) (core.TraceSummary, error) {
	var s core.TraceSummary
	var meta []byte
	err := row.Scan(&s.Project, &s.TraceID, &s.Name, &s.RootSpanID, &s.StartedAt, &s.EndedAt, &s.DurationMS, &s.Status,
		&s.Errors, &s.Spans, &s.Calls, &s.CostUSD, &s.InputTokens, &s.CacheReadTokens, &s.CacheWriteTokens,
		&s.ReasoningTokens, &s.OutputTokens, &s.UnpricedCalls, &s.UserID, &s.SessionID, &s.Tenant, &s.Environment,
		&s.Release, &s.Tags, &meta, &s.Operations, &s.Models, &s.Names, &s.Tools, &s.Agents, &s.FailedSteps,
		&s.RootStatus, &s.FirstFailedStep, &s.Truncated, &s.Sensitive, &s.UpdatedAt)
	if err != nil {
		return core.TraceSummary{}, err
	}
	if err := json.Unmarshal(meta, &s.Metadata); err != nil {
		return core.TraceSummary{}, err
	}
	if s.Metadata == nil {
		s.Metadata = map[string]string{}
	}
	for _, l := range []*[]string{&s.Tags, &s.Operations, &s.Models, &s.Names, &s.Tools, &s.Agents, &s.FailedSteps} {
		if *l == nil {
			*l = []string{}
		}
	}
	s.StartedAt, s.EndedAt, s.UpdatedAt = s.StartedAt.UTC(), s.EndedAt.UTC(), s.UpdatedAt.UTC()
	return s, nil
}

// upsertTrace writes a summary: every column of traceColumns, cost_usd from text so it is exact.
var upsertTrace = func() string {
	cols := strings.Split(traceColumns, ",")
	values, set := make([]string, len(cols)), []string{}
	for i, c := range cols {
		c = strings.TrimSpace(c)
		values[i] = "$" + strconv.Itoa(i+1)
		switch c {
		case "cost_usd":
			values[i] += "::text::numeric"
		case "metadata":
			values[i] += "::jsonb"
		}
		if c != "project" && c != "trace_id" {
			set = append(set, c+" = excluded."+c)
		}
	}
	return `INSERT INTO traces (` + traceColumns + `) VALUES (` + strings.Join(values, ", ") +
		`) ON CONFLICT (project, trace_id) DO UPDATE SET ` + strings.Join(set, ", ")
}()

// nanoText is nano-dollars as numeric text: 300000001 is "0.300000001".
func nanoText(nanos int64) string {
	sign := ""
	if nanos < 0 {
		sign, nanos = "-", -nanos
	}
	return fmt.Sprintf("%s%d.%09d", sign, nanos/1e9, nanos%1e9)
}

type traceMark struct{ project, traceID string }

// RefreshTraces takes up to limit marks of traces_dirty, oldest first; waits until the writes in flight when it
// took them have ended (at most settleWait); then recomputes each trace's summary in its own transaction, and
// answers how many marks it took. A trace that fails is marked dirty again, and the others go on; the error is a
// *core.TraceRefreshError that holds the first failure and how many traces failed. Any other error means no trace
// was rebuilt: the marks could not be taken, or the wait failed and they were all put back.
//
// One trace that fails is not marked again: one whose summary the scan of the summaries stored before root_status
// has read and that is still without one (scanMarked). Such a summary fails for what is stored, its spans or its
// project's settings, so its mark would come back on every round for good, one more in the queue of the traces
// coming in for each such summary of the installation. It keeps its summary as stored, with an empty root_status,
// until a new span or call of the trace marks it and the rebuild goes through. A failure with ctx ended is the
// round's, not the trace's, and its mark is put back.
//
// Why the wait: a trigger adds a mark with ON CONFLICT DO NOTHING, which takes no lock, so a writer whose
// trigger found the mark already there may still be running when the marks are taken. Its rows would be missed
// until the trace's next write. Waiting for every transaction that was running then makes the read see them,
// and writers never wait for anything. Only this database's transactions are waited for (settle).
func (s *PG) RefreshTraces(ctx context.Context, limit int) (int, error) {
	if limit < 1 {
		return 0, nil
	}
	rows, _ := s.pool.Query(ctx, `DELETE FROM traces_dirty WHERE (project, trace_id) IN (
		SELECT project, trace_id FROM traces_dirty ORDER BY marked_at, project, trace_id LIMIT $1
		FOR UPDATE SKIP LOCKED)
		RETURNING project, trace_id`, limit)
	marks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (traceMark, error) {
		var m traceMark
		return m, r.Scan(&m.project, &m.traceID)
	})
	if err != nil || len(marks) == 0 {
		return 0, err
	}
	now, err := s.settle(ctx)
	if err != nil {
		s.remark(ctx, marks...)
		return len(marks), err
	}
	settings := map[string]core.TraceSettings{}
	failed := &core.TraceRefreshError{}
	for _, m := range marks {
		ts, ok := settings[m.project]
		var err error
		if !ok {
			if ts, err = traces.ProjectSettings(ctx, s, m.project); err == nil {
				settings[m.project] = ts
			}
		}
		if err == nil {
			err = s.refreshTrace(ctx, m, ts, now)
		}
		if err != nil {
			if !s.scanFailed(ctx, m) {
				s.remark(ctx, m)
			}
			if failed.Failed++; failed.Err == nil {
				failed.Err = fmt.Errorf("trace %s of project %s: %w", m.traceID, m.project, err)
			}
		}
	}
	if failed.Err != nil {
		return len(marks), failed
	}
	return len(marks), nil
}

// scanFailed reports whether the trace of m, which could not be rebuilt, is one whose mark is not put back: its
// summary is one the scan has read and that still has no root_status (scanMarked). Not when ctx has ended, which
// fails every trace left, nor when the read fails: then the mark is put back, as for any other trace.
func (s *PG) scanFailed(ctx context.Context, m traceMark) bool {
	var scan bool
	return ctx.Err() == nil && s.pool.QueryRow(ctx, scanMarked, m.project, m.traceID).Scan(&scan) == nil && scan
}

// settle waits until every transaction in flight now has ended, or settleWait has passed, and answers the
// database's now(), which the summaries take as their updated_at.
//
// Transaction ids belong to the whole server, so the snapshot also lists the transactions of the server's other
// databases, which never write this one. settle leaves out each transaction pg_stat_activity shows in another
// database: one open transaction there, of another app or of another test on a shared server, would otherwise hold
// every refresh for settleWait, and the summaries a second behind would fall 15 seconds behind. A transaction it
// cannot place (a prepared one, or one pg_stat_activity does not show) is still waited for.
//
// The other databases' transactions are read before any status (settleRunning), so one that ends between the two
// reads is not counted as still running.
func (s *PG) settle(ctx context.Context) (time.Time, error) {
	var snapshot string
	var now time.Time
	if err := s.pool.QueryRow(ctx, `SELECT pg_current_snapshot()::text, now()`).Scan(&snapshot, &now); err != nil {
		return now, err
	}
	deadline := time.Now().Add(settleWait)
	for time.Now().Before(deadline) {
		var running int
		if err := s.pool.QueryRow(ctx, settleRunning, snapshot).Scan(&running); err != nil {
			return now, err
		}
		if running == 0 {
			break
		}
		if settleHook != nil {
			settleHook()
		}
		select {
		case <-ctx.Done():
			return now, ctx.Err()
		case <-time.After(min(settlePoll, time.Until(deadline))):
		}
	}
	return now.UTC(), nil
}

// remark puts marks back, marked now, so they go to the back. It runs even when ctx has ended.
func (s *PG) remark(ctx context.Context, marks ...traceMark) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, m := range marks {
		_, _ = s.pool.Exec(ctx, `INSERT INTO traces_dirty (project, trace_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			m.project, m.traceID)
	}
}

// scanMarked reports whether the trace $2 of project $1 has a summary that ScanTraceSummaries marked and that was
// not rebuilt since: one with no root_status that the scan has read, which is every such summary once the scan has
// ended, and before that those up to the key traces_summary_scan holds. The scan marks each one it reads, and a
// rebuild sets root_status, so the two facts say it without a column on the mark: a trace that a new call marks
// before the scan reaches it is not the scan's, and one whose rebuild failed stays the scan's, also when a new
// call marks it later.
const scanMarked = `SELECT EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.trace_id = $2 AND t.root_status = ''
	AND NOT EXISTS (SELECT 1 FROM traces_summary_scan k WHERE (k.project, k.trace_id) < (t.project, t.trace_id)))`

// refreshTrace recomputes one trace's summary in one transaction, with the media check. The transaction holds the
// project lock a trace deletion holds and reads the spans after taking it, so a deletion either waits for the
// summary and deletes it, or commits first and the summary is built without the deleted spans.
//
// A trace with no stored span gets no summary when its project has tracing off or its sample rate leaves the trace
// out, and loses the one it has. Not when the mark is the scan's (scanMarked): that summary was stored while the
// project kept the trace, nothing of the trace is new, and the rebuild only adds its root_status. An upgrade must
// not take old traces off the list because the project lowered its sample rate or turned tracing off since.
func (s *PG) refreshTrace(ctx context.Context, m traceMark, ts core.TraceSettings, now time.Time) error {
	return s.writeTx(ctx, []string{m.project}, func(tx pgx.Tx) error {
		spans, err := traceSpans(ctx, tx, m.project, m.traceID)
		if err != nil {
			return err
		}
		rs, _ := tx.Query(ctx, `SELECT `+selectCallColumns+` FROM calls WHERE project = $1 AND trace_id = $2
			ORDER BY started_at, id LIMIT `+strconv.Itoa(maxTraceRows), m.project, m.traceID)
		calls, err := pgx.CollectRows(rs, func(r pgx.CollectableRow) (core.CallRow, error) { return scanCall(r) })
		if err != nil {
			return err
		}
		sum, listed := traces.Summarize(m.project, m.traceID, spans, calls, ts.MaxSpansPerTrace, now)
		keep := listed
		if keep && len(spans) == 0 && (ts.Disabled || !traces.SampleKeeps(m.traceID, *ts.Sample)) {
			if err := tx.QueryRow(ctx, scanMarked, m.project, m.traceID).Scan(&keep); err != nil {
				return err
			}
		}
		if !keep {
			_, err := tx.Exec(ctx, `DELETE FROM traces WHERE project = $1 AND trace_id = $2`, m.project, m.traceID)
			return err
		}
		meta, err := json.Marshal(sum.Metadata)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, upsertTrace, sum.Project, sum.TraceID, sum.Name, sum.RootSpanID, sum.StartedAt, sum.EndedAt,
			sum.DurationMS, sum.Status, sum.Errors, sum.Spans, sum.Calls, nanoText(traces.CostNanos(calls)), sum.InputTokens,
			sum.CacheReadTokens, sum.CacheWriteTokens, sum.ReasoningTokens, sum.OutputTokens, sum.UnpricedCalls, sum.UserID,
			sum.SessionID, sum.Tenant, sum.Environment, sum.Release, sum.Tags, string(meta), sum.Operations, sum.Models,
			sum.Names, sum.Tools, sum.Agents, sum.FailedSteps, sum.RootStatus, sum.FirstFailedStep, sum.Truncated, sum.Sensitive,
			sum.UpdatedAt); err != nil {
			return err
		}
		// The media check: media follows its span's text rules. An upload can come before its span; once the span
		// is stored sensitive, or with no text kept, its media goes. Media with no span id belongs to the root.
		_, err = tx.Exec(ctx, `DELETE FROM trace_media m WHERE m.project = $1 AND m.trace_id = $2 AND EXISTS (
			SELECT 1 FROM spans s WHERE s.project = m.project AND s.trace_id = m.trace_id
			AND s.span_id = CASE WHEN m.span_id = '' THEN $3 ELSE m.span_id END AND (s.sensitive OR NOT s.has_text))`,
			m.project, m.traceID, sum.RootSpanID)
		return err
	})
}

// summaryPass is where this process's own pass over the trace summaries stands (ScanTraceSummaries). It is kept
// in memory, so every server start has one, and none is stored.
type summaryPass struct {
	mu   sync.Mutex
	key  [2]string // the project and trace id of the last summary the pass read
	done bool      // the pass has ended, or this process read the stored scan and makes none
}

// ScanTraceSummaries implements core.TraceStore: it reads the next limit summaries stored before migration 1210, in
// key order after the key traces_summary_scan holds, marks dirty each that has no root_status, so RefreshTraces
// rebuilds it with one, and moves the key past them, all in one transaction. When fewer than limit are left it
// deletes the key, and it answers done once there is none. A summary written after 1210 has its root_status and is
// only read. The marks go in byte order of project, then trace id, as the triggers add theirs. The rebuild of a
// summary it marked adds the root_status and deletes no summary for the project's sample rate or for tracing
// turned off (refreshTrace). The scan marks a summary once: one whose rebuild fails is not marked again
// (RefreshTraces) and keeps its empty root_status, and the key is past it.
//
// Such a summary is read again at the next server start. A process that finds no key stored makes one pass of its
// own, from the first key, with the same reads and the same marks, and keeps its place in memory (summaryPass):
// what failed for a moment, as on a busy database, is rebuilt then, and what never rebuilds fails once more and is
// skipped again. No key is stored during that pass, so each summary it marks is the scan's (scanMarked): its mark
// does not come back, and its rebuild deletes nothing. A process that read the stored key makes no pass of its own:
// the scan it ran is its pass, so no summary is marked twice in one run.
func (s *PG) ScanTraceSummaries(ctx context.Context, limit int) (bool, error) {
	s.rescan.mu.Lock()
	defer s.rescan.mu.Unlock()
	done, stored, key := false, false, s.rescan.key
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var at [2]string
		err := tx.QueryRow(ctx, `SELECT project, trace_id FROM traces_summary_scan LIMIT 1 FOR UPDATE`).Scan(&at[0], &at[1])
		switch {
		case err == nil:
			stored, key = true, at
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		case s.rescan.done:
			done = true
			return nil
		}
		rows, _ := tx.Query(ctx, `SELECT project, trace_id, root_status = '' FROM traces
			WHERE (project, trace_id) > ($1, $2) ORDER BY project, trace_id LIMIT $3`, key[0], key[1], limit)
		var projects, traces []string
		var unset bool
		n := 0
		if _, err := pgx.ForEachRow(rows, []any{&key[0], &key[1], &unset}, func() error {
			n++
			if unset {
				projects, traces = append(projects, key[0]), append(traces, key[1])
			}
			return nil
		}); err != nil {
			return err
		}
		if len(traces) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO traces_dirty (project, trace_id)
				SELECT p COLLATE "C", t COLLATE "C" FROM unnest($1::text[], $2::text[]) AS u(p, t) ORDER BY 1, 2
				ON CONFLICT DO NOTHING`, projects, traces); err != nil {
				return err
			}
		}
		done = n < limit
		switch {
		case !stored:
			return nil
		case done:
			_, err = tx.Exec(ctx, `DELETE FROM traces_summary_scan`)
		default:
			_, err = tx.Exec(ctx, `UPDATE traces_summary_scan SET project = $1, trace_id = $2`, key[0], key[1])
		}
		return err
	})
	if err != nil {
		return false, err
	}
	if stored {
		s.rescan.done = true
	} else {
		s.rescan.key, s.rescan.done = key, done
	}
	return done, nil
}

// GetTrace answers a trace's stored summary, or core.ErrNotFound.
func (s *PG) GetTrace(ctx context.Context, project, traceID string) (*core.TraceSummary, error) {
	sum, err := scanTrace(s.pool.QueryRow(ctx, `SELECT `+traceColumns+` FROM traces WHERE project = $1 AND trace_id = $2`,
		project, traceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, core.Errorf(core.ErrNotFound, "trace %s has no summary", traceID)
	}
	if err != nil {
		return nil, err
	}
	return &sum, nil
}

// staleSessionComments selects up to $3 comments on a session only in project $1 that DeleteTracesBefore deletes
// for the cutoff $2: the comment is dated before $2 and its session has nothing at or after $2, as a trace's
// comments go with their trace. That is no summary that ended then, no call that started then, and no span of a
// trace not summarized yet. Ledger rows are never deleted, so a session's calls count only while they are that new.
// The comment's own date only keeps a newer comment, so an imported comment dated long ago stays while its session
// is active. The terms that rule out an empty session_id let traces_session and calls_session, which hold only rows
// with a session, answer the checks: without them every call of the project is read for each comment.
const staleSessionComments = `SELECT c.id FROM trace_comments c
	WHERE c.project = $1 AND c.trace_id = '' AND c.session_id <> '' AND c.created_at < $2
	AND NOT EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id <> ''
		AND t.session_id = c.session_id AND t.ended_at >= $2)
	AND NOT EXISTS (SELECT 1 FROM calls r WHERE r.project = $1 AND r.session_id <> ''
		AND r.session_id = c.session_id AND r.started_at >= $2)
	AND NOT EXISTS (SELECT 1 FROM traces_dirty d JOIN spans s ON s.project = d.project AND s.trace_id = d.trace_id
		WHERE d.project = $1 AND s.session_id = c.session_id)
	LIMIT $3`

// DeleteTracesBefore deletes, in one transaction and statements of at most batch rows, the spans of up to 100
// traces of project that ended before before, the captures of those spans that have no call id, then the
// summaries, comments, media, dirty marks and capture-off records of those traces once no span of them is left, and
// the comments on a session only that staleSessionComments picks. It holds the traces' capture locks (lockTraces)
// until it commits, as a span write does. It answers every row it deleted: 0 means nothing is
// left. Ledger rows are never deleted, nor the capture of a model-call span, which is its row's and follows
// capture_days.
func (s *PG) DeleteTracesBefore(ctx context.Context, project string, before time.Time, batch int) (int64, error) {
	if batch < 1 {
		return 0, core.Errorf(core.ErrInvalid, "batch must be at least 1, got %d", batch)
	}
	var total int64
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		total = 0
		exec := func(sql string, args ...any) (int64, error) {
			tag, err := tx.Exec(ctx, sql, args...)
			total += tag.RowsAffected()
			return tag.RowsAffected(), err
		}
		rows, _ := tx.Query(ctx, `SELECT trace_id FROM traces WHERE project = $1 AND started_at < $2 AND ended_at < $2
			ORDER BY started_at LIMIT `+strconv.Itoa(maxOldTraces), project, before)
		old, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(old) > 0 {
			// The traces' capture locks first, as deleteTraceBatch takes them: a span of one of them written meanwhile
			// waits, so none is stored capture off after its trace's record is deleted.
			if err := lockTraces(ctx, tx, project, old, false); err != nil {
				return err
			}
			// The spans, then the text of those that are no model call.
			rows, _ = tx.Query(ctx, `DELETE FROM spans s USING (SELECT project, trace_id, span_id FROM spans
				WHERE project = $1 AND trace_id = ANY($2) LIMIT $3) d
				WHERE s.project = d.project AND s.trace_id = d.trace_id AND s.span_id = d.span_id
				RETURNING s.id::text, s.call_id IS NULL`, project, old, batch)
			var id string
			var noCall bool
			var texts []string
			deleted, err := pgx.ForEachRow(rows, []any{&id, &noCall}, func() error {
				if noCall {
					texts = append(texts, id)
				}
				return nil
			})
			if err != nil {
				return err
			}
			total += deleted.RowsAffected()
			n, err := deleteCaptures(ctx, tx, project, texts)
			total += n
			if err != nil {
				return err
			}
			// The summaries of the traces with no span left, then their comments, media and marks.
			rows, _ = tx.Query(ctx, `DELETE FROM traces t WHERE t.project = $1 AND t.trace_id = ANY($2)
				AND NOT EXISTS (SELECT 1 FROM spans s WHERE s.project = t.project AND s.trace_id = t.trace_id)
				RETURNING t.trace_id`, project, old)
			gone, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			total += int64(len(gone))
			if len(gone) > 0 {
				for _, sql := range []string{
					`DELETE FROM trace_comments WHERE id IN (SELECT id FROM trace_comments
						WHERE project = $1 AND trace_id = ANY($2) LIMIT $3)`,
					`DELETE FROM trace_media WHERE id IN (SELECT id FROM trace_media
						WHERE project = $1 AND trace_id = ANY($2) LIMIT $3)`,
					`DELETE FROM traces_dirty WHERE (project, trace_id) IN (SELECT project, trace_id FROM traces_dirty
						WHERE project = $1 AND trace_id = ANY($2) LIMIT $3)`,
					`DELETE FROM capture_off_traces WHERE (project, trace_id) IN (SELECT project, trace_id FROM capture_off_traces
						WHERE project = $1 AND trace_id = ANY($2) LIMIT $3)`,
				} {
					for {
						n, err := exec(sql, project, gone, batch)
						if err != nil {
							return err
						}
						if n < int64(batch) {
							break
						}
					}
				}
			}
		}
		_, err = exec(`DELETE FROM trace_comments WHERE id IN (`+staleSessionComments+`)`, project, before, batch)
		return err
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// DeleteCaptures deletes the captures of ids in project, 5,000 ids a statement, and answers how many. Ids
// that are not UUIDs are skipped.
func (s *PG) DeleteCaptures(ctx context.Context, project string, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int64
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var err error
		n, err = deleteCaptures(ctx, tx, project, ids)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// deleteCaptures deletes the captures of ids in project inside tx, 5,000 ids a statement; ids that are
// not UUIDs are skipped. Task 52 deletes a trace's captures in its own transaction with it.
func deleteCaptures(ctx context.Context, tx pgx.Tx, project string, ids []string) (int64, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if core.ValidID(id) {
			valid = append(valid, id)
		}
	}
	var total int64
	for chunk := range slices.Chunk(valid, captureBatch) {
		tag, err := tx.Exec(ctx, `DELETE FROM captures WHERE project = $1 AND call_id = ANY($2::uuid[])`, project, chunk)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
	}
	return total, nil
}

// DeleteExpiredMedia deletes, in every project, the trace_media rows past expires_at and those older than 24
// hours that no stored span claims, 10,000 a statement until one deletes fewer, and answers how many. A row
// with no span id is claimed by any span of its trace. It stops with ctx.Err() when ctx ends between statements.
func (s *PG) DeleteExpiredMedia(ctx context.Context, now time.Time) (int64, error) {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var n int64
		err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `DELETE FROM trace_media WHERE id IN (SELECT m.id FROM trace_media m
				WHERE m.expires_at <= $1 OR (m.created_at < $1 - interval '`+unclaimedMediaAt+`' AND NOT EXISTS (
					SELECT 1 FROM spans s WHERE s.project = m.project AND s.trace_id = m.trace_id
					AND (m.span_id = '' OR s.span_id = m.span_id)))
				LIMIT $2)`, now, mediaBatch)
			n = tag.RowsAffected()
			return err
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < mediaBatch {
			return total, nil
		}
	}
}
