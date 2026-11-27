// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Langfuse's v1 reads of traces, observations and sessions (observability task 77): the trace store and the ledger
// in Langfuse's shapes (internal/langfuse/reads.go), for the key's project only. They never write.

const (
	langfuseTraceText         = 200 // observations of one trace answer that get their text
	langfuseObservationTraces = 200 // traces an observation list without traceId reads
)

// langfuseEnv is Langfuse's rule for an environment name.
var langfuseEnv = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

const msgLangfuseEnv = "environment must be lowercase letters, digits, - and _"

// langfusePage is a v1 list answer.
type langfusePage struct {
	Data any           `json:"data"`
	Meta langfuse.Meta `json:"meta"`
}

// langfuseList is a v1 list's page and time window.
type langfuseList struct {
	page, limit  int
	from, to     time.Time // as given; zero when absent
	since, until time.Time // the window: from, else to (or now) minus LangfuseDefaultWindow; to, else now
}

// readLangfuseList reads page, limit and the times named from and to, and refuses filter. msg is "" when they are
// good, else the 400's message.
func (a *API) readLangfuseList(q url.Values, from, to string) (l langfuseList, msg string) {
	l = langfuseList{page: 1, limit: core.LangfuseDefaultLimit}
	if q.Has("filter") {
		return l, "filter is answered on /api/public/v2/observations only"
	}
	if v := q.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return l, "page must be an integer from 1"
		}
		l.page = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > core.LangfuseMaxLimit {
			return l, "limit must be from 1 to 100"
		}
		l.limit = n
	}
	if l.page > core.LangfuseMaxRows/l.limit { // page × limit above LangfuseMaxRows, without the product that can wrap
		return l, "page times limit is at most 100000: narrow the time range"
	}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{from, &l.from}, {to, &l.to}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return l, p.name + " must be an ISO 8601 date-time"
			}
			*p.dst = t
		}
	}
	if !l.from.IsZero() && !l.to.IsZero() && !l.from.Before(l.to) {
		return l, from + " must be before " + to
	}
	l.until = cmp.Or(l.to, a.p.Clock.Now().UTC())
	l.since = cmp.Or(l.from, l.until.Add(-core.LangfuseDefaultWindow))
	return l, ""
}

// pageOf is the page of list l asks: (page - 1) × limit skipped, limit kept.
func pageOf[T any](list []T, l langfuseList) []T {
	start := min(len(list), (l.page-1)*l.limit)
	return list[start:min(len(list), start+l.limit)]
}

func langfuseBad(w http.ResponseWriter, msg string) {
	writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", msg)
}

// langfuseStoreError writes a store error in Langfuse's shape; the query engine's busy answer is a 429.
func (a *API) langfuseStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, analytics.ErrBusy) {
		w.Header().Set("Retry-After", "1")
		writeError(w, FormatLangfuse, http.StatusTooManyRequests, "limited", err.Error())
		return
	}
	a.writeStoreError(w, FormatLangfuse, err)
}

// whereQuote quotes one value for the filter text; a double quote, a backslash or a line break is refused.
func whereQuote(param, value string) (string, error) {
	if strings.ContainsAny(value, "\"\\\r\n") {
		return "", core.Errorf(core.ErrInvalid, "%s must not hold a double quote, a backslash or a line break", param)
	}
	return `"` + value + `"`, nil
}

// traceWhere writes the v1 trace filters as task 46's filter text: user:"<userId>", name:"<name>",
// session:"<sessionId>", release:"<release>", one tag:"<t>" per tag, env:<e1>,<e2>.
func traceWhere(q url.Values) (string, error) {
	var terms []string
	for _, p := range [][2]string{{"userId", "user"}, {"name", "name"}, {"sessionId", "session"}, {"release", "release"}} {
		if v := q.Get(p[0]); v != "" {
			s, err := whereQuote(p[0], v)
			if err != nil {
				return "", err
			}
			terms = append(terms, p[1]+":"+s)
		}
	}
	for _, v := range q["tags"] {
		s, err := whereQuote("tags", v)
		if err != nil {
			return "", err
		}
		terms = append(terms, "tag:"+s)
	}
	if envs := q["environment"]; len(envs) > 0 {
		for _, e := range envs {
			if !langfuseEnv.MatchString(e) {
				return "", core.Errorf(core.ErrInvalid, msgLangfuseEnv)
			}
		}
		terms = append(terms, "env:"+strings.Join(envs, ","))
	}
	text := strings.Join(terms, " ")
	if _, err := traces.ParseWhere(text); err != nil {
		return "", err
	}
	return text, nil
}

// loadTrace reads one trace as getTrace does (task 47's steps, copied): its spans, up to traceRowCap rows, the stored
// summary or one built on the spot, the spans in tree order cut at max_spans_per_trace, and the call nodes; with
// withScores its scores. No span and no row wraps core.ErrNotFound.
func (a *API) loadTrace(ctx context.Context, project, id string, withScores bool) (*langfuse.Loaded, error) {
	spans, err := a.p.Store.TraceSpans(ctx, project, id)
	if err != nil {
		return nil, err
	}
	var rows []core.CallRow
	capped := false
	for cursor := ""; ; {
		page, next, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{TraceID: id, Limit: 500, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		rows = append(rows, page...)
		if len(rows) >= traceRowCap {
			capped, rows = next != "" || len(rows) > traceRowCap, rows[:traceRowCap]
			break
		}
		if next == "" {
			break
		}
		cursor = next
	}
	slices.SortFunc(rows, func(x, y core.CallRow) int {
		return cmp.Or(x.StartedAt.Compare(y.StartedAt), strings.Compare(x.ID, y.ID))
	})
	if len(spans) == 0 && len(rows) == 0 {
		return nil, core.Errorf(core.ErrNotFound, "trace %s is not stored", id)
	}
	ts, err := traces.ProjectSettings(ctx, a.p.Store, project)
	if err != nil {
		return nil, err
	}
	l := &langfuse.Loaded{}
	switch stored, err := a.p.Store.GetTrace(ctx, project, id); {
	case errors.Is(err, core.ErrNotFound):
		l.Sum, _ = traces.Summarize(project, id, spans, rows, ts.MaxSpansPerTrace, a.p.Clock.Now())
		l.Sum.Stale = true
	case err != nil:
		return nil, err
	default:
		l.Sum = *stored
	}
	l.Sum.Truncated = l.Sum.Truncated || capped
	l.Spans, _ = traces.Ordered(spans)
	if len(l.Spans) > ts.MaxSpansPerTrace {
		l.Spans, l.Sum.Truncated = l.Spans[:ts.MaxSpansPerTrace], true
	}
	root := ""
	if len(l.Spans) > 0 {
		root = l.Spans[0].SpanID
	}
	l.Nodes, l.SpanRows = traces.CallNodes(l.Spans, rows, root)
	l.RowStarts = make(map[string]time.Time, len(rows))
	for _, r := range rows {
		l.RowStarts[r.ID] = r.StartedAt
	}
	if withScores {
		if l.Scores, err = a.p.Store.ListTargetScores(ctx, a.p.EvalKeys, project, core.ScoreTarget{TraceID: id}); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// spanText answers a span's sides as task 44 reads them: under its call id for a model-call span (CallSide), else
// under its own id (SpanSide, which also gives the status message). None for a sensitive span or one with no text,
// and a read error is not the request's. Text is never logged.
func (a *API) spanText(ctx context.Context, project string, s core.SpanRecord) (in, out json.RawMessage, status string) {
	if s.Sensitive || !s.HasText {
		return nil, nil, ""
	}
	req, resp, ok := a.stepText(ctx, project, cmp.Or(s.CallID, s.ID))
	switch {
	case !ok:
		return nil, nil, ""
	case s.CallID != "":
		return langfuse.CallSide(req), langfuse.CallSide(resp), ""
	}
	in, _ = langfuse.SpanSide(req, false)
	out, status = langfuse.SpanSide(resp, true)
	return in, out, status
}

// observationText sets an observation's input and output, and a span's status message, from its text; never for a
// sensitive span or call node.
func (a *API) observationText(ctx context.Context, project string, l *langfuse.Loaded, o *langfuse.Observation) {
	var in, out json.RawMessage
	status := ""
	if i := slices.IndexFunc(l.Spans, func(s core.SpanRecord) bool { return s.SpanID == o.ID }); i >= 0 {
		in, out, status = a.spanText(ctx, project, l.Spans[i])
	} else if i := slices.IndexFunc(l.Nodes, func(n traces.CallNode) bool { return n.NodeID == o.ID }); i >= 0 && !l.Nodes[i].Sensitive {
		if req, resp, ok := a.stepText(ctx, project, l.Nodes[i].CallID); ok {
			in, out = langfuse.CallSide(req), langfuse.CallSide(resp)
		}
	}
	if in != nil {
		o.Input, o.Output = in, out
	}
	if status != "" {
		o.StatusMessage = &status
	}
}

// rootSides answers the trace's own input and output: its root span's sides, none on a sensitive trace.
func (a *API) rootSides(ctx context.Context, project string, l *langfuse.Loaded) (in, out json.RawMessage) {
	if l.Sum.Sensitive || len(l.Spans) == 0 || l.Spans[0].ParentSpanID != "" {
		return nil, nil
	}
	in, out, _ = a.spanText(ctx, project, l.Spans[0])
	return in, out
}

// langfuseFields reads the trace list's fields: a comma list of core, io, scores, observations and metrics.
func langfuseFields(v string) (langfuse.Fields, string) {
	var f langfuse.Fields
	for w := range strings.SplitSeq(v, ",") {
		switch strings.TrimSpace(w) {
		case "core":
		case "io":
			f.IO = true
		case "scores":
			f.Scores = true
		case "observations":
			f.Observations = true
		case "metrics":
			f.Metrics = true
		default:
			return f, "fields takes core, io, scores, observations and metrics"
		}
	}
	return f, ""
}

// langfuseListTraces answers GET /api/public/traces: Traces.
func (a *API) langfuseListTraces(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	l, msg := a.readLangfuseList(q, "fromTimestamp", "toTimestamp")
	order, fields := "-started_at", langfuse.AllFields
	switch o := q.Get("orderBy"); {
	case msg != "":
	case q.Has("version"):
		msg = "version is not a trace filter in bobr: filter by release"
	case o == "timestamp.asc":
		order = "started_at"
	case o != "" && o != "timestamp.desc":
		msg = "orderBy must be timestamp.asc or timestamp.desc"
	}
	if v := q.Get("fields"); msg == "" && v != "" {
		fields, msg = langfuseFields(v)
	}
	text := ""
	if msg == "" {
		var err error
		if text, err = traceWhere(q); err != nil {
			msg = err.Error()
		}
	}
	if msg != "" {
		langfuseBad(w, msg)
		return
	}
	where, _ := traces.ParseWhere(text) // traceWhere parsed it
	// The count first: the engine refuses a window over 400 days before the walk reads any page.
	res, err := a.p.Store.Query(ctx, project, core.QuerySpec{Measures: []string{"traces"}, Where: text, Since: l.since, Until: l.until},
		a.p.Clock.Now())
	if err != nil {
		a.langfuseStoreError(w, err)
		return
	}
	var total int64
	if v := res.Totals.Values; len(v) > 0 && v[0] != nil {
		total = int64(*v[0])
	}
	skip, list := (l.page-1)*l.limit, []core.TraceSummary{}
	for cursor := ""; len(list) < l.limit; {
		page, next, err := a.p.Store.ListTraces(ctx, project, core.TraceFilter{Where: where, Since: l.since, Until: l.until,
			Order: order, Limit: 200, Cursor: cursor})
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		n := min(skip, len(page))
		skip -= n
		list = append(list, page[n:min(len(page), n+l.limit-len(list))]...)
		if next == "" {
			break
		}
		cursor = next
	}
	data := make([]langfuse.Trace, 0, len(list))
	for _, s := range list {
		lt, err := a.loadTrace(ctx, project, s.TraceID, fields.Scores)
		if errors.Is(err, core.ErrNotFound) { // a summary whose spans and rows are gone
			lt, err = &langfuse.Loaded{Sum: s}, nil
		}
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		t := langfuse.TraceOf(lt, project, fields)
		if fields.IO {
			t.Input, t.Output = a.rootSides(ctx, project, lt)
		}
		data = append(data, t)
	}
	writeJSON(w, http.StatusOK, langfusePage{data, langfuse.MetaFor(l.page, l.limit, total)})
}

// langfuseGetTrace answers GET /api/public/traces/{traceId}: TraceWithFullDetails, its first 200 observations
// with their text.
func (a *API) langfuseGetTrace(w http.ResponseWriter, r *http.Request) {
	ctx, project, id := r.Context(), principal(r).Project, r.PathValue("traceId")
	if r.URL.Query().Has("filter") {
		langfuseBad(w, "filter is answered on /api/public/v2/observations only")
		return
	}
	err := core.Errorf(core.ErrNotFound, "not a trace id")
	var l *langfuse.Loaded
	if traces.ValidTraceID(id) {
		l, err = a.loadTrace(ctx, project, id, true)
	}
	if errors.Is(err, core.ErrNotFound) {
		writeError(w, FormatLangfuse, http.StatusNotFound, "not_found", "Trace "+id+" not found within authorized project")
		return
	}
	if err != nil {
		a.langfuseStoreError(w, err)
		return
	}
	t := langfuse.TraceOf(l, project, langfuse.AllFields)
	obs := langfuse.Observations(l, project)
	for i := range obs[:min(len(obs), langfuseTraceText)] {
		a.observationText(ctx, project, l, &obs[i])
	}
	scores := []langfuse.ScoreV1{}
	for _, s := range l.Scores {
		if v, ok := langfuse.ScoreV1Of(l, s); ok {
			scores = append(scores, v)
		}
	}
	t.Observations, t.Scores = obs, scores
	t.Input, t.Output = a.rootSides(ctx, project, l)
	writeJSON(w, http.StatusOK, t)
}

// observationMatch reports whether o of trace l passes the observation list's filters.
func observationMatch(q url.Values, l *langfuse.Loaded, o langfuse.Observation, from, to time.Time) bool {
	is := func(p *string, param string) bool { return q.Get(param) == "" || p != nil && *p == q.Get(param) }
	start, _ := time.Parse(time.RFC3339Nano, o.StartTime)
	return is(o.Name, "name") && is(&o.Level, "level") && is(o.ParentObservationID, "parentObservationId") &&
		is(o.Version, "version") && is(&l.Sum.UserID, "userId") &&
		(q.Get("type") == "" || o.Type == strings.ToUpper(q.Get("type"))) &&
		(len(q["environment"]) == 0 || slices.Contains(q["environment"], o.Environment)) &&
		(from.IsZero() || !start.Before(from)) && (to.IsZero() || start.Before(to))
}

// langfuseListObservations answers GET /api/public/observations: ObservationsViews. With traceId it reads that whole
// trace; without, the traces of the window, at most 200.
func (a *API) langfuseListObservations(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	l, msg := a.readLangfuseList(q, "fromStartTime", "toStartTime")
	if v := q.Get("level"); msg == "" && v != "" && !slices.Contains([]string{"DEBUG", "DEFAULT", "WARNING", "ERROR"}, v) {
		msg = "level must be DEBUG, DEFAULT, WARNING or ERROR"
	}
	text := ""
	if msg == "" {
		var err error
		if text, err = traceWhere(url.Values{"userId": q["userId"], "environment": q["environment"]}); err != nil {
			msg = err.Error()
		}
	}
	if msg != "" {
		langfuseBad(w, msg)
		return
	}
	var ids []string
	if id := q.Get("traceId"); id != "" {
		if traces.ValidTraceID(id) { // another id is no stored trace: the empty page
			ids = []string{id}
		}
	} else {
		where, _ := traces.ParseWhere(text) // traceWhere parsed it
		list, next, err := a.p.Store.ListTraces(ctx, project, core.TraceFilter{Where: where, Since: l.since, Until: l.until,
			Limit: langfuseObservationTraces})
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		if next != "" {
			langfuseBad(w, "narrow the time range or set traceId: observations without traceId read at most 200 traces")
			return
		}
		for _, s := range list {
			ids = append(ids, s.TraceID)
		}
	}
	type found struct {
		l *langfuse.Loaded
		o langfuse.Observation
	}
	var keep []found
	for _, id := range ids {
		lt, err := a.loadTrace(ctx, project, id, false)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		for _, o := range langfuse.Observations(lt, project) {
			if observationMatch(q, lt, o, l.from, l.to) {
				keep = append(keep, found{lt, o})
			}
		}
	}
	page := pageOf(keep, l)
	data := make([]langfuse.Observation, len(page))
	for i, f := range page {
		data[i] = f.o
		a.observationText(ctx, project, f.l, &data[i])
	}
	writeJSON(w, http.StatusOK, langfusePage{data, langfuse.MetaFor(l.page, l.limit, int64(len(keep)))})
}

// langfuseGetObservation answers GET /api/public/observations/{observationId}: ObservationsViewSingle. A span is
// found at any age, a gateway call node when it started within LangfuseDefaultWindow.
func (a *API) langfuseGetObservation(w http.ResponseWriter, r *http.Request) {
	ctx, project, id := r.Context(), principal(r).Project, r.PathValue("observationId")
	if r.URL.Query().Has("filter") {
		langfuseBad(w, "filter is answered on /api/public/v2/observations only")
		return
	}
	notFound := func() {
		writeError(w, FormatLangfuse, http.StatusNotFound, "not_found", "Observation "+id+" not found within authorized project")
	}
	if !traces.ValidSpanID(id) {
		notFound()
		return
	}
	traceID, err := a.p.Store.ObservationTrace(ctx, project, id, a.p.Clock.Now().Add(-core.LangfuseDefaultWindow))
	var l *langfuse.Loaded
	if err == nil {
		l, err = a.loadTrace(ctx, project, traceID, false)
	}
	if errors.Is(err, core.ErrNotFound) {
		notFound()
		return
	}
	if err != nil {
		a.langfuseStoreError(w, err)
		return
	}
	for _, o := range langfuse.Observations(l, project) {
		if o.ID == id {
			a.observationText(ctx, project, l, &o)
			writeJSON(w, http.StatusOK, o)
			return
		}
	}
	notFound()
}

// sessionEnv answers a session's environment as Langfuse shows it: its first trace's, "default" without one.
func (a *API) sessionEnv(ctx context.Context, project, id string) (string, error) {
	first, _, err := a.p.Store.ListTraces(ctx, project, core.TraceFilter{
		Where: []core.Filter{{Key: "session", Op: core.FilterEq, Values: []string{id}}}, Order: "started_at", Limit: 1})
	if err != nil || len(first) == 0 {
		return "default", err
	}
	return langfuse.Env(first[0].Environment), nil
}

// langfuseListSessions answers GET /api/public/sessions: PaginatedSessions, the most recently active first.
// totalItems counts the window's sessions up to LangfuseMaxRows.
func (a *API) langfuseListSessions(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	l, msg := a.readLangfuseList(q, "fromTimestamp", "toTimestamp")
	var where []core.Filter
	if envs := q["environment"]; msg == "" && len(envs) > 0 {
		for _, e := range envs {
			if !langfuseEnv.MatchString(e) {
				msg = msgLangfuseEnv
			}
		}
		if msg == "" {
			var err error
			if where, err = traces.ParseSessionWhere("env:" + strings.Join(envs, ",")); err != nil {
				msg = err.Error()
			}
		}
	}
	if msg != "" {
		langfuseBad(w, msg)
		return
	}
	skip, total, list := int64((l.page-1)*l.limit), int64(0), []core.SessionSummary{}
	for cursor := ""; total < core.LangfuseMaxRows; {
		page, next, err := a.p.Store.ListSessions(ctx, project, core.ListFilter{Where: where, Since: l.since, Until: l.until,
			Limit: 200, Cursor: cursor})
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		for _, s := range page[:min(int64(len(page)), core.LangfuseMaxRows-total)] {
			if total >= skip && len(list) < l.limit {
				list = append(list, s)
			}
			total++
		}
		if next == "" {
			break
		}
		cursor = next
	}
	data := make([]langfuse.Session, len(list))
	for i, s := range list {
		env, err := a.sessionEnv(ctx, project, s.SessionID)
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		data[i] = langfuse.SessionOf(s, env, project)
	}
	writeJSON(w, http.StatusOK, langfusePage{data, langfuse.MetaFor(l.page, l.limit, total)})
}

// langfuseGetSession answers GET /api/public/sessions/{sessionId}: SessionWithTraces, its traces in start order with
// no group (no spans are read for them).
func (a *API) langfuseGetSession(w http.ResponseWriter, r *http.Request) {
	ctx, project, id := r.Context(), principal(r).Project, r.PathValue("sessionId")
	if r.URL.Query().Has("filter") {
		langfuseBad(w, "filter is answered on /api/public/v2/observations only")
		return
	}
	var sum *core.SessionSummary
	var list []core.TraceSummary
	err := core.Errorf(core.ErrNotFound, "session id over 256 bytes or not UTF-8")
	if len(id) <= maxSessionID && utf8.ValidString(id) {
		sum, list, err = a.p.Store.GetSession(ctx, project, id)
	}
	if errors.Is(err, core.ErrNotFound) {
		writeError(w, FormatLangfuse, http.StatusNotFound, "not_found", "Session not found within authorized project")
		return
	}
	if err != nil {
		a.langfuseStoreError(w, err)
		return
	}
	out := langfuse.SessionWithTraces{Traces: make([]langfuse.Trace, len(list))}
	env := "default"
	for i, tr := range list {
		out.Traces[i] = langfuse.TraceOf(&langfuse.Loaded{Sum: tr}, project, langfuse.Fields{})
		out.Traces[i].HTMLPath = "" // Langfuse's Trace has no htmlPath
	}
	if len(list) > 0 {
		env = langfuse.Env(list[0].Environment)
	}
	out.Session = langfuse.SessionOf(*sum, env, project)
	writeJSON(w, http.StatusOK, out)
}
