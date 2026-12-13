// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// speedTarget is a gateway route entry: fast when speed is set, on a host whose dialect takes fast mode in
// providerOptions when dialect is set.
func speedTarget(speed string, dialect bool) core.Target {
	tg := core.Target{Vendor: "gateway", Adapter: "openai", VendorModel: "large-1", Route: core.RouteVendor{Vendor: "gateway", Speed: speed}}
	if dialect {
		tg.Dialect.Speed = core.DialectProviderOptions
	}
	return tg
}

// speedBodies is the call's body without and with streaming.
func speedBodies(t *testing.T, req *core.Request, tg core.Target) (chat, stream []byte) {
	t.Helper()
	chat, err := EncodeRequest(req, tg)
	if err != nil {
		t.Fatal(err)
	}
	if stream, err = encodeStreamRequest(req, tg); err != nil {
		t.Fatal(err)
	}
	return chat, stream
}

// A fast route entry on a host whose dialect takes fast mode in providerOptions sends providerOptions.gateway
// with speed fast and allowFallbackFromFast false, streamed or not: the host answers fast or fails, never at the
// standard speed while bobr bills the fast rate. A standard entry sends no providerOptions.
func TestFastModeOnTheWire(t *testing.T) {
	const opts = `"providerOptions":{"gateway":{"speed":"fast","allowFallbackFromFast":false}}`
	chat, stream := speedBodies(t, dialectHi(core.ThinkingUnset), speedTarget(core.SpeedFast, true))
	dialectSame(t, "chat", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+opts+`}`)
	dialectSame(t, "stream", stream, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+opts+
		`,"stream":true,"stream_options":{"include_usage":true}}`)

	chat, stream = speedBodies(t, dialectHi(core.ThinkingUnset), speedTarget("", true))
	dialectSame(t, "standard chat", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}]}`)
	dialectSame(t, "standard stream", stream, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],"stream":true,"stream_options":{"include_usage":true}}`)
}

// A fast route entry on a host whose dialect has no fast mode is not sent: kind unavailable, NotSent, so the
// route tries its next vendor. The store refuses such an entry at write time; this is the codec's own guard.
func TestFastModeWithoutDialectIsNotSent(t *testing.T) {
	tg := speedTarget(core.SpeedFast, false)
	if _, err := EncodeRequest(dialectHi(core.ThinkingUnset), tg); !notSentUnavailable(err) {
		t.Errorf("chat: %v, want unavailable, not sent", err)
	}
	if _, err := encodeStreamRequest(dialectHi(core.ThinkingUnset), tg); !notSentUnavailable(err) {
		t.Errorf("stream: %v, want unavailable, not sent", err)
	}
}

func notSentUnavailable(err error) bool {
	ve, ok := errors.AsType[*core.VendorError](err)
	return ok && ve.Kind == core.ErrUnavailable && ve.NotSent
}

// A privacy claim that sets the gateway's own options merges with the speed key by key, streamed or not, and a
// claim that sets another speed is refused before anything is sent. A security rule.
func TestFastModeClaimMerges(t *testing.T) {
	tg := speedTarget(core.SpeedFast, true)
	tg.ExtraBody = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"gateway":{"zeroDataRetention":true,"only":["vendor-x"]}}`)}
	const opts = `"providerOptions":{"gateway":{"speed":"fast","allowFallbackFromFast":false,"zeroDataRetention":true,"only":["vendor-x"]}}`
	chat, stream := speedBodies(t, dialectHi(core.ThinkingUnset), tg)
	dialectSame(t, "chat", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+opts+`}`)
	dialectSame(t, "stream", stream, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+opts+
		`,"stream":true,"stream_options":{"include_usage":true}}`)

	tg.ExtraBody = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"gateway":{"speed":"standard"}}`)}
	for name, encode := range map[string]func(*core.Request, core.Target) ([]byte, error){"chat": EncodeRequest, "stream": encodeStreamRequest} {
		_, err := encode(dialectHi(core.ThinkingUnset), tg)
		if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrPrivacy || !ve.NotSent {
			t.Errorf("%s: a claim with another speed: %v, want a privacy refusal, not sent", name, err)
		}
	}
}

// Only the route sets the speed, the model and the providers a call is billed at, on a fast entry or a standard
// one, streamed or not: a caller's top-level speed is dropped, and of its providerOptions only the gateway's caching,
// user and tags are kept, so neither a model maker's speed, nor the gateway's speed, models list (a -fast slug),
// routing or byok reaches the host. A caller's providerOptions does not replace the fast entry's. A money rule.
func TestCallerSpeedIsDropped(t *testing.T) {
	req := dialectHi(core.ThinkingUnset)
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{
		"speed": json.RawMessage(`"fast"`),
		"providerOptions": json.RawMessage(`{"anthropic":{"speed":"fast"},"openai":{"serviceTier":"priority"},"other":{"k":1},` +
			`"gateway":{"speed":"fast","allowFallbackFromFast":true,"models":["maker/large-1-fast"],"order":["vendor-x"],"only":["vendor-x"],` +
			`"byok":{"vendor-x":[{"apiKey":"k"}]},"user":"u-1","tags":["t"],"caching":"auto"}}`),
		"metadata": json.RawMessage(`{"k":"v"}`),
	}
	const kept = `"metadata":{"k":"v"},"providerOptions":{"gateway":{"caching":"auto","tags":["t"],"user":"u-1"}}`
	for _, dialect := range []bool{false, true} {
		chat, stream := speedBodies(t, req, speedTarget("", dialect))
		dialectSame(t, "standard chat", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+kept+`}`)
		dialectSame(t, "standard stream", stream, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+kept+
			`,"stream":true,"stream_options":{"include_usage":true}}`)
	}

	req.Extra = map[string]json.RawMessage{"speed": json.RawMessage(`"fast"`),
		"providerOptions": json.RawMessage(`{"anthropic":{"speed":"fast"},"gateway":{"speed":"fast","models":["maker/large-1-fast"]}}`)}
	chat, _ := speedBodies(t, req, speedTarget("", true))
	dialectSame(t, "nothing allowed left", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}]}`)

	req.Extra = map[string]json.RawMessage{"speed": json.RawMessage(`"standard"`),
		"providerOptions": json.RawMessage(`{"gateway":{"allowFallbackFromFast":true,"user":"u-1"}}`)}
	chat, _ = speedBodies(t, req, speedTarget(core.SpeedFast, true))
	dialectSame(t, "fast entry", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+
		`"providerOptions":{"gateway":{"speed":"fast","allowFallbackFromFast":false}}}`)
}

// A fast entry's answer carries the fact speed fast unless it says it ran at another speed, streamed or not: the call
// asked for fast or nothing, so a 2xx answer was served fast. Where an AI-SDK gateway says it, inside the choice
// (fakevendor.GatewayChat, the shape the gateway sends), at the answer's top level as an earlier form had it, or
// nowhere, changes nothing; an answer that says standard in either place, and any answer to a standard entry,
// carries no fact. A streamed answer may say it on any chunk up to its usage, the usage's own chunk included, and
// with stream_usage none the counted usage carries the fact. A money rule.
func TestServedSpeedIsRead(t *testing.T) {
	top := func(speed string) string {
		return `,"provider_metadata":{"gateway":{"routing":{"speed":"` + speed + `"}}}`
	}
	answer := func(meta string) string {
		return `{"id":"c-1","object":"chat.completion","model":"large-1","choices":[{"index":0,"message":{"role":"assistant","content":"Hi."},` +
			`"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}` + meta + `}`
	}
	events := func(finishMeta, usageMeta string, usage bool) string {
		s := `data: {"id":"c-1","object":"chat.completion.chunk","model":"large-1","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi."},"finish_reason":null}]}` + "\n\n" +
			`data: {"id":"c-1","object":"chat.completion.chunk","model":"large-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]` + finishMeta + `}` + "\n\n"
		if usage {
			s += `data: {"id":"c-1","object":"chat.completion.chunk","model":"large-1","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2}` + usageMeta + `}` + "\n\n"
		}
		return s + "data: [DONE]\n\n"
	}
	for _, c := range []struct {
		name, body string
		stream     bool
		speed      string // the target's
		countUsage bool   // stream_usage none
		want       string
	}{
		{"chat, the gateway's answer", fakevendor.GatewayChat(false, core.SpeedFast), false, core.SpeedFast, false, core.SpeedFast},
		{"chat, no provider_metadata", fakevendor.GatewayChat(false, ""), false, core.SpeedFast, false, core.SpeedFast},
		{"chat at the standard speed", fakevendor.GatewayChat(false, core.SpeedStandard), false, core.SpeedFast, false, ""},
		{"chat, metadata at the top level", answer(top("fast")), false, core.SpeedFast, false, core.SpeedFast},
		{"chat at the standard speed, at the top level", answer(top("standard")), false, core.SpeedFast, false, ""},
		{"chat on a standard entry", fakevendor.GatewayChat(false, core.SpeedFast), false, "", false, ""},
		{"stream, the gateway's answer", fakevendor.GatewayChat(true, core.SpeedFast), true, core.SpeedFast, false, core.SpeedFast},
		{"stream, no provider_metadata", fakevendor.GatewayChat(true, ""), true, core.SpeedFast, false, core.SpeedFast},
		{"stream at the standard speed, on the usage's own chunk", fakevendor.GatewayChat(true, core.SpeedStandard), true, core.SpeedFast, false, ""},
		{"stream, top level, on the usage chunk", events("", top("fast"), true), true, core.SpeedFast, false, core.SpeedFast},
		{"stream, top level, on the finish chunk", events(top("fast"), "", true), true, core.SpeedFast, false, core.SpeedFast},
		{"stream at the standard speed, top level", events(top("standard"), "", true), true, core.SpeedFast, false, ""},
		{"stream with counted usage", events("", "", false), true, core.SpeedFast, true, core.SpeedFast},
		{"stream with counted usage at the standard speed", events(top("standard"), "", false), true, core.SpeedFast, true, ""},
		{"stream on a standard entry", fakevendor.GatewayChat(true, core.SpeedFast), true, "", false, ""},
	} {
		tg := speedTarget(c.speed, true)
		if c.countUsage {
			tg.Dialect.StreamUsage = core.DialectNone
		}
		u := answerUsage(t, tg, c.stream, c.body)
		if got := u.Facts[core.FactSpeed]; got != c.want {
			t.Errorf("%s: fact speed %q, want %q (usage %+v)", c.name, got, c.want, u)
		}
		if !c.countUsage && (u.InputTokens == 0 || u.OutputTokens == 0) {
			t.Errorf("%s: usage %+v, want the answer's tokens", c.name, u)
		}
	}
}

// The gateway's own cost, usage.cost, is the vendor's cost only on a vendor whose dialect sets cost_field openrouter,
// streamed or not; without it the price table prices the call. An answer the gateway served on the team's own
// provider key reports a cost of 0, so a gateway dialect does not read it by default.
func TestGatewayCostNeedsCostField(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, field := range []string{"", core.DialectOpenRouter} {
			tg := speedTarget(core.SpeedFast, true)
			tg.Dialect.CostField = field
			u := answerUsage(t, tg, stream, fakevendor.GatewayChat(stream, core.SpeedFast))
			got := u.VendorCostUSD
			if field == "" && got != nil || field != "" && (got == nil || *got != 0.000296) {
				t.Errorf("stream %v, cost_field %q: vendor cost %v, want %v", stream, field, got, map[string]any{"": nil, core.DialectOpenRouter: 0.000296}[field])
			}
		}
	}
}

// answerUsage is the usage of a call at tg to a host that answers body: a JSON answer, or an event stream when stream
// is set. For a stream it is the last usage a chunk carried.
func answerUsage(t *testing.T, tg core.Target, stream bool, body string) core.Usage {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	tg.BaseURL = srv.URL + "/v1"
	ad := New(http.DefaultClient)
	if !stream {
		out, err := ad.Chat(context.Background(), tg, dialectHi(core.ThinkingUnset))
		if err != nil {
			t.Fatal(err)
		}
		return out.Usage
	}
	st, err := ad.ChatStream(context.Background(), tg, dialectHi(core.ThinkingUnset))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var u core.Usage
	for {
		ch, err := st.Next(context.Background())
		if errors.Is(err, io.EOF) {
			return u
		}
		if err != nil {
			t.Fatal(err)
		}
		if ch.Usage != nil {
			u = *ch.Usage
		}
	}
}
