// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// The observability workstream's shared types: the settings that send spans out and take them in, the alert kind,
// the analytics query and its catalogs, and the records the store keeps for them.

// KindAlert is the registry kind of an alert. A change key may write it (changeRoleKinds).
const KindAlert Kind = "alert"

// SourceOTel is the source of a ledger row taken in through POST /otlp/v1/traces.
const SourceOTel = "otel"

// Values of the observability settings.
const (
	ProtocolProtobuf = "http/protobuf"
	ProtocolJSON     = "http/json"
	ContentRef       = "ref"
	ContentNone      = "none"
	ContentFull      = "full"
	ChannelWebhook   = "webhook"
	ChannelSlack     = "slack"
)

// ObservabilitySettings is the observability block of the project's settings object. Only admin writes it.
type ObservabilitySettings struct {
	Exporters     map[string]ExporterSpec `json:"exporters,omitempty"`
	Channels      map[string]ChannelSpec  `json:"channels,omitempty"`
	Ingest        IngestSettings          `json:"ingest,omitzero"`
	TraceURL      string                  `json:"trace_url,omitempty"`      // a link to one trace in the user's trace tool; holds {trace_id}
	HealthChannel string                  `json:"health_channel,omitempty"` // the channel health notifications go to
	// Traces tune the trace store: retention, sampling and the spans kept per trace.
	Traces *TraceSettings `json:"traces,omitempty"`
}

// ExporterSpec is one place spans go: an OTLP/HTTP traces endpoint, with what to send there.
type ExporterSpec struct {
	Endpoint    string   `json:"endpoint"`               // the traces URL, e.g. https://otel.example.com/v1/traces
	Protocol    string   `json:"protocol,omitempty"`     // "http/protobuf" (default) | "http/json"
	HeadersRef  string   `json:"headers_ref,omitempty"`  // a secret holding "k=v,k=v", the OTEL_EXPORTER_OTLP_HEADERS format
	Content     string   `json:"content,omitempty"`      // "ref" (default) | "none" | "full"
	Sample      float64  `json:"sample,omitempty"`       // share of clean calls kept, 0 < x <= 1; 0 means 1
	Groups      []string `json:"groups,omitempty"`       // only these groups; empty means all
	Operations  []string `json:"operations,omitempty"`   // only these operations; empty means all
	ServiceName string   `json:"service_name,omitempty"` // default "bobr"
	Legacy      bool     `json:"legacy,omitempty"`       // also write gen_ai.system and the older usage names
	Disabled    bool     `json:"disabled,omitempty"`
}

// ChannelSpec is where notifications go: a webhook that gets the whole notification as signed JSON, or a
// Slack incoming webhook that gets its title and text.
type ChannelSpec struct {
	Type      string `json:"type"`                 // "webhook" | "slack"
	URL       string `json:"url,omitempty"`        // webhook only: where to post
	URLRef    string `json:"url_ref,omitempty"`    // a secret holding the URL; a Slack URL always goes here
	SecretRef string `json:"secret_ref,omitempty"` // webhook only: the secret that signs each post (X-Bobr-Signature)
	Disabled  bool   `json:"disabled,omitempty"`
}

// IngestSettings tune POST /otlp/v1/traces.
type IngestSettings struct {
	GatewayHosts        []string `json:"gateway_hosts,omitempty"`        // hosts whose spans are bobr's own calls, beside BOBR_PUBLIC_URL's host
	OperationAttributes []string `json:"operation_attributes,omitempty"` // the span attributes that name the operation, in order; empty means the built-in list
	MaxSpansPerMinute   int      `json:"max_spans_per_minute,omitempty"` // per project and process; 0 means 60000
}

// AlertSpec is the spec of an alert object.
type AlertSpec struct {
	Measure    string     `json:"measure"`             // a measure of Measures
	Where      string     `json:"where,omitempty"`     // the filter grammar; parsed outside core (analytics.ParseWhere)
	By         string     `json:"by,omitempty"`        // a dimension: each value is its own series
	Window     string     `json:"window"`              // a duration from 1m to 24h
	Condition  Condition  `json:"condition"`           // what must hold of the value for the alert to fire
	Compare    string     `json:"compare,omitempty"`   // "" | "previous" | "week": then Condition.Value is a percent change
	MinCalls   *int       `json:"min_calls,omitempty"` // nil means 20
	For        string     `json:"for,omitempty"`       // a duration; "" means 0
	Repeat     string     `json:"repeat,omitempty"`    // a duration; "" means never repeat
	Notify     []string   `json:"notify,omitempty"`    // channel names in observability.channels
	Severity   string     `json:"severity,omitempty"`  // "" (warning) | "warning" | "critical"
	MutedUntil *time.Time `json:"muted_until,omitempty"`
	MuteReason string     `json:"mute_reason,omitempty"`
	Disabled   bool       `json:"disabled,omitempty"`
}

// Condition is what must hold of an alert's value for it to fire.
type Condition struct {
	Op    string  `json:"op"` // ">", ">=", "<" or "<="
	Value float64 `json:"value"`
}

// AlertData is the Data of an alert's Notification, as JSON.
type AlertData struct {
	State     string  `json:"state"` // the new state: "firing" or "resolved"
	Alert     string  `json:"alert"`
	Series    string  `json:"series,omitempty"`
	Measure   string  `json:"measure"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
}

// View is a saved query and the page it opens, or a dashboard: a view of page ViewPageDashboard holds Charts and an
// empty Query. Owner is "" for a shared view.
type View struct {
	Project   string           `json:"project"`
	Name      string           `json:"name"`
	Owner     string           `json:"owner"`
	Page      string           `json:"page"` // one of ViewPages
	Query     QuerySpec        `json:"query"`
	Charts    []DashboardChart `json:"charts,omitempty"`    // a dashboard's charts, in its order; nil on any other view
	UpdatedAt time.Time        `json:"updated_at,omitzero"` // absent on a preset, which bobr ships and nobody saved
	UpdatedBy string           `json:"updated_by"`
}

// DashboardChart is one chart of a dashboard. Its Query follows the rules of a view's query.
type DashboardChart struct {
	Title string    `json:"title"`
	Type  string    `json:"type"` // one of ChartTypes
	Query QuerySpec `json:"query"`
	Span  int       `json:"span"` // the columns of the dashboard's two-column grid the chart takes: 1 or 2
}

// ViewPageDashboard is the page of a view that is a dashboard.
const ViewPageDashboard = "dashboard"

// MaxDashboardCharts is the most charts a dashboard holds.
const MaxDashboardCharts = 24

// ChartTypes are the ways a dashboard's chart draws its query.
var ChartTypes = []string{"line", "bar", "number", "table"}

// AlertState is the state of one series of one alert. Series is the by value; "" without by.
type AlertState struct {
	Project        string    `json:"project"`
	Alert          string    `json:"alert"`
	Series         string    `json:"series"`
	State          string    `json:"state"` // "ok" | "pending" | "firing"
	Since          time.Time `json:"since"`
	Value          float64   `json:"value"`
	Calls          int64     `json:"calls"`
	LastNotifiedAt time.Time `json:"last_notified_at,omitzero"`
}

// AlertEvent is one state change of one series, with what each channel answered.
type AlertEvent struct {
	ID        int64             `json:"id"`
	Project   string            `json:"project"`
	Alert     string            `json:"alert"`
	Series    string            `json:"series"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	Value     float64           `json:"value"`
	Threshold float64           `json:"threshold"`
	At        time.Time         `json:"at"`
	Channels  map[string]string `json:"channels"` // channel name to its answer
}

// ExportHealth is one exporter as one process (Instance, its service.instance.id) sees it. Counts are for the current UTC day.
type ExportHealth struct {
	Project       string    `json:"project"`
	Exporter      string    `json:"exporter"`
	Instance      string    `json:"instance"`
	LastSuccessAt time.Time `json:"last_success_at,omitzero"`
	LastErrorAt   time.Time `json:"last_error_at,omitzero"`
	LastError     string    `json:"last_error,omitempty"`
	Sent          int64     `json:"sent"`
	Dropped       int64     `json:"dropped"`
	Failed        int64     `json:"failed"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// OtelStatus is the answer of GET /admin/v1/otel/status.
type OtelStatus struct {
	Exporters []ExportHealth `json:"exporters"`
	Ingest    IngestDay      `json:"ingest"`
}

// IngestDay is one UTC day of the ingest funnel: a count per outcome of IngestOutcomes.
type IngestDay struct {
	Day    string           `json:"day"` // YYYY-MM-DD
	Counts map[string]int64 `json:"counts"`
}

// IngestOutcomes are what can happen to an ingested span, the keys of ingest_stats.
var IngestOutcomes = []string{"accepted", "duplicate", "skipped_gateway", "skipped_not_model", "skipped_outer_span",
	"text_dropped_sensitive", "rejected_invalid", "rejected_limit"}

// ExportTest is what sending one test span to an exporter got back.
type ExportTest struct {
	Exporter string `json:"exporter"`
	OK       bool   `json:"ok"`                // a 2xx answer
	Status   int    `json:"status"`            // the HTTP status; 0 when no answer came
	Message  string `json:"message,omitempty"` // why it failed; never a URL, a header or a secret
}

// ReplayInput asks to export a window of stored calls again to one exporter.
type ReplayInput struct {
	Exporter string    `json:"exporter"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until,omitzero"` // zero means now
	Where    string    `json:"where,omitempty"`
	DryRun   bool      `json:"dry_run,omitempty"`
}

// ReplayResult is what a replay sent, or on a dry run would send.
type ReplayResult struct {
	Exporter string    `json:"exporter"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`
	DryRun   bool      `json:"dry_run"`
	Calls    int64     `json:"calls"`
	Spans    int64     `json:"spans"`
}

// IngestInput is one OTLP trace export, as the route checked it (key, size, gzip).
type IngestInput struct {
	Project string
	Caller  string // the key or person's name: the rows' caller
	JSON    bool   // OTLP JSON; false is protobuf
	Body    []byte // unzipped
}

// IngestOutput tells the route what to answer.
type IngestOutput struct {
	Status        int           // the HTTP status
	RetryAfter    time.Duration // with 429 or 503; 0 sends no Retry-After
	RejectedSpans int64         // partial_success.rejected_spans
	Message       string        // partial_success.error_message, or the error text
}

// Metric is one sample /metrics writes. A histogram sets Buckets (upper bounds), Counts, Sum and Count.
// Instance marks a sample with no project label that counts every project's numbers together. GET /metrics
// shows it only to the keys of the catalog admin project, and leaves out for them the samples of the same
// name that carry a project label, so each key sees one set of series per name.
type Metric struct {
	Name, Help, Type string // Type: "counter" | "gauge" | "histogram"
	Labels           map[string]string
	Value            float64
	Buckets          []float64
	Counts           []uint64
	Sum              float64
	Count            uint64
	Instance         bool
}

// MetricsSource is any part that counts something: exporters, ingest, alerts, the ledger writer (through an adapter).
type MetricsSource interface {
	Metrics() []Metric
}

// SpanIngester turns one OTLP trace export into ledger rows. The route has checked the key, the size and gzip;
// the ingester decodes, maps, prices, writes and counts. Out tells the route what to answer.
type SpanIngester interface {
	Ingest(ctx context.Context, in IngestInput) IngestOutput
}

// SpanExporter is the span export part: an observer, plus what the admin routes ask of it.
type SpanExporter interface {
	CallObserver
	Test(ctx context.Context, project, exporter string) (ExportTest, error)
	// Replay answers a dry run's counts. A run that sends is checked, goes on in the background and returns at
	// once with no counts; while one sends to an exporter of the project, another to it answers ErrConflict.
	Replay(ctx context.Context, project string, in ReplayInput) (ReplayResult, error)
}

// Grains and units of the measure catalog.
const (
	GrainAttempts = "attempts" // one row per ledger row
	GrainCalls    = "calls"    // one row per call id: dimensions and status from the last attempt, cost over every attempt
	GrainBoth     = "both"     // a measure either grain reads
	UnitCount     = "count"
	UnitUSD       = "usd"
	UnitRatio     = "ratio"
	UnitMS        = "ms"
)

// Intervals are the time buckets of a query's series (QuerySpec.Interval), each in UTC.
var Intervals = []string{"hour", "day", "week"}

// QuerySpec is one analytics query (POST /admin/v1/query).
type QuerySpec struct {
	Grain    string    `json:"grain,omitempty"`    // "attempts" (default) | "calls"
	Measures []string  `json:"measures,omitempty"` // names in Measures
	By       []string  `json:"by,omitempty"`       // at most two dimensions that are not filter-only
	Where    string    `json:"where,omitempty"`    // the filter grammar (see Filter)
	Since    time.Time `json:"since,omitzero"`
	Until    time.Time `json:"until,omitzero"`
	Window   string    `json:"window,omitempty"`   // a saved view only: from that long ago until now, like "24h"
	Interval string    `json:"interval,omitempty"` // "" | "hour" | "day" | "week": a series over time
	Compare  string    `json:"compare,omitempty"`  // "" | "previous" | "week"
	Order    string    `json:"order,omitempty"`    // "<measure>" lowest first, "-<measure>" highest first, "delta:<measure>" most grown first
	Limit    int       `json:"limit,omitempty"`    // top N keys: 0 means 10, at most 50
	Raw      bool      `json:"raw,omitempty"`      // skip the rollups
	Saved    string    `json:"saved,omitempty"`    // a saved view to run; fields sent beside it override the view's
}

// QueryResult is the answer of a query. Columns lists each by dimension (kind "key"), then the time bucket
// (kind "time", named after the interval) when there is one, then each measure (kind "measure"), in that order.
// Columns, Rows and Filters are empty, never null: the contract marks them required arrays.
type QueryResult struct {
	Columns     []Column   `json:"columns"`
	Rows        []QueryRow `json:"rows"`
	Totals      QueryRow   `json:"totals"`      // no keys: every row of the window
	Filters     []Filter   `json:"filters"`     // the parsed where, so a client draws chips without parsing it
	Source      string     `json:"source"`      // "raw" | "rollup" | "mixed"
	Approximate bool       `json:"approximate"` // a percentile came from a rollup histogram
}

// QueryRow is one row of a result. Keys holds one value per key and time column, in column order ("_other"
// for the top-N fold; a time key is the bucket's start in RFC 3339, UTC). Values holds one value per measure,
// in the order of QuerySpec.Measures; a ratio or a percentile over no rows is 0. Keys and Values are empty, never
// null (Totals has no keys: []).
type QueryRow struct {
	Keys     []string   `json:"keys"`
	Values   []*float64 `json:"values"`
	Previous []*float64 `json:"previous,omitempty"` // with compare: the earlier window's values
	Delta    []*float64 `json:"delta,omitempty"`    // with compare: value minus previous
}

// Column describes one column of a result.
type Column struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`               // "key" | "time" | "measure"
	Unit     string `json:"unit,omitempty"`     // a measure's unit
	Additive bool   `json:"additive,omitempty"` // a measure whose rows add up to the total
}

// Filter ops.
const (
	FilterEq     = "eq"
	FilterPrefix = "prefix"
	FilterGt     = "gt"
	FilterGte    = "gte"
	FilterLt     = "lt"
	FilterLte    = "lte"
)

// Filter is one parsed term of the filter grammar, the text a query's where, an alert's where and the call list's
// q hold. The parser (analytics.ParseWhere) and every screen follow these rules:
//
//  1. The text is terms separated by spaces or tabs, all ANDed. Empty text, or only spaces, is no filter.
//  2. A term is key:value. A leading "-" negates the term (Negate).
//  3. A key is a name in Dimensions (filter-only keys included) or an alias in FilterAliases, which resolves to its
//     dimension. Any other key is an error that starts "unknown key <key>" and lists the keys and aliases, sorted.
//  4. A value is one or more items separated by commas, any of which matches (OR). An item in double quotes is
//     taken as written, spaces and commas included, with \" and \\ as escapes; a quote that does not close is the
//     error "unclosed quote".
//  5. When the items end in "*", the term matches a prefix (prefix, each item without its "*"). A term that mixes
//     items with and without "*" is the error "<key> mixes exact and prefix values".
//  6. A key of NumericFilterKeys may start its value with ">", ">=", "<" or "<=" (gt, gte, lt, lte) and then takes
//     one number. Any other key with one of those is the error "only cost, latency, ttft, tokens, attempt and tier
//     take >, >=, < and <=". A number that does not parse is the error "<key> takes a number". Without a
//     comparison, a numeric key matches any of its comma items (eq), each a number.
//  7. cost is in USD, latency and ttft in milliseconds, tokens the sum of the six token columns, attempt and tier
//     whole numbers.
//  8. The keys stream, trusted and tagged take true or false; anything else is the error "<key> takes true or false".
//  9. A key with no value is the error "<key> needs a value".
//  10. Values are kept as written (numbers as text). The parsed filters keep the order of the terms.
//
// For example `operation:support.* -status:ok vendor:fake-a,fake-b cost:>0.01 tenant:"acme corp"`.
// internal/analytics/testdata/where.json holds the test vectors.
type Filter struct {
	Key    string   `json:"key"`              // a dimension name, aliases resolved
	Op     string   `json:"op"`               // eq, prefix, gt, gte, lt or lte
	Values []string `json:"values"`           // eq and prefix: any one matches (OR); gt to lte: one number
	Negate bool     `json:"negate,omitempty"` // the term started with "-"
}

// FilterAliases are short keys the grammar accepts for a dimension.
var FilterAliases = map[string]string{"op": "operation", "error": "error_kind", "cache": "cache_status"}

// NumericFilterKeys take the comparisons >, >=, < and <=.
var NumericFilterKeys = []string{"cost", "latency", "ttft", "tokens", "attempt", "tier"}

// MeasureDef is one measure of the catalog.
type MeasureDef struct {
	Name             string
	Unit             string // UnitCount, UnitUSD, UnitRatio or UnitMS
	Grain            string // GrainAttempts, GrainCalls or GrainBoth
	Additive         bool   // rows add up to the total
	AfterAggregation bool   // computed after the SQL (needs each row's price version)
}

// Measures is the measure catalog, the one list every query, alert and screen reads:
//
//   - calls: distinct call ids; attempts: rows; errors: rows whose status is not ok; failed_calls: calls whose last
//     attempt is not ok.
//   - error_rate: failed calls over calls; fallback_rate: calls served after a failed attempt over calls.
//   - cost_usd: the sum of cost; wasted_cost_usd: the cost of rows whose status is not ok; cost_per_call_usd: cost
//     over calls.
//   - the token measures and units: sums. cache_share: cache read over input plus cache read plus both cache writes.
//   - cache_savings_usd and cache_write_premium_usd: what cache reads saved against the input price and what cache
//     writes cost above it, at each row's price version.
//   - the latency percentiles: over ok attempts; call_latency_p95_ms: first start to last end; the ttft
//     percentiles: over streamed ok attempts.
//   - truncated_share: ok attempts that stopped on length.
//   - unpriced_calls: distinct calls with a row of cost source none that has usage.
//   - price_drift: computed cost over vendor-reported cost, on rows that have both.
var Measures = []MeasureDef{
	{Name: "calls", Unit: UnitCount, Grain: GrainBoth, Additive: true},
	{Name: "attempts", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "errors", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "failed_calls", Unit: UnitCount, Grain: GrainCalls, Additive: true},
	{Name: "error_rate", Unit: UnitRatio, Grain: GrainCalls},
	{Name: "fallback_rate", Unit: UnitRatio, Grain: GrainCalls},
	{Name: "cost_usd", Unit: UnitUSD, Grain: GrainBoth, Additive: true},
	{Name: "wasted_cost_usd", Unit: UnitUSD, Grain: GrainAttempts, Additive: true},
	{Name: "cost_per_call_usd", Unit: UnitUSD, Grain: GrainCalls},
	{Name: "input_tokens", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "cache_read_tokens", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "cache_write_tokens", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "cache_write_long_tokens", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "reasoning_tokens", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "output_tokens", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "units", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "cache_share", Unit: UnitRatio, Grain: GrainAttempts},
	{Name: "cache_savings_usd", Unit: UnitUSD, Grain: GrainAttempts, Additive: true, AfterAggregation: true},
	{Name: "cache_write_premium_usd", Unit: UnitUSD, Grain: GrainAttempts, Additive: true, AfterAggregation: true},
	{Name: "latency_p50_ms", Unit: UnitMS, Grain: GrainAttempts},
	{Name: "latency_p95_ms", Unit: UnitMS, Grain: GrainAttempts},
	{Name: "latency_p99_ms", Unit: UnitMS, Grain: GrainAttempts},
	{Name: "call_latency_p95_ms", Unit: UnitMS, Grain: GrainCalls},
	{Name: "ttft_p50_ms", Unit: UnitMS, Grain: GrainAttempts},
	{Name: "ttft_p95_ms", Unit: UnitMS, Grain: GrainAttempts},
	{Name: "truncated_share", Unit: UnitRatio, Grain: GrainAttempts},
	{Name: "unpriced_calls", Unit: UnitCount, Grain: GrainAttempts, Additive: true},
	{Name: "price_drift", Unit: UnitRatio, Grain: GrainAttempts},
}

// DimensionDef is one dimension or filter-only key of the catalog.
type DimensionDef struct {
	Name       string
	Column     string // the SQL over the calls table, with no table alias
	FilterOnly bool   // a where key, never a by
	InRollup   bool   // calls_hourly has it
	Grain      string // "" for the calls catalog; GrainTraces or GrainSpans in TraceDimensions
}

// Dimensions is the dimension catalog: what a query groups by (by) and filters on (where). Time by hour, day or
// week is QuerySpec.Interval, not a dimension.
var Dimensions = []DimensionDef{
	{Name: "operation", Column: "operation", InRollup: true},
	{Name: "group", Column: "grp", InRollup: true},
	{Name: "variant", Column: "variant", InRollup: true},
	{Name: "model", Column: "model", InRollup: true},
	{Name: "vendor", Column: "vendor", InRollup: true},
	{Name: "vendor_model", Column: "vendor_model", InRollup: true},
	{Name: "tier", Column: "tier", InRollup: true},
	{Name: "attempt", Column: "attempt"},
	{Name: "status", Column: "status", InRollup: true},
	{Name: "error_kind", Column: "error_kind", InRollup: true},
	{Name: "cache_status", Column: "cache_status", InRollup: true},
	{Name: "thinking_sent", Column: "thinking_sent"},
	{Name: "prompt", Column: "CASE WHEN prompt_name = '' THEN '' ELSE prompt_name || '@' || prompt_version::text END"},
	{Name: "finish_reason", Column: "finish_reason"},
	{Name: "stream", Column: "stream"},
	{Name: "tenant", Column: "tenant"},
	{Name: "entity", Column: "entity"},
	{Name: "caller", Column: "caller", InRollup: true},
	{Name: "source", Column: "source", InRollup: true},
	{Name: "trusted", Column: "trusted", InRollup: true},
	{Name: "session_id", Column: "session_id"},
	{Name: "run", Column: "run"},
	{Name: "experiment", Column: "experiment"},
	{Name: "lane", Column: "lane"},
	{Name: "payer", Column: "payer", InRollup: true},
	{Name: "family", Column: "family"},
	{Name: "trace_id", Column: "trace_id", FilterOnly: true},
	{Name: "call_id", Column: "call_id::text", FilterOnly: true},
	{Name: "model_version", Column: "model_version", FilterOnly: true},
	{Name: "tagged", Column: "run <> ''", FilterOnly: true, InRollup: true},
	{Name: "cost", Column: "cost_usd", FilterOnly: true},
	{Name: "latency", Column: "latency_ms", FilterOnly: true},
	{Name: "ttft", Column: "ttft_ms", FilterOnly: true},
	{Name: "tokens", Column: "input_tokens + cache_read_tokens + cache_write_tokens + cache_write_long_tokens + reasoning_tokens + output_tokens", FilterOnly: true},
}

// MeasureByName looks one measure up.
func MeasureByName(name string) (MeasureDef, bool) {
	for _, m := range Measures {
		if m.Name == name {
			return m, true
		}
	}
	return MeasureDef{}, false
}

// DimensionByName looks one dimension up.
func DimensionByName(name string) (DimensionDef, bool) {
	for _, d := range Dimensions {
		if d.Name == name {
			return d, true
		}
	}
	return DimensionDef{}, false
}

// validOTelProvider reports whether s may be a vendor's otel_provider: 1 to 64 bytes of a-z, 0-9, "." and "_",
// starting with a letter.
func validOTelProvider(s string) bool {
	if len(s) == 0 || len(s) > 64 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_') })
}

// outboundURLProblem is the message of a URL validOutboundURL refuses.
const outboundURLProblem = "must be an http or https URL with no user info or fragment, and not a link-local or metadata address, got %q"

func (o *ObservabilitySettings) validate(p *problems) {
	for _, name := range sortedKeys(o.Exporters) {
		if !ValidName(name) {
			p.add("observability.exporters", "%q is not a valid exporter name", name)
		}
		o.Exporters[name].validate(p, "observability.exporters."+name)
	}
	for _, name := range sortedKeys(o.Channels) {
		if !ValidName(name) {
			p.add("observability.channels", "%q is not a valid channel name", name)
		}
		o.Channels[name].validate(p, "observability.channels."+name)
	}
	o.Ingest.validate(p)
	if o.TraceURL != "" && !validTraceURL(o.TraceURL) {
		p.add("observability.trace_url", "must be an http or https URL that holds {trace_id}, like https://traces.example.com/trace/{trace_id}, got %q", o.TraceURL)
	}
	if _, ok := o.Channels[o.HealthChannel]; o.HealthChannel != "" && !ok {
		p.add("observability.health_channel", "names channel %q, which is not in observability.channels", o.HealthChannel)
	}
	if o.Traces != nil {
		o.Traces.validate(p)
	}
}

// validTraceURL reports whether s is a trace link the app may put in a link: at most 2048 bytes, holding
// {trace_id}, and an http or https URL with a host once {trace_id} is filled in. javascript: never passes.
func validTraceURL(s string) bool {
	if len(s) > 2048 || !strings.Contains(s, "{trace_id}") {
		return false
	}
	u, err := url.Parse(strings.ReplaceAll(s, "{trace_id}", "0"))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (e ExporterSpec) validate(p *problems, field string) {
	if !validOutboundURL(e.Endpoint) {
		p.add(field+".endpoint", outboundURLProblem, e.Endpoint)
	}
	switch e.Protocol {
	case "", ProtocolProtobuf, ProtocolJSON:
	default:
		p.add(field+".protocol", "must be http/protobuf or http/json, got %q", e.Protocol)
	}
	if e.HeadersRef != "" && !ValidName(e.HeadersRef) {
		p.add(field+".headers_ref", "must be a secret name, got %q", e.HeadersRef)
	}
	switch e.Content {
	case "", ContentRef, ContentNone, ContentFull:
	default:
		p.add(field+".content", "must be ref, none or full, got %q", e.Content)
	}
	if !(e.Sample >= 0 && e.Sample <= 1) { // written so NaN fails
		p.add(field+".sample", "must be more than 0 and at most 1 (0 or absent means 1), got %v", e.Sample)
	}
	for i, g := range e.Groups {
		if !ValidName(g) {
			p.add(fmt.Sprintf("%s.groups[%d]", field, i), "%q is not a group name", g)
		}
	}
	for i, op := range e.Operations {
		if !ValidName(op) {
			p.add(fmt.Sprintf("%s.operations[%d]", field, i), "%q is not an operation name", op)
		}
	}
	if len(e.ServiceName) > 128 || strings.ContainsFunc(e.ServiceName, unicode.IsControl) {
		p.add(field+".service_name", "must be at most 128 characters with no control characters")
	}
}

func (c ChannelSpec) validate(p *problems, field string) {
	switch c.Type {
	case ChannelWebhook:
		if (c.URL == "") == (c.URLRef == "") {
			p.add(field, "set one of url and url_ref")
		}
		if c.URL != "" && !validOutboundURL(c.URL) {
			p.add(field+".url", outboundURLProblem, c.URL)
		}
		if c.URLRef != "" && !ValidName(c.URLRef) {
			p.add(field+".url_ref", "must be a secret name, got %q", c.URLRef)
		}
		if c.SecretRef != "" && !ValidName(c.SecretRef) {
			p.add(field+".secret_ref", "must be a secret name, got %q", c.SecretRef)
		}
	case ChannelSlack:
		if !ValidName(c.URLRef) {
			p.add(field+".url_ref", "a slack channel needs url_ref, the secret that holds its webhook URL")
		}
		if c.URL != "" {
			p.add(field+".url", "a slack webhook URL is a secret: store it with bobr secret set and name it in url_ref")
		}
		if c.SecretRef != "" {
			p.add(field+".secret_ref", "slack does not sign: leave secret_ref empty")
		}
	default:
		p.add(field+".type", "must be webhook or slack, got %q", c.Type)
	}
}

func (in IngestSettings) validate(p *problems) {
	for i, h := range in.GatewayHosts {
		if h == "" || len(h) > 253 || strings.ContainsAny(h, "/:@ ") {
			p.add(fmt.Sprintf("observability.ingest.gateway_hosts[%d]", i), "%q must be a host name, without a scheme, port or path", h)
		}
	}
	for i, a := range in.OperationAttributes {
		if a == "" || len(a) > 256 || strings.ContainsFunc(a, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			p.add(fmt.Sprintf("observability.ingest.operation_attributes[%d]", i), "%q is not an attribute name", a)
		}
	}
	if in.MaxSpansPerMinute < 0 {
		p.add("observability.ingest.max_spans_per_minute", "must be 0 or more")
	}
}

func (s *AlertSpec) validate(p *problems) {
	_, calls := MeasureByName(s.Measure)
	traceMeasure, trace := TraceMeasureByName(s.Measure)
	if !calls && !trace {
		p.add("measure", "unknown measure %q", s.Measure)
	}
	if len(s.Where) > 2048 {
		p.add("where", "must be at most 2048 bytes")
	}
	d, ok := DimensionByName(s.By)
	if !calls && trace {
		d, ok = TraceDimensionByName(traceMeasure.Grain, s.By)
	}
	if s.By != "" && (!ok || d.FilterOnly) {
		p.add("by", "unknown dimension %q, or one that is only a filter", s.By)
	}
	if d, err := time.ParseDuration(s.Window); err != nil || d < time.Minute || d > 24*time.Hour {
		p.add("window", "must be a duration from 1m to 24h, like 5m, got %q", s.Window)
	}
	switch s.Condition.Op {
	case ">", ">=", "<", "<=":
	default:
		p.add("condition.op", "must be >, >=, < or <=, got %q", s.Condition.Op)
	}
	switch s.Compare {
	case "", "previous", "week":
	default:
		p.add("compare", "must be previous or week, got %q", s.Compare)
	}
	if s.MinCalls != nil && *s.MinCalls < 0 {
		p.add("min_calls", "must be 0 or more")
	}
	for _, d := range []struct{ field, value string }{{"for", s.For}, {"repeat", s.Repeat}} {
		if v, err := time.ParseDuration(d.value); d.value != "" && (err != nil || v < 0) {
			p.add(d.field, "must be a duration, like 2m, got %q", d.value)
		}
	}
	for i, ch := range s.Notify {
		if !ValidName(ch) {
			p.add(fmt.Sprintf("notify[%d]", i), "%q is not a channel name", ch)
		}
	}
	switch s.Severity {
	case "", "warning", "critical":
	default:
		p.add("severity", "must be warning or critical, got %q", s.Severity)
	}
}
