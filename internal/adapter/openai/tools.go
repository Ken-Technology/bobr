// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Tools, tool calls, tool results and JSON output in OpenAI's chat completions format. An error names a
// tool call by its id or a tool by its type, never the arguments, a result or a schema.

var errFunctions = errors.New("use tools instead of functions")

// toolCall is one entry of an assistant message's tool_calls, in a request and in an answer.
type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// decodeTools reads tools, tool_choice and parallel_tool_calls onto req. functions and function_call,
// the older form of tools, are refused.
func decodeTools(top map[string]json.RawMessage, req *core.Request) error {
	if present(top["functions"]) || present(top["function_call"]) {
		return errFunctions
	}
	if raw := top["tools"]; present(raw) {
		var tools []struct {
			Type     string `json:"type"`
			Function *struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
				Strict      *bool           `json:"strict"`
			} `json:"function"`
		}
		if json.Unmarshal(raw, &tools) != nil {
			return errors.New("tools must be an array of tool objects")
		}
		for _, t := range tools {
			switch {
			case t.Type == "":
				return errors.New("each tool needs a type")
			case t.Type != "function":
				return fmt.Errorf("%s tools are not supported yet", cut(t.Type, 40))
			case t.Function == nil || t.Function.Name == "":
				return errors.New("each function tool needs a function with a name")
			}
			tool := core.Tool{Name: t.Function.Name, Description: t.Function.Description,
				Strict: t.Function.Strict != nil && *t.Function.Strict}
			if present(t.Function.Parameters) {
				tool.Schema = t.Function.Parameters
			}
			req.Tools = append(req.Tools, tool)
		}
	}
	if raw := top["tool_choice"]; present(raw) {
		var mode string
		var fn struct {
			Type     string `json:"type"`
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		switch {
		case json.Unmarshal(raw, &mode) == nil && (mode == "auto" || mode == "none" || mode == "required"):
			req.ToolChoice = &core.ToolChoice{Mode: mode}
		case json.Unmarshal(raw, &fn) == nil && fn.Type == "function" && fn.Function.Name != "":
			req.ToolChoice = &core.ToolChoice{Mode: "tool", Name: fn.Function.Name}
		default:
			return errors.New(`tool_choice must be "auto", "none", "required" or a function with a name`)
		}
	}
	var parallel *bool
	if err := field(top, "parallel_tool_calls", &parallel); err != nil {
		return err
	}
	if parallel != nil && !*parallel {
		// With no tools, a choice bobr made up would reach the vendor as a tool_choice the caller never sent.
		if req.ToolChoice == nil && len(req.Tools) > 0 {
			req.ToolChoice = &core.ToolChoice{Mode: "auto"}
		}
		if req.ToolChoice != nil {
			req.ToolChoice.DisableParallel = true
		}
	}
	return nil
}

// decodeResponseFormat reads response_format onto req. {"type": "text"} is the default and sets nothing.
func decodeResponseFormat(raw json.RawMessage, req *core.Request) error {
	if !present(raw) {
		return nil
	}
	var f struct {
		Type       string `json:"type"`
		JSONSchema *struct {
			Name   string          `json:"name"`
			Schema json.RawMessage `json:"schema"`
			Strict *bool           `json:"strict"`
		} `json:"json_schema"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return errors.New("response_format must be an object with a type")
	}
	switch f.Type {
	case "text":
	case "json_object":
		req.ResponseFormat = &core.ResponseFormat{Type: "json_object"}
	case "json_schema":
		if f.JSONSchema == nil {
			return errors.New("response_format json_schema needs a json_schema object")
		}
		rf := &core.ResponseFormat{Type: "json_schema", Name: f.JSONSchema.Name,
			Strict: f.JSONSchema.Strict != nil && *f.JSONSchema.Strict}
		if present(f.JSONSchema.Schema) {
			rf.Schema = f.JSONSchema.Schema
		}
		req.ResponseFormat = rf
	default:
		return errors.New("response_format type must be text, json_object or json_schema")
	}
	return nil
}

// decodeToolCalls reads an assistant message's tool_calls. Each call's arguments, a string of JSON, become
// its Arguments: "" is {}, and text that is not JSON is refused.
func decodeToolCalls(raw json.RawMessage) ([]core.ToolCall, error) {
	if !present(raw) {
		return nil, nil
	}
	var calls []toolCall
	if json.Unmarshal(raw, &calls) != nil {
		return nil, errors.New("tool_calls must be an array of tool calls")
	}
	if len(calls) == 0 {
		return nil, nil
	}
	out := make([]core.ToolCall, 0, len(calls))
	for _, c := range calls {
		if c.Type != "" && c.Type != "function" {
			return nil, fmt.Errorf("%s tool calls are not supported yet", cut(c.Type, 40))
		}
		if c.ID == "" || c.Function.Name == "" {
			return nil, errors.New("each tool call needs an id and a function name")
		}
		args, ok := toolArguments(c.Function.Arguments)
		if !ok {
			return nil, fmt.Errorf("tool call %s has arguments that are not JSON", cut(c.ID, 64))
		}
		out = append(out, core.ToolCall{ID: c.ID, Name: c.Function.Name, Arguments: args})
	}
	return out, nil
}

// toolArguments turns a call's arguments string into JSON: "" (or only spaces) is {}; ok is false for text
// that is not one JSON value.
func toolArguments(s string) (json.RawMessage, bool) {
	if strings.TrimSpace(s) == "" {
		return json.RawMessage("{}"), true
	}
	if !json.Valid([]byte(s)) {
		return nil, false
	}
	return json.RawMessage(s), true
}

// decodeToolMessage reads a role "tool" message: its tool_call_id and its content, already decoded. OpenAI takes
// only text in a tool message, so another part is refused.
func decodeToolMessage(m map[string]json.RawMessage, content []core.ContentPart) (core.Message, error) {
	var id string
	if present(m["tool_call_id"]) && json.Unmarshal(m["tool_call_id"], &id) != nil {
		return core.Message{}, errors.New("tool_call_id must be a string")
	}
	if id == "" {
		return core.Message{}, errors.New("a tool message needs a tool_call_id")
	}
	for _, p := range content {
		if p.Type != core.PartText {
			return core.Message{}, errors.New("a tool message's content must be text")
		}
	}
	return core.Message{Role: core.RoleTool, ToolCallID: id, Content: content}, nil
}

// encodeTools writes req.Tools, req.ToolChoice and a JSON req.ResponseFormat onto out.
func encodeTools(req *core.Request, out map[string]any) error {
	if len(req.Tools) > 0 {
		tools := make([]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			fn := map[string]any{"name": t.Name}
			if t.Description != "" {
				fn["description"] = t.Description
			}
			if len(t.Schema) > 0 {
				fn["parameters"] = t.Schema
			}
			if t.Strict {
				fn["strict"] = true
			}
			tools = append(tools, map[string]any{"type": "function", "function": fn})
		}
		out["tools"] = tools
	}
	if tc := req.ToolChoice; tc != nil {
		switch tc.Mode {
		case "":
		case "auto", "none", "required":
			out["tool_choice"] = tc.Mode
		case "tool":
			out["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": tc.Name}}
		default:
			return errors.New("tool_choice mode must be auto, none, required or tool")
		}
		if tc.DisableParallel {
			out["parallel_tool_calls"] = false
		}
	}
	rf := req.ResponseFormat
	switch jsonOutputMode(req) {
	case "json_object":
		out["response_format"] = map[string]string{"type": "json_object"}
	case "json_schema":
		name := rf.Name
		if name == "" {
			name = "response" // OpenAI requires a name
		}
		js := map[string]any{"name": name, "strict": rf.Strict}
		if len(rf.Schema) > 0 {
			js["schema"] = rf.Schema
		}
		out["response_format"] = map[string]any{"type": "json_schema", "json_schema": js}
	default:
		if rf != nil && rf.Type != "" && rf.Type != "text" {
			return errors.New("response_format type must be text, json_object or json_schema")
		}
	}
	return nil
}

// jsonOutputMode is how a request's response format is sent to an OpenAI-format vendor, for
// Response.SchemaMode: "json_object", "json_schema", or "" when no JSON output is asked.
func jsonOutputMode(req *core.Request) string {
	if rf := req.ResponseFormat; rf != nil && (rf.Type == "json_object" || rf.Type == "json_schema") {
		return rf.Type
	}
	return ""
}

// encodeToolTurn writes a tool message, or an assistant message with tool calls. raw says whether a part's Raw
// may be written (the request came in OpenAI's format).
func encodeToolTurn(m core.Message, raw bool) (any, error) {
	if m.Role == core.RoleTool {
		// OpenAI has no field for IsError: the result's text has to say it.
		var text strings.Builder
		for _, p := range m.Content {
			if p.Type != core.PartText {
				return nil, fmt.Errorf("a tool result with a %s part cannot be sent to an OpenAI-format vendor", cut(string(p.Type), 40))
			}
			text.WriteString(p.Text)
		}
		return map[string]any{"role": "tool", "tool_call_id": m.ToolCallID, "content": text.String()}, nil
	}
	content, err := encodeContent(m.Content, raw)
	if err != nil {
		return nil, err
	}
	calls, err := encodeToolCalls(m.ToolCalls)
	if err != nil {
		return nil, err
	}
	return map[string]any{"role": string(m.Role), "content": content, "tool_calls": calls}, nil
}

// encodeToolCalls writes tool calls with their arguments as a string. The string is the compact form of
// Arguments (json.Compact), so the same call always gives the same string, whichever format it came in.
func encodeToolCalls(calls []core.ToolCall) ([]toolCall, error) {
	out := make([]toolCall, 0, len(calls))
	for _, c := range calls {
		args := c.Arguments
		if len(bytes.TrimSpace(args)) == 0 {
			args = json.RawMessage("{}")
		}
		var b bytes.Buffer
		if json.Compact(&b, args) != nil {
			return nil, fmt.Errorf("tool call %s has arguments that are not JSON", cut(c.ID, 64))
		}
		tc := toolCall{ID: c.ID, Type: "function"}
		tc.Function.Name, tc.Function.Arguments = c.Name, b.String()
		out = append(out, tc)
	}
	return out, nil
}
