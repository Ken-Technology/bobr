// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Scores on traces, spans and sessions (observability task 50), in the evals score store beside the
// scores on calls. A comment is dropped, never refused, when its target may be sensitive.

// commentRows is the most ledger rows the comment rule reads for one trace or session; a target
// with that many or more keeps no comment.
const commentRows = 500

// traceSpansRead is the most spans TraceSpans answers (internal/store); a trace with that many keeps no
// comment, since a sensitive span past them would go unseen.
const traceSpansRead = 100_000

// The messages of an id that is not a trace, span or session id.
const (
	msgTraceID   = "trace_id must be 32 lowercase hex characters, not all zeros"
	msgSpanID    = "span_id must be 16 lowercase hex characters, not all zeros"
	msgSessionID = "session_id must be at most 256 bytes of valid UTF-8, with no control characters"
)

// checkScore checks one score input and answers its problem without the "scores[i]: " prefix.
func checkScore(in scoreInput) error {
	targets := 0
	for _, id := range []string{in.CallID, in.TraceID, in.SessionID} {
		if id != "" {
			targets++
		}
	}
	msg := ""
	switch {
	case targets == 0:
		msg = "set call_id, trace_id or session_id"
	case targets > 1:
		msg = "set one of call_id, trace_id and session_id"
	case in.SpanID != "" && in.TraceID == "":
		msg = "span_id needs trace_id"
	case in.TraceID != "" && !traces.ValidTraceID(in.TraceID):
		msg = msgTraceID
	case in.SpanID != "" && !traces.ValidSpanID(in.SpanID):
		msg = msgSpanID
	case !plainText(in.SessionID, maxCallField):
		msg = msgSessionID
	default:
		msg = in.check()
	}
	if msg != "" {
		return core.Errorf(core.ErrInvalid, "%s", msg)
	}
	return nil
}

// traceRead is what bobr holds of one trace: its stored spans and its first commentRows ledger rows.
type traceRead struct {
	spans []core.SpanRecord
	rows  []core.CallRow
}

// spanCall answers the call id of a stored span that became a ledger row, else "".
func (t traceRead) spanCall(spanID string) string {
	for _, s := range t.spans {
		if s.SpanID != spanID || s.CallID == "" {
			continue
		}
		for _, r := range t.rows {
			if r.ID == s.CallID {
				return r.CallID
			}
		}
		return s.CallID // an ingested row's id is its call id
	}
	return ""
}

// storeScores stores checked inputs in project with the given source (core.ScoreSourceFeedback
// for people and apps): it adds the call of a model-call span, drops comments by the target rule,
// and upserts. It answers the stored scores in input order.
func (a *API) storeScores(ctx context.Context, project string, in []scoreInput, source string) ([]core.Score, error) {
	// Flush first, so the comment rule's reads see the rows of calls made just before this post.
	for _, s := range in {
		if s.Comment != "" {
			a.flushLedger(ctx)
			break
		}
	}
	read := map[string]traceRead{}
	for _, s := range in {
		// Only a span (its call) and a comment (its rule) need what bobr holds of the trace.
		if _, seen := read[s.TraceID]; s.TraceID == "" || seen || s.SpanID == "" && s.Comment == "" {
			continue
		}
		var t traceRead
		var err error
		if t.spans, err = a.p.Store.TraceSpans(ctx, project, s.TraceID); err != nil && !errors.Is(err, core.ErrNotFound) {
			return nil, err
		}
		if t.rows, _, err = a.p.Store.ListCalls(ctx, project, core.CallFilter{TraceID: s.TraceID, Limit: commentRows}); err != nil &&
			!errors.Is(err, core.ErrNotFound) {
			return nil, err
		}
		read[s.TraceID] = t
	}
	keep := map[scoreInput]bool{} // by target alone: the other fields are cleared in the key
	scores := make([]core.Score, len(in))
	for i, s := range in {
		t := read[s.TraceID]
		sc := core.Score{Project: project, CallID: s.CallID, TraceID: s.TraceID, SpanID: s.SpanID, SessionID: s.SessionID,
			Name: s.Name, Value: s.Value, ExternalID: s.ExternalID, Source: source, State: core.StateScored}
		if s.SpanID != "" {
			sc.CallID = t.spanCall(s.SpanID)
		}
		if s.Choice != nil {
			sc.Choice = *s.Choice
		}
		if s.Comment != "" {
			target := scoreInput{CallID: s.CallID, TraceID: s.TraceID, SpanID: s.SpanID, SessionID: s.SessionID}
			ok, seen := keep[target]
			if !seen {
				ok = a.targetKeepsComment(ctx, project, target, t.spans, t.rows)
				keep[target] = ok
			}
			if ok {
				sc.Comment = s.Comment
			}
		}
		scores[i] = sc
	}
	if _, err := a.p.Store.UpsertCallScores(ctx, a.p.EvalKeys, scores); err != nil {
		return nil, err
	}
	return scores, nil
}

// targetKeepsComment reports whether a comment on in's target may be stored. spans and rows are what
// bobr holds of in's trace. Anything unknown keeps no comment: a registry snapshot or a read that fails
// drops the comment and never refuses the score.
//   - A call: it has rows in project, none sensitive or zero retention, and its operation is not
//     sensitive in the live snapshot.
//   - A span: it is stored and not sensitive, and when it became a row, its call passes the call rule.
//   - A trace: bobr holds a span or a row of it, no span is sensitive, and its first 500 rows pass the
//     row rule and number fewer than 500.
//   - A session: GetSession finds it, none of its traces is sensitive, and its rows (read with the
//     session_id filter, at most 500) pass the row rule and number fewer than 500.
func (a *API) targetKeepsComment(ctx context.Context, project string, in scoreInput, spans []core.SpanRecord, rows []core.CallRow) bool {
	snap, ok := a.readSnapshot(project)
	if !ok { // an empty snapshot would mark no operation sensitive
		return false
	}
	switch {
	case in.SessionID != "":
		_, ts, err := a.p.Store.GetSession(ctx, project, in.SessionID)
		if err != nil {
			return false
		}
		for _, t := range ts {
			if t.Sensitive {
				return false
			}
		}
		rows, _, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{Limit: commentRows,
			Where: []core.Filter{{Key: "session_id", Op: core.FilterEq, Values: []string{in.SessionID}}}})
		return err == nil && len(rows) < commentRows && rowsKeepComment(rows, snap)
	case in.SpanID != "":
		for _, s := range spans {
			if s.SpanID != in.SpanID {
				continue
			}
			if s.Sensitive {
				return false
			}
			if s.CallID == "" {
				return true
			}
			return a.callKeepsComment(ctx, project, snap, traceRead{spans, rows}.spanCall(in.SpanID))
		}
		return false
	case in.TraceID != "":
		if len(spans) >= traceSpansRead { // a sensitive span past what TraceSpans answers would be missed
			return false
		}
		for _, s := range spans {
			if s.Sensitive {
				return false
			}
		}
		return (len(spans) > 0 || len(rows) > 0) && len(rows) < commentRows && rowsKeepComment(rows, snap)
	}
	return a.callKeepsComment(ctx, project, snap, in.CallID)
}

// callKeepsComment is the comment rule of a call: it has rows in project, and they pass the row rule.
// A call with no rows yet, or whose rows cannot be read, may have been sensitive, so it keeps no comment.
func (a *API) callKeepsComment(ctx context.Context, project string, snap *core.Snapshot, callID string) bool {
	rows, _, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{CallID: callID, Limit: 10})
	return err == nil && len(rows) > 0 && rowsKeepComment(rows, snap)
}

// rowsKeepComment reports whether no row is sensitive, has zero retention (or a privacy that does not
// parse), or is of an operation the live snapshot marks sensitive.
func rowsKeepComment(rows []core.CallRow, snap *core.Snapshot) bool {
	for _, row := range rows {
		privacy, err := core.ParsePrivacy(row.Privacy)
		if row.Sensitive || err != nil || privacy != nil && privacy.ZDR || snap.Operations[row.Operation].Sensitive {
			return false
		}
	}
	return true
}

// flushLedger writes the ledger's pending rows first, so a score posted right after its call finds them.
// Best effort: a slower ledger only costs the comment.
func (a *API) flushLedger(ctx context.Context) {
	if f, ok := a.p.Ledger.(interface{ Flush(context.Context) error }); ok {
		fctx, cancel := context.WithTimeout(ctx, scoresFlushWait)
		_ = f.Flush(fctx)
		cancel()
	}
}

// listTraceScores answers GET /admin/v1/traces/{trace_id}/scores: the scores of a trace, its spans and
// its calls, or with ?span= those of one span and its call, oldest first, opened, 1,000 a page.
func (a *API) listTraceScores(w http.ResponseWriter, r *http.Request) {
	id, span := r.PathValue("trace_id"), r.URL.Query().Get("span")
	if !traces.ValidTraceID(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgTraceID)
		return
	}
	if r.URL.Query().Has("span") && !traces.ValidSpanID(span) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgSpanID)
		return
	}
	a.writeTargetScores(w, r, core.ScoreTarget{TraceID: id, SpanID: span})
}

// listSessionScores answers GET /admin/v1/sessions/{session_id}/scores: the scores whose target is the
// session, oldest first, opened, 1,000 a page.
func (a *API) listSessionScores(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("session_id")
	if id == "" || !plainText(id, maxCallField) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgSessionID)
		return
	}
	a.writeTargetScores(w, r, core.ScoreTarget{SessionID: id})
}

// writeTargetScores answers one page of t's scores in the key's project, after the cursor in ?after=:
// {"scores": [...]}, [] when there are none, with "next_cursor" when another page follows.
func (a *API) writeTargetScores(w http.ResponseWriter, r *http.Request, t core.ScoreTarget) {
	q := r.URL.Query()
	if q.Has("after") && (q.Get("after") == "" || len(q["after"]) > 1) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "after must be given once, as the next_cursor of the page before")
		return
	}
	scores, next, err := a.p.Store.ListTargetScorePage(r.Context(), a.p.EvalKeys, principal(r).Project, t, q.Get("after"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if scores == nil {
		scores = []core.Score{}
	}
	writeJSON(w, http.StatusOK, struct {
		Scores     []core.Score `json:"scores"`
		NextCursor string       `json:"next_cursor,omitempty"`
	}{scores, next})
}
