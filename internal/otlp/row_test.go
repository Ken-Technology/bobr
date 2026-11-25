// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"encoding/hex"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The row id is a UUIDv7 of the span's start, the same for the same project and span, another for another project.
func TestRowIDStable(t *testing.T) {
	s := testSpan(nil)
	id := rowID("demo", s)
	if again := rowID("demo", testSpan(nil)); again != id {
		t.Fatalf("same span: %s then %s", id, again)
	}
	if other := rowID("other", s); other == id {
		t.Fatal("another project gave the same id")
	}
	s2 := testSpan(nil)
	s2.SpanID = "eee19b7ec3c1b175"
	if rowID("demo", s2) == id {
		t.Fatal("another span gave the same id")
	}
	if !core.ValidID(id) {
		t.Fatalf("%s is not a UUID", id)
	}
	b, err := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	if err != nil {
		t.Fatal(err)
	}
	if b[6]>>4 != 7 || b[8]>>6 != 0b10 {
		t.Errorf("version %x variant %b, want 7 and 10", b[6]>>4, b[8]>>6)
	}
	var ms int64
	for _, c := range b[:6] {
		ms = ms<<8 | int64(c)
	}
	if ms != s.Start.UnixMilli() {
		t.Errorf("time %d, want %d", ms, s.Start.UnixMilli())
	}
}

func TestNameOf(t *testing.T) {
	for in, want := range map[string]string{
		"Shop API":               "shop-api",
		"_x":                     "x",
		"claude-3.5@2024":        "claude-3.5-2024",
		"@@@":                    "",
		"":                       "",
		"--Ünïcode.op":           "n-code.op",
		strings.Repeat("a", 200): strings.Repeat("a", 128),
	} {
		if got := nameOf(in); got != want {
			t.Errorf("nameOf(%q) = %q, want %q", in, got, want)
		}
		if got := nameOf(in); got != "" && !core.ValidName(got) {
			t.Errorf("nameOf(%q) = %q, not a valid name", in, got)
		}
	}
}

func TestErrorKind(t *testing.T) {
	for in, want := range map[string]core.ErrorKind{
		"rate_limit":              core.ErrRateLimit,
		"429":                     core.ErrRateLimit,
		"401":                     core.ErrAuth,
		"403":                     core.ErrAuth,
		"402":                     core.ErrBilling,
		"422":                     core.ErrBadRequest,
		"404":                     core.ErrUnavailable,
		"504":                     core.ErrTimeout,
		"503":                     core.ErrServer,
		"DeadlineExceeded":        core.ErrTimeout,
		"APITimeoutError":         core.ErrTimeout,
		"RateLimitError":          core.ErrRateLimit,
		"AuthenticationError":     core.ErrAuth,
		"context_length_exceeded": core.ErrContextLength,
		"content_filter":          core.ErrRefused,
		"Cancelled":               core.ErrCanceled,
		"SomethingElse":           core.ErrServer,
		"":                        core.ErrServer,
	} {
		if got := errorKind(in); got != want {
			t.Errorf("errorKind(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestFinishReason(t *testing.T) {
	for in, want := range map[string]string{
		"stop": "stop", "end_turn": "stop", "STOP": "stop", "length": "length", "max_tokens": "length",
		"MAX_TOKENS": "length", "tool_calls": "tool_calls", "tool_use": "tool_calls", "content_filter": "content_filter",
		"SAFETY": "content_filter", "recitation": "", "": "",
	} {
		if got := finishReason(in); got != want {
			t.Errorf("finishReason(%q) = %q, want %q", in, got, want)
		}
	}
}

// The usage is made disjoint: gen_ai counts cache inside input and reasoning inside output; bobr does not.
func TestUsageDisjoint(t *testing.T) {
	row := func(a Attrs) core.Usage {
		t.Helper()
		v, f := classify(testSpan(a))
		if v != ModelCall {
			t.Fatalf("%v is not a model call", a)
		}
		return buildRow("demo", mapSpan(testSpan(a), f)).Usage
	}
	u := row(Attrs{"gen_ai.operation.name": "chat", "gen_ai.usage.input_tokens": "1200",
		"gen_ai.usage.cache_read.input_tokens": "800", "gen_ai.usage.cache_write.input_tokens": "100"})
	if u.InputTokens != 300 || u.CacheReadTokens != 800 || u.CacheWriteTokens != 100 {
		t.Errorf("gen_ai 1200 with cache 800 + 100: %+v", u)
	}
	u = row(Attrs{"gen_ai.operation.name": "chat", "gen_ai.usage.input_tokens": "500",
		"gen_ai.usage.cache_read.input_tokens": "800"})
	if u.InputTokens != 0 || u.CacheReadTokens != 800 {
		t.Errorf("gen_ai 500 with cache 800: %+v", u)
	}
	u = row(Attrs{"bobr.operation": "support.reply", "bobr.usage.input_tokens": "1200",
		"bobr.usage.cache_read_tokens": "800"})
	if u.InputTokens != 1200 || u.CacheReadTokens != 800 {
		t.Errorf("bobr 1200 with cache 800: %+v", u)
	}
	u = row(Attrs{"gen_ai.operation.name": "chat", "gen_ai.usage.output_tokens": "50",
		"gen_ai.usage.reasoning.output_tokens": "20"})
	if u.OutputTokens != 30 || u.ReasoningTokens != 20 {
		t.Errorf("gen_ai output 50 with reasoning 20: %+v", u)
	}
	u = row(Attrs{"gen_ai.operation.name": "chat", "gen_ai.usage.cache_creation.input_tokens": "7",
		"gen_ai.usage.input_tokens": "10", "gen_ai.usage.cost": "0.5"})
	if u.CacheWriteTokens != 7 || u.InputTokens != 3 || u.VendorCostUSD == nil || *u.VendorCostUSD != 0.5 {
		t.Errorf("cache_creation name and cost: %+v", u)
	}
	if u := row(Attrs{"gen_ai.operation.name": "chat", "gen_ai.usage.cost": "-1"}); u.VendorCostUSD != nil {
		t.Errorf("a negative cost was kept: %v", *u.VendorCostUSD)
	}
}

// buildRow fills the span's fields and leaves the ones ledger.Normalize owns.
func TestBuildRow(t *testing.T) {
	s := testSpan(Attrs{"gen_ai.operation.name": "chat", "service.name": "Shop API",
		"gen_ai.response.finish_reasons": `["end_turn"]`, "gen_ai.conversation.id": "conv\n-1",
		"user.id": strings.Repeat("é", 200), "gen_ai.prompt.version": "1.5", "error.type": "429"})
	s.ParentID = "eee19b7ec3c1b173"
	_, f := classify(s)
	m := mapSpan(s, f)
	r := buildRow("demo", m)
	if r.ID != r.CallID || r.Attempt != 1 || r.ExternalID != "otel:5b8efff798038103d269b633813fc60c:eee19b7ec3c1b174" ||
		r.LatencyMS != 1200 || r.TraceID != s.TraceID || r.ParentSpanID != s.ParentID || r.Status != "ok" ||
		r.FinishReason != "stop" || r.SessionID != "conv-1" || r.PromptVersion != 0 || r.ErrorKind != "" {
		t.Errorf("row: %+v", r)
	}
	if len(r.UnitKey) > 256 || !utf8.ValidString(r.UnitKey) {
		t.Errorf("unit key %d bytes, valid %v", len(r.UnitKey), utf8.ValidString(r.UnitKey))
	}
	if r.CostSource != "" || r.Group != "" || r.Caller != "" || r.Source != "" || r.ErrorMessage != "" {
		t.Errorf("buildRow set what Normalize owns: %+v", r)
	}
	if got := operationName(m, nil); got != "shop-api.chat" {
		t.Errorf("operation %q", got)
	}
	if got := operationName(m, []string{"absent", "service.name"}); got != "shop-api" {
		t.Errorf("operation from the given attributes: %q", got)
	}
	if got := operationName(mapSpan(testSpan(Attrs{"bobr.operation": "Support Reply"}), nil), nil); got != "support-reply" {
		t.Errorf("operation from bobr.operation: %q", got)
	}
	if got := operationName(mapSpan(testSpan(Attrs{}), nil), nil); got != "unknown.call" {
		t.Errorf("operation of a bare span: %q", got)
	}

	s.Error = true
	r = buildRow("demo", mapSpan(s, f))
	if r.Status != "error" || r.ErrorKind != core.ErrRateLimit || r.FinishReason != "" || r.ErrorMessage != "" {
		t.Errorf("error row: %+v", r)
	}
}

// The loop guard skips a span with bobr.call_id or a server.address that is a gateway host.
func TestFromGateway(t *testing.T) {
	in := New(nil, nil, nil, nil, nil, Options{PublicURL: "https://Bobr.Example.com:8443/base"})
	hosts := []string{"gw.internal.example", "10.1.2.3"}
	for _, c := range []struct {
		attrs Attrs
		want  bool
	}{
		{Attrs{"bobr.call_id": ""}, true},
		{Attrs{"server.address": "bobr.example.com"}, true},
		{Attrs{"server.address": "BOBR.example.com:443"}, true},
		{Attrs{"server.address": "gw.internal.example"}, true},
		{Attrs{"server.address": "10.1.2.3:8080"}, true},
		{Attrs{"server.address": "api.openai.example"}, false},
		{Attrs{"server.address": ""}, false},
		{Attrs{}, false},
	} {
		if got := in.fromGateway(testSpan(c.attrs), hosts); got != c.want {
			t.Errorf("%v: %v, want %v", c.attrs, got, c.want)
		}
	}
	if New(nil, nil, nil, nil, nil, Options{}).fromGateway(testSpan(Attrs{"server.address": "x"}), nil) {
		t.Error("no public URL and no hosts: skipped")
	}
}
