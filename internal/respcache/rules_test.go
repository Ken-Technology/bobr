// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

// testQuery is a call of tenant t1 that may use the cache.
func testQuery() core.CacheQuery {
	return core.CacheQuery{CallID: core.NewID(), Project: "demo", Tenant: "t1", Resolved: testResolved(), Request: testRequest()}
}

func TestDecide(t *testing.T) {
	tools := func(q *core.CacheQuery) { q.Request.Tools = []core.Tool{{Name: "lookup"}} }
	for _, c := range []struct {
		name   string
		change func(q *core.CacheQuery)
		status core.CacheStatus
		reason string
		ok     bool
	}{
		{"plain", func(*core.CacheQuery) {}, "", "", true},
		{"no resolved", func(q *core.CacheQuery) { q.Resolved = nil }, core.CacheOff, ReasonOperationOff, false},
		{"cache off", func(q *core.CacheQuery) { q.Resolved.Settings.Cache.Response = false }, core.CacheOff, ReasonOperationOff, false},
		{"no policy", func(q *core.CacheQuery) { q.Resolved.Settings.Cache = nil; q.Request = nil }, core.CacheOff, ReasonOperationOff, false},
		{"not chat", func(q *core.CacheQuery) { q.Request = nil; q.Resolved.Sensitive = true }, core.CacheOff, ReasonNotChat, false},
		{"sensitive with tools", func(q *core.CacheQuery) { q.Resolved.Sensitive = true; tools(q) }, core.CacheBypass, ReasonSensitive, false},
		{"tools with no tenant", func(q *core.CacheQuery) { tools(q); q.Tenant = "" }, core.CacheBypass, ReasonTools, false},
		{"no-cache with tools", func(q *core.CacheQuery) { tools(q); q.Control.NoCache = true }, core.CacheBypass, ReasonTools, false},
		{"tool choice", func(q *core.CacheQuery) { q.Request.ToolChoice = &core.ToolChoice{Mode: "none"} }, core.CacheBypass, ReasonTools, false},
		{"tool call", func(q *core.CacheQuery) {
			q.Request.Messages = append(q.Request.Messages, core.Message{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "c1", Name: "f"}}})
		}, core.CacheBypass, ReasonTools, false},
		{"tool call id", func(q *core.CacheQuery) {
			q.Request.Messages = append(q.Request.Messages, core.Message{Role: core.RoleTool, ToolCallID: "c1"})
		}, core.CacheBypass, ReasonTools, false},
		{"tool result part", func(q *core.CacheQuery) {
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: core.PartToolResult, Text: "42"})
		}, core.CacheBypass, ReasonTools, false},
		{"no tenant with sampling", func(q *core.CacheQuery) { q.Tenant = ""; q.Request.Temperature = nil }, core.CacheBypass, ReasonNoTenant, false},
		{"no tenant, project scope", func(q *core.CacheQuery) { q.Tenant = ""; q.Resolved.Settings.Cache.Scope = core.CacheScopeProject }, "", "", true},
		{"temperature unset", func(q *core.CacheQuery) { q.Request.Temperature = nil }, core.CacheBypass, ReasonSampling, false},
		{"temperature 0.7 with remote image", func(q *core.CacheQuery) {
			q.Request.Temperature = ptr(0.7)
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: core.PartImage, ImageURL: "https://example.com/a.png"})
		}, core.CacheBypass, ReasonSampling, false},
		{"temperature unset, sampling on", func(q *core.CacheQuery) {
			q.Request.Temperature = nil
			q.Resolved.Settings.Cache.Sampling = true
		}, "", "", true},
		{"temperature 0.7, buckets 3", func(q *core.CacheQuery) {
			q.Request.Temperature = ptr(0.7)
			q.Resolved.Settings.Cache.Buckets = 3
		}, "", "", true},
		{"https image", func(q *core.CacheQuery) {
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: core.PartImage, ImageURL: "HTTPS://example.com/a.png"})
		}, core.CacheBypass, ReasonRemoteContent, false},
		{"http image in system", func(q *core.CacheQuery) {
			q.Request.System = append(q.Request.System, core.ContentPart{Type: core.PartImage, ImageURL: "http://example.com/a.png"})
		}, core.CacheBypass, ReasonRemoteContent, false},
		{"data image", func(q *core.CacheQuery) {
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: core.PartImage, ImageURL: "data:image/png;base64,AAAA"})
		}, "", "", true},
		{"https document", func(q *core.CacheQuery) {
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: core.PartDocument, DocumentURL: "https://example.com/policy.pdf"})
		}, core.CacheBypass, ReasonRemoteContent, false},
		{"http document in system", func(q *core.CacheQuery) {
			q.Request.System = append(q.Request.System, core.ContentPart{Type: core.PartDocument, DocumentURL: "Http://example.com/policy.pdf"})
		}, core.CacheBypass, ReasonRemoteContent, false},
		{"data document", func(q *core.CacheQuery) {
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: core.PartDocument, DocumentURL: "data:application/pdf;base64,AAAA"})
		}, "", "", true},
		{"raw part", func(q *core.CacheQuery) {
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: "file", Raw: json.RawMessage(`{"type":"file"}`)})
		}, core.CacheBypass, ReasonRemoteContent, false},
		{"https image with n 2", func(q *core.CacheQuery) {
			q.Request.Messages[0].Content = append(q.Request.Messages[0].Content, core.ContentPart{Type: core.PartImage, ImageURL: "https://example.com/a.png"})
			q.Request.Extra = map[string]json.RawMessage{"n": json.RawMessage(`2`)}
		}, core.CacheBypass, ReasonRemoteContent, false},
		{"n 2", func(q *core.CacheQuery) { q.Request.Extra = map[string]json.RawMessage{"n": json.RawMessage(`2`)} }, core.CacheBypass, ReasonUnsupportedField, false},
		{"n 2 with no-cache", func(q *core.CacheQuery) {
			q.Request.Extra = map[string]json.RawMessage{"n": json.RawMessage(`2`)}
			q.Control.NoCache = true
		}, core.CacheBypass, ReasonUnsupportedField, false},
		{"n 1", func(q *core.CacheQuery) { q.Request.Extra = map[string]json.RawMessage{"n": json.RawMessage(`1`)} }, "", "", true},
		{"logprobs true", func(q *core.CacheQuery) {
			q.Request.Extra = map[string]json.RawMessage{"logprobs": json.RawMessage(`true`)}
		}, core.CacheBypass, ReasonUnsupportedField, false},
		{"logprobs false", func(q *core.CacheQuery) {
			q.Request.Extra = map[string]json.RawMessage{"logprobs": json.RawMessage(`false`)}
		}, "", "", true},
		{"top_logprobs", func(q *core.CacheQuery) {
			q.Request.Extra = map[string]json.RawMessage{"top_logprobs": json.RawMessage(`3`)}
		}, core.CacheBypass, ReasonUnsupportedField, false},
		{"top_logprobs null", func(q *core.CacheQuery) {
			q.Request.Extra = map[string]json.RawMessage{"top_logprobs": json.RawMessage(`null`)}
		}, "", "", true},
		{"no-cache", func(q *core.CacheQuery) { q.Control.NoCache = true }, core.CacheRefresh, ReasonNoCache, true},
	} {
		q := testQuery()
		c.change(&q)
		status, reason, ok := Decide(q)
		if status != c.status || reason != c.reason || ok != c.ok {
			t.Errorf("%s: Decide = %q %q %v, want %q %q %v", c.name, status, reason, ok, c.status, c.reason, c.ok)
		}
	}
}

// TestRemoteContentAcrossShapes decodes each request through its inbound decoder: an inline image is not remote in
// any shape, though the OpenAI decoder keeps every image_url part in Raw; an image at a URL, an image source bobr
// does not read and a part type it does not model are.
func TestRemoteContentAcrossShapes(t *testing.T) {
	const (
		oaMsgs = `{"model":"small-1","temperature":0,"messages":[{"role":"user","content":[{"type":"text","text":"Describe it"},%s]}]}`
		anMsgs = `{"model":"small-1","max_tokens":512,"temperature":0,"messages":[{"role":"user","content":[{"type":"text","text":"Describe it"},%s]}]}`
	)
	for _, c := range []struct {
		name, shape, part string
		remote            bool
	}{
		{"openai data image", "openai", `{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA","detail":"low"}}`, false},
		{"openai https image", "openai", `{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}`, true},
		{"openai text with a cache hint", "openai", `{"type":"text","text":"more","cache_control":{"type":"ephemeral"}}`, false},
		{"openai file part", "openai", `{"type":"file","file":{"file_id":"file-1"}}`, true},
		{"anthropic data image", "anthropic", `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}`, false},
		{"anthropic url image", "anthropic", `{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}`, true},
		{"anthropic file image", "anthropic", `{"type":"image","source":{"type":"file","file_id":"file-1"}}`, true},
		{"anthropic document", "anthropic", `{"type":"document","source":{"type":"url","url":"https://example.com/a.pdf"}}`, true},
	} {
		var req *core.Request
		var err error
		if c.shape == "openai" {
			req, _, err = openai.DecodeRequest([]byte(fmt.Sprintf(oaMsgs, c.part)))
		} else {
			req, _, err = anthropic.DecodeRequest([]byte(fmt.Sprintf(anMsgs, c.part)))
		}
		if err != nil {
			t.Fatalf("%s: decode: %v", c.name, err)
		}
		q := testQuery()
		q.Request = req
		status, reason, ok := Decide(q)
		switch {
		case c.remote && (status != core.CacheBypass || reason != ReasonRemoteContent):
			t.Errorf("%s: Decide = %q %q %v, want bypass %s", c.name, status, reason, ok, ReasonRemoteContent)
		case !c.remote && !ok:
			t.Errorf("%s: Decide = %q %q %v, want a lookup", c.name, status, reason, ok)
		}
	}
}

func TestStorable(t *testing.T) {
	answer := func() *core.Response {
		return &core.Response{FinishReason: "stop", Content: []core.ContentPart{{Type: core.PartText, Text: "Hi Ana"}},
			Usage: core.Usage{InputTokens: 12, OutputTokens: 5}}
	}
	if ok, why := Storable(testQuery(), answer()); !ok {
		t.Fatalf("a finished text answer is not storable: %s", why)
	}
	for _, c := range []struct {
		name   string
		change func(q *core.CacheQuery, r *core.Response) *core.Response
		why    string
	}{
		{"no answer", func(*core.CacheQuery, *core.Response) *core.Response { return nil }, whyNoAnswer},
		{"length", func(_ *core.CacheQuery, r *core.Response) *core.Response { r.FinishReason = "length"; return r }, whyNotFinished},
		{"no text", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.Content = []core.ContentPart{{Type: core.PartText}, {Type: core.PartThinking, Text: "hmm"}}
			return r
		}, whyNoText},
		{"tool call", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.ToolCalls = []core.ToolCall{{ID: "c1", Name: "f", Arguments: json.RawMessage(`{}`)}}
			return r
		}, whyToolCall},
		{"refusal", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.Extra = map[string]json.RawMessage{"refusal": json.RawMessage(`"I cannot help with that."`)}
			return r
		}, whyRefusal},
		{"image part", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.Content = append(r.Content, core.ContentPart{Type: core.PartImage, ImageURL: "data:image/png;base64,AAAA"})
			return r
		}, whyOtherPart},
		{"sensitive", func(q *core.CacheQuery, r *core.Response) *core.Response { q.Resolved.Sensitive = true; return r }, ReasonSensitive},
		{"no-store", func(q *core.CacheQuery, r *core.Response) *core.Response { q.Control.NoStore = true; return r }, whyNoStore},
		{"over 1 MiB", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.Content[0].Text = strings.Repeat("a", MaxAnswerBytes)
			return r
		}, whyTooLarge},
	} {
		q := testQuery()
		r := c.change(&q, answer())
		if ok, why := Storable(q, r); ok || why != c.why {
			t.Errorf("%s: Storable = %v %q, want false %q", c.name, ok, why, c.why)
		}
	}
	// An empty refusal is no refusal.
	r := answer()
	r.Extra = map[string]json.RawMessage{"refusal": json.RawMessage(`""`)}
	if ok, why := Storable(testQuery(), r); !ok {
		t.Errorf("an empty refusal: %s", why)
	}
}
