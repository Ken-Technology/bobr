// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The reasons on a call's rows (cache_reason) and in X-Bobr-Cache-Reason.
const (
	ReasonOperationOff     = "operation_off"
	ReasonNotChat          = "not_chat"
	ReasonSensitive        = "sensitive"
	ReasonTools            = "tools"
	ReasonNoTenant         = "no_tenant"
	ReasonSampling         = "sampling"
	ReasonRemoteContent    = "remote_content"
	ReasonUnsupportedField = "unsupported_field"
	ReasonNoCache          = "no_cache"
	ReasonNotFound         = "not_found"
	ReasonTooOld           = "too_old"
	ReasonStoreError       = "store_error"
	ReasonWaitTimeout      = "wait_timeout"
)

// Why Storable refuses an answer. They are not on any row: Fill runs after the call's rows are written.
const (
	whyNoAnswer    = "no_answer"
	whyNotFinished = "not_finished"
	whyNoText      = "no_text"
	whyToolCall    = "tool_call"
	whyRefusal     = "refusal"
	whyTooLarge    = "too_large"
	whyNoStore     = "no_store"
	whyOtherPart   = "other_part"
)

// MaxAnswerBytes is the largest encoded answer the cache stores.
const MaxAnswerBytes = 1 << 20

// Decide applies the rules table in order. ok is true when the call may use the cache: then status
// is CacheRefresh (reason no_cache) or "" (look it up).
func Decide(q core.CacheQuery) (status core.CacheStatus, reason string, ok bool) {
	rs, req := q.Resolved, q.Request
	if rs == nil || !rs.Settings.Cache.ResponseOn() {
		return core.CacheOff, ReasonOperationOff, false
	}
	if req == nil {
		return core.CacheOff, ReasonNotChat, false
	}
	pol := rs.Settings.Cache
	switch {
	case rs.Sensitive:
		return core.CacheBypass, ReasonSensitive, false
	case usesTools(req):
		return core.CacheBypass, ReasonTools, false
	case !pol.ProjectScope() && q.Tenant == "":
		return core.CacheBypass, ReasonNoTenant, false
	case (req.Temperature == nil || *req.Temperature > 0) && !pol.Sampling && pol.Buckets == 0:
		return core.CacheBypass, ReasonSampling, false
	case remoteContent(req):
		return core.CacheBypass, ReasonRemoteContent, false
	case unsupportedField(req.Extra):
		return core.CacheBypass, ReasonUnsupportedField, false
	case q.Control.NoCache:
		return core.CacheRefresh, ReasonNoCache, true
	}
	return "", "", true
}

// usesTools reports whether req offers tools or a tool choice, or holds a tool call, a tool call id or a
// tool_result part.
func usesTools(req *core.Request) bool {
	if len(req.Tools) > 0 || req.ToolChoice != nil {
		return true
	}
	toolPart := func(p core.ContentPart) bool { return p.Type == core.PartToolResult || p.ToolCallID != "" }
	for _, p := range req.System {
		if toolPart(p) {
			return true
		}
	}
	for _, m := range req.Messages {
		if len(m.ToolCalls) > 0 || m.ToolCallID != "" {
			return true
		}
		for _, p := range m.Content {
			if toolPart(p) {
				return true
			}
		}
	}
	return false
}

// remoteContent reports whether a system or message part is an image or a document at an http or https URL, an
// image whose source bobr does not read (Raw and no ImageURL), or a part of another type with Raw set: what such a
// part holds can change behind the same request (the key holds the URL, not what it points to). Raw on a text
// part, or on an image with an inline URL (the OpenAI decoder keeps every image_url part), holds no content from
// elsewhere; it stays in the key, as a data: document does.
func remoteContent(req *core.Request) bool {
	remote := func(p core.ContentPart) bool {
		switch p.Type {
		case core.PartText:
			return false
		case core.PartImage:
			if p.ImageURL == "" {
				return len(p.Raw) > 0
			}
			return webURL(p.ImageURL)
		case core.PartDocument:
			return webURL(p.DocumentURL) || len(p.Raw) > 0
		default:
			return len(p.Raw) > 0
		}
	}
	for _, p := range req.System {
		if remote(p) {
			return true
		}
	}
	for _, m := range req.Messages {
		for _, p := range m.Content {
			if remote(p) {
				return true
			}
		}
	}
	return false
}

// webURL reports whether u is an http or https URL, in any case: a vendor fetches what it points to.
func webURL(u string) bool {
	u = strings.ToLower(u[:min(len(u), len("https://"))])
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
}

// unsupportedField reports whether extra asks for more than one answer (n above 1) or for log probabilities
// (logprobs true, or top_logprobs not null): answers the cache does not keep.
func unsupportedField(extra map[string]json.RawMessage) bool {
	if raw, ok := extra["n"]; ok {
		var n float64
		if json.Unmarshal(raw, &n) == nil && n > 1 {
			return true
		}
	}
	if raw, ok := extra["logprobs"]; ok {
		var on bool
		if json.Unmarshal(raw, &on) == nil && on {
			return true
		}
	}
	if raw, ok := extra["top_logprobs"]; ok {
		if t := bytes.TrimSpace(raw); len(t) > 0 && !bytes.Equal(t, []byte("null")) {
			return true
		}
	}
	return false
}

// Storable reports whether an answer may be stored (spec 3.4), and why not.
func Storable(q core.CacheQuery, resp *core.Response) (ok bool, why string) {
	_, _, why = storedForm(q, resp)
	return why == "", why
}

// storedAnswer is what an entry seals: the text parts (type and text only), the finish reason and the usage
// without the vendor's raw object. Thinking parts and their signatures are never kept.
type storedAnswer struct {
	Content      []core.ContentPart `json:"content"`
	FinishReason string             `json:"finish_reason"`
	Usage        core.Usage         `json:"usage"`
}

// storedForm is the stored answer of resp and its encoding, or why it may not be stored.
func storedForm(q core.CacheQuery, resp *core.Response) (*storedAnswer, []byte, string) {
	switch {
	case q.Resolved == nil || !q.Resolved.Settings.Cache.ResponseOn():
		return nil, nil, ReasonOperationOff
	case q.Resolved.Sensitive:
		return nil, nil, ReasonSensitive
	case q.Control.NoStore:
		return nil, nil, whyNoStore
	case resp == nil:
		return nil, nil, whyNoAnswer
	case resp.FinishReason != "stop":
		return nil, nil, whyNotFinished
	case len(resp.ToolCalls) > 0:
		return nil, nil, whyToolCall
	case refused(resp):
		return nil, nil, whyRefusal
	}
	a := storedAnswer{FinishReason: resp.FinishReason, Usage: resp.Usage}
	a.Usage.Raw = nil
	text := false
	for _, p := range resp.Content {
		switch p.Type {
		case core.PartText:
			a.Content = append(a.Content, core.ContentPart{Type: core.PartText, Text: p.Text})
			text = text || p.Text != ""
		case core.PartThinking:
			// dropped: a signature belongs to one vendor account
		default:
			// an image or another part the entry cannot keep: replaying only the text would change the answer
			return nil, nil, whyOtherPart
		}
	}
	if !text {
		return nil, nil, whyNoText
	}
	b, err := json.Marshal(a)
	if err != nil {
		return nil, nil, whyNoAnswer
	}
	if len(b) > MaxAnswerBytes {
		return nil, nil, whyTooLarge
	}
	return &a, b, ""
}

// refused reports whether resp carries a refusal: Extra["refusal"] a non-empty string.
func refused(resp *core.Response) bool {
	raw, ok := resp.Extra["refusal"]
	if !ok {
		return false
	}
	var s string
	return json.Unmarshal(raw, &s) == nil && s != ""
}
