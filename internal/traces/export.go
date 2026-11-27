// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/semconv"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	resourcepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/resource/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Trace export and send (observability task 52): a stored trace as one OTLP request, its app spans with their
// fields written back as attributes, its gateway calls as replay builds them, and its scores as evaluation
// events; and a window of such traces posted to one exporter.

// Spans is what export and send need from the span exporter; internal/otel's *Exporter has these methods.
type Spans interface {
	RefBase() string
	CallSpans(ctx context.Context, project, content string, legacy bool, rows []core.CallRow) (*tracepb.ResourceSpans, error)
	RowContent(ctx context.Context, project, content string, row core.CallRow, span *tracepb.Span)
	Target(project, exporter string) (content string, legacy bool, err error)
	Send(ctx context.Context, project, exporter string, req *coltracepb.ExportTraceServiceRequest) (int, error)
	JSON(req *coltracepb.ExportTraceServiceRequest) ([]byte, error)
}

// TextReader reads a capture: the api's capture reader (Parts.Capturer) has this method.
type TextReader interface {
	Read(ctx context.Context, project, id string) (request, response []byte, truncated bool, err error)
}

// ExportDeps is what Build and Send read.
type ExportDeps struct {
	Store core.Store
	Keys  core.EvalKeys
	Spans Spans
	Text  TextReader // nil: full content sends no app span text
}

const (
	exportMaxRows = 10000 // ledger rows one trace export reads at most
	exportRowPage = 500   // rows per ListCalls page, its largest
	sendPerSecond = 100   // traces a send posts a second at most
	sendPage      = 200   // traces per ListTraces page, its largest
	evalEvent     = "gen_ai.evaluation.result"
)

var statusCodes = map[string]tracepb.Status_StatusCode{
	core.SpanStatusOK: tracepb.Status_STATUS_CODE_OK, core.SpanStatusError: tracepb.Status_STATUS_CODE_ERROR}

// Build answers one stored trace as an OTLP request. content is none, ref or full; legacy applies to call spans.
// A trace with no span and no row is core.ErrNotFound.
func Build(ctx context.Context, d ExportDeps, project, traceID, content string, legacy bool) (*coltracepb.ExportTraceServiceRequest, error) {
	spans, err := d.Store.TraceSpans(ctx, project, traceID)
	if err != nil {
		return nil, err
	}
	var rows []core.CallRow
	for cursor := ""; len(rows) < exportMaxRows; {
		page, next, err := d.Store.ListCalls(ctx, project, core.CallFilter{TraceID: traceID, Limit: exportRowPage, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		if rows = append(rows, page...); next == "" {
			break
		}
		cursor = next
	}
	rows = rows[:min(len(rows), exportMaxRows)]
	if len(spans) == 0 && len(rows) == 0 {
		return nil, core.Errorf(core.ErrNotFound, "trace %s does not exist", traceID)
	}
	byID := make(map[string]core.CallRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}

	req := &coltracepb.ExportTraceServiceRequest{}
	scopes := map[string]*tracepb.ScopeSpans{}
	out := make([]*tracepb.Span, len(spans))
	for i, s := range spans {
		var row *core.CallRow
		if r, ok := byID[s.CallID]; ok {
			row = &r
		}
		p := appSpan(s, row)
		if !s.Sensitive && s.HasText && content != core.ContentNone {
			if content == core.ContentRef {
				ref := d.Spans.RefBase() + "/admin/v1/traces/" + traceID + "/spans/" + s.SpanID
				a := attrs(p.Attributes)
				a.str("bobr.input_ref", ref)
				a.str("bobr.output_ref", ref)
				p.Attributes = a
			}
			if row != nil {
				d.Spans.RowContent(ctx, project, content, *row, p)
			} else if content == core.ContentFull {
				spanText(ctx, d.Text, project, s.ID, p)
			}
		}
		out[i] = p
		ss := scopes[s.Service]
		if ss == nil {
			ss = &tracepb.ScopeSpans{Scope: &commonpb.InstrumentationScope{Name: "bobr"}}
			scopes[s.Service] = ss
			var res attrs
			res.str("service.name", s.Service)
			req.ResourceSpans = append(req.ResourceSpans, &tracepb.ResourceSpans{Resource: &resourcepb.Resource{Attributes: res},
				ScopeSpans: []*tracepb.ScopeSpans{ss}})
		}
		ss.Spans = append(ss.Spans, p)
	}

	calls, err := d.Spans.CallSpans(ctx, project, content, legacy, rows)
	if err != nil {
		return nil, err
	}
	var callSpans []*tracepb.Span
	if calls != nil {
		req.ResourceSpans = append(req.ResourceSpans, calls)
		for _, ss := range calls.GetScopeSpans() {
			callSpans = append(callSpans, ss.GetSpans()...)
		}
	}

	scores, err := d.Store.ListTargetScores(ctx, d.Keys, project, core.ScoreTarget{TraceID: traceID})
	if err != nil {
		return nil, err
	}
	for _, sc := range scores {
		target, sensitive := scoreTarget(sc, spans, out, callSpans, rows)
		if target == nil {
			continue
		}
		var a attrs
		a.str(semconv.GenAIEvaluationName, sc.Name)
		if sc.Value != nil {
			a.add(semconv.GenAIEvaluationScoreValue, &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: *sc.Value}})
		}
		a.str(semconv.GenAIEvaluationScoreLabel, sc.Choice)
		a.str("bobr.score.source", sc.Source)
		if content == core.ContentFull && !sensitive {
			a.str(semconv.GenAIEvaluationExplanation, sc.Reason)
		}
		target.Events = append(target.Events, &tracepb.Span_Event{Name: evalEvent, TimeUnixNano: nanos(sc.CreatedAt), Attributes: a})
	}
	return req, nil
}

// appSpan is a stored span as OTLP: its ids, name, kind, times and status code, its stored attributes, its fields
// written back under the names ingest reads them from (empty ones left out, none a stored attribute holds), what
// task 08 reads to make a model-call span's row, and its events but the evaluation ones (the scores hold them).
func appSpan(s core.SpanRecord, row *core.CallRow) *tracepb.Span {
	traceID, _ := hex.DecodeString(s.TraceID)
	spanID, _ := hex.DecodeString(s.SpanID)
	p := &tracepb.Span{TraceId: traceID, SpanId: spanID, Name: s.Name, Kind: tracepb.Span_SpanKind(slices.Index(core.SpanKinds, s.Kind) + 1),
		StartTimeUnixNano: nanos(s.StartedAt), EndTimeUnixNano: nanos(s.EndedAt), Status: &tracepb.Status{Code: statusCodes[s.Status]}}
	if s.ParentSpanID != "" {
		p.ParentSpanId, _ = hex.DecodeString(s.ParentSpanID)
	}
	var a attrs
	usage := false // the bobr family made the row: only beside bobr.usage.* does it read bobr.operation as a model call
	for _, k := range slices.Sorted(maps.Keys(s.Attributes)) {
		a.add(k, str(s.Attributes[k]))
		usage = usage || strings.HasPrefix(k, "bobr.usage.")
	}
	put := func(k string, v *commonpb.AnyValue) {
		if _, stored := s.Attributes[k]; !stored && v != nil {
			a.add(k, v)
		}
	}
	text := func(v string) *commonpb.AnyValue {
		if v == "" {
			return nil
		}
		return str(v)
	}
	op := s.Operation
	if row != nil && !usage {
		op = "" // task 08 names the row's operation again from the same attributes
	}
	for _, f := range [][2]string{{"bobr.span.type", s.Type}, {"bobr.level", s.Level}, {"bobr.operation", op},
		{"bobr.trace.name", s.TraceName}, {"bobr.user", s.UserID}, {"bobr.session", s.SessionID}, {"bobr.tenant", s.Tenant},
		{"bobr.environment", s.Environment}, {"bobr.release", s.Release}, {"bobr.version", s.Version}} {
		put(f[0], text(f[1]))
	}
	if len(s.Tags) > 0 {
		tags := make([]*commonpb.AnyValue, len(s.Tags))
		for i, t := range s.Tags {
			tags[i] = str(t)
		}
		put("bobr.tags", &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{Values: tags}}})
	}
	for _, k := range slices.Sorted(maps.Keys(s.TraceMetadata)) {
		put("bobr.metadata."+k, text(s.TraceMetadata[k]))
	}
	if s.Type == core.SpanTypeTool {
		put(semconv.GenAIToolName, text(s.Tool))
	}
	if s.Type == core.SpanTypeAgent {
		put(semconv.GenAIAgentName, text(s.Agent))
	}
	put("error.type", text(s.ErrorType))
	if s.Sensitive {
		put("bobr.sensitive", &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}})
	}
	if row != nil {
		op := string(row.Type)
		switch row.Type {
		case "":
			op = semconv.GenAIOperationNameChat
		case core.TypeEmbedding:
			op = semconv.GenAIOperationNameEmbeddings
		}
		put(semconv.GenAIOperationName, text(op))
		put(semconv.GenAIProviderName, text(row.Vendor))
		u := row.Usage
		for _, n := range []struct {
			name string
			v    int64
		}{{semconv.GenAIUsageInputTokens, u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens},
			{semconv.GenAIUsageCacheReadInputTokens, u.CacheReadTokens},
			{semconv.GenAIUsageCacheWriteInputTokens, u.CacheWriteTokens + u.CacheWriteLongTokens},
			{semconv.GenAIUsageOutputTokens, u.OutputTokens + u.ReasoningTokens},
			{semconv.GenAIUsageReasoningOutputTokens, u.ReasoningTokens}} {
			if n.v != 0 {
				put(n.name, &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: n.v}})
			}
		}
	}
	model := s.Model
	if row != nil {
		model = cmp.Or(model, row.VendorModel)
	}
	put(semconv.GenAIRequestModel, text(model))
	p.Attributes = a
	for _, ev := range s.Events {
		if ev.Name != evalEvent {
			p.Events = append(p.Events, event(ev.Name, ev.At, ev.Attributes))
		}
	}
	return p
}

// spanText puts an app span's text on it as 44's span route reads it: the capture under the span's id, each
// side a JSON object of attribute name to value. Each key becomes an attribute of that name (a string as it is,
// anything else as compact JSON), but the output's status_message (the status message) and exceptions (each an
// exception event, in place of the stored ones). No reader or no capture puts nothing.
func spanText(ctx context.Context, tr TextReader, project, id string, p *tracepb.Span) {
	if tr == nil {
		return
	}
	reqJSON, respJSON, _, err := tr.Read(ctx, project, id)
	if err != nil {
		return
	}
	var in, out map[string]json.RawMessage
	_ = json.Unmarshal(reqJSON, &in)
	_ = json.Unmarshal(respJSON, &out)
	a := attrs(p.Attributes)
	for side, m := range []map[string]json.RawMessage{in, out} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			switch v := m[k]; {
			case k == "truncated":
			case side == 1 && k == "status_message":
				_ = json.Unmarshal(v, &p.Status.Message)
			case side == 1 && k == "exceptions":
				var exc []core.SpanException
				if json.Unmarshal(v, &exc) != nil || len(exc) == 0 {
					continue
				}
				p.Events = slices.DeleteFunc(p.Events, func(e *tracepb.Span_Event) bool { return e.Name == "exception" })
				for _, x := range exc {
					p.Events = append(p.Events, event("exception", x.Time, map[string]string{
						"exception.type": x.Type, "exception.message": x.Message, "exception.stacktrace": x.Stacktrace}))
				}
			default:
				var s string
				if json.Unmarshal(v, &s) != nil {
					var b bytes.Buffer
					if json.Compact(&b, v) != nil {
						continue
					}
					s = b.String()
				}
				a.str(k, s)
			}
		}
	}
	p.Attributes = a
}

// scoreTarget answers the span a score goes on and whether its target is sensitive: the stored span it names;
// else, for a score on a call, that call's span when the trace's calls built one, else the stored span of its
// row; else the root; and with no app span, the first call span.
func scoreTarget(sc core.Score, spans []core.SpanRecord, out, calls []*tracepb.Span, rows []core.CallRow) (*tracepb.Span, bool) {
	at := func(match func(core.SpanRecord) bool) int { return slices.IndexFunc(spans, match) }
	callSensitive := func(callID string) bool {
		return slices.ContainsFunc(rows, func(r core.CallRow) bool { return r.CallID == callID && r.Sensitive })
	}
	if i := at(func(s core.SpanRecord) bool { return s.SpanID == sc.SpanID }); sc.SpanID != "" && i >= 0 {
		return out[i], spans[i].Sensitive
	}
	if sc.CallID != "" {
		for _, c := range calls {
			if c.Kind == tracepb.Span_SPAN_KIND_SERVER && stringAttr(c, "bobr.call_id") == sc.CallID {
				return c, callSensitive(sc.CallID)
			}
		}
		if i := at(func(s core.SpanRecord) bool { return s.CallID == sc.CallID }); i >= 0 {
			return out[i], spans[i].Sensitive
		}
	}
	if root, ok := Root(spans); ok {
		i := at(func(s core.SpanRecord) bool { return s.SpanID == root.SpanID })
		return out[i], root.Sensitive
	}
	for _, c := range calls {
		if c.Kind == tracepb.Span_SPAN_KIND_SERVER {
			return c, callSensitive(stringAttr(c, "bobr.call_id"))
		}
	}
	return nil, false
}

// SendInput is one traces send: the exporter with its content mode and legacy flag, and the traces to send.
type SendInput struct {
	Exporter, Content string
	Legacy            bool
	Where             []core.Filter
	Since, Until      time.Time
	DryRun            bool
}

// SendResult is what a send sent, or on a dry run would send.
type SendResult struct {
	Exporter string    `json:"exporter"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`
	DryRun   bool      `json:"dry_run"`
	Traces   int64     `json:"traces"`
	Spans    int64     `json:"spans"`
}

// Send pages the matching traces and posts each through d.Spans.Send, at most sendPerSecond a second; a dry run
// counts the traces and their summaries' spans. A failed POST is logged at Warn with the project, the exporter and
// the error (never the endpoint, never text) and the run goes on. It returns when the window is done, when ctx ends,
// or when the exporter is removed or disabled (Spans.Send's core.ErrNotFound or core.ErrInvalid).
func Send(ctx context.Context, d ExportDeps, log *slog.Logger, project string, in SendInput) (SendResult, error) {
	res := SendResult{Exporter: in.Exporter, Since: in.Since, Until: in.Until, DryRun: in.DryRun}
	tick := time.NewTicker(time.Second / sendPerSecond)
	defer tick.Stop()
	f := core.TraceFilter{Where: in.Where, Since: in.Since, Until: in.Until, Limit: sendPage}
	for {
		page, next, err := d.Store.ListTraces(ctx, project, f)
		if err != nil {
			return res, err
		}
		for _, t := range page {
			if in.DryRun {
				res.Traces, res.Spans = res.Traces+1, res.Spans+t.Spans
				continue
			}
			select {
			case <-ctx.Done():
				return res, ctx.Err()
			case <-tick.C:
			}
			req, err := Build(ctx, d, project, t.TraceID, in.Content, in.Legacy)
			if err == nil {
				var n int
				n, err = d.Spans.Send(ctx, project, in.Exporter, req)
				res.Spans += int64(n)
				if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid) {
					return res, err // the exporter was removed or disabled, or its headers broke: no later trace can go
				}
			}
			if err != nil {
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				log.Warn("traces send: a trace was not sent", "project", project, "exporter", in.Exporter, "err", err)
				continue
			}
			res.Traces++
		}
		if next == "" {
			return res, nil
		}
		f.Cursor = next
	}
}

// attrs builds OTLP attributes in the order they are added.
type attrs []*commonpb.KeyValue

func (a *attrs) add(k string, v *commonpb.AnyValue) {
	*a = append(*a, &commonpb.KeyValue{Key: k, Value: v})
}

// str adds a string attribute, leaving out "".
func (a *attrs) str(k, v string) {
	if v != "" {
		a.add(k, str(v))
	}
}

func str(v string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}
}

// event is a span event with its attributes as strings, in key order, empty ones left out.
func event(name string, at time.Time, m map[string]string) *tracepb.Span_Event {
	var a attrs
	for _, k := range slices.Sorted(maps.Keys(m)) {
		a.str(k, m[k])
	}
	return &tracepb.Span_Event{Name: name, TimeUnixNano: nanos(at), Attributes: a}
}

// stringAttr is a span's string attribute k, "" when absent.
func stringAttr(s *tracepb.Span, k string) string {
	for _, kv := range s.GetAttributes() {
		if kv.GetKey() == k {
			return kv.GetValue().GetStringValue()
		}
	}
	return ""
}

// nanos is t in Unix nanoseconds; 0 for the zero time.
func nanos(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	return uint64(t.UnixNano())
}
