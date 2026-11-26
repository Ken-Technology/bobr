// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"strings"
	"sync"
)

// The attributes that hold a span's text (observability task 44). Their values are never a column: they become
// the span's capture (span_text.go), or nothing. Task 42's textAttr keeps the same names out of every column; the
// two lists must stay equal.

// spanTextSources lists the attributes whose values are span text (spec 3.3). prefix: every name starting with
// attr is one.
var spanTextSources = []struct {
	attr, side string // side "input" or "output"
	prefix     bool
}{
	// bobr.*
	{"bobr.input", "input", false},
	{"bobr.output", "output", false},
	// gen_ai.*
	{"gen_ai.system_instructions", "input", false},
	{"gen_ai.input.messages", "input", false},
	{"gen_ai.tool.call.arguments", "input", false},
	{"gen_ai.tool.definitions", "input", false},
	{"gen_ai.retrieval.query.text", "input", false},
	{"gen_ai.output.messages", "output", false},
	{"gen_ai.tool.call.result", "output", false},
	{"gen_ai.retrieval.documents", "output", false},
	// older gen_ai.*, traceloop.*
	{"gen_ai.prompt.", "input", true},
	{"traceloop.entity.input", "input", false},
	{"gen_ai.completion.", "output", true},
	{"traceloop.entity.output", "output", false},
	// langfuse.*
	{"langfuse.observation.input", "input", false},
	{"langfuse.trace.input", "input", false},
	{"langfuse.observation.output", "output", false},
	{"langfuse.trace.output", "output", false},
	// ai.*
	{"ai.prompt", "input", false},
	{"ai.prompt.messages", "input", false},
	{"ai.toolCall.args", "input", false},
	{"ai.response.text", "output", false},
	{"ai.response.object", "output", false},
	{"ai.response.toolCalls", "output", false},
	{"ai.toolCall.result", "output", false},
	// OpenInference
	{"input.value", "input", false},
	{"llm.input_messages.", "input", true},
	{"output.value", "output", false},
	{"llm.output_messages.", "output", true},
	{"retrieval.documents.", "output", true},
	// MLflow
	{"mlflow.spanInputs", "input", false},
	{"mlflow.spanOutputs", "output", false},
	// Beyond the spec's table: the other user text task 42 keeps out of every column (span_attrs.go's textNames
	// and textPrefixes; the embedding text is read in textSide).
	{"ai.value", "input", false},
	{"ai.values", "input", false},
	{"llm.prompt_template.variables", "input", false},
	{"llm.prompts", "input", false},
	{"llm.prompts.", "input", true},
	{"reranker.query", "input", false},
	{"reranker.input_documents.", "input", true},
	{"ai.response.reasoning", "output", false},
	{"ai.result.text", "output", false},
	{"ai.result.object", "output", false},
	{"ai.result.toolCalls", "output", false},
	{"reranker.output_documents.", "output", true},
	{"exception.message", "output", false},
	{"exception.stacktrace", "output", false},
}

// textSides is spanTextSources and every registered family's Text sources: exact names, and prefixes.
var textSides struct {
	once     sync.Once
	exact    map[string]string // name: side
	prefixes [][2]string       // prefix, side
}

// textSide answers "input" or "output" for an attribute that holds span text, else "". It reads spanTextSources
// and every registered family's Text sources: each Attr, and for a TextIndexed one every name starting Attr + "."
// (side "system" reads as "input"), built once.
func textSide(name string) string {
	textSides.once.Do(func() {
		textSides.exact = map[string]string{}
		add := func(attr, side string, prefix bool) {
			if prefix {
				textSides.prefixes = append(textSides.prefixes, [2]string{attr, side})
			} else {
				textSides.exact[attr] = side
			}
		}
		for _, src := range spanTextSources {
			add(src.attr, src.side, src.prefix)
		}
		for _, f := range families() {
			for _, src := range f.Text {
				side := src.Side
				if side == "system" {
					side = "input"
				}
				add(src.Attr, side, false)
				if src.Shape == TextIndexed {
					add(src.Attr+".", side, true)
				}
			}
		}
	})
	if side, ok := textSides.exact[name]; ok {
		return side
	}
	for _, p := range textSides.prefixes {
		if strings.HasPrefix(name, p[0]) {
			return p[1]
		}
	}
	if strings.HasPrefix(name, textEmbeddingPrefix) && strings.HasSuffix(name, textEmbeddingSuffix) {
		return "input" // OpenInference's embedded texts
	}
	return ""
}
