// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"cmp"

	"github.com/Ken-Technology/bobr/internal/core"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// A kept span's fields. Observability task 42 fills it with the full attribute mapping.

// spanTypes maps gen_ai.operation.name to a span type; any other value is "span".
var spanTypes = map[string]string{
	"chat": core.SpanTypeGeneration, "text_completion": core.SpanTypeGeneration, "generate_content": core.SpanTypeGeneration,
	"embeddings":   core.SpanTypeEmbedding,
	"invoke_agent": core.SpanTypeAgent, "create_agent": core.SpanTypeAgent, "invoke_runner": core.SpanTypeAgent,
	"invoke_workflow": core.SpanTypeChain, "plan": core.SpanTypeChain,
	"execute_tool": core.SpanTypeTool,
	"retrieval":    core.SpanTypeRetriever, "search_memory": core.SpanTypeRetriever,
}

// mapSpanRecord maps a kept span to its row in spans: every field read from its attributes, status
// and events. keepSpans sets ID, Project, Caller, ReceivedAt, ViaGateway, Sensitive, CallID and
// HasText after it, so it leaves those.
//
// This stub maps the ids, the name (through clip: control characters dropped, as Postgres refuses NUL, and cut
// to maxText, 256 bytes, at a character boundary), the times, the kind, the status and level, the service,
// the type, and a model call's operation and model.
func mapSpanRecord(s *spanIn) core.SpanRecord {
	sp := s.span
	rec := core.SpanRecord{
		TraceID: sp.TraceID, SpanID: sp.SpanID, ParentSpanID: sp.ParentID,
		Name:      clip(sp.Name),
		Type:      cmp.Or(spanTypes[s.attr("gen_ai.operation.name")], core.SpanTypeSpan),
		Kind:      core.SpanKinds[0],
		StartedAt: sp.Start.UTC(), EndedAt: sp.End.UTC(), LatencyMS: max(0, sp.End.Sub(sp.Start).Milliseconds()),
		Status: core.SpanStatusUnset, Level: core.SpanLevelDefault,
		Service: clip(s.resource[attrServiceName]),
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
	if s.row != nil {
		rec.Operation, rec.Model = s.row.Operation, s.row.VendorModel
	}
	return rec
}
