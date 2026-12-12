// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// speedTarget is anthTarget with no fake vendor yet: speedCall points it at its own.
func speedTarget(speed string) core.Target {
	return core.Target{Project: "demo", Model: "small-1", Vendor: "fake-b", Adapter: "anthropic", VendorModel: "small-1-vendor",
		Route: core.RouteVendor{Vendor: "fake-b", VendorModel: "small-1-vendor", Speed: speed}}
}

// speedCall sends one call to a fresh fake vendor, streamed or not, and returns the body and headers it received.
func speedCall(t *testing.T, tg core.Target, req *core.Request, stream bool) (map[string]any, http.Header) {
	t.Helper()
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Text: "Hi."})
	tg.BaseURL, tg.APIKey = fv.URL+"/", "sk-fake-b"
	ad := anthropic.New(http.DefaultClient)
	ctx := context.Background()
	if stream {
		st, err := ad.ChatStream(ctx, tg, req)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		for {
			if _, err := st.Next(ctx); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
		}
	} else if _, err := ad.Chat(ctx, tg, req); err != nil {
		t.Fatal(err)
	}
	got := fv.Requests()
	if len(got) != 1 {
		t.Fatalf("%d requests", len(got))
	}
	var body map[string]any
	if err := json.Unmarshal(got[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	return body, got[0].Header
}

// A fast route entry sends the Messages API's top-level speed, on a call and on a stream, with no beta header (fast
// mode on a model that is generally available needs none); an entry with no speed sends none.
func TestFastModeOnTheWire(t *testing.T) {
	for _, stream := range []bool{false, true} {
		body, header := speedCall(t, speedTarget(core.SpeedFast), anthHello(), stream)
		anthField(t, body, "speed", `"fast"`)
		anthField(t, body, "stream", map[bool]string{false: `null`, true: `true`}[stream])
		if beta := header.Get("anthropic-beta"); beta != "" {
			t.Errorf("stream %v: anthropic-beta %q", stream, beta)
		}

		body, _ = speedCall(t, speedTarget(""), anthHello(), stream)
		if _, ok := body["speed"]; ok {
			t.Errorf("stream %v: a standard entry sent speed: %v", stream, body)
		}
	}
}

// Only the route sets the speed, the model and the providers a call is billed at: a caller's own speed is never
// sent, and of its providerOptions only the gateway's caching, user and tags go, so neither a model maker's speed nor
// the gateway's speed, models list (a -fast slug), routing or byok reaches the host. The rest of the caller's
// fields still go, and the route's own speed stays. A money rule.
func TestCallerSpeedIsDropped(t *testing.T) {
	req := anthHello()
	req.Format = "anthropic"
	req.Extra = map[string]json.RawMessage{
		"speed": json.RawMessage(`"fast"`),
		"providerOptions": json.RawMessage(`{"anthropic":{"speed":"fast"},"gateway":{"speed":"fast","models":["maker/small-1-fast"],` +
			`"order":["a"],"byok":{"a":[{"apiKey":"k"}]},"user":"u-1"}}`),
		"metadata": json.RawMessage(`{"user_id":"u-1"}`),
	}
	for _, stream := range []bool{false, true} {
		body, _ := speedCall(t, speedTarget(""), req, stream)
		if _, ok := body["speed"]; ok {
			t.Errorf("stream %v: the caller's speed was sent: %v", stream, body)
		}
		anthField(t, body, "providerOptions", `{"gateway":{"user":"u-1"}}`)
		anthField(t, body, "metadata", `{"user_id":"u-1"}`)
	}

	req.Extra = map[string]json.RawMessage{"speed": json.RawMessage(`"standard"`),
		"providerOptions": json.RawMessage(`{"anthropic":{"speed":"standard"},"gateway":{"speed":"fast"}}`)}
	body, _ := speedCall(t, speedTarget(core.SpeedFast), req, false)
	anthField(t, body, "speed", `"fast"`)
	if _, ok := body["providerOptions"]; ok {
		t.Errorf("a providerOptions holding nothing a caller may send was sent: %v", body)
	}
}

// An answer whose usage.speed is fast carries the fact speed fast, streamed or not, wherever the stream's usage says
// it (message_start or message_delta); one at the standard speed, or with no speed, carries none.
func TestServedSpeedIsRead(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply fakevendor.Reply
		want  string
	}{
		{"fast", fakevendor.Reply{}, core.SpeedFast},
		{"standard", fakevendor.Reply{Speed: "standard"}, ""},
	} {
		for _, stream := range []bool{false, true} {
			fv := fakevendor.Start(t)
			fv.Script(c.reply)
			tg := speedTarget(core.SpeedFast)
			tg.BaseURL = fv.URL + "/"
			if got := speedUsage(t, tg, stream).Facts[core.FactSpeed]; got != c.want {
				t.Errorf("%s, stream %v: fact speed %q, want %q", c.name, stream, got, c.want)
			}
		}
	}

	// A stream that says the speed only in its last usage, message_delta's.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range []string{
			`{"type":"message_start","message":{"id":"m-1","type":"message","role":"assistant","model":"small-1","content":[],"usage":{"input_tokens":3,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2,"speed":"fast"}}`,
			`{"type":"message_stop"}`,
		} {
			_, _ = io.WriteString(w, "data: "+ev+"\n\n")
		}
	}))
	defer srv.Close()
	tg := speedTarget(core.SpeedFast)
	tg.BaseURL = srv.URL
	if got := speedUsage(t, tg, true).Facts[core.FactSpeed]; got != core.SpeedFast {
		t.Errorf("speed in message_delta: fact speed %q, want fast", got)
	}
}

// speedUsage is the usage of one call to tg, streamed or not: a stream's last usage.
func speedUsage(t *testing.T, tg core.Target, stream bool) core.Usage {
	t.Helper()
	ad := anthropic.New(http.DefaultClient)
	ctx := context.Background()
	if !stream {
		out, err := ad.Chat(ctx, tg, anthHello())
		if err != nil {
			t.Fatal(err)
		}
		return out.Usage
	}
	st, err := ad.ChatStream(ctx, tg, anthHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var u core.Usage
	for {
		c, err := st.Next(ctx)
		if errors.Is(err, io.EOF) {
			return u
		}
		if err != nil {
			t.Fatal(err)
		}
		if c.Usage != nil {
			u = *c.Usage
		}
	}
}

// A fast entry on a vendor on another platform, such as Vertex, which has no fast mode, is not sent: kind
// unavailable, NotSent, so the route tries its next vendor. The store refuses such an entry at write time; this is
// the codec's own guard.
func TestFastModeOffAnthropicsAPIIsNotSent(t *testing.T) {
	tg := speedTarget(core.SpeedFast)
	tg.VendorSpec.Platform = "vertex"
	hello := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	_, err := anthropic.EncodeRequest(hello, tg)
	if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrUnavailable || !ve.NotSent {
		t.Fatalf("a fast entry on vertex: %v, want unavailable, not sent", err)
	}
}
