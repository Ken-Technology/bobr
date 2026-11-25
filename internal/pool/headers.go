// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// quota is one limit, remaining count and reset a vendor's headers state. 0 means not stated.
type quota struct {
	limit, remaining int
	reset            time.Duration
}

// stated reports whether the limit or the remaining count was stated.
func (q quota) stated() bool { return q.limit > 0 || q.remaining > 0 }

// parseRateLimit reads the rate-limit headers of one vendor answer: OpenAI's names first, then
// Anthropic's. ok is true when a limit or a remaining count was stated. A value that does not
// parse, or is negative, is left at 0 ("not stated").
//
// OpenAI sends x-ratelimit-{limit,remaining,reset}-{requests,tokens}, with a reset as a Go-style
// duration ("1s", "6m0s", "20ms"). Anthropic sends anthropic-ratelimit-{requests,tokens}-{limit,
// remaining,reset}, with a reset as an RFC 3339 time, turned into the duration from now (0 when
// past). With no tokens-* limit or remaining count, Anthropic's input-tokens-* or output-tokens-*
// three stand in, whichever has the smaller remaining share.
func parseRateLimit(h http.Header, now time.Time) (core.VendorRateLimit, bool) {
	duration := func(v string) time.Duration {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil || d < 0 {
			return 0
		}
		return d
	}
	openAI := func(kind string) quota {
		return quota{
			limit:     count(h.Get("x-ratelimit-limit-" + kind)),
			remaining: count(h.Get("x-ratelimit-remaining-" + kind)),
			reset:     duration(h.Get("x-ratelimit-reset-" + kind)),
		}
	}
	if req, tok := openAI("requests"), openAI("tokens"); req.stated() || tok.stated() {
		return limits(req, tok), true
	}

	until := func(v string) time.Duration {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(v))
		if err != nil || !t.After(now) {
			return 0
		}
		return t.Sub(now)
	}
	anthropic := func(kind string) quota {
		return quota{
			limit:     count(h.Get("anthropic-ratelimit-" + kind + "-limit")),
			remaining: count(h.Get("anthropic-ratelimit-" + kind + "-remaining")),
			reset:     until(h.Get("anthropic-ratelimit-" + kind + "-reset")),
		}
	}
	req, tok := anthropic("requests"), anthropic("tokens")
	if !tok.stated() {
		tok = tighter(anthropic("input-tokens"), anthropic("output-tokens"))
	}
	if req.stated() || tok.stated() {
		return limits(req, tok), true
	}
	return core.VendorRateLimit{}, false
}

// count parses a whole number; one that does not parse, or is negative, is 0.
func count(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// tighter is the quota with the smaller remaining share of its limit; a quota with no limit loses
// to one with a limit, and a tie goes to a.
func tighter(a, b quota) quota {
	switch {
	case a.limit <= 0 && b.limit <= 0:
		if a.stated() {
			return a
		}
		return b
	case a.limit <= 0:
		return b
	case b.limit <= 0:
		return a
	case int64(b.remaining)*int64(a.limit) < int64(a.remaining)*int64(b.limit):
		return b
	}
	return a
}

// limits puts a request quota and a token quota into one VendorRateLimit.
func limits(req, tok quota) core.VendorRateLimit {
	return core.VendorRateLimit{
		LimitRequests: req.limit, RemainingRequests: req.remaining, ResetRequests: req.reset,
		LimitTokens: tok.limit, RemainingTokens: tok.remaining, ResetTokens: tok.reset,
	}
}
