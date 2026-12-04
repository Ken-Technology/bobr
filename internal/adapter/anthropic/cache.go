// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"encoding/json"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Prompt caching on Anthropic: a CacheHint on a content part or a tool becomes that block's cache_control,
// and finishCache makes the request's breakpoints valid and useful before the body is written. A request
// with a prompt-cache key and no breakpoint of its own gets Anthropic's automatic caching instead.

// cacheMinTokens is the smallest prompt prefix Anthropic caches on most models. A breakpoint on a
// shorter prefix caches nothing, and the vendor says nothing.
const cacheMinTokens = 1024

// cacheMaxSlots is the most breakpoints Anthropic takes in one request, the automatic one included.
const cacheMaxSlots = 4

// cacheShortSeconds is the lifetime of Anthropic's default cache entry. A hint above it gets the one-hour one.
const cacheShortSeconds = 300

// cacheControl is the cache_control of a block or tool that carries h, or nil for none.
func cacheControl(h *core.CacheHint) *wireCache {
	switch {
	case h == nil:
		return nil
	case h.TTLSeconds <= 0:
		return &wireCache{Type: "ephemeral"} // the vendor's default, 5 minutes
	case h.TTLSeconds <= cacheShortSeconds:
		return &wireCache{Type: "ephemeral", TTL: "5m"}
	default:
		// Anthropic has only the two lifetimes: a caller who asks for more than 5 minutes gets the longer one.
		return &wireCache{Type: "ephemeral", TTL: "1h"}
	}
}

// finishCache makes the breakpoints on w valid for Anthropic and adds automatic caching. It runs last in
// wireEncode, after every block and tool is built. In order: no breakpoint on thinking, none on a prefix
// below the minimum Anthropic caches, at most four slots, no one-hour entry after a five-minute one, and
// automatic caching for a request with a prompt-cache key and no breakpoint of its own.
func finishCache(req *core.Request, w *wireRequest) {
	blocks := cacheBlocks(w)
	marked := false
	for _, b := range blocks {
		if t := b["type"]; t == "thinking" || t == "redacted_thinking" {
			delete(b, "cache_control") // Anthropic refuses a breakpoint on thinking
		}
		_, has := b["cache_control"]
		marked = marked || has
	}

	top := 0 // the caller's own automatic caching takes one of the slots
	if _, own := req.Extra["cache_control"]; own && req.Format == "anthropic" {
		top = 1
	}
	if !marked {
		if req.PromptCacheKey != "" && top == 0 {
			w.CacheControl = &wireCache{Type: "ephemeral"}
		}
		return
	}

	// Minimum size, at about 4 bytes a token. The estimate errs toward keeping a breakpoint. Once the prefix
	// reaches the floor every later breakpoint keeps its place, so no later block is measured. A document
	// block reaches it alone, whatever the size of its source here: a URL source is a few bytes, and Anthropic
	// counts every PDF page as an image and its text, over a thousand tokens.
	var marks []wireBlock
	total := 0
	for _, b := range blocks {
		if total < 4*cacheMinTokens {
			if b["type"] == "document" {
				total = 4 * cacheMinTokens
			} else {
				raw, _ := json.Marshal(b)
				total += len(raw)
			}
		}
		if _, has := b["cache_control"]; !has {
			continue
		}
		if total < 4*cacheMinTokens {
			delete(b, "cache_control")
			continue
		}
		marks = append(marks, b)
	}

	// Slots: keep the first breakpoint, which holds the prefix most shared across calls, and the last ones,
	// which hold the conversation.
	if keepLast := cacheMaxSlots - 1 - top; len(marks) > 1+keepLast {
		for _, b := range marks[1 : len(marks)-keepLast] {
			delete(b, "cache_control")
		}
		marks = append(marks[:1:1], marks[len(marks)-keepLast:]...)
	}

	// Lifetimes in order: Anthropic refuses a one-hour entry after a five-minute one, and the shorter
	// lifetime is the cheaper fix.
	short := false
	for _, b := range marks {
		ttl, ok := cacheTTL(b["cache_control"])
		switch {
		case !ok:
		case ttl != "1h":
			short = true
		case short:
			b["cache_control"] = &wireCache{Type: "ephemeral", TTL: "5m"}
		}
	}
}

// cacheBlocks lists every block that can carry cache_control, in prompt order: w.Tools, then
// w.System, then each message's Content. The blocks are the ones in w (maps), so a change shows in w.
func cacheBlocks(w *wireRequest) []wireBlock {
	n := len(w.Tools) + len(w.System)
	for _, m := range w.Messages {
		n += len(m.Content)
	}
	out := make([]wireBlock, 0, n)
	out = append(out, w.Tools...)
	out = append(out, w.System...)
	for _, m := range w.Messages {
		out = append(out, m.Content...)
	}
	return out
}

// cacheTTL reads the ttl of a cache_control value, a *wireCache or a map[string]any; ok is false for anything else.
func cacheTTL(v any) (ttl string, ok bool) {
	switch c := v.(type) {
	case *wireCache:
		if c == nil {
			return "", false
		}
		return c.TTL, true
	case map[string]any:
		ttl, _ = c["ttl"].(string)
		return ttl, true
	}
	return "", false
}
