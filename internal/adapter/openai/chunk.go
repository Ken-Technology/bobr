// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"encoding/json"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// chunkIn is a chat.completion.chunk as a vendor sends it: only the keys bobr reads.
type chunkIn struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage json.RawMessage `json:"usage"`
}

// DecodeChunk reads one chat.completion.chunk, the data of one event. Its error is always a *core.VendorError.
// An error event (a top-level "error" object) is refused for a content filter, billing when its code or type says
// the account cannot pay, or when it has no code and its message does (as classify reads them on a 429), and
// server_error otherwise, with HTTP status 200: the vendor answered, so its message is the vendor's text.
// Keys bobr does not read (role, refusal, reasoning_content, logprobs and the rest) are ignored.
func DecodeChunk(data []byte) (*core.Chunk, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) != nil || top == nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: 200, Message: "the vendor sent an event that is not a JSON object"}
	}
	if present(top["error"]) {
		var e struct {
			Message string `json:"message"`
			Type    any    `json:"type"`
			Code    any    `json:"code"`
		}
		_ = json.Unmarshal(top["error"], &e)
		code, _ := e.Code.(string)
		typ, _ := e.Type.(string)
		ve := &core.VendorError{Kind: core.ErrServer, HTTPStatus: 200, Message: cut(e.Message, 300)}
		switch {
		case code == "content_filter", code == "content_policy_violation":
			ve.Kind = core.ErrRefused
		case billingError(e.Code, typ), billingByMessage(e.Code, e.Message):
			ve.Kind = core.ErrBilling
		}
		return nil, ve
	}
	var in chunkIn
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: 200, Message: "the vendor sent an event that is not a chat completion chunk"}
	}
	c := &core.Chunk{ID: in.ID, VendorModel: in.Model}
	if present(in.Usage) {
		u := decodeUsage(in.Usage)
		c.Usage = &u
	}
	if len(in.Choices) == 0 {
		return c, nil
	}
	ch := in.Choices[0]
	var text string
	if json.Unmarshal(ch.Delta.Content, &text) == nil && text != "" {
		c.Content = []core.ContentPart{{Type: core.PartText, Text: text}}
	}
	for _, tc := range ch.Delta.ToolCalls {
		c.ToolCalls = append(c.ToolCalls, core.ToolCallDelta{Index: tc.Index, ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
	}
	if ch.FinishReason != nil {
		c.FinishReason = *ch.FinishReason
	}
	return c, nil
}

// chunkOut is a chat.completion.chunk as bobr writes it, with its keys in the order OpenAI sends them.
type chunkOut struct {
	ID      string           `json:"id"`
	Object  string           `json:"object"`
	Created int64            `json:"created"`
	Model   string           `json:"model"`
	Choices []chunkChoiceOut `json:"choices"`
	Usage   *usage           `json:"usage,omitempty"`
}

type chunkChoiceOut struct {
	Index        int           `json:"index"`
	Delta        chunkDeltaOut `json:"delta"`
	Logprobs     any           `json:"logprobs"`
	FinishReason *string       `json:"finish_reason"`
}

type chunkDeltaOut struct {
	Role      string             `json:"role,omitempty"`
	Content   *string            `json:"content,omitempty"`
	ToolCalls []toolCallDeltaOut `json:"tool_calls,omitempty"`
}

type toolCallDeltaOut struct {
	Index    int    `json:"index"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// EncodeChunk writes c as one chat.completion.chunk with the given id, model and created time. With role, the
// delta starts with "role": "assistant". It writes c's text, tool call deltas and finish reason, never its usage.
// Thinking parts are left out.
func EncodeChunk(c *core.Chunk, id, model string, created int64, role bool) ([]byte, error) {
	var d chunkDeltaOut
	var text strings.Builder
	for _, p := range c.Content {
		if p.Type == core.PartText {
			text.WriteString(p.Text)
		}
	}
	if role {
		d.Role = "assistant"
	}
	if s := text.String(); s != "" || role {
		d.Content = &s
	}
	for _, tc := range c.ToolCalls {
		o := toolCallDeltaOut{Index: tc.Index, ID: tc.ID}
		if tc.ID != "" {
			o.Type = "function"
		}
		o.Function.Name, o.Function.Arguments = tc.Name, tc.Arguments
		d.ToolCalls = append(d.ToolCalls, o)
	}
	ch := chunkChoiceOut{Delta: d}
	if c.FinishReason != "" {
		fr := c.FinishReason
		ch.FinishReason = &fr
	}
	return json.Marshal(chunkOut{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: []chunkChoiceOut{ch}})
}

// EncodeUsageChunk writes the usage chunk OpenAI sends last when a caller asks for usage: "choices": [] and the usage.
func EncodeUsageChunk(u core.Usage, id, model string, created int64) ([]byte, error) {
	eu := encodeUsage(u)
	return json.Marshal(chunkOut{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: []chunkChoiceOut{}, Usage: &eu})
}
