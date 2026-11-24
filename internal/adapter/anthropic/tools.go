// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import "github.com/Ken-Technology/bobr/internal/core"

// tools.go - the tools task replaces this file. Keep these signatures.

// encodeTools writes req.Tools, req.ToolChoice and a JSON ResponseFormat onto w. t is there so the
// tools task can choose by the target's capabilities. This release refuses them.
func encodeTools(req *core.Request, t core.Target, w *wireRequest) error {
	if len(req.Tools) > 0 || req.ToolChoice != nil {
		return badRequest("tools arrive in a later release")
	}
	if req.ResponseFormat != nil && req.ResponseFormat.Type != "" && req.ResponseFormat.Type != "text" {
		return badRequest("JSON output arrives in a later release")
	}
	return nil
}

// toolBlocks returns the blocks a message adds for tools: an assistant's tool_use blocks for its
// ToolCalls, or the tool_result block of a tool message. This release refuses both.
func toolBlocks(m core.Message) ([]wireBlock, error) {
	if len(m.ToolCalls) > 0 || m.Role == core.RoleTool {
		return nil, badRequest("tools arrive in a later release")
	}
	return nil, nil
}

// toolAsText reports whether a tool_use block with this name is bobr's own forced output tool, whose
// input is the answer's text. The decoder and the stream ask it. This release has none.
func toolAsText(name string) bool { return false }
