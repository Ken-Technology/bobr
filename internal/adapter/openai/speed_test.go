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
	"strings"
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

// A fast entry's answer carries the fact speed fast only when it says it ran fast, streamed or not: a 2xx answer
// that says nothing is not taken as fast. An AI-SDK gateway says it in provider_metadata inside the choice
// (fakevendor.GatewayChat, the shape the gateway sends), or at the answer's top level as an earlier form had it: its
// own gateway.routing.speed, or the model maker's usage.speed. Where both say a speed, standard wins. A streamed
// answer's usage carries the fact it bills at, fast or standard, from the last chunk that said a speed, also one after
// the usage: the chunk that says it carries the usage again, at that speed. With stream_usage none the counted usage
// carries it. An answer to a standard entry carries no fact. A money rule.
func TestServedSpeedIsRead(t *testing.T) {
	// md is a provider_metadata key: the gateway's routing speed and the model maker's usage.speed, each left out
	// when "".
	md := func(routing, maker string) string {
		var keys []string
		if maker != "" {
			keys = append(keys, `"maker":{"usage":{"input_tokens":3,"service_tier":"standard","speed":"`+maker+`"}}`)
		}
		if routing != "" {
			keys = append(keys, `"gateway":{"routing":{"finalProvider":"maker","speed":"`+routing+`"}}`)
		}
		return `"provider_metadata":{` + strings.Join(keys, ",") + `}`
	}
	top := func(speed string) string { return "," + md(speed, "") }
	answer := func(meta string) string {
		return `{"id":"c-1","object":"chat.completion","model":"large-1","choices":[{"index":0,"message":{"role":"assistant","content":"Hi."},` +
			`"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}` + meta + `}`
	}
	inMessage := func(meta string) string {
		return `{"id":"c-1","object":"chat.completion","model":"large-1","choices":[{"index":0,"message":{"role":"assistant","content":"Hi.",` +
			meta + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`
	}
	const usage = `,"usage":{"prompt_tokens":3,"completion_tokens":2}`
	// ev is one chunk: choices, then tail at the top level. choice is one choice with delta.
	ev := func(choices, tail string) string {
		return `data: {"id":"c-1","object":"chat.completion.chunk","model":"large-1","choices":[` + choices + `]` + tail + `}` + "\n\n"
	}
	choice := func(delta, finish string) string {
		return `{"index":0,"delta":{` + delta + `},"finish_reason":` + finish + `}`
	}
	const done = "data: [DONE]\n\n"
	events := func(finishMeta, usageMeta string, withUsage bool) string {
		s := ev(choice(`"role":"assistant","content":"Hi."`, "null"), "") + ev(choice("", `"stop"`), finishMeta)
		if withUsage {
			s += ev("", usage+usageMeta)
		}
		return s + done
	}
	for _, c := range []struct {
		name, body string
		stream     bool
		speed      string // the target's
		countUsage bool   // stream_usage none
		want       string
	}{
		{"chat, the gateway's answer", fakevendor.GatewayChat(false, core.SpeedFast), false, core.SpeedFast, false, core.SpeedFast},
		{"chat, no provider_metadata", fakevendor.GatewayChat(false, ""), false, core.SpeedFast, false, ""},
		{"chat at the standard speed", fakevendor.GatewayChat(false, core.SpeedStandard), false, core.SpeedFast, false, ""},
		{"chat, metadata at the top level", answer(top("fast")), false, core.SpeedFast, false, core.SpeedFast},
		{"chat at the standard speed, at the top level", answer(top("standard")), false, core.SpeedFast, false, ""},
		{"chat, only the maker says fast", inMessage(md("", "fast")), false, core.SpeedFast, false, core.SpeedFast},
		{"chat, only the maker says standard", inMessage(md("", "standard")), false, core.SpeedFast, false, ""},
		{"chat, the gateway says fast and the maker standard", inMessage(md("fast", "standard")), false, core.SpeedFast, false, ""},
		{"chat, the gateway says standard and the maker fast", inMessage(md("standard", "fast")), false, core.SpeedFast, false, ""},
		{"chat on a standard entry", fakevendor.GatewayChat(false, core.SpeedFast), false, "", false, ""},
		{"stream, the gateway's answer", fakevendor.GatewayChat(true, core.SpeedFast), true, core.SpeedFast, false, core.SpeedFast},
		{"stream, no provider_metadata", fakevendor.GatewayChat(true, ""), true, core.SpeedFast, false, core.SpeedStandard},
		{"stream at the standard speed, on the usage's own chunk", fakevendor.GatewayChat(true, core.SpeedStandard), true, core.SpeedFast, false, core.SpeedStandard},
		{"stream, top level, on the usage chunk", events("", top("fast"), true), true, core.SpeedFast, false, core.SpeedFast},
		{"stream, top level, on the finish chunk", events(top("fast"), "", true), true, core.SpeedFast, false, core.SpeedFast},
		{"stream at the standard speed, top level", events(top("standard"), "", true), true, core.SpeedFast, false, core.SpeedStandard},
		{"stream, only the maker says standard", ev(choice(`"content":"Hi.",`+md("", "standard"), `"stop"`), usage) + done, true, core.SpeedFast, false, core.SpeedStandard},
		{"stream, the usage on its own chunk, then a chunk that says standard",
			ev(choice(`"content":"Hi.",`+md("fast", ""), "null"), "") + ev(choice("", `"stop"`), "") + ev("", usage) +
				ev(choice(md("standard", ""), "null"), "") + done, true, core.SpeedFast, false, core.SpeedStandard},
		{"stream, the usage on its own chunk, then a chunk that says fast",
			ev(choice(`"content":"Hi."`, "null"), "") + ev(choice("", `"stop"`), "") + ev("", usage) +
				ev(choice(md("fast", ""), "null"), "") + done, true, core.SpeedFast, false, core.SpeedFast},
		{"stream, the usage on every chunk, the last says standard",
			ev(choice(`"content":"Hi.",`+md("fast", ""), "null"), usage) + ev(choice(md("standard", ""), `"stop"`), usage) + done,
			true, core.SpeedFast, false, core.SpeedStandard},
		{"stream, the usage on every chunk, the last says fast",
			ev(choice(`"content":"Hi.",`+md("standard", ""), "null"), usage) + ev(choice(md("fast", ""), `"stop"`), usage) + done,
			true, core.SpeedFast, false, core.SpeedFast},
		{"stream, a speed after the usage, ended without [DONE]",
			ev(choice(`"content":"Hi."`, "null"), usage) + ev(choice(md("fast", ""), `"stop"`), ""), true, core.SpeedFast, false, core.SpeedFast},
		{"stream with counted usage", events("", "", false), true, core.SpeedFast, true, core.SpeedStandard},
		{"stream with counted usage, said fast", events(top("fast"), "", false), true, core.SpeedFast, true, core.SpeedFast},
		{"stream with counted usage at the standard speed", events(top("standard"), "", false), true, core.SpeedFast, true, core.SpeedStandard},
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
// streamed or not; without it the price table prices the call. A cost the host reports for a call it served on the
// caller's own provider key (usage.is_byok) is the host's fee, not the call's: it is never read, so the price table
// prices that call too.
func TestGatewayCostNeedsCostField(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, field := range []string{"", core.DialectOpenRouter} {
			for _, byok := range []bool{false, true} {
				tg := speedTarget(core.SpeedFast, true)
				tg.Dialect.CostField = field
				body := fakevendor.GatewayChat(stream, core.SpeedFast)
				if byok {
					body = strings.Replace(body, `"is_byok":false`, `"is_byok":true`, 1)
				}
				got := answerUsage(t, tg, stream, body).VendorCostUSD
				if field == "" || byok {
					if got != nil {
						t.Errorf("stream %v, cost_field %q, byok %v: vendor cost %v, want none", stream, field, byok, *got)
					}
				} else if got == nil || *got != 0.000296 {
					t.Errorf("stream %v, cost_field %q: vendor cost %v, want 0.000296", stream, field, got)
				}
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
