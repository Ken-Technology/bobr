// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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

// Only the route sets the speed a call is billed at: a caller's own speed, and its providerOptions.gateway.speed,
// are never sent, while the rest of its providerOptions still goes. The route's own speed stays.
func TestCallerSpeedIsDropped(t *testing.T) {
	req := anthHello()
	req.Format = "anthropic"
	req.Extra = map[string]json.RawMessage{
		"speed":           json.RawMessage(`"fast"`),
		"providerOptions": json.RawMessage(`{"gateway":{"speed":"fast","order":["a"]}}`),
		"metadata":        json.RawMessage(`{"user_id":"u-1"}`),
	}
	for _, stream := range []bool{false, true} {
		body, _ := speedCall(t, speedTarget(""), req, stream)
		if _, ok := body["speed"]; ok {
			t.Errorf("stream %v: the caller's speed was sent: %v", stream, body)
		}
		anthField(t, body, "providerOptions", `{"gateway":{"order":["a"]}}`)
		anthField(t, body, "metadata", `{"user_id":"u-1"}`)
	}

	req.Extra = map[string]json.RawMessage{"speed": json.RawMessage(`"standard"`), "providerOptions": json.RawMessage(`{"gateway":{"speed":"fast"}}`)}
	body, _ := speedCall(t, speedTarget(core.SpeedFast), req, false)
	anthField(t, body, "speed", `"fast"`)
	if _, ok := body["providerOptions"]; ok {
		t.Errorf("a providerOptions holding only the caller's speed was sent: %v", body)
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
