// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Langfuse's current reads (observability task 78): v2 observations with field groups and cursors, the score lists
// and v3 scores. Shapes from the same commit as reads.go; testdata/shapes_current.json keeps them for the tests.

// V2Groups are the field groups of v2 observations.
var V2Groups = []string{"core", "basic", "time", "io", "metadata", "model", "usage", "prompt", "metrics", "trace_context"}

const (
	v2MetadataChars = 200 // characters of a metadata string v2 answers, unless its key is expanded
	v2MaxConditions = 50  // conditions in one v2 filter
)

// words joins list as "a, b and c", with conj in place of and.
func words(list []string, conj string) string {
	return strings.Join(list[:len(list)-1], ", ") + " " + conj + " " + list[len(list)-1]
}

// ParseV2Fields reads fields: "" is core,basic; an empty item is skipped; an unknown group is an error naming
// V2Groups.
func ParseV2Fields(s string) (map[string]bool, error) {
	if strings.TrimSpace(s) == "" {
		return map[string]bool{"core": true, "basic": true}, nil
	}
	groups := map[string]bool{}
	for g := range strings.SplitSeq(s, ",") {
		if g = strings.TrimSpace(g); g == "" {
			continue
		} else if !slices.Contains(V2Groups, g) {
			return nil, core.Errorf(core.ErrInvalid, "fields takes %s", words(V2Groups, "and"))
		}
		groups[g] = true
	}
	return groups, nil
}

// rawText answers a side as v2 does, raw text: a JSON string is that string, null is nil, any other value its JSON.
func rawText(m json.RawMessage) any {
	if len(m) == 0 || string(m) == "null" {
		return nil
	}
	var s string
	if m[0] == '"' && json.Unmarshal(m, &s) == nil {
		return s
	}
	return string(m)
}

// V2Of answers one observation as Langfuse's v2 shape, holding only the groups asked. tr is the observation's trace
// summary; expand holds the metadata keys answered in full. A sensitive trace answers no text, metadata or status.
func V2Of(o Observation, tr core.TraceSummary, groups map[string]bool, expand map[string]bool, project string) map[string]any {
	out := map[string]any{"id": o.ID, "traceId": o.TraceID, "startTime": o.StartTime, "endTime": o.EndTime, "projectId": project,
		"parentObservationId": o.ParentObservationID, "type": o.Type, "modelId": nil, "inputPrice": nil, "outputPrice": nil, "totalPrice": nil}
	status, in, output, meta := o.StatusMessage, rawText(o.Input), rawText(o.Output), o.Metadata
	if tr.Sensitive {
		status, in, output, meta = nil, nil, nil, nil
	}
	if groups["basic"] {
		out["isRootObservation"], out["name"], out["level"], out["statusMessage"] = o.ParentObservationID == nil, o.Name, o.Level, status
		out["version"], out["environment"], out["bookmarked"], out["public"] = o.Version, o.Environment, false, false
		out["userId"], out["sessionId"] = str(tr.UserID), str(tr.SessionID)
	}
	if groups["time"] {
		updated := o.StartTime // bobr keeps no write times for an observation
		if o.EndTime != nil {
			updated = *o.EndTime
		}
		out["completionStartTime"], out["createdAt"], out["updatedAt"] = o.CompletionStartTime, o.StartTime, updated
	}
	if groups["io"] {
		out["input"], out["output"] = in, output
	}
	if groups["metadata"] && meta != nil {
		m := make(map[string]any, len(meta))
		for k, v := range meta {
			if s, ok := v.(string); ok && !expand[k] && utf8.RuneCountInString(s) > v2MetadataChars {
				v = string([]rune(s)[:v2MetadataChars])
			}
			m[k] = v
		}
		out["metadata"] = m
	}
	if groups["model"] {
		out["model"], out["internalModelId"], out["modelParameters"] = o.Model, nil, nil
	}
	if groups["usage"] {
		out["usageDetails"], out["costDetails"], out["totalCost"], out["usagePricingTierName"] = o.UsageDetails, o.CostDetails, o.CalculatedTotalCost, nil
	}
	if groups["prompt"] {
		out["promptId"], out["promptName"], out["promptVersion"] = nil, o.PromptName, o.PromptVersion
	}
	if groups["metrics"] {
		out["latency"], out["timeToFirstToken"] = o.Latency, o.TimeToFirstToken
	}
	if groups["trace_context"] {
		out["traceName"], out["tags"], out["release"] = str(tr.Name), append([]string{}, tr.Tags...), str(tr.Release)
	}
	return out
}

// ObsCursor is where a v2 observation list stopped.
type ObsCursor struct {
	List  string `json:"c,omitempty"` // the ListTraces cursor of the page being read; "" for the first
	Trace int    `json:"t"`           // the next trace's index in that page
	Obs   int    `json:"o"`           // the next observation's index in that trace
}

// ScoreCursor is the last score of a v3 page.
type ScoreCursor struct {
	At string `json:"t"`  // the last score's created_at, RFC 3339 with nanoseconds
	ID string `json:"id"` // its id
}

// EncodeCursor answers v as a cursor: base64url, no padding, of its JSON.
func EncodeCursor(v any) string {
	b, _ := json.Marshal(v) // the cursors always marshal
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeCursor reads a cursor EncodeCursor wrote into v, a pointer to a cursor struct.
func DecodeCursor(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) == 0 || b[0] != '{' || json.Unmarshal(b, v) != nil {
		return core.Errorf(core.ErrInvalid, "cursor is not one this list gave")
	}
	return nil
}

// scoreBase is what a score is read against: l, else a trace of only tr, else of only the score's trace id. A trace
// with no summary (not stored yet) counts as sensitive: its scores answer no comment until the summary says.
func scoreBase(l *Loaded, s core.Score, tr *core.TraceSummary) *Loaded {
	switch {
	case l != nil:
		return l
	case tr != nil:
		return &Loaded{Sum: *tr}
	}
	return &Loaded{Sum: core.TraceSummary{TraceID: s.TraceID, Sensitive: s.TraceID != ""}}
}

// ScoreV2Of answers one score in GetScoresResponseData's shape: task 77's ScoreV1 fields with traceId, sessionId and
// datasetRunId (run_id) each null when "", and, when tr is not nil and withTrace, trace {userId, tags, environment,
// sessionId}, each omitted when empty. false: left out (77's rule).
func ScoreV2Of(l *Loaded, s core.Score, tr *core.TraceSummary, withTrace bool) (map[string]any, bool) {
	v, ok := ScoreV1Of(scoreBase(l, s, tr), s)
	if !ok {
		return nil, false
	}
	out := map[string]any{"id": v.ID, "traceId": str(v.TraceID), "sessionId": str(s.SessionID), "observationId": v.ObservationID,
		"datasetRunId": str(s.RunID), "name": v.Name, "source": v.Source, "timestamp": v.Timestamp, "createdAt": v.CreatedAt,
		"updatedAt": v.UpdatedAt, "authorUserId": v.AuthorUserID, "comment": v.Comment, "metadata": v.Metadata, "configId": nil,
		"queueId": nil, "environment": v.Environment, "dataType": v.DataType, "value": *v.Value}
	if v.StringValue != nil {
		out["stringValue"] = *v.StringValue
	}
	if withTrace && tr != nil {
		t := map[string]any{}
		for k, x := range map[string]string{"userId": tr.UserID, "environment": tr.Environment, "sessionId": tr.SessionID} {
			if x != "" {
				t[k] = x
			}
		}
		if len(tr.Tags) > 0 {
			t["tags"] = tr.Tags
		}
		out["trace"] = t
	}
	return out, true
}

// ScoreV3Of answers one score in ScoreV3's shape with the groups asked. The value is a number for NUMERIC and the
// choice (a string) for CATEGORICAL.
func ScoreV3Of(l *Loaded, s core.Score, tr *core.TraceSummary, groups map[string]bool, project string) (map[string]any, bool) {
	v, ok := ScoreV1Of(scoreBase(l, s, tr), s)
	if !ok {
		return nil, false
	}
	out := map[string]any{"id": v.ID, "projectId": project, "name": v.Name, "dataType": v.DataType, "value": *v.Value,
		"source": v.Source, "timestamp": v.Timestamp, "environment": v.Environment, "createdAt": v.CreatedAt, "updatedAt": v.UpdatedAt}
	if v.StringValue != nil {
		out["value"] = *v.StringValue
	}
	if groups["details"] {
		out["comment"], out["configId"], out["metadata"] = v.Comment, nil, v.Metadata
	}
	if groups["annotation"] {
		out["authorUserId"], out["queueId"] = v.AuthorUserID, nil
	}
	if sub := Subject(l, s); groups["subject"] && sub != nil {
		out["subject"] = sub
	}
	return out, true
}

// Subject answers a score's v3 subject, the first that holds:
//
//	SpanID set: {kind: observation, id: SpanID, traceId};
//	CallID that ObservationIDOf maps in l: {kind: observation, id, traceId};
//	TraceID: {kind: trace, id}; SessionID: {kind: session, id}; RunID: {kind: experiment, id: RunID};
//	else, read through trace l (a score on one of its calls): {kind: trace, id}.
//
// nil when none holds. l is nil when the score was not read through a trace.
func Subject(l *Loaded, s core.Score) map[string]any {
	trace := s.TraceID
	if trace == "" && l != nil {
		trace = l.Sum.TraceID
	}
	obs := func(id string) map[string]any {
		m := map[string]any{"kind": "observation", "id": id}
		if trace != "" {
			m["traceId"] = trace
		}
		return m
	}
	switch {
	case s.SpanID != "":
		return obs(s.SpanID)
	case l != nil && s.CallID != "" && ObservationIDOf(l, s) != "":
		return obs(ObservationIDOf(l, s))
	case s.TraceID != "":
		return map[string]any{"kind": "trace", "id": s.TraceID}
	case s.SessionID != "":
		return map[string]any{"kind": "session", "id": s.SessionID}
	case s.RunID != "":
		return map[string]any{"kind": "experiment", "id": s.RunID}
	case trace != "":
		return map[string]any{"kind": "trace", "id": trace}
	}
	return nil
}

// Condition is one condition of v2 observations' filter.
type Condition struct {
	Type     string    `json:"type"` // Langfuse's value type; the column decides here
	Column   string    `json:"column"`
	Operator string    `json:"operator"`
	Value    any       `json:"value"`
	Key      string    `json:"key"` // metadata's key
	At       time.Time `json:"-"`   // startTime's value, parsed
}

// conditionColumns are the columns filter takes, and conditionOps the operators each takes.
var (
	conditionColumns = []string{"startTime", "name", "type", "level", "traceId", "userId", "sessionId", "environment", "metadata", "input", "output"}
	conditionOps     = map[string][]string{"startTime": {">", ">=", "<", "<="}, "input": {"matches"}, "output": {"matches"}}
)

// ParseConditions reads filter, a JSON list of conditions. Errors wrap core.ErrInvalid and name what is supported.
func ParseConditions(s string) ([]Condition, error) {
	var list []Condition
	if t := strings.TrimSpace(s); !strings.HasPrefix(t, "[") || json.Unmarshal([]byte(t), &list) != nil {
		return nil, core.Errorf(core.ErrInvalid, "filter must be a JSON list of conditions")
	}
	if len(list) > v2MaxConditions {
		return nil, core.Errorf(core.ErrInvalid, "filter takes at most %d conditions", v2MaxConditions)
	}
	for i := range list {
		c := &list[i]
		ops, ok := conditionOps[c.Column]
		if !ok {
			ops = []string{"="}
		}
		text, isText := c.Value.(string)
		switch {
		case !slices.Contains(conditionColumns, c.Column):
			return nil, core.Errorf(core.ErrInvalid, "filter column %s is not supported: use %s", c.Column, words(conditionColumns, "or"))
		case !slices.Contains(ops, c.Operator):
			return nil, core.Errorf(core.ErrInvalid, "filter column %s takes %s", c.Column, strings.Join(ops, ", "))
		case c.Column == "metadata" && c.Key == "":
			return nil, core.Errorf(core.ErrInvalid, "filter column metadata needs a key")
		case c.Column == "startTime":
			at, err := time.Parse(time.RFC3339Nano, text)
			if !isText || err != nil {
				return nil, core.Errorf(core.ErrInvalid, "filter column startTime needs a date-time value")
			}
			c.At = at
		case !isText:
			return nil, core.Errorf(core.ErrInvalid, "filter column %s needs a string value", c.Column)
		}
	}
	return list, nil
}

// Holds reports whether observation o of trace l, which starts at start (o.StartTime parsed once for every
// condition), passes c. matches are the trace's text matches, for input and output; metadata never matches on a
// sensitive trace.
func (c Condition) Holds(l *Loaded, o Observation, start time.Time, matches []core.TraceTextMatch) bool {
	v, _ := c.Value.(string)
	switch c.Column {
	case "startTime":
		switch c.Operator {
		case ">":
			return start.After(c.At)
		case ">=":
			return !start.Before(c.At)
		case "<":
			return start.Before(c.At)
		}
		return !start.After(c.At)
	case "name":
		return o.Name != nil && *o.Name == v
	case "type":
		return o.Type == strings.ToUpper(v)
	case "level":
		return o.Level == v
	case "traceId":
		return l.Sum.TraceID == v
	case "userId":
		return l.Sum.UserID == v
	case "sessionId":
		return l.Sum.SessionID == v
	case "environment":
		return o.Environment == v
	case "metadata":
		s, ok := o.Metadata[c.Key].(string)
		return ok && !l.Sum.Sensitive && s == v
	}
	return textHit(l, matches, o.ID, c.Column)
}

// textHit reports whether matches hold one of side for observation id of l: a span's own text (span_id), a row the
// span names, or a call node's call (call_id).
func textHit(l *Loaded, matches []core.TraceTextMatch, id, side string) bool {
	calls := map[string]bool{}
	for _, r := range l.SpanRows[id] {
		calls[strings.ToLower(r.CallID)] = true
	}
	for _, n := range l.Nodes {
		if n.NodeID == id {
			calls[strings.ToLower(n.CallID)] = true
		}
	}
	return slices.ContainsFunc(matches, func(m core.TraceTextMatch) bool {
		return m.Side == side && (m.SpanID != "" && m.SpanID == id || m.CallID != "" && calls[strings.ToLower(m.CallID)])
	})
}
