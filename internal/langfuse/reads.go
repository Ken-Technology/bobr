// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Langfuse's v1 public reads of traces, observations, sessions and scores (observability task 77): the answers'
// shapes and bobr's data mapped to them. Field names and types are Langfuse's (fern/apis/server/definition/ at
// commit 4ca201226d3c4de3614588cd1337ae178f63e74b, MIT); testdata/shapes_v1.json keeps them for the tests.

// Meta is v1's page meta, MetaResponse.
type Meta struct {
	Page       int   `json:"page"`
	Limit      int   `json:"limit"`
	TotalItems int64 `json:"totalItems"`
	TotalPages int64 `json:"totalPages"`
}

// Usage is an observation's token counts.
type Usage struct {
	Input     int64    `json:"input"`
	Output    int64    `json:"output"`
	Total     int64    `json:"total"`
	Unit      *string  `json:"unit"`
	TotalCost *float64 `json:"totalCost,omitempty"`
}

// Trace is Trace, TraceWithDetails and TraceWithFullDetails: Observations and Scores are ids in a list and the
// full objects on one trace.
type Trace struct {
	ID           string            `json:"id"`
	Timestamp    string            `json:"timestamp"`
	CreatedAt    string            `json:"createdAt"`
	UpdatedAt    string            `json:"updatedAt"`
	Name         *string           `json:"name"`
	UserID       *string           `json:"userId"`
	SessionID    *string           `json:"sessionId"`
	Release      *string           `json:"release"`
	Version      *string           `json:"version"`
	ExternalID   *string           `json:"externalId"`
	Input        json.RawMessage   `json:"input,omitempty"` // present (maybe null) only when IOAsked
	Output       json.RawMessage   `json:"output,omitempty"`
	IOAsked      bool              `json:"-"`
	Metadata     map[string]string `json:"metadata,omitempty"` // omitted on a sensitive trace
	Tags         []string          `json:"tags"`
	Public       bool              `json:"public"`
	Bookmarked   bool              `json:"bookmarked"`
	Environment  string            `json:"environment"`
	ProjectID    string            `json:"projectId"`
	HTMLPath     string            `json:"htmlPath,omitempty"` // "" only on a session's traces: Trace has no htmlPath
	Latency      *float64          `json:"latency,omitempty"`  // omitted when metrics is not asked
	TotalCost    *float64          `json:"totalCost,omitempty"`
	Observations any               `json:"observations,omitempty"` // []string, []Observation, or omitted
	Scores       any               `json:"scores,omitempty"`       // []string, []ScoreV1, or omitted
}

// MarshalJSON writes input and output as null when io was asked and they are not set.
func (t Trace) MarshalJSON() ([]byte, error) {
	type plain Trace
	if t.IOAsked {
		t.Input, t.Output = orNull(t.Input), orNull(t.Output)
	}
	return json.Marshal(plain(t))
}

// Observation is ObservationsView with the fields Langfuse's answers hold beyond its definition.
type Observation struct {
	ID                   string             `json:"id"`
	TraceID              *string            `json:"traceId"`
	Type                 string             `json:"type"`
	Name                 *string            `json:"name"`
	StartTime            string             `json:"startTime"`
	EndTime              *string            `json:"endTime"`
	CompletionStartTime  *string            `json:"completionStartTime"`
	Model                *string            `json:"model"`
	ModelParameters      json.RawMessage    `json:"modelParameters"`
	Input                json.RawMessage    `json:"input"`
	Version              *string            `json:"version"`
	Metadata             map[string]any     `json:"metadata,omitempty"` // omitted when sensitive
	Output               json.RawMessage    `json:"output"`
	Usage                Usage              `json:"usage"`
	Level                string             `json:"level"`
	StatusMessage        *string            `json:"statusMessage"`
	ParentObservationID  *string            `json:"parentObservationId"`
	PromptID             *string            `json:"promptId"`
	UsageDetails         map[string]int64   `json:"usageDetails"`
	CostDetails          map[string]float64 `json:"costDetails"`
	Environment          string             `json:"environment"`
	PromptName           *string            `json:"promptName"`
	PromptVersion        *int64             `json:"promptVersion"`
	ModelID              *string            `json:"modelId"`
	InputPrice           *float64           `json:"inputPrice"`
	OutputPrice          *float64           `json:"outputPrice"`
	TotalPrice           *float64           `json:"totalPrice"`
	CalculatedInputCost  *float64           `json:"calculatedInputCost"`
	CalculatedOutputCost *float64           `json:"calculatedOutputCost"`
	CalculatedTotalCost  *float64           `json:"calculatedTotalCost"`
	Latency              *float64           `json:"latency"`
	TimeToFirstToken     *float64           `json:"timeToFirstToken"`
	PromptTokens         int64              `json:"promptTokens"`
	CompletionTokens     int64              `json:"completionTokens"`
	TotalTokens          int64              `json:"totalTokens"`
	Unit                 *string            `json:"unit"`
	UsagePricingTierName *string            `json:"usagePricingTierName"`
	UsagePricingTierID   *string            `json:"usagePricingTierId"`
}

// ScoreV1 is one score of a trace answer: NUMERIC or CATEGORICAL.
type ScoreV1 struct {
	ID            string         `json:"id"`
	TraceID       string         `json:"traceId"`
	Name          string         `json:"name"`
	Source        string         `json:"source"`
	ObservationID *string        `json:"observationId"`
	Timestamp     string         `json:"timestamp"`
	CreatedAt     string         `json:"createdAt"`
	UpdatedAt     string         `json:"updatedAt"`
	AuthorUserID  *string        `json:"authorUserId"`
	Comment       *string        `json:"comment"`
	Metadata      map[string]any `json:"metadata"`
	ConfigID      *string        `json:"configId"`
	QueueID       *string        `json:"queueId"`
	Environment   string         `json:"environment"`
	DataType      string         `json:"dataType"`
	Value         *float64       `json:"value,omitempty"`       // omitted for TEXT
	StringValue   *string        `json:"stringValue,omitempty"` // omitted for NUMERIC
}

// Session is one session of the session list.
type Session struct {
	ID          string `json:"id"`
	CreatedAt   string `json:"createdAt"`
	ProjectID   string `json:"projectId"`
	Environment string `json:"environment"`
}

// SessionWithTraces is one session with its traces.
type SessionWithTraces struct {
	Session
	Traces []Trace `json:"traces"`
}

// Fields are the trace list's field groups beyond core, which is always on.
type Fields struct{ IO, Scores, Observations, Metrics bool }

// AllFields asks every group.
var AllFields = Fields{IO: true, Scores: true, Observations: true, Metrics: true}

// Loaded is one trace as the API read it: task 47's pieces.
type Loaded struct {
	Sum       core.TraceSummary
	Spans     []core.SpanRecord         // traces.Ordered's order, cut at max_spans_per_trace
	SpanRows  map[string][]core.CallRow // rows a span names, by span id
	Nodes     []traces.CallNode
	Scores    []core.Score         // when read
	RowStarts map[string]time.Time // each ledger row's start, by row id: a node's last attempt counts its TTFT from it
}

var null = json.RawMessage("null")

func orNull(m json.RawMessage) json.RawMessage {
	if len(m) == 0 {
		return null
	}
	return m
}

// MetaFor answers v1's meta: totalPages is ceil(total / limit), 0 when total is 0.
func MetaFor(page, limit int, total int64) Meta {
	return Meta{Page: page, Limit: limit, TotalItems: total, TotalPages: (total + int64(limit) - 1) / int64(limit)}
}

// Env answers a stored environment as Langfuse shows it: "" is "default".
func Env(e string) string {
	if e == "" {
		return "default"
	}
	return e
}

// Upper answers a lowercase type or level in capitals; "" is "DEFAULT".
func Upper(s string) string {
	if s == "" {
		return "DEFAULT"
	}
	return strings.ToUpper(s)
}

// stamp is a time as Langfuse writes it: RFC 3339 with milliseconds, UTC.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z07:00") }

// str is s, or nil when s is "".
func str(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func num(f float64) *float64 { return &f }

// side answers a side's value as JSON: nil is null; a string or the JSON of anything else over LangfuseMaxIOBytes
// is its first LangfuseMaxIOBytes bytes, cut at a rune boundary, as a JSON string.
func side(v any) json.RawMessage {
	text, isText := v.(string)
	if v == nil {
		return null
	}
	if !isText {
		b, err := json.Marshal(v)
		if err != nil {
			return null
		}
		if len(b) <= core.LangfuseMaxIOBytes {
			return b
		}
		text = string(b)
	}
	if len(text) > core.LangfuseMaxIOBytes {
		n := core.LangfuseMaxIOBytes
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n]
	}
	b, _ := json.Marshal(text) // a string always marshals
	return b
}

// SpanSide decodes one side of a span's capture: the JSON object task 44 stores, keyed by attribute names. It drops
// "truncated", and on the output takes out "status_message" (a string) and "exceptions" (the first one's
// "message"), answered as status: status_message when it is a non-empty string, else that message. What remains: no
// key is null; one key is its value; else the object. A side that is not a JSON object is its text as a string.
func SpanSide(raw []byte, output bool) (json.RawMessage, string) {
	if len(raw) == 0 {
		return null, ""
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil || m == nil || d.More() {
		return side(string(raw)), ""
	}
	delete(m, "truncated")
	status := ""
	if output {
		status, _ = m["status_message"].(string)
		if ex, _ := m["exceptions"].([]any); status == "" && len(ex) > 0 {
			first, _ := ex[0].(map[string]any)
			status, _ = first["message"].(string)
		}
		delete(m, "status_message")
		delete(m, "exceptions")
	}
	switch len(m) {
	case 0:
		return null, status
	case 1:
		for _, v := range m {
			return side(v), status
		}
	}
	return side(m), status
}

// CallSide answers a call capture's side (core.Request or core.Response as stored) as JSON, with the same size rule;
// empty is null, and text that is not JSON is a string.
func CallSide(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return null
	}
	if json.Valid(raw) && len(raw) <= core.LangfuseMaxIOBytes {
		return json.RawMessage(raw)
	}
	return side(string(raw))
}

// root answers the trace's root span: the first span when it has no parent.
func root(l *Loaded) *core.SpanRecord {
	if len(l.Spans) > 0 && l.Spans[0].ParentSpanID == "" {
		return &l.Spans[0]
	}
	return nil
}

// TraceOf answers the trace as a list item: ids for observations and scores, each group only when f asks it.
func TraceOf(l *Loaded, project string, f Fields) Trace {
	s := l.Sum
	t := Trace{ID: s.TraceID, Timestamp: stamp(s.StartedAt), CreatedAt: stamp(s.StartedAt), UpdatedAt: stamp(s.UpdatedAt),
		Name: str(s.Name), UserID: str(s.UserID), SessionID: str(s.SessionID), Release: str(s.Release), IOAsked: f.IO,
		Tags: append([]string{}, s.Tags...), Environment: Env(s.Environment), ProjectID: project, HTMLPath: "/#/traces/t/" + s.TraceID}
	if r := root(l); r != nil {
		t.Version = str(r.Version)
	}
	if !s.Sensitive {
		t.Metadata = s.Metadata
	}
	if f.Metrics {
		t.Latency, t.TotalCost = num(float64(s.DurationMS)/1000), num(s.CostUSD)
	}
	if f.Observations {
		ids := make([]string, 0, len(l.Spans)+len(l.Nodes))
		for _, sp := range l.Spans {
			ids = append(ids, sp.SpanID)
		}
		for _, n := range l.Nodes {
			ids = append(ids, n.NodeID)
		}
		t.Observations = ids
	}
	if f.Scores {
		ids := []string{}
		for _, sc := range l.Scores {
			if v, ok := ScoreV1Of(l, sc); ok {
				ids = append(ids, v.ID)
			}
		}
		t.Scores = ids
	}
	return t
}

// tokens are an observation's token and cost sums.
type tokens struct {
	in, cacheRead, cacheWrite, reasoning, out int64
	cost                                      *float64
}

// observation answers the fields every observation of the trace shares, with null text sides.
func observation(l *Loaded, id, parent string, tk tokens, unit *string) Observation {
	o := Observation{ID: id, TraceID: str(l.Sum.TraceID), ParentObservationID: str(parent), Environment: Env(l.Sum.Environment),
		Input: null, Output: null, ModelParameters: null, Unit: unit, CalculatedTotalCost: tk.cost,
		Usage:        Usage{Input: tk.in, Output: tk.out, Total: tk.in + tk.out, Unit: unit, TotalCost: tk.cost},
		UsageDetails: map[string]int64{"input": tk.in, "output": tk.out, "total": tk.in + tk.out}, CostDetails: map[string]float64{},
		PromptTokens: tk.in, CompletionTokens: tk.out, TotalTokens: tk.in + tk.out}
	for k, v := range map[string]int64{"input_cache_read": tk.cacheRead, "input_cache_write": tk.cacheWrite, "output_reasoning": tk.reasoning} {
		if v > 0 {
			o.UsageDetails[k] = v
		}
	}
	if tk.cost != nil {
		o.CostDetails["total"] = *tk.cost
	}
	return o
}

// ObservationFromSpan answers a span as an observation; its usage and cost are its named rows'.
func ObservationFromSpan(l *Loaded, s core.SpanRecord, project string) Observation {
	var tk tokens
	if rows := l.SpanRows[s.SpanID]; len(rows) > 0 {
		for _, r := range rows {
			u := r.Usage
			tk.in, tk.cacheRead, tk.out = tk.in+u.InputTokens, tk.cacheRead+u.CacheReadTokens, tk.out+u.OutputTokens
			tk.cacheWrite, tk.reasoning = tk.cacheWrite+u.CacheWriteTokens+u.CacheWriteLongTokens, tk.reasoning+u.ReasoningTokens
		}
		tk.cost = num(float64(traces.CostNanos(rows)) / 1e9)
	}
	o := observation(l, s.SpanID, s.ParentSpanID, tk, nil)
	end := stamp(s.EndedAt)
	o.Type, o.Name, o.StartTime, o.EndTime, o.Level = Upper(s.Type), str(s.Name), stamp(s.StartedAt), &end, Upper(s.Level)
	o.Model, o.Version, o.Latency = str(s.Model), str(s.Version), num(float64(s.LatencyMS)/1000)
	if !s.Sensitive {
		o.Metadata = make(map[string]any, len(s.Attributes))
		for k, v := range s.Attributes {
			o.Metadata[k] = v
		}
	}
	return o
}

// attempt is one entry of a call node's bobr.attempts.
type attempt struct {
	Vendor      string  `json:"vendor"`
	VendorModel string  `json:"vendor_model"`
	Status      string  `json:"status"`
	ErrorKind   string  `json:"error_kind"`
	CostUSD     float64 `json:"cost_usd"`
}

// ObservationFromNode answers a gateway call node as a GENERATION; its attempts are one observation.
func ObservationFromNode(l *Loaded, n traces.CallNode, project string) Observation {
	unit := "TOKENS"
	o := observation(l, n.NodeID, n.ParentSpanID, tokens{in: n.InputTokens, cacheRead: n.CacheReadTokens,
		cacheWrite: n.CacheWriteTokens, reasoning: n.ReasoningTokens, out: n.OutputTokens, cost: num(n.CostUSD)}, &unit)
	end := stamp(n.StartedAt.Add(time.Duration(n.LatencyMS) * time.Millisecond))
	o.Type, o.Name, o.StartTime, o.EndTime, o.Level = "GENERATION", str(n.Operation), stamp(n.StartedAt), &end, "DEFAULT"
	o.Latency = num(float64(n.LatencyMS) / 1000)
	if n.TTFTMS > 0 { // the last attempt's TTFT, from that attempt's start; null when it is not known
		start, ok := n.StartedAt, len(n.Attempts) <= 1
		if k := len(n.Attempts); k > 1 {
			start, ok = l.RowStarts[n.Attempts[k-1].RowID]
		}
		if ok {
			o.CompletionStartTime = str(stamp(start.Add(time.Duration(n.TTFTMS) * time.Millisecond)))
		}
		o.TimeToFirstToken = num(float64(n.TTFTMS) / 1000)
	}
	if n.Status != "ok" {
		o.Level = "ERROR"
	}
	if k := len(n.Attempts); k > 0 {
		last := n.Attempts[k-1]
		o.Model = str(last.VendorModel)
		if !n.Sensitive {
			o.StatusMessage = str(last.ErrorKind)
		}
	}
	if i := strings.LastIndex(n.Prompt, "@"); i > 0 { // name@version
		o.PromptName = str(n.Prompt[:i])
		if ver, err := strconv.ParseInt(n.Prompt[i+1:], 10, 64); err == nil {
			o.PromptVersion = &ver
		}
	}
	if !n.Sensitive {
		list := make([]attempt, len(n.Attempts))
		for i, a := range n.Attempts {
			list[i] = attempt{Vendor: a.Vendor, VendorModel: a.VendorModel, Status: a.Status, ErrorKind: a.ErrorKind, CostUSD: a.CostUSD}
		}
		o.Metadata = map[string]any{"bobr.call_id": n.CallID, "bobr.fell_back": n.FellBack, "bobr.cache_status": n.CacheStatus,
			"bobr.attempts": list}
	}
	return o
}

// Observations answers the trace's observations: spans in order, then call nodes in order.
func Observations(l *Loaded, project string) []Observation {
	out := make([]Observation, 0, len(l.Spans)+len(l.Nodes))
	for _, s := range l.Spans {
		out = append(out, ObservationFromSpan(l, s, project))
	}
	for _, n := range l.Nodes {
		out = append(out, ObservationFromNode(l, n, project))
	}
	return out
}

// scoreSources maps bobr's score sources to Langfuse's.
var scoreSources = map[string]string{core.ScoreSourceHuman: "ANNOTATION", core.ScoreSourceJudge: "EVAL",
	core.ScoreSourceCode: "EVAL", core.ScoreSourceFeedback: "API", core.ScoreSourceImported: "API"}

// ScoreV1Of answers a score of the trace as Langfuse's; false leaves it out: not scored, or neither a choice nor a value.
func ScoreV1Of(l *Loaded, s core.Score) (ScoreV1, bool) {
	if s.State != core.StateScored || s.Choice == "" && s.Value == nil {
		return ScoreV1{}, false
	}
	at := stamp(s.CreatedAt)
	v := ScoreV1{ID: s.ID, TraceID: l.Sum.TraceID, Name: s.Name, Source: scoreSources[s.Source], ObservationID: str(ObservationIDOf(l, s)),
		Timestamp: at, CreatedAt: at, UpdatedAt: at, AuthorUserID: str(s.Labeler), Metadata: map[string]any{},
		Environment: Env(l.Sum.Environment), DataType: "NUMERIC"}
	if v.Source == "" {
		v.Source = "API"
	}
	if !l.Sum.Sensitive {
		v.Comment = str(s.Comment)
	}
	for k, x := range map[string]string{"criterion": s.Criterion, "rubric": s.Rubric, "judge": s.Judge} {
		if x != "" {
			v.Metadata[k] = x
		}
	}
	if s.JudgeVersion > 0 {
		v.Metadata["judge_version"] = s.JudgeVersion
	}
	value := 0.0
	if s.Value != nil {
		value = *s.Value
	}
	v.Value = &value
	if s.Choice != "" {
		v.DataType, v.StringValue = "CATEGORICAL", str(s.Choice)
	}
	return v, true
}

// ObservationIDOf answers the observation a score is on: its span; else, for a call id, the span whose named rows
// hold that call, or the call node; "" when the score is on the trace.
func ObservationIDOf(l *Loaded, s core.Score) string {
	if s.SpanID != "" {
		return s.SpanID
	}
	if s.CallID == "" {
		return ""
	}
	for _, sp := range l.Spans {
		for _, r := range l.SpanRows[sp.SpanID] {
			if strings.EqualFold(r.CallID, s.CallID) {
				return sp.SpanID
			}
		}
	}
	for _, n := range l.Nodes {
		if strings.EqualFold(n.CallID, s.CallID) {
			return n.NodeID
		}
	}
	return ""
}

// SessionOf answers a session of the list; env is its first trace's environment as Env shows it.
func SessionOf(s core.SessionSummary, env, project string) Session {
	return Session{ID: s.SessionID, CreatedAt: stamp(s.FirstAt), ProjectID: project, Environment: env}
}
