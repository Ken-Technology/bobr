// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// chatFromStream is Chat for a host whose dialect says upstream stream: it sends the call as ChatStream does, with
// "stream": true and the usage asked for as stream_usage says, reads the stream to its end, and answers what Chat
// answers for the same answer sent whole: the reasoning as a thinking part, then the text, the tool calls in the
// order they began, the finish reason, the refusal, and the usage of the last chunk that carried one, or what bobr
// counts (countedUsage) when none did. A tool call delta joins the call its index names, unless it names another id:
// that starts a new call, for a host that numbers no calls. An answer with no text and no tool call (refused when the
// finish reason is content_filter or the vendor sent a refusal), or a tool call whose arguments are not JSON, is the
// error Chat returns for it, with the response.
//
// A failure before the stream opens is the error Chat returns for the same answer. After it, an error event, a
// connection that broke, and a stream that ended before a chunk with a finish reason fail the call too; after that
// chunk the answer is whole, and nothing that follows fails it. Before the vendor's first output (text, reasoning or
// a tool call or a refusal) the route's rules pick what runs next, as after an error answer. After it the vendor
// already made and billed that output: the error is Committed, so the call is not sent again, and the response
// carries the usage the vendor reported, each count raised to what bobr counts of the request and of what it
// streamed (brokenUsage). A timeout or a cancel is not the vendor's failure: it carries that usage too, but the
// route's rules still decide, as for an answer that never came.
func (a *Adapter) chatFromStream(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	s, err := a.openStream(ctx, t, req)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	out := &core.Response{Format: "openai", SchemaMode: jsonOutputMode(req)}
	var (
		text, thinking strings.Builder
		calls          []*core.ToolCallDelta // in the order they began, each with its arguments joined
		at             = map[int]int{}       // the place in calls of the last call each index named
		usage          *core.Usage
	)
	output := func() bool { return text.Len() > 0 || thinking.Len() > 0 || len(calls) > 0 || s.refusal.Len() > 0 }
	fail := func(err error) (*core.Response, error) {
		var ve *core.VendorError
		if !errors.As(err, &ve) {
			ve = &core.VendorError{Kind: core.ErrServer, Message: "the answer ended early"}
		}
		if !output() {
			return nil, ve
		}
		out.Usage = s.brokenUsage(usage)
		if ve.Kind == core.ErrTimeout || ve.Kind == core.ErrCanceled {
			return out, ve // the call's own deadline or the caller ended it, not the vendor: the route's rules decide
		}
		e := *ve
		e.Committed = true
		return out, &e
	}
	for {
		c, err := s.Next(ctx)
		if err == io.EOF {
			break
		}
		if err != nil && out.FinishReason != "" {
			break // the answer is whole: what follows its finish chunk is read only for the usage
		}
		if err != nil {
			return fail(err)
		}
		if out.ID == "" {
			out.ID = c.ID
		}
		if out.VendorModel == "" {
			out.VendorModel = c.VendorModel
		}
		for _, p := range c.Content {
			switch p.Type {
			case core.PartThinking:
				thinking.WriteString(p.Text)
			case core.PartText:
				text.WriteString(p.Text)
			}
		}
		for _, d := range c.ToolCalls {
			i, ok := at[d.Index]
			if !ok || d.ID != "" && calls[i].ID != "" && d.ID != calls[i].ID {
				i = len(calls)
				at[d.Index] = i
				calls = append(calls, &core.ToolCallDelta{Index: d.Index})
			}
			tc := calls[i]
			if tc.ID == "" {
				tc.ID = d.ID
			}
			if tc.Name == "" {
				tc.Name = d.Name
			}
			tc.Arguments += d.Arguments
		}
		if c.FinishReason != "" {
			out.FinishReason = c.FinishReason
		}
		if c.Usage != nil {
			usage = c.Usage
		}
		if s.outBytes+s.reasoningBytes > maxAnswer {
			return fail(&core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor's answer is larger than 32 MiB"})
		}
	}
	if out.FinishReason == "" { // [DONE] before a chunk with a finish reason
		return fail(&core.VendorError{Kind: core.ErrServer, HTTPStatus: http.StatusOK, Message: "the answer ended early"})
	}
	out.Usage = s.usageOr(usage)
	if ve := core.FailedFinish(out.FinishReason); ve != nil {
		return out, ve // as Chat's DecodeResponse: billed, not committed, so the route's rules pick what runs next
	}
	if thinking.Len() > 0 {
		out.Content = append(out.Content, core.ContentPart{Type: core.PartThinking, Text: thinking.String()})
	}
	if text.Len() > 0 {
		out.Content = append(out.Content, core.ContentPart{Type: core.PartText, Text: text.String()})
	}
	if s.refusal.Len() > 0 {
		refusal, _ := json.Marshal(s.refusal.String())
		out.Extra = map[string]json.RawMessage{"refusal": refusal}
	}
	for _, tc := range calls {
		args, ok := toolArguments(tc.Arguments)
		if !ok {
			return out, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor's answer has a tool call whose arguments are not JSON"}
		}
		out.ToolCalls = append(out.ToolCalls, core.ToolCall{ID: tc.ID, Name: tc.Name, Arguments: args})
	}
	if text.Len() == 0 && len(out.ToolCalls) == 0 { // reasoning alone is not an answer
		if out.FinishReason == "content_filter" || s.refusal.Len() > 0 {
			return out, &core.VendorError{Kind: core.ErrRefused, HTTPStatus: http.StatusOK, Message: "the vendor refused to answer"}
		}
		return out, &core.VendorError{Kind: core.ErrEmptyOutput, HTTPStatus: http.StatusOK, Message: "the vendor's answer has no text"}
	}
	return out, nil
}

// usageOr is u when the stream carried a usage, else the usage bobr counts of the request and what the stream sent
// (countedUsage), with the speed a fast entry's stream said.
func (s *chatStream) usageOr(u *core.Usage) core.Usage {
	if u != nil {
		return *u
	}
	u = countedUsage(s.inBytes, s.outBytes, s.reasoningBytes)
	s.markSpeed(u)
	return *u
}

// brokenUsage is the usage of a stream that failed after its first output: usageOr, with the input raised to what
// bobr counts of the request and the output to what it counts of what the stream sent, as the pipeline estimates a
// caller's broken stream, since a usage sent before the break may not cover all of it. A raised count marks the
// usage counted.
func (s *chatStream) brokenUsage(u *core.Usage) core.Usage {
	if u == nil {
		return s.usageOr(nil)
	}
	out := *u
	c := countedUsage(s.inBytes, s.outBytes, s.reasoningBytes)
	raised := false
	if have := out.InputTokens + out.CacheReadTokens + out.CacheWriteTokens + out.CacheWriteLongTokens; have < c.InputTokens {
		out.InputTokens, raised = out.InputTokens+c.InputTokens-have, true
	}
	if n := c.OutputTokens + c.ReasoningTokens; out.OutputTokens+out.ReasoningTokens < n {
		out.OutputTokens, raised = n-out.ReasoningTokens, true
	}
	out.UnitsCounted = out.UnitsCounted || raised
	return out
}
