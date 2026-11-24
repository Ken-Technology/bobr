// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/semconv"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Not in the pinned conventions: the general names the GenAI files only reference, and the cost.
const (
	AttrUsageCost         = "gen_ai.usage.cost" // the row's cost in USD; Opik and Langfuse read it
	AttrServerAddress     = "server.address"
	AttrServerPort        = "server.port"
	AttrErrorType         = "error.type"
	AttrServiceName       = "service.name"
	AttrServiceVersion    = "service.version"
	AttrServiceInstanceID = "service.instance.id"
)

// errorOther is error.type for a failure with no error kind.
const errorOther = "_OTHER"

// SpanInput is what the builder needs besides the call.
type SpanInput struct {
	Vendors map[string]core.VendorSpec // the project's vendors: otel_provider, adapter and base_url
}

// BuildSpans returns the call span, then one attempt span per row in row order (spans[i+1] is Rows[i]'s),
// as spec 3.2 says. It puts no text and no reference on them (content.go does). A CallEnd with no rows,
// or whose trace id is not 32 hex, gives nil.
func BuildSpans(end core.CallEnd, in SpanInput) []*tracepb.Span {
	traceID, err := hex.DecodeString(end.Trace.TraceID)
	if len(end.Rows) == 0 || err != nil || len(traceID) != 16 {
		return nil
	}
	callID := CallSpanID(end.CallID, end.Rows[0].Attempt)
	spans := []*tracepb.Span{callSpan(end, traceID, callID)}
	for _, r := range end.Rows {
		spans = append(spans, attemptSpan(end, r, traceID, callID, in))
	}
	return spans
}

// CallSpanID and AttemptSpanID are the span ids of spec 3.2.
func CallSpanID(callID string, firstAttempt int) []byte {
	return spanID("call:" + callID + ":" + strconv.Itoa(firstAttempt))
}

func AttemptSpanID(rowID string) []byte { return spanID("attempt:" + rowID) }

func spanID(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:8]
}

// sent reports whether a row made a vendor request: not refused, and not a circuit_open, limited,
// budget or privacy error with http_status 0.
func sent(r core.CallRow) bool {
	if r.Status == "refused" {
		return false
	}
	switch r.ErrorKind {
	case core.ErrCircuitOpen, core.ErrLimited, core.ErrBudget, core.ErrPrivacy:
		return r.HTTPStatus != 0
	}
	return true
}

func callSpan(end core.CallEnd, traceID, spanID []byte) *tracepb.Span {
	last := end.Rows[len(end.Rows)-1]
	name := "bobr call"
	if last.Operation != "" {
		name = "bobr " + last.Operation
	}
	s := &tracepb.Span{TraceId: traceID, SpanId: spanID, Name: validUTF8(name), Kind: tracepb.Span_SPAN_KIND_SERVER,
		StartTimeUnixNano: nanos(end.StartedAt), EndTimeUnixNano: nanos(end.EndedAt)}
	if p, err := hex.DecodeString(end.Trace.ParentID); err == nil && len(p) == 8 {
		s.ParentSpanId = p
	}
	var a attrs
	s.Status = status(&a, last, "")
	var cost float64
	for _, r := range end.Rows {
		cost += r.CostUSD
	}
	a.str("bobr.call_id", end.CallID)
	a.str("bobr.project", end.Project)
	a.str("bobr.operation", last.Operation)
	a.str("bobr.group", last.Group)
	a.str("bobr.variant", last.Variant)
	a.flag("bobr.variant_forced", last.VariantForced)
	a.str("bobr.run", last.Run)
	a.str("bobr.model", last.Model)
	a.str("bobr.config_hash", last.ConfigHash)
	a.int("bobr.attempts", int64(len(end.Rows)))
	a.flag("bobr.fell_back", last.FellBack)
	a.double("bobr.cost.usd", math.Round(cost*1e9)/1e9) // the ledger keeps 9 decimals
	if ms, ok := overheadMS(end); ok {
		a.int("bobr.overhead_ms", ms)
	}
	a.flag("bobr.stream", last.Stream)
	a.str("bobr.session", last.SessionID)
	a.str("bobr.tenant", last.Tenant)
	a.str("bobr.entity", last.Entity)
	a.str("bobr.unit", last.UnitKey)
	if last.Stream && !end.FirstChunkAt.IsZero() {
		a.double(semconv.GenAIResponseTimeToFirstChunk, end.FirstChunkAt.Sub(end.StartedAt).Seconds())
	}
	s.Attributes = a
	return s
}

// overheadMS is X-Bobr-Overhead-Ms from the rows: the first sent attempt's start minus the call's start, plus
// the call's end minus the last sent attempt's end. None with no sent attempt, or with Resolved nil (replay).
func overheadMS(end core.CallEnd) (int64, bool) {
	if end.Resolved == nil {
		return 0, false
	}
	first, last := -1, -1
	for i, r := range end.Rows {
		if sent(r) {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return 0, false
	}
	f, l := end.Rows[first], end.Rows[last]
	d := f.StartedAt.Sub(end.StartedAt) + end.EndedAt.Sub(l.StartedAt.Add(time.Duration(l.LatencyMS)*time.Millisecond))
	return d.Milliseconds(), true
}

func attemptSpan(end core.CallEnd, r core.CallRow, traceID, parent []byte, in SpanInput) *tracepb.Span {
	op := operationName(r.Type)
	name := op
	if r.VendorModel != "" {
		name += " " + r.VendorModel
	}
	kind := tracepb.Span_SPAN_KIND_INTERNAL
	if sent(r) {
		kind = tracepb.Span_SPAN_KIND_CLIENT
	}
	s := &tracepb.Span{TraceId: traceID, SpanId: AttemptSpanID(r.ID), ParentSpanId: parent, Name: validUTF8(name), Kind: kind,
		StartTimeUnixNano: nanos(r.StartedAt), EndTimeUnixNano: nanos(r.StartedAt.Add(time.Duration(r.LatencyMS) * time.Millisecond))}
	var a attrs
	message := r.ErrorMessage
	if r.Sensitive || end.Resolved != nil && end.Resolved.Sensitive {
		message = ""
	}
	s.Status = status(&a, r, message)

	vendor, known := in.Vendors[r.Vendor]
	provider := r.Vendor
	if known {
		provider = vendor.OTelProvider
		if provider == "" {
			provider = vendor.Adapter
		}
	}
	a.str(semconv.GenAIOperationName, op)
	a.str(semconv.GenAIProviderName, provider)
	a.str(semconv.GenAIRequestModel, r.VendorModel)
	if end.Resolved != nil && end.Resolved.Settings.MaxTokens > 0 {
		a.int(semconv.GenAIRequestMaxTokens, int64(end.Resolved.Settings.MaxTokens))
	}
	if end.Resolved != nil && end.Resolved.Settings.Temperature != nil {
		a.double(semconv.GenAIRequestTemperature, *end.Resolved.Settings.Temperature)
	}
	a.str(semconv.GenAIRequestReasoningLevel, string(r.ThinkingSent))
	if r.FinishReason != "" {
		a.strs(semconv.GenAIResponseFinishReasons, r.FinishReason)
	}
	a.str(semconv.GenAIPromptName, r.PromptName)
	if r.PromptVersion != 0 { // a string in the conventions
		a.str(semconv.GenAIPromptVersion, strconv.FormatInt(r.PromptVersion, 10))
	}
	a.str(semconv.GenAIConversationID, r.SessionID)
	if known {
		if u, err := url.Parse(vendor.BaseURL); err == nil && u.Hostname() != "" {
			a.str(AttrServerAddress, u.Hostname())
			port, _ := strconv.ParseInt(u.Port(), 10, 64)
			if port == 0 && u.Scheme == "https" {
				port = 443
			} else if port == 0 && u.Scheme == "http" {
				port = 80
			}
			a.num(AttrServerPort, port)
		}
	}

	u := r.Usage
	if u.InputTokens > 0 || u.CacheReadTokens > 0 || u.CacheWriteTokens > 0 || u.CacheWriteLongTokens > 0 ||
		u.ReasoningTokens > 0 || u.OutputTokens > 0 {
		a.int(semconv.GenAIUsageInputTokens, u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens+u.CacheWriteLongTokens)
		a.num(semconv.GenAIUsageCacheReadInputTokens, u.CacheReadTokens)
		a.num(semconv.GenAIUsageCacheWriteInputTokens, u.CacheWriteTokens+u.CacheWriteLongTokens)
		a.int(semconv.GenAIUsageOutputTokens, u.OutputTokens+u.ReasoningTokens)
		a.num(semconv.GenAIUsageReasoningOutputTokens, u.ReasoningTokens)
		a.double(AttrUsageCost, r.CostUSD)
	}

	a.str("bobr.call_id", r.CallID)
	a.str("bobr.row_id", r.ID)
	a.int("bobr.attempt", int64(r.Attempt))
	a.int("bobr.tier", int64(r.Tier))
	a.str("bobr.vendor", r.Vendor)
	a.str("bobr.model", r.Model)
	a.num("bobr.http_status", int64(r.HTTPStatus))
	a.num("bobr.ttft_ms", r.TTFTMS)
	a.double("bobr.cost.usd", r.CostUSD)
	a.str("bobr.cost.source", string(r.CostSource))
	a.str("bobr.cache.status", string(r.CacheStatus))
	a.str("bobr.thinking.asked", string(r.ThinkingAsked))
	if u.Units != 0 {
		a.double("bobr.units", u.Units)
	}
	a.str("bobr.payer", r.Payer)
	a.str("bobr.budget.action", r.BudgetAction)
	a.flag("bobr.attempt.sent", kind == tracepb.Span_SPAN_KIND_CLIENT)
	s.Attributes = a
	return s
}

// operationName is gen_ai.operation.name for a row's type: embedding is embeddings, "" is chat, and every other
// type is itself.
func operationName(t core.OperationType) string {
	switch t {
	case core.TypeEmbedding:
		return semconv.GenAIOperationNameEmbeddings
	case "":
		return semconv.GenAIOperationNameChat
	}
	return string(t)
}

// status is OK for a row whose status is ok; else ERROR with message, and error.type (the error kind, or _OTHER)
// added to a.
func status(a *attrs, r core.CallRow, message string) *tracepb.Status {
	if r.Status == "ok" {
		return &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
	}
	kind := string(r.ErrorKind)
	if kind == "" {
		kind = errorOther
	}
	a.str(AttrErrorType, kind)
	return &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: validUTF8(message)}
}

// nanos is t in Unix nanoseconds; 0 for the zero time.
func nanos(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	return uint64(t.UnixNano())
}

// attrs builds a span's attributes in the order they are added. str leaves out "", flag false and num 0;
// int and double always write.
type attrs []*commonpb.KeyValue

func (a *attrs) add(k string, v *commonpb.AnyValue) {
	*a = append(*a, &commonpb.KeyValue{Key: k, Value: v})
}

func (a *attrs) str(k, v string) {
	if v != "" {
		a.add(k, &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: validUTF8(v)}})
	}
}

func (a *attrs) flag(k string, v bool) {
	if v {
		a.add(k, &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}})
	}
}

func (a *attrs) int(k string, v int64) {
	a.add(k, &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}})
}

func (a *attrs) num(k string, v int64) {
	if v != 0 {
		a.int(k, v)
	}
}

func (a *attrs) double(k string, v float64) {
	a.add(k, &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v}})
}

// validUTF8 replaces bytes that are not UTF-8 with U+FFFD: proto.Marshal refuses such a string, which would
// drop the whole batch the span is in.
func validUTF8(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }

func (a *attrs) strs(k string, vs ...string) {
	values := make([]*commonpb.AnyValue, len(vs))
	for i, v := range vs {
		values[i] = &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: validUTF8(v)}}
	}
	a.add(k, &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{Values: values}}})
}
