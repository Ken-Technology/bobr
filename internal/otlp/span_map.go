// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// A kept span's fields (observability task 42): every field of its row from its attributes, status and
// events, by the families' span rules in span_families.go. Text never reaches a column.

// mapSpanRecord maps a kept span to its row in spans: every field read from its attributes, status
// and events. While capture is off for the span (s.keep set), its attributes, trace metadata and event
// attributes hold only the names the capture-off allowlist keeps (span_allow.go), its name, trace name, tags, event
// names and the tool or agent its name stands for only name-shaped values (nameShaped: a name that is not becomes
// the span's type, any other value is left out), and DroppedAttributes counts the rest. keepSpans sets ID, Project,
// Caller, ReceivedAt, ViaGateway, CaptureOff, Sensitive, CallID and HasText after it, so it leaves those.
//
// The name goes through clip (control characters dropped, as Postgres refuses NUL, and cut to maxText, 256
// bytes, at a character boundary), as every text field does. It is pure: no store, no clock, no log.
func mapSpanRecord(s *spanIn) core.SpanRecord {
	sp := s.span
	rec := core.SpanRecord{
		TraceID: sp.TraceID, SpanID: sp.SpanID, ParentSpanID: sp.ParentID,
		Name:      clip(sp.Name),
		Kind:      core.SpanKinds[0],
		StartedAt: sp.Start.UTC(), EndedAt: sp.End.UTC(), LatencyMS: max(0, sp.End.Sub(sp.Start).Milliseconds()),
		Status: core.SpanStatusUnset, Level: core.SpanLevelDefault,
		Service: clip(cut(s.resource[attrServiceName], maxText+keepRoom)),
	}
	if k := int(s.raw.GetKind()); k >= 1 && k <= len(core.SpanKinds) {
		rec.Kind = core.SpanKinds[k-1]
	}
	switch s.raw.GetStatus().GetCode() {
	case tracepb.Status_STATUS_CODE_OK:
		rec.Status = core.SpanStatusOK
	case tracepb.Status_STATUS_CODE_ERROR:
		rec.Status, rec.Level = core.SpanStatusError, core.SpanLevelError
	}

	used := map[string]bool{attrServiceName: true} // every attribute a field took: it stays out of attributes
	use := func(from string) {
		if from != "" {
			used[from] = true
		}
	}
	take := func(f spanField) string {
		v, from := readField(s, f)
		use(from)
		return v
	}
	model, modelFrom := modelOf(s)
	rec.Type = spanType(s, take, model)
	if v, from := readField(s, sfLevel); slices.Contains(core.SpanLevels, strings.ToLower(cut(v, maxWord))) {
		rec.Level, used[from] = strings.ToLower(v), true
	}
	rec.ErrorType = fieldText(errorType(s, used))
	if op := take(sfOperation); s.row != nil {
		rec.Operation = s.row.Operation
	} else {
		rec.Operation = fieldText(op)
	}
	// While capture is off, a name that is not name-shaped is not kept: the span takes its type for a name, and the
	// tool or agent its name stands for, and the trace name, are left out. Each counts once in DroppedAttributes.
	dropped, name := 0, sp.Name
	if s.keep != nil && rec.Name != "" && !nameShaped(s, rec.Name) {
		rec.Name, name = rec.Type, ""
		dropped++
	}
	switch rec.Type {
	case core.SpanTypeTool:
		rec.Tool = fieldText(cmp.Or(take(sfTool), name))
	case core.SpanTypeAgent:
		rec.Agent = fieldText(cmp.Or(take(sfAgent), name))
	case core.SpanTypeGeneration, core.SpanTypeEmbedding:
		if model != "" {
			rec.Model, used[modelFrom] = fieldText(model), true
		}
	}
	rec.TraceName, rec.UserID = fieldText(take(sfTraceName)), fieldText(take(sfUser))
	if s.keep != nil && rec.TraceName != "" && !nameShaped(s, rec.TraceName) {
		rec.TraceName = ""
		dropped++
	}
	rec.SessionID, rec.Tenant = fieldText(take(sfSession)), fieldText(take(sfTenant))
	rec.Environment, rec.Release = fieldText(take(sfEnvironment)), fieldText(take(sfRelease))
	rec.Version = fieldText(take(sfVersion))

	tags, from := readTags(s)
	for _, t := range tags {
		if s.keep == nil || isName(t) {
			rec.Tags = append(rec.Tags, t)
		} else {
			dropped++
		}
	}
	use(from)
	meta, took := readMetadata(s)
	rec.TraceMetadata = meta
	for name := range took {
		used[name] = true
	}
	var droppedAttrs, droppedEvents int
	rec.Attributes, droppedAttrs = readAttributes(s, used)
	rec.Events, droppedEvents = readEvents(s)
	rec.DroppedAttributes = droppedAttrs + droppedEvents + dropped
	return rec
}

// spanType is the explicit type (lowercased; one outside the ten is span), else the first family's type
// rule by rank that names one, else generation when a model attribute is present, else span.
func spanType(s *spanIn, take func(spanField) string, model string) string {
	if v := take(sfType); v != "" {
		if t := strings.ToLower(cut(v, maxWord)); slices.Contains(core.SpanTypes, t) {
			return t
		}
		return core.SpanTypeSpan
	}
	for _, fam := range families() {
		if rule := spanFamilies[fam.Name].Type; rule != nil {
			if t := rule(s); t != "" {
				return t
			}
		}
	}
	if model != "" {
		return core.SpanTypeGeneration
	}
	return core.SpanTypeSpan
}

// errorType is error.type (own, then resource), else the exception.type of the first event named exception.
func errorType(s *spanIn, used map[string]bool) string {
	if v := cmp.Or(s.own[attrErrorType], s.resource[attrErrorType]); v != "" {
		used[attrErrorType] = true
		return v
	}
	for _, ev := range s.raw.GetEvents() {
		if ev.GetName() == "exception" {
			a := Attrs{}
			addAttrs(a, ev.GetAttributes())
			return a["exception.type"]
		}
	}
	return ""
}
