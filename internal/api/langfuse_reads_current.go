// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Langfuse's current reads (observability task 78): the score lists (GET /api/public/scores and /v2/scores), v2
// observations and v3 scores, in the shapes of internal/langfuse/reads_current.go, for the key's project only. They
// never write.

const (
	v2TraceReads    = 200  // traces one v2 observations request loads
	v3MaxValues     = 10   // values in one v3 comma list
	maxTargetScores = 1000 // scores read per target
)

// scoreRead is one score with the trace it was read through (nil for a session's or a run's) and its trace's summary.
type scoreRead struct {
	s  core.Score
	l  *langfuse.Loaded
	tr *core.TraceSummary
}

// readScores reads the scores of each target id of kind: a trace's with loadTrace, a session's with ListTargetScores,
// a run's with ListScores, each at most maxTargetScores, deduplicated by id, newest first. A session's or a run's
// score on a trace gets that trace's summary, read once.
func (a *API) readScores(ctx context.Context, project, kind string, ids []string) ([]scoreRead, error) {
	var out []scoreRead
	seen, sums := map[string]bool{}, map[string]*core.TraceSummary{}
	for _, id := range ids {
		var l *langfuse.Loaded
		var list []core.Score
		var err error
		switch kind {
		case "traceId":
			if !traces.ValidTraceID(id) {
				continue // no stored trace: nothing to read
			}
			if l, err = a.loadTrace(ctx, project, id, true); errors.Is(err, core.ErrNotFound) {
				continue
			} else if err == nil {
				list = l.Scores
			}
		case "sessionId":
			if !plainText(id, maxCallField) {
				continue // no score is on a session id that is not plain text
			}
			list, err = a.p.Store.ListTargetScores(ctx, a.p.EvalKeys, project, core.ScoreTarget{SessionID: id})
		default: // a run
			list, err = a.p.Store.ListScores(ctx, a.p.EvalKeys, project, core.ScoreFilter{RunID: id, Limit: maxTargetScores})
		}
		if err != nil {
			return nil, err
		}
		for _, s := range list { // each read is at most maxTargetScores: ListTargetScores' cap, or Limit
			if seen[s.ID] {
				continue
			}
			seen[s.ID] = true
			r := scoreRead{s: s, l: l}
			if l != nil {
				r.tr = &l.Sum
			} else if s.TraceID != "" {
				if _, read := sums[s.TraceID]; !read {
					tr, err := a.p.Store.GetTrace(ctx, project, s.TraceID)
					if err != nil && !errors.Is(err, core.ErrNotFound) {
						return nil, err
					}
					sums[s.TraceID] = tr
				}
				r.tr = sums[s.TraceID]
			}
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(x, y scoreRead) int {
		return cmp.Or(y.s.CreatedAt.Compare(x.s.CreatedAt), strings.Compare(y.s.ID, x.s.ID))
	})
	return out, nil
}

// scoreTarget answers the one target parameter of names that q sets and its values; msg is the 400's when none
// or more than one is set.
func scoreTarget(q url.Values, names []string, none, many string) (kind string, msg string) {
	for _, n := range names {
		if q.Get(n) == "" {
			continue
		}
		if kind != "" {
			return "", many
		}
		kind = n
	}
	if kind == "" {
		return "", none
	}
	return kind, ""
}

// compare answers x op y for the score lists' operators.
func compare(x float64, op string, y float64) bool {
	switch op {
	case "<":
		return x < y
	case ">":
		return x > y
	case "<=":
		return x <= y
	case ">=":
		return x >= y
	case "!=":
		return x != y
	}
	return x == y
}

// langfuseListScores answers GET /api/public/scores and /api/public/v2/scores: GetScoresResponse, the scores of one
// trace, session or run, newest first.
func (a *API) langfuseListScores(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	if q.Has("filter") { // even empty: task 77's list check refuses any filter
		langfuseBad(w, "filter is not supported on scores: use the query parameters")
		return
	}
	l, msg := a.readLangfuseList(q, "fromTimestamp", "toTimestamp")
	withTrace := true
	if v := q.Get("fields"); msg == "" && v != "" {
		withTrace = false
		for f := range strings.SplitSeq(v, ",") {
			switch strings.TrimSpace(f) {
			case "", "score": // an empty item is skipped, as v3 and v2 observations do
			case "trace":
				withTrace = true
			default:
				msg = "fields takes score and trace"
			}
		}
	}
	op, value, user := q.Get("operator"), math.NaN(), q.Get("userId") // a parameter set to "" is as if absent
	src, dataType := q.Get("source"), q.Get("dataType")
	switch {
	case msg != "":
	case !withTrace && (user != "" || len(q["traceTags"]) > 0):
		msg = "userId and traceTags need fields to hold trace"
	case src != "" && !slices.Contains([]string{"ANNOTATION", "API", "EVAL"}, src):
		msg = "source must be ANNOTATION, API or EVAL"
	case dataType != "" && !slices.Contains([]string{"NUMERIC", "BOOLEAN", "CATEGORICAL", "CORRECTION", "TEXT"}, dataType):
		msg = "dataType must be NUMERIC, BOOLEAN, CATEGORICAL, CORRECTION or TEXT"
	case op != "" && !slices.Contains([]string{"<", ">", "<=", ">=", "!=", "="}, op):
		msg = "operator must be one of <, >, <=, >=, !=, ="
	case op != "" && q.Get("value") == "":
		msg = "operator needs value"
	case q.Get("value") != "":
		var err error
		if value, err = strconv.ParseFloat(q.Get("value"), 64); err != nil || math.IsNaN(value) {
			msg = "value must be a number"
		}
	}
	kind := ""
	if msg == "" {
		kind, msg = scoreTarget(q, []string{"traceId", "sessionId", "datasetRunId"},
			"set traceId, sessionId or datasetRunId: bobr reads scores by their target", "set one of traceId, sessionId and datasetRunId")
	}
	if msg != "" {
		langfuseBad(w, msg)
		return
	}
	data := []map[string]any{}
	var total int64
	if q.Get("configId") == "" && q.Get("queueId") == "" { // bobr's scores have neither
		list, err := a.readScores(ctx, project, kind, []string{q.Get(kind)})
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		ids, obsIDs := q.Get("scoreIds"), q.Get("observationId")
		for _, sr := range list {
			v, ok := langfuse.ScoreV2Of(sr.l, sr.s, sr.tr, withTrace)
			if !ok || q.Get("name") != "" && sr.s.Name != q.Get("name") || src != "" && v["source"] != src || dataType != "" && v["dataType"] != dataType ||
				!l.from.IsZero() && sr.s.CreatedAt.Before(l.from) || !l.to.IsZero() && !sr.s.CreatedAt.Before(l.to) ||
				len(q["environment"]) > 0 && !slices.Contains(q["environment"], v["environment"].(string)) ||
				ids != "" && !slices.Contains(strings.Split(ids, ","), sr.s.ID) ||
				!math.IsNaN(value) && !compare(v["value"].(float64), cmp.Or(op, "="), value) {
				continue
			}
			if obsIDs != "" {
				id, _ := v["observationId"].(*string)
				if id == nil || !slices.Contains(strings.Split(obsIDs, ","), *id) {
					continue
				}
			}
			if user != "" || len(q["traceTags"]) > 0 {
				if sr.tr == nil || user != "" && sr.tr.UserID != user ||
					slices.ContainsFunc(q["traceTags"], func(tag string) bool { return !slices.Contains(sr.tr.Tags, tag) }) {
					continue
				}
			}
			total++
			if total > int64((l.page-1)*l.limit) && len(data) < l.limit {
				data = append(data, v)
			}
		}
	}
	writeJSON(w, http.StatusOK, langfusePage{data, langfuse.MetaFor(l.page, l.limit, total)})
}

// v2Found is one observation a v2 list keeps, with its trace.
type v2Found struct {
	l *langfuse.Loaded
	o langfuse.Observation
}

// langfuseListObservationsV2 answers GET /api/public/v2/observations: ObservationsV2Response. With one trace id it
// reads that trace; without, the traces of the window newest first, at most v2TraceReads a request, and the cursor
// says where it stopped.
func (a *API) langfuseListObservationsV2(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	bad := func(msg string) { langfuseBad(w, msg) }
	limit := core.LangfuseDefaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > core.LangfuseV2MaxLimit {
			bad("limit must be from 1 to 1000")
			return
		}
		limit = n
	}
	if q.Get("parseIoAsJson") == "true" {
		bad("parseIoAsJson is not supported: input and output are raw strings")
		return
	}
	groups, err := langfuse.ParseV2Fields(q.Get("fields"))
	if err != nil {
		bad(err.Error())
		return
	}
	expand := map[string]bool{}
	for k := range strings.SplitSeq(q.Get("expandMetadata"), ",") {
		expand[strings.TrimSpace(k)] = true
	}
	var cur langfuse.ObsCursor
	if v := q.Get("cursor"); v != "" {
		if err := langfuse.DecodeCursor(v, &cur); err != nil || cur.Trace < 0 || cur.Obs < 0 {
			bad("cursor is not one this list gave")
			return
		}
	}

	// The filters: filter's conditions, else the parameters (task 77's and sessionId, isRootObservation).
	var conds []langfuse.Condition
	var from, to time.Time
	traceID, where := q.Get("traceId"), url.Values{}
	textTerms, byFilter := []string{}, q.Get("filter") != ""
	if byFilter {
		if conds, err = langfuse.ParseConditions(q.Get("filter")); err != nil {
			bad(err.Error())
			return
		}
		traceID = ""
		for _, c := range conds {
			v, _ := c.Value.(string)
			switch c.Column {
			case "traceId":
				traceID = v
			case "userId", "sessionId", "environment":
				where[c.Column] = append(where[c.Column], v)
			case "input", "output":
				s, err := whereQuote("filter", v)
				if err != nil {
					bad(err.Error())
					return
				}
				textTerms = append(textTerms, c.Column+":"+s)
			case "startTime":
				if c.Operator[0] == '>' && c.At.After(from) {
					from = c.At
				} else if c.Operator[0] == '<' && (to.IsZero() || c.At.Before(to)) {
					to = c.At.Add(time.Nanosecond) // the window is open at its end; each observation is checked
				}
			}
		}
	} else {
		ll, msg := a.readLangfuseList(url.Values{"fromStartTime": q["fromStartTime"], "toStartTime": q["toStartTime"]}, "fromStartTime", "toStartTime")
		switch v := q.Get("level"); {
		case msg != "":
		case v != "" && !slices.Contains([]string{"DEBUG", "DEFAULT", "WARNING", "ERROR"}, v):
			msg = "level must be DEBUG, DEFAULT, WARNING or ERROR"
		case q.Get("isRootObservation") != "" && q.Get("isRootObservation") != "true" && q.Get("isRootObservation") != "false":
			msg = "isRootObservation must be true or false"
		}
		if msg != "" {
			bad(msg)
			return
		}
		from, to = ll.from, ll.to
		where = url.Values{"userId": q["userId"], "sessionId": q["sessionId"], "environment": q["environment"]}
	}
	text, err := traceWhere(where)
	if err != nil {
		bad(err.Error())
		return
	}
	idOK := traces.ValidTraceID(traceID)
	if traceID != "" && idOK {
		textTerms = append(textTerms, "trace_id:"+traceID)
	}
	filters, err := traces.ParseListWhere(strings.TrimSpace(text + " " + strings.Join(textTerms, " ")))
	if err != nil {
		bad(err.Error())
		return
	}
	if traces.HasText(filters) {
		ts, err := traces.ProjectSettings(ctx, a.p.Store, project)
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		if !ts.SearchText {
			bad(traces.SearchOff(project).Error())
			return
		}
	}
	keep := func(l *langfuse.Loaded, o langfuse.Observation) bool {
		if byFilter {
			start, _ := time.Parse(time.RFC3339Nano, o.StartTime)
			return !slices.ContainsFunc(conds, func(c langfuse.Condition) bool { return !c.Holds(l, o, start, l.Sum.Matches) })
		}
		root := q.Get("isRootObservation")
		return observationMatch(q, l, o, from, to) && (q.Get("sessionId") == "" || l.Sum.SessionID == q.Get("sessionId")) &&
			(root == "" || (root == "true") == (o.ParentObservationID == nil))
	}

	// Reading: the page holds up to min(limit, 200); the cursor is the next observation to look at.
	size, reads, found, next := min(limit, core.LangfuseV2PageMax), 0, []v2Found{}, (*langfuse.ObsCursor)(nil)
	walk := func(l *langfuse.Loaded, c langfuse.ObsCursor) bool { // false: the page is full, next is set
		obs := langfuse.Observations(l, project)
		for ; c.Obs < len(obs); c.Obs++ {
			if keep(l, obs[c.Obs]) {
				if len(found) == size {
					next = &c
					return false
				}
				found = append(found, v2Found{l, obs[c.Obs]})
			}
		}
		return true
	}
	switch {
	case traceID != "" && !idOK: // no stored trace: the empty page
	case traceID != "" && !traces.HasText(filters):
		if cur.List != "" || cur.Trace != 0 {
			bad("cursor is not one this list gave")
			return
		}
		l, err := a.loadTrace(ctx, project, traceID, false)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			a.langfuseStoreError(w, err)
			return
		}
		if err == nil {
			walk(l, langfuse.ObsCursor{Obs: cur.Obs})
		}
	default:
		since, until := time.Time{}, time.Time{}
		if traceID == "" { // task 77's window: the 7 days before to (or now) when from is not given
			until = cmp.Or(to, a.p.Clock.Now().UTC())
			since = cmp.Or(from, until.Add(-core.LangfuseDefaultWindow))
		}
	pages:
		for {
			page, more, err := a.p.Store.ListTraces(ctx, project, core.TraceFilter{Where: filters, Since: since, Until: until, Limit: 50, Cursor: cur.List})
			if errors.Is(err, core.ErrTextSearchSlow) {
				writeError(w, FormatLangfuse, http.StatusServiceUnavailable, "unavailable", err.Error())
				return
			}
			if err != nil {
				a.langfuseStoreError(w, err)
				return
			}
			for ; cur.Trace < len(page); cur.Trace, cur.Obs = cur.Trace+1, 0 {
				if reads == v2TraceReads {
					next = &cur
					break pages
				}
				l, err := a.loadTrace(ctx, project, page[cur.Trace].TraceID, false)
				reads++
				if errors.Is(err, core.ErrNotFound) {
					continue
				}
				if err != nil {
					a.langfuseStoreError(w, err)
					return
				}
				l.Sum.Matches = page[cur.Trace].Matches
				if !walk(l, cur) {
					break pages
				}
			}
			if more == "" {
				break
			}
			cur = langfuse.ObsCursor{List: more}
		}
	}

	data := make([]map[string]any, len(found))
	for i, f := range found {
		if groups["io"] && !f.l.Sum.Sensitive { // V2Of answers no text of a sensitive trace
			a.observationText(ctx, project, f.l, &f.o)
		}
		data[i] = langfuse.V2Of(f.o, f.l.Sum, groups, expand, project)
	}
	meta := map[string]any{}
	if next != nil {
		meta["cursor"] = langfuse.EncodeCursor(*next)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data, "meta": meta})
}

// v3List reads one v3 comma list: its values, case-folded to upper when upper; more than v3MaxValues is an error.
func v3List(q url.Values, name string, upper bool) ([]string, string) {
	if q.Get(name) == "" {
		return nil, ""
	}
	list := strings.Split(q.Get(name), ",")
	if len(list) > v3MaxValues {
		return nil, name + " takes at most 10 values"
	}
	for i, v := range list {
		if list[i] = strings.TrimSpace(v); upper {
			list[i] = strings.ToUpper(list[i])
		}
	}
	return list, ""
}

// langfuseListScoresV3 answers GET /api/public/v3/scores: GetScoresV3Response, the scores of the traces, sessions
// or runs named, newest first, a page after the cursor.
func (a *API) langfuseListScoresV3(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	msg, limit, groups := "", core.LangfuseDefaultLimit, map[string]bool{}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > core.LangfuseMaxLimit {
			msg = "limit must be from 1 to 100"
		}
		limit = n
	}
	for f := range strings.SplitSeq(q.Get("fields"), ",") {
		switch f = strings.TrimSpace(f); f {
		case "":
		case "details", "subject", "annotation":
			groups[f] = true
		default:
			msg = cmp.Or(msg, "fields takes details, subject and annotation")
		}
	}
	lists := map[string][]string{}
	for _, name := range []string{"id", "name", "source", "dataType", "environment", "authorUserId", "traceId", "sessionId",
		"observationId", "experimentId", "value"} {
		var m string
		lists[name], m = v3List(q, name, name == "source" || name == "dataType")
		msg = cmp.Or(msg, m)
	}
	kind, m := scoreTarget(q, []string{"traceId", "sessionId", "experimentId"},
		"set traceId, sessionId or experimentId: bobr reads scores by their target", "traceId, sessionId and experimentId cannot be combined")
	types, bounds := lists["dataType"], [2]float64{math.Inf(-1), math.Inf(1)}
	switch {
	case msg != "":
	case len(lists["observationId"]) > 0 && len(lists["traceId"]) == 0:
		msg = "observationId needs traceId"
	case m != "":
		msg = m
	case len(lists["value"]) > 0 && (len(types) != 1 || !slices.Contains([]string{"NUMERIC", "BOOLEAN", "CATEGORICAL"}, types[0])):
		msg = "value needs one dataType: NUMERIC, BOOLEAN or CATEGORICAL"
	case (q.Get("valueMin") != "" || q.Get("valueMax") != "") && (len(types) != 1 || types[0] != "NUMERIC"):
		msg = "valueMin and valueMax need dataType NUMERIC"
	}
	for i, name := range []string{"valueMin", "valueMax"} {
		if v := q.Get(name); msg == "" && v != "" {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsNaN(f) {
				msg = name + " must be a number"
			}
			bounds[i] = f
		}
	}
	nums := []float64{}
	for _, v := range lists["value"] {
		f, err := strconv.ParseFloat(v, 64)
		switch {
		case msg != "":
		case types[0] == "NUMERIC" && (err != nil || math.IsNaN(f) || math.IsInf(f, 0)):
			msg = "value must hold numbers for NUMERIC"
		case types[0] == "BOOLEAN" && v != "true" && v != "false":
			msg = "value must hold true or false for BOOLEAN"
		}
		nums = append(nums, f)
	}
	var from, to time.Time
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"fromTimestamp", &from}, {"toTimestamp", &to}} {
		if v := q.Get(p.name); msg == "" && v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				msg = p.name + " must be an ISO 8601 date-time"
			}
			*p.dst = t
		}
	}
	if msg == "" && !from.IsZero() && !to.IsZero() && !from.Before(to) {
		msg = "fromTimestamp must be before toTimestamp" // task 77's rule
	}
	var after langfuse.ScoreCursor
	var afterAt time.Time
	if v := q.Get("cursor"); msg == "" && v != "" {
		var err error
		if langfuse.DecodeCursor(v, &after) != nil {
			msg = "cursor is not one this list gave"
		} else if afterAt, err = time.Parse(time.RFC3339Nano, after.At); err != nil || after.ID == "" {
			msg = "cursor is not one this list gave"
		}
	}
	if msg != "" {
		langfuseBad(w, msg)
		return
	}
	data, meta := []map[string]any{}, map[string]any{"limit": limit}
	if q.Get("configId") == "" && q.Get("queueId") == "" { // bobr's scores have neither
		list, err := a.readScores(ctx, project, kind, lists[kind])
		if err != nil {
			a.langfuseStoreError(w, err)
			return
		}
		in := func(name string, v any) bool {
			s, _ := v.(string)
			return len(lists[name]) == 0 || slices.Contains(lists[name], s)
		}
		var last core.Score
		for _, sr := range list {
			s := sr.s
			v, ok := langfuse.ScoreV3Of(sr.l, s, sr.tr, groups, project)
			obsID := ""
			if sr.l != nil {
				obsID = langfuse.ObservationIDOf(sr.l, s)
			}
			num, isNum := v["value"].(float64) // NUMERIC; a CATEGORICAL value is its choice
			if !ok || !in("id", s.ID) || !in("name", s.Name) || !in("source", v["source"]) || !in("dataType", v["dataType"]) ||
				!in("environment", v["environment"]) || !in("authorUserId", s.Labeler) || !in("observationId", obsID) ||
				len(nums) > 0 && (isNum && !slices.Contains(nums, num) || !isNum && !in("value", v["value"])) ||
				isNum && (num < bounds[0] || num > bounds[1]) ||
				!from.IsZero() && s.CreatedAt.Before(from) || !to.IsZero() && !s.CreatedAt.Before(to) ||
				!afterAt.IsZero() && cmp.Or(s.CreatedAt.Compare(afterAt), strings.Compare(s.ID, after.ID)) >= 0 {
				continue
			}
			if len(data) == limit { // one more passes: the page ends with a cursor after its last score
				meta["cursor"] = langfuse.EncodeCursor(langfuse.ScoreCursor{At: last.CreatedAt.Format(time.RFC3339Nano), ID: last.ID})
				break
			}
			data, last = append(data, v), s
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data, "meta": meta})
}
