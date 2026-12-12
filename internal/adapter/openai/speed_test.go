// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"encoding/json"
	"errors"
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

// Only the route sets the speed a call is billed at: a caller's providerOptions.gateway.speed is dropped and the
// rest of its providerOptions kept, on a fast entry or a standard one. A caller's providerOptions does not replace
// the fast entry's.
func TestCallerSpeedIsDropped(t *testing.T) {
	req := dialectHi(core.ThinkingUnset)
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"gateway":{"speed":"fast","order":["vendor-x"]},"other":{"k":1}}`)}
	chat, stream := speedBodies(t, req, speedTarget("", true))
	const kept = `"providerOptions":{"gateway":{"order":["vendor-x"]},"other":{"k":1}}`
	dialectSame(t, "standard chat", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+kept+`}`)
	dialectSame(t, "standard stream", stream, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+kept+
		`,"stream":true,"stream_options":{"include_usage":true}}`)

	req.Extra = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"gateway":{"speed":"fast"}}`)}
	chat, _ = speedBodies(t, req, speedTarget("", true))
	dialectSame(t, "a caller's speed alone", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}]}`)

	req.Extra = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"gateway":{"allowFallbackFromFast":true}}`)}
	chat, _ = speedBodies(t, req, speedTarget(core.SpeedFast, true))
	dialectSame(t, "fast entry", chat, `{"model":"large-1","messages":[{"role":"user","content":"hi"}],`+
		`"providerOptions":{"gateway":{"speed":"fast","allowFallbackFromFast":false}}}`)
}
