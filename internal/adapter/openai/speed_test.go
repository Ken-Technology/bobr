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

// A fast entry's answer that says it ran fast, in provider_metadata.gateway.routing.speed as an AI-SDK gateway
// reports it, carries the fact speed fast, streamed or not; one that does not, and any answer to a standard entry,
// carries none. A streamed answer may say it on any chunk up to its usage, and with stream_usage none the counted
// usage carries it.
func TestServedSpeedIsRead(t *testing.T) {
	const md = `,"provider_metadata":{"gateway":{"routing":{"speed":"fast"}}}`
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
		{"chat", answer(md), false, core.SpeedFast, false, core.SpeedFast},
		{"chat at the standard speed", answer(""), false, core.SpeedFast, false, ""},
		{"chat on a standard entry", answer(md), false, "", false, ""},
		{"stream, on the usage chunk", events("", md, true), true, core.SpeedFast, false, core.SpeedFast},
		{"stream, on the finish chunk", events(md, "", true), true, core.SpeedFast, false, core.SpeedFast},
		{"stream at the standard speed", events("", "", true), true, core.SpeedFast, false, ""},
		{"stream with counted usage", events(md, "", false), true, core.SpeedFast, true, core.SpeedFast},
		{"stream on a standard entry", events("", md, true), true, "", false, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.stream {
				w.Header().Set("Content-Type", "text/event-stream")
			} else {
				w.Header().Set("Content-Type", "application/json")
			}
			_, _ = io.WriteString(w, c.body)
		}))
		tg := speedTarget(c.speed, true)
		tg.BaseURL = srv.URL + "/v1"
		if c.countUsage {
			tg.Dialect.StreamUsage = core.DialectNone
		}
		var u core.Usage
		ad := New(http.DefaultClient)
		if c.stream {
			st, err := ad.ChatStream(context.Background(), tg, dialectHi(core.ThinkingUnset))
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			for {
				ch, err := st.Next(context.Background())
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				if ch.Usage != nil {
					u = *ch.Usage
				}
			}
			st.Close()
		} else {
			out, err := ad.Chat(context.Background(), tg, dialectHi(core.ThinkingUnset))
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			u = out.Usage
		}
		srv.Close()
		if got := u.Facts[core.FactSpeed]; got != c.want {
			t.Errorf("%s: fact speed %q, want %q (usage %+v)", c.name, got, c.want, u)
		}
	}
}
