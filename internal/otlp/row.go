// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Attributes the engine reads outside the families' tables.
const (
	attrServiceName   = "service.name"
	attrServerAddress = "server.address"
	attrBobrCallID    = "bobr.call_id"
)

// maxText is the most bytes kept of a free-text field of the row (tenant, session, ...); the ledger refuses longer.
const maxText = 256

// rowID is the row id and call id of an ingested span: a UUIDv7 whose 48-bit time is the span's start in
// Unix milliseconds and whose other bits come from h = SHA-256(project + "\x00" + trace id hex + "\x00" + span id hex):
// byte 6 is 0x70 | h[0]&0x0f, byte 7 is h[1], byte 8 is 0x80 | h[2]&0x3f, bytes 9 to 15 are h[3:10].
func rowID(project string, s *Span) string {
	h := sha256.Sum256([]byte(project + "\x00" + s.TraceID + "\x00" + s.SpanID))
	var b [16]byte
	ms := uint64(s.Start.UnixMilli())
	for i := range 6 {
		b[i] = byte(ms >> (40 - 8*i))
	}
	b[6] = 0x70 | h[0]&0x0f
	b[7] = h[1]
	b[8] = 0x80 | h[2]&0x3f
	copy(b[9:], h[3:10])
	x := hex.EncodeToString(b[:])
	return x[0:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:]
}

// nameOf makes s a bobr name: lowercase; every character outside a-z, 0-9, '.', '_' and '-' becomes '-';
// leading characters that are not a letter or digit are dropped; cut to 128 bytes. It may return "".
func nameOf(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case b.Len() == 0:
			continue // a name starts with a letter or digit
		case r == '.', r == '_', r == '-':
		default:
			r = '-'
		}
		b.WriteRune(r)
		if b.Len() == 128 {
			break
		}
	}
	return b.String()
}

// operationName is the row's operation: the first of attrs that holds a value nameOf keeps, else
// nameOf(service.name + "." + the first OpWord by Rank), with "unknown" for a missing service.name
// and "call" for a missing word. nil attrs means every family's FieldOperation list by Rank.
func operationName(m *mapped, attrs []string) string {
	if attrs == nil {
		for _, f := range families() {
			attrs = append(attrs, f.Fields[FieldOperation]...)
		}
	}
	for _, a := range attrs {
		if n := nameOf(read(m.span.Attrs, a)); n != "" {
			return n
		}
	}
	word := ""
	for _, f := range families() {
		if f.OpWord != nil {
			if word = nameOf(f.OpWord(m.span)); word != "" {
				break
			}
		}
	}
	return nameOf(cmp.Or(nameOf(m.span.Attrs[attrServiceName]), "unknown") + "." + cmp.Or(word, "call"))
}

// errorKind maps error.type to a bobr error kind: the value itself when core.DefaultActions has it;
// an HTTP status: 429 rate_limit, 401 and 403 auth, 402 billing, 400 and 422 bad_request, 404 unavailable,
// 408 and 504 timeout, other 5xx server_error; else a word in it (lowercased): "rate" rate_limit,
// "timeout" or "deadline" timeout, "auth" or "permission" auth, "context" and "length" context_length,
// "content_filter" or "refus" refused, "cancel" canceled; else server_error.
func errorKind(errorType string) core.ErrorKind {
	if _, ok := core.DefaultActions[core.ErrorKind(errorType)]; ok && errorType != "" {
		return core.ErrorKind(errorType)
	}
	if code, err := strconv.Atoi(strings.TrimSpace(errorType)); err == nil {
		switch {
		case code == 429:
			return core.ErrRateLimit
		case code == 401, code == 403:
			return core.ErrAuth
		case code == 402:
			return core.ErrBilling
		case code == 400, code == 422:
			return core.ErrBadRequest
		case code == 404:
			return core.ErrUnavailable
		case code == 408, code == 504:
			return core.ErrTimeout
		}
		return core.ErrServer
	}
	s := strings.ToLower(errorType)
	has := strings.Contains
	switch {
	case has(s, "rate"):
		return core.ErrRateLimit
	case has(s, "timeout"), has(s, "deadline"):
		return core.ErrTimeout
	case has(s, "auth"), has(s, "permission"):
		return core.ErrAuth
	case has(s, "context") && has(s, "length"):
		return core.ErrContextLength
	case has(s, "content_filter"), has(s, "refus"):
		return core.ErrRefused
	case has(s, "cancel"):
		return core.ErrCanceled
	}
	return core.ErrServer
}

// finishReason maps a vendor's finish reason: stop, end_turn and STOP are stop; length, max_tokens and
// MAX_TOKENS are length; tool_calls and tool_use are tool_calls; content_filter and SAFETY are
// content_filter; anything else is "". Case does not matter.
func finishReason(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "stop", "end_turn":
		return "stop"
	case "length", "max_tokens":
		return "length"
	case "tool_calls", "tool_use":
		return "tool_calls"
	case "content_filter", "safety":
		return "content_filter"
	}
	return ""
}

// buildRow fills a row from a mapped span. It sets no cost, group, caller, trust or source: those are
// ledger.Normalize's.
func buildRow(project string, m *mapped) core.CallRow {
	s := m.span
	id := rowID(project, s)
	row := core.CallRow{
		Project:      project,
		ID:           id,
		CallID:       id,
		Attempt:      1,
		ExternalID:   "otel:" + s.TraceID + ":" + s.SpanID,
		StartedAt:    s.Start,
		LatencyMS:    max(0, s.End.Sub(s.Start).Milliseconds()),
		TraceID:      s.TraceID,
		ParentSpanID: s.ParentID,
		Status:       "ok",
		Tenant:       clip(m.str(FieldTenant)),
		Entity:       clip(m.str(FieldEntity)),
		UnitKey:      clip(m.str(FieldUnit)),
		SessionID:    clip(m.str(FieldSession)),
		PromptName:   clip(m.str(FieldPromptName)),
	}
	if s.Error {
		row.Status, row.ErrorKind = "error", errorKind(m.str(FieldErrorType))
	} else {
		row.FinishReason = finishReason(m.str(FieldFinishReason))
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(m.str(FieldPromptVersion)), 10, 64); err == nil && v > 0 {
		row.PromptVersion = v
	}

	input, read, write := m.int(FieldInput), m.int(FieldCacheRead), m.int(FieldCacheWrite)
	if f := m.from[FieldInput]; f != nil && f.InputHasCache != nil && f.InputHasCache(s) {
		input = max(0, input-read-write)
	}
	output, reasoning := m.int(FieldOutput), m.int(FieldReasoning)
	if f := m.from[FieldOutput]; f != nil && f.OutputHasReasoning != nil && f.OutputHasReasoning(s) {
		output = max(0, output-reasoning)
	}
	row.Usage = core.Usage{InputTokens: input, CacheReadTokens: read, CacheWriteTokens: write,
		ReasoningTokens: reasoning, OutputTokens: output}
	if cost, ok := m.float(FieldCost); ok && cost >= 0 {
		row.Usage.VendorCostUSD = &cost
	}
	return row
}

// clip drops control characters, which the ledger refuses, and cuts s to maxText bytes at a character boundary.
func clip(s string) string {
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		s = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, s)
	}
	if len(s) <= maxText {
		return s
	}
	cut := maxText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
