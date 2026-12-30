// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The agent trace store's shared types: the settings block observability.traces, the span row and its
// vocabulary, the trace, session and user summaries, comments, media, deletions, the trace filter's keys, and
// the traces and spans grains of the analytics catalog. Text never sits in a column: it is a sealed capture
// under the span's id.

// TraceSettings is observability.traces in the project's settings: how the trace store keeps spans.
type TraceSettings struct {
	Disabled         bool     `json:"disabled,omitempty"`            // keep no spans; ingest works as tasks 08 to 10 built it
	KeepDays         int      `json:"keep_days,omitempty"`           // 1 to 3650; 0 means 90
	Sample           *float64 `json:"sample,omitempty"`              // 0 to 1; nil means 1 (a pointer, so 0 is a real rate)
	MaxSpansPerTrace int      `json:"max_spans_per_trace,omitempty"` // 1 to 100000; 0 means 10000
	// SearchText indexes the words of span and call text for the trace list's text, input and output keys; false
	// by default.
	SearchText bool `json:"search_text,omitempty"`
	// KeepAttributes extends the attributes a span keeps while capture is off for it, beside the built-in list:
	// each entry an exact attribute name, or a prefix ending in ".". It has no effect while capture is on.
	KeepAttributes []string `json:"keep_attributes,omitempty"`
}

// The trace settings' defaults and limits.
const (
	DefaultTraceKeepDays    = 90
	DefaultMaxSpansPerTrace = 10000
	MaxKeepAttributes       = 200 // entries of keep_attributes
	MaxKeepAttributeBytes   = 256 // bytes of one entry
)

// EffectiveTraces answers the trace settings with every default filled in. nil settings give the defaults.
func EffectiveTraces(o *ObservabilitySettings) TraceSettings {
	var t TraceSettings
	if o != nil && o.Traces != nil {
		t = *o.Traces
	}
	if t.KeepDays == 0 {
		t.KeepDays = DefaultTraceKeepDays
	}
	if t.MaxSpansPerTrace == 0 {
		t.MaxSpansPerTrace = DefaultMaxSpansPerTrace
	}
	sample := 1.0
	if t.Sample != nil {
		sample = *t.Sample
	}
	t.Sample = &sample // a copy, so o is never changed through it
	return t
}

func (t *TraceSettings) validate(p *problems) {
	if t.KeepDays != 0 && (t.KeepDays < 1 || t.KeepDays > 3650) {
		p.add("observability.traces.keep_days", "must be from 1 to 3650 (0 or absent means 90), got %d", t.KeepDays)
	}
	if v := t.Sample; v != nil && !(*v >= 0 && *v <= 1) { // written so NaN fails
		p.add("observability.traces.sample", "must be from 0 to 1 (absent means 1), got %v", *v)
	}
	if t.MaxSpansPerTrace != 0 && (t.MaxSpansPerTrace < 1 || t.MaxSpansPerTrace > 100000) {
		p.add("observability.traces.max_spans_per_trace", "must be from 1 to 100000 (0 or absent means 10000), got %d", t.MaxSpansPerTrace)
	}
	if len(t.KeepAttributes) > MaxKeepAttributes {
		p.add("observability.traces.keep_attributes", "holds at most %d entries, got %d", MaxKeepAttributes, len(t.KeepAttributes))
	}
	seen := map[string]bool{}
	for i, a := range t.KeepAttributes {
		field := fmt.Sprintf("observability.traces.keep_attributes[%d]", i)
		switch {
		case a == "" || len(a) > MaxKeepAttributeBytes:
			p.add(field, "must be 1 to %d bytes, got %d", MaxKeepAttributeBytes, len(a))
		case strings.ContainsFunc(a, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) || !utf8.ValidString(a):
			p.add(field, "must hold no spaces or control characters, got %q", a)
		case strings.Contains(a, "*"):
			p.add(field, "takes an exact attribute name or a prefix ending in \".\", not a wildcard, got %q", a)
		case strings.HasPrefix(a, "."):
			p.add(field, "must not start with \".\", got %q", a)
		case seen[a]:
			p.add(field, "%q is listed twice", a)
		}
		seen[a] = true
	}
}

// Span types: what a span does in an agent's run.
const (
	SpanTypeSpan       = "span"
	SpanTypeGeneration = "generation"
	SpanTypeEmbedding  = "embedding"
	SpanTypeAgent      = "agent"
	SpanTypeTool       = "tool"
	SpanTypeRetriever  = "retriever"
	SpanTypeChain      = "chain"
	SpanTypeEvaluator  = "evaluator"
	SpanTypeGuardrail  = "guardrail"
	SpanTypeEvent      = "event"
)

// SpanTypes lists the span types.
var SpanTypes = []string{
	"span",
	"generation",
	"embedding",
	"agent",
	"tool",
	"retriever",
	"chain",
	"evaluator",
	"guardrail",
	"event",
}

// SpanKinds are the OTel span kinds 1 to 5; 0 (unspecified) is "internal".
var SpanKinds = []string{
	"internal",
	"server",
	"client",
	"producer",
	"consumer",
}

// Span statuses.
const (
	SpanStatusOK    = "ok"
	SpanStatusError = "error"
	SpanStatusUnset = "unset"
)

// SpanStatuses lists the span statuses.
var SpanStatuses = []string{
	"ok",
	"error",
	"unset",
}

// Span levels.
const (
	SpanLevelDebug   = "debug"
	SpanLevelDefault = "default"
	SpanLevelWarning = "warning"
	SpanLevelError   = "error"
)

// SpanLevels lists the span levels.
var SpanLevels = []string{
	"debug",
	"default",
	"warning",
	"error",
}

// SpanRecord is one span an app sent, as the trace store keeps it. It never holds text.
type SpanRecord struct {
	ID            string            `json:"id"` // UUIDv7 from the start time and SHA-256(project, trace id, span id); keys the span's text in captures
	Project       string            `json:"-"`
	TraceID       string            `json:"trace_id"`       // 32 lowercase hex
	SpanID        string            `json:"span_id"`        // 16 lowercase hex
	ParentSpanID  string            `json:"parent_span_id"` // "" for a root
	Name          string            `json:"name"`           // at most 256 bytes
	Type          string            `json:"type"`           // one of SpanTypes
	Kind          string            `json:"kind"`           // one of SpanKinds
	StartedAt     time.Time         `json:"started_at"`
	EndedAt       time.Time         `json:"ended_at"`
	LatencyMS     int64             `json:"latency_ms"`
	Status        string            `json:"status"` // one of SpanStatuses
	ErrorType     string            `json:"error_type,omitempty"`
	Level         string            `json:"level"` // one of SpanLevels
	Service       string            `json:"service,omitempty"`
	Operation     string            `json:"operation,omitempty"`
	Tool          string            `json:"tool,omitempty"`
	Agent         string            `json:"agent,omitempty"`
	Model         string            `json:"model,omitempty"`
	CallID        string            `json:"call_id,omitempty"`     // the ledger row's id when the span became one
	ViaGateway    bool              `json:"via_gateway,omitempty"` // the app's own client span around a call to bobr
	TraceName     string            `json:"trace_name,omitempty"`
	UserID        string            `json:"user_id,omitempty"`
	SessionID     string            `json:"session_id,omitempty"`
	Tenant        string            `json:"tenant,omitempty"`
	Environment   string            `json:"environment,omitempty"`
	Release       string            `json:"release,omitempty"`
	Version       string            `json:"version,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	TraceMetadata map[string]string `json:"trace_metadata,omitempty"`
	Attributes    map[string]string `json:"attributes,omitempty"`
	Events        []SpanEvent       `json:"events,omitempty"`
	// DroppedAttributes counts the attributes, trace metadata and event attributes the span did not keep because
	// capture was off for it and their names are not on the capture-off allowlist. Never their names or values.
	DroppedAttributes int `json:"dropped_attributes,omitempty"`
	// CaptureOff is set when capture was off for the span's trace when it was stored: a span of the trace that
	// comes later is stored with capture off too, and a trace summary reads names and metadata only from such spans.
	CaptureOff bool      `json:"-"`
	HasText    bool      `json:"has_text"`
	Sensitive  bool      `json:"sensitive"`
	Caller     string    `json:"caller,omitempty"` // the ingesting key's name
	ReceivedAt time.Time `json:"received_at"`
}

// SpanEvent is one event of a span: its name, time and a short allow-list of attributes.
type SpanEvent struct {
	Name       string            `json:"name"`
	At         time.Time         `json:"at"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// SpanText is a span's text in the stored shape: each side a JSON object keyed by the attribute the
// value came from. Output also holds "status_message" and "exceptions" (SpanException). A side cut to
// fit 1 MiB holds "truncated": true; readers move it to Truncated.
type SpanText struct {
	Input     map[string]any `json:"input,omitempty"`
	Output    map[string]any `json:"output,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
}

// SpanException is one exception event of a span, as its text holds it.
type SpanException struct {
	Type       string    `json:"type,omitempty"`
	Message    string    `json:"message,omitempty"`
	Stacktrace string    `json:"stacktrace,omitempty"`
	Time       time.Time `json:"time"`
}

// TraceSummary is one trace, summed over its spans and ledger rows: a row of traces. Stale is answer-only.
// A trace whose Status is error and whose RootStatus is ok went on after the steps that failed.
type TraceSummary struct {
	Project          string            `json:"-"`
	TraceID          string            `json:"trace_id"`
	Name             string            `json:"name"`
	RootSpanID       string            `json:"root_span_id,omitempty"`
	StartedAt        time.Time         `json:"started_at"`
	EndedAt          time.Time         `json:"ended_at"`
	DurationMS       int64             `json:"duration_ms"`
	Status           string            `json:"status"` // ok or error
	Errors           int64             `json:"errors"`
	Spans            int64             `json:"spans"`
	Calls            int64             `json:"calls"`
	CostUSD          float64           `json:"cost_usd"` // the sum over every ledger row of the trace, never from spans
	InputTokens      int64             `json:"input_tokens"`
	CacheReadTokens  int64             `json:"cache_read_tokens"`
	CacheWriteTokens int64             `json:"cache_write_tokens"`
	ReasoningTokens  int64             `json:"reasoning_tokens"`
	OutputTokens     int64             `json:"output_tokens"`
	UnpricedCalls    int64             `json:"unpriced_calls"`
	UserID           string            `json:"user_id,omitempty"`
	SessionID        string            `json:"session_id,omitempty"`
	Tenant           string            `json:"tenant,omitempty"`
	Environment      string            `json:"environment,omitempty"`
	Release          string            `json:"release,omitempty"`
	Tags             []string          `json:"tags"`       // at most 20
	Metadata         map[string]string `json:"metadata"`   // at most 50 keys, 8 KiB
	Operations       []string          `json:"operations"` // at most 200 each, these six
	Models           []string          `json:"models"`
	Names            []string          `json:"names"`
	Tools            []string          `json:"tools"`
	Agents           []string          `json:"agents"`
	FailedSteps      []string          `json:"failed_steps"`
	RootStatus       string            `json:"root_status,omitempty"`       // ok or error: a top step of the tree failed itself; "" on an older row
	FirstFailedStep  string            `json:"first_failed_step,omitempty"` // the step the trace failed in: the first of its failing steps
	Truncated        bool              `json:"truncated"`                   // spans reached max_spans_per_trace
	Sensitive        bool              `json:"sensitive"`                   // a span or row of the trace is sensitive
	UpdatedAt        time.Time         `json:"updated_at"`
	Stale            bool              `json:"stale,omitempty"` // built on the spot: the summary job has not run yet
	// Matches is answer-only: the indexed text a positive text term matched, at most TextMaxMatches.
	Matches []TraceTextMatch `json:"matches,omitempty"`
}

// TraceFilter selects traces: Where is the parsed trace filter.
type TraceFilter struct {
	Where        []Filter
	Since, Until time.Time // by trace start; zero means open
	Order        string    // "-started_at" (default), "started_at", "-cost_usd", "-duration_ms", "-errors"
	Limit        int       // 1 to 200; 0 means 50
	Cursor       string
}

// ListFilter selects sessions or users.
type ListFilter struct {
	Where        []Filter
	Since, Until time.Time
	Limit        int
	Cursor       string
}

// SessionSummary is one session: the traces and calls that share a session_id.
type SessionSummary struct {
	SessionID string    `json:"session_id"`
	FirstAt   time.Time `json:"first_at"`
	LastAt    time.Time `json:"last_at"`
	Traces    int64     `json:"traces"`
	Calls     int64     `json:"calls"` // calls in the session, in traces or not
	CostUSD   float64   `json:"cost_usd"`
	Errors    int64     `json:"errors"`
	UserID    string    `json:"user_id,omitempty"`
}

// UserSummary is one user id across its traces and sessions.
type UserSummary struct {
	UserID   string    `json:"user_id"`
	Traces   int64     `json:"traces"`
	Sessions int64     `json:"sessions"`
	CostUSD  float64   `json:"cost_usd"`
	Errors   int64     `json:"errors"`
	FirstAt  time.Time `json:"first_at"`
	LastAt   time.Time `json:"last_at"`
}

// TraceComment is a person's comment on a trace, a span of it, or a session. Text is sealed at rest.
type TraceComment struct {
	ID        string    `json:"id"`
	Project   string    `json:"-"`
	TraceID   string    `json:"trace_id,omitempty"`
	SpanID    string    `json:"span_id,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	Author    string    `json:"author"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	Sealed    []byte    `json:"-"`          // the sealed body as the store reads and writes it; never in an answer
	PostedBy  string    `json:"-"`          // the name of the key that posted it, whose comment it is to delete; never in an answer
	CanDelete bool      `json:"can_delete"` // whether the caller of this answer may delete it; never stored
}

// Where a media item came from.
const (
	MediaSourceDataURI = "data_uri"
	MediaSourceUpload  = "upload"
)

// TraceMedia is one media item of a span's text, one copy per project by SHA-256. Its bytes are sealed.
type TraceMedia struct {
	ID          string     `json:"id"`
	Project     string     `json:"-"`
	TraceID     string     `json:"trace_id,omitempty"`
	SpanID      string     `json:"span_id,omitempty"`
	ContentType string     `json:"content_type"`
	Size        int64      `json:"size"`
	SHA256      string     `json:"sha256"` // 64 lowercase hex
	Source      string     `json:"source"` // MediaSourceDataURI or MediaSourceUpload
	CreatedAt   time.Time  `json:"created_at"`
	UploadedAt  *time.Time `json:"uploaded_at,omitempty"`
	ExpiresAt   time.Time  `json:"expires_at"`
}

// TraceDeletion counts what a trace deletion removed (or, in a dry run, would remove).
type TraceDeletion struct {
	Traces   int64 `json:"traces,omitempty"`
	Spans    int64 `json:"spans,omitempty"`
	Comments int64 `json:"comments,omitempty"`
	Media    int64 `json:"media,omitempty"`
	Scores   int64 `json:"scores,omitempty"`
	Captures int64 `json:"captures,omitempty"`
}

// The outcomes ingest counts for the trace store, in the same ingest_stats rows as IngestOutcomes.
const (
	OutcomeSpanStored               = "span_stored"
	OutcomeSpanDuplicate            = "span_duplicate"
	OutcomeSpanDroppedSampled       = "span_dropped_sampled"
	OutcomeSpanDroppedLimit         = "span_dropped_limit"
	OutcomeSpanDroppedTime          = "span_dropped_time"
	OutcomeSpanTextDroppedSensitive = "span_text_dropped_sensitive"
	OutcomeScoreImported            = "score_imported"
)

// SpanOutcomes lists them in funnel order.
var SpanOutcomes = []string{
	OutcomeSpanStored,
	OutcomeSpanDuplicate,
	OutcomeSpanDroppedSampled,
	OutcomeSpanDroppedLimit,
	OutcomeSpanDroppedTime,
	OutcomeSpanTextDroppedSensitive,
	OutcomeScoreImported,
}

// TraceFilterKeys are the keys of the trace filter: the trace list's q, the sessions list's q, and the
// where of the traces grain. "meta.<key>" (a top-level metadata key) is a key too. The grammar is Filter's;
// internal/traces/testdata/where.json holds the test vectors.
var TraceFilterKeys = []string{"name", "user", "session", "tenant", "environment", "release", "tag",
	"status", "operation", "model", "tool", "agent", "step", "failed", "type",
	"cost", "duration", "steps", "calls", "tokens", "trace_id", "sensitive"}

// TraceFilterAliases are short keys the trace filter accepts.
var TraceFilterAliases = map[string]string{"env": "environment"}

// TraceNumericFilterKeys take the comparisons >, >=, < and <=: cost in USD, duration in ms, the rest counts.
var TraceNumericFilterKeys = []string{"cost", "duration", "steps", "calls", "tokens"}

// TraceBoolFilterKeys take true or false.
var TraceBoolFilterKeys = []string{"sensitive"}

// TraceMetaPrefix starts a key that names a top-level metadata key.
const TraceMetaPrefix = "meta."

// The grains of the trace store's analytics.
const (
	GrainTraces = "traces" // one row per trace summary
	GrainSpans  = "spans"  // one row per span
)

// TraceMeasures are the measures of the traces and spans grains. They read the raw tables, never rollups.
//
//   - traces: traces; failed_traces: traces with a failed step; trace_error_rate: failed over all.
//   - trace_cost_usd: the traces' cost (every attempt of every call in them); cost_per_trace_usd: cost over traces.
//   - sessions and users: distinct ids; cost_per_session_usd and cost_per_user_usd: cost over those.
//   - the duration percentiles: first start to last end; steps_per_trace: average spans per trace.
//   - trace_input_tokens and trace_output_tokens: sums.
//   - spans: spans; failed_spans: spans with status error; span_error_rate: failed over all.
//   - tool_calls: spans of type tool; failed_tool_calls: those that failed; tool_error_rate: failed over all.
//   - retrievals: spans of type retriever.
//   - the step latency percentiles: over the spans' latency_ms.
//
// A span carries no price, so no spans-grain measure is money.
var TraceMeasures = []MeasureDef{
	{Name: "traces", Unit: UnitCount, Grain: GrainTraces, Additive: true},
	{Name: "failed_traces", Unit: UnitCount, Grain: GrainTraces, Additive: true},
	{Name: "trace_error_rate", Unit: UnitRatio, Grain: GrainTraces},
	{Name: "trace_cost_usd", Unit: UnitUSD, Grain: GrainTraces, Additive: true},
	{Name: "cost_per_trace_usd", Unit: UnitUSD, Grain: GrainTraces},
	{Name: "sessions", Unit: UnitCount, Grain: GrainTraces},
	{Name: "users", Unit: UnitCount, Grain: GrainTraces},
	{Name: "cost_per_session_usd", Unit: UnitUSD, Grain: GrainTraces},
	{Name: "cost_per_user_usd", Unit: UnitUSD, Grain: GrainTraces},
	{Name: "trace_duration_p50_ms", Unit: UnitMS, Grain: GrainTraces},
	{Name: "trace_duration_p95_ms", Unit: UnitMS, Grain: GrainTraces},
	{Name: "steps_per_trace", Unit: UnitCount, Grain: GrainTraces},
	{Name: "trace_input_tokens", Unit: UnitCount, Grain: GrainTraces, Additive: true},
	{Name: "trace_output_tokens", Unit: UnitCount, Grain: GrainTraces, Additive: true},
	{Name: "spans", Unit: UnitCount, Grain: GrainSpans, Additive: true},
	{Name: "failed_spans", Unit: UnitCount, Grain: GrainSpans, Additive: true},
	{Name: "span_error_rate", Unit: UnitRatio, Grain: GrainSpans},
	{Name: "tool_calls", Unit: UnitCount, Grain: GrainSpans, Additive: true},
	{Name: "failed_tool_calls", Unit: UnitCount, Grain: GrainSpans, Additive: true},
	{Name: "tool_error_rate", Unit: UnitRatio, Grain: GrainSpans},
	{Name: "retrievals", Unit: UnitCount, Grain: GrainSpans, Additive: true},
	{Name: "step_latency_p50_ms", Unit: UnitMS, Grain: GrainSpans},
	{Name: "step_latency_p95_ms", Unit: UnitMS, Grain: GrainSpans},
	{Name: "step_latency_p99_ms", Unit: UnitMS, Grain: GrainSpans},
}

// envColumn names the default environment, as a span or trace with none has it.
const envColumn = "CASE WHEN environment = '' THEN 'default' ELSE environment END"

// TraceDimensions are their dimensions; Column is SQL over the grain's table (traces or spans), no alias.
// The traces grain's filter-only keys are TraceFilterKeys, whose SQL the trace filter's parser writes.
var TraceDimensions = []DimensionDef{
	{Name: "trace_name", Column: "name", Grain: GrainTraces},
	{Name: "user", Column: "user_id", Grain: GrainTraces},
	{Name: "session", Column: "session_id", Grain: GrainTraces},
	{Name: "tenant", Column: "tenant", Grain: GrainTraces},
	{Name: "environment", Column: envColumn, Grain: GrainTraces},
	{Name: "release", Column: "release", Grain: GrainTraces},
	{Name: "span_name", Column: "name", Grain: GrainSpans},
	{Name: "span_type", Column: "type", Grain: GrainSpans},
	{Name: "tool", Column: "tool", Grain: GrainSpans},
	{Name: "agent", Column: "agent", Grain: GrainSpans},
	{Name: "service", Column: "service", Grain: GrainSpans},
	{Name: "environment", Column: envColumn, Grain: GrainSpans},
	{Name: "status", Column: "status", Grain: GrainSpans},
	{Name: "level", Column: "level", Grain: GrainSpans},
	{Name: "operation", Column: "operation", Grain: GrainSpans},
	{Name: "model", Column: "model", Grain: GrainSpans},
	{Name: "trace_id", Column: "trace_id", Grain: GrainSpans, FilterOnly: true},
	{Name: "user", Column: "user_id", Grain: GrainSpans, FilterOnly: true},
	{Name: "session", Column: "session_id", Grain: GrainSpans, FilterOnly: true},
	{Name: "via_gateway", Column: "via_gateway", Grain: GrainSpans, FilterOnly: true},
}

// TraceMeasureByName looks one measure of TraceMeasures up.
func TraceMeasureByName(name string) (MeasureDef, bool) {
	for _, m := range TraceMeasures {
		if m.Name == name {
			return m, true
		}
	}
	return MeasureDef{}, false
}

// TraceDimensionByName looks one dimension of TraceDimensions up in a grain.
func TraceDimensionByName(grain, name string) (DimensionDef, bool) {
	for _, d := range TraceDimensions {
		if d.Grain == grain && d.Name == name {
			return d, true
		}
	}
	return DimensionDef{}, false
}

// ViewPages are the pages a saved view opens. A view of the last one, ViewPageDashboard, is a dashboard.
var ViewPages = []string{"analytics", "calls", "traces", ViewPageDashboard}

// KindTraceDeletion is the change-only kind a trace deletion writes, with its reason, target and counts.
const KindTraceDeletion Kind = "trace_deletion"
