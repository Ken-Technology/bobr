// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"encoding/json"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Tools, tool calls, tool results and JSON output toward an Anthropic-format vendor. An error names a tool
// call by its id or a tool by its type, never the arguments, a result or a schema.

// jsonTool is the name of bobr's forced output tool. A caller's tool may not use it.
const jsonTool = "bobr_json"

// toolAsText reports whether a tool_use block is bobr's forced output tool, whose input is the answer's
// text. The decoder and the stream ask it.
func toolAsText(name string) bool { return name == jsonTool }

// emptySchema is the input_schema of a tool that has none: it takes no arguments.
var emptySchema = json.RawMessage(`{"type":"object","properties":{}}`)

// encodeTools writes req.Tools, req.ToolChoice and a JSON ResponseFormat onto w. JSON output goes in
// output_config.format when the target takes a JSON schema, else as the forced tool bobr_json, whose input
// is the answer: the decoder turns it back into text. The choice is made by the target's capabilities,
// never by the vendor's name.
func encodeTools(req *core.Request, t core.Target, w *wireRequest) error {
	for _, tool := range req.Tools {
		if tool.Name == jsonTool {
			return badRequest("the tool name " + jsonTool + " is reserved")
		}
		b := wireBlock{"name": tool.Name, "input_schema": emptySchema}
		if len(tool.Schema) > 0 {
			b["input_schema"] = tool.Schema
		}
		if tool.Description != "" {
			b["description"] = tool.Description
		}
		if tool.Strict {
			b["strict"] = true
		}
		if c := cacheControl(tool.Cache); c != nil {
			b["cache_control"] = c
		}
		w.Tools = append(w.Tools, b)
	}
	if tc := req.ToolChoice; tc != nil {
		var b wireBlock
		switch tc.Mode {
		case "auto", "":
			b = wireBlock{"type": "auto"}
		case "none":
			b = wireBlock{"type": "none"}
		case "required":
			b = wireBlock{"type": "any"}
		case "tool":
			b = wireBlock{"type": "tool", "name": tc.Name}
		default:
			return badRequest("tool_choice mode must be auto, none, required or tool")
		}
		if tc.DisableParallel && tc.Mode != "none" {
			b["disable_parallel_tool_use"] = true
		}
		w.ToolChoice = b
	}

	rf := req.ResponseFormat
	switch {
	case rf == nil, rf.Type == "", rf.Type == "text":
		return nil
	case rf.Type != "json_schema" && rf.Type != "json_object":
		return badRequest("response_format type must be text, json_object or json_schema")
	}
	schema := rf.Schema
	if len(schema) == 0 {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	switch jsonOutputMode(req, t) {
	case "json_schema":
		format, err := json.Marshal(map[string]any{"type": "json_schema", "schema": schema})
		if err != nil {
			return badRequest("the response format's schema is not JSON")
		}
		if w.OutputConfig == nil {
			w.OutputConfig = &wireOutputConfig{}
		}
		w.OutputConfig.Format = format
		return nil
	case "tool":
		if len(req.Tools) > 0 {
			return badRequest("JSON output with tools needs a vendor that takes a JSON schema")
		}
		w.Tools = append(w.Tools, wireBlock{"name": jsonTool, "description": "Write the answer as JSON.", "input_schema": schema})
		w.ToolChoice = wireBlock{"type": "tool", "name": jsonTool}
		return nil
	}
	// Each mode has its branch: a type the check above let through is refused, never sent as the forced tool.
	return badRequest("response_format type must be text, json_object or json_schema")
}

// jsonOutputMode is how a request's response format is sent to target t, for Response.SchemaMode:
// "json_schema" in output_config.format, "tool" as the forced tool bobr_json, or "" when no JSON
// output is asked. encodeTools follows it.
func jsonOutputMode(req *core.Request, t core.Target) string {
	rf := req.ResponseFormat
	switch {
	case rf == nil || (rf.Type != "json_schema" && rf.Type != "json_object"):
		return ""
	case rf.Type == "json_schema" && takesJSONSchema(t):
		return "json_schema"
	}
	return "tool"
}

// takesJSONSchema reports whether the target takes output_config.format: yes, unless the route vendor's
// capabilities are set and say it does not.
func takesJSONSchema(t core.Target) bool {
	return t.Route.Capabilities == nil || t.Route.Capabilities.JSONSchema
}

// toolBlocks returns the blocks a message adds for tools: one tool_use block per ToolCall of an assistant
// message, or the tool_result block of a tool message. Any other message adds none.
func toolBlocks(m core.Message) ([]wireBlock, error) {
	switch {
	case m.Role == core.RoleAssistant:
		blocks := make([]wireBlock, 0, len(m.ToolCalls))
		for _, c := range m.ToolCalls {
			input := c.Arguments
			if !wirePresent(input) {
				input = json.RawMessage("{}")
			} else if !json.Valid(input) {
				return nil, badRequest("tool call " + wireCut(c.ID, 64) + " has arguments that are not JSON")
			}
			blocks = append(blocks, wireBlock{"type": "tool_use", "id": c.ID, "name": c.Name, "input": input})
		}
		return blocks, nil
	case m.Role == core.RoleTool:
		content := make([]wireBlock, 0, len(m.Content))
		var hint *core.CacheHint // the last part's hint, which may make no block (empty text)
		for _, p := range m.Content {
			if p.Cache != nil {
				hint = p.Cache
			}
			if p.Type == core.PartText || p.ImageURL != "" {
				// The part's fields say all Anthropic takes, and its Raw may be another format's block. An image
				// decoded from Anthropic's own format with an ImageURL never has Raw.
				p.Raw = nil
			}
			b, err := wirePartBlock(p, "anthropic")
			if err != nil {
				return nil, err
			}
			if b != nil {
				content = append(content, b)
			}
		}
		b := wireBlock{"type": "tool_result", "tool_use_id": m.ToolCallID}
		if len(content) > 0 {
			b["content"] = content
		}
		// A breakpoint goes on the tool_result block, as Anthropic's callers send it: finishCache sees only the
		// blocks of a message's content, not the blocks inside a tool result.
		for _, c := range content {
			if cc, ok := c["cache_control"]; ok {
				delete(c, "cache_control")
				b["cache_control"] = cc
			}
		}
		if _, ok := b["cache_control"]; !ok {
			if cc := cacheControl(hint); cc != nil {
				b["cache_control"] = cc
			}
		}
		if m.IsError {
			b["is_error"] = true
		}
		return []wireBlock{b}, nil
	}
	return nil, nil
}
