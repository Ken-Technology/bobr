// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The span rules of each attribute family (observability task 42): which attributes fill each field of a
// span row, which prefixes are trace metadata, and what type of span the family names. They are data, one
// entry per registered family name, beside the families' model-call tables, so no family file changes.

// spanField is a field of a span row that the families fill.
type spanField int

const (
	sfType spanField = iota // the explicit type
	sfLevel
	sfOperation
	sfTool
	sfAgent
	sfTraceName
	sfUser
	sfSession
	sfTenant
	sfEnvironment
	sfRelease
	sfVersion
	sfTags
)

// spanRules is one family's span rules: per field, the attributes to read in order; the prefixes whose keys
// become trace metadata; and the family's type rule.
type spanRules struct {
	Fields   map[spanField][]string
	Metadata []string // prefixes, like "bobr.metadata."; each key's rest is the metadata key
	// MetadataJSON are attributes holding a JSON object whose top-level keys are metadata keys, read after
	// every family's prefixes.
	MetadataJSON []string
	Type         func(s *spanIn) string // "" when the family names no type for this span
}

// spanFamilies are the span rules per registered family name.
var spanFamilies = map[string]spanRules{
	"bobr": {
		Fields: map[spanField][]string{
			sfType: {"bobr.span.type"}, sfLevel: {"bobr.level"}, sfOperation: {"bobr.operation"},
			sfTraceName: {"bobr.trace.name"}, sfUser: {"bobr.user"}, sfSession: {"bobr.session"},
			sfTenant: {"bobr.tenant"}, sfEnvironment: {"bobr.environment"}, sfRelease: {"bobr.release"},
			sfVersion: {"bobr.version"}, sfTags: {"bobr.tags"},
		},
		Metadata: []string{"bobr.metadata."},
	},
	"gen_ai": {
		Fields: map[spanField][]string{
			sfTool: {"gen_ai.tool.name"}, sfAgent: {"gen_ai.agent.name"},
			sfSession: {"gen_ai.conversation.id"}, sfVersion: {"gen_ai.agent.version"},
		},
		Type: genAIType,
	},
	"gen_ai_legacy": {},
	"langfuse": {
		Fields: map[spanField][]string{
			sfType: {"langfuse.observation.type"}, sfLevel: {"langfuse.observation.level"},
			sfTraceName: {"langfuse.trace.name"}, sfUser: {"langfuse.user.id"}, sfSession: {"langfuse.session.id"},
			sfEnvironment: {"langfuse.environment"}, sfRelease: {"langfuse.release"}, sfVersion: {"langfuse.version"},
			sfTags: {"langfuse.trace.tags"},
		},
		Metadata: []string{"langfuse.trace.metadata."},
	},
	"ai": {
		Fields: map[spanField][]string{sfOperation: {"ai.telemetry.functionId"}, sfTool: {"ai.toolCall.name"}},
		Type:   aiType,
	},
	"llm": {
		Fields:       map[spanField][]string{sfTool: {"tool.name"}},
		MetadataJSON: []string{"metadata"},
		Type:         openInferenceType,
	},
	"traceloop": {
		Fields: map[spanField][]string{
			sfTool: {"traceloop.entity.name"}, sfAgent: {"traceloop.entity.name"},
			sfTenant: {"traceloop.association.properties.customer_id"},
		},
		// customer_id is the tenant: a field's attribute is never a metadata key.
		Metadata: []string{"traceloop.association.properties."},
		Type:     traceloopType,
	},
}

// generalFields are attributes no family owns, read after every family.
var generalFields = map[spanField][]string{
	sfUser:        {"user.id", "enduser.id"},
	sfSession:     {"session.id"},
	sfEnvironment: {"deployment.environment.name", "deployment.environment"},
	sfRelease:     {attrServiceVersion},
	sfTags:        {"tag.tags"},
}

// attrServiceVersion is read as the release only from the resource: a span's own service.version is not.
const attrServiceVersion = "service.version"

// genAITypes maps gen_ai.operation.name to a span type.
var genAITypes = map[string]string{
	"chat": core.SpanTypeGeneration, "text_completion": core.SpanTypeGeneration, "generate_content": core.SpanTypeGeneration,
	"embeddings":   core.SpanTypeEmbedding,
	"invoke_agent": core.SpanTypeAgent, "create_agent": core.SpanTypeAgent, "invoke_runner": core.SpanTypeAgent,
	"invoke_workflow": core.SpanTypeChain, "plan": core.SpanTypeChain,
	"execute_tool": core.SpanTypeTool,
	"retrieval":    core.SpanTypeRetriever, "search_memory": core.SpanTypeRetriever,
}

// genAIType reads gen_ai.operation.name: another value ending in _memory is a tool, any other value a span.
func genAIType(s *spanIn) string {
	op := s.attr("gen_ai.operation.name")
	switch {
	case op == "":
		return ""
	case genAITypes[op] != "":
		return genAITypes[op]
	case strings.HasSuffix(op, "_memory"):
		return core.SpanTypeTool
	}
	return core.SpanTypeSpan
}

// openInferenceTypes maps openinference.span.kind to a span type.
var openInferenceTypes = map[string]string{
	"LLM": core.SpanTypeGeneration, "EMBEDDING": core.SpanTypeEmbedding, "TOOL": core.SpanTypeTool,
	"RETRIEVER": core.SpanTypeRetriever, "RERANKER": core.SpanTypeRetriever, "AGENT": core.SpanTypeAgent,
	"CHAIN": core.SpanTypeChain, "GUARDRAIL": core.SpanTypeGuardrail, "EVALUATOR": core.SpanTypeEvaluator,
}

// openInferenceType reads openinference.span.kind, in any case as the llm family does; another kind is a span.
func openInferenceType(s *spanIn) string {
	kind := strings.ToUpper(cut(s.attr(attrOpenInferenceKind), maxWord))
	if kind == "" {
		return ""
	}
	if t := openInferenceTypes[kind]; t != "" {
		return t
	}
	return core.SpanTypeSpan
}

// aiType reads ai.operationId, else the span name, as the Vercel AI SDK names its spans; another name no answer.
func aiType(s *spanIn) string {
	name := s.attr("ai.operationId")
	if name == "" {
		name = s.span.Name
	}
	switch {
	case name == "ai.toolCall":
		return core.SpanTypeTool
	case name == "ai.embed" || name == "ai.embedMany" || strings.HasPrefix(name, "ai.") && strings.HasSuffix(name, ".doEmbed"):
		return core.SpanTypeEmbedding
	case strings.HasPrefix(name, "ai.") && (strings.HasSuffix(name, ".doGenerate") || strings.HasSuffix(name, ".doStream")):
		return core.SpanTypeGeneration
	case name == "ai.generateText" || name == "ai.streamText" || name == "ai.generateObject" || name == "ai.streamObject":
		return core.SpanTypeChain
	}
	return ""
}

// traceloopTypes maps traceloop.span.kind to a span type; another kind no answer.
var traceloopTypes = map[string]string{
	"workflow": core.SpanTypeChain, "task": core.SpanTypeSpan, "agent": core.SpanTypeAgent, "tool": core.SpanTypeTool,
}

func traceloopType(s *spanIn) string { return traceloopTypes[s.attr("traceloop.span.kind")] }
