// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// anthPrivacyExtra is what a "request" privacy claim adds to the body: zdr.
func anthPrivacyExtra() map[string]json.RawMessage {
	return map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}
}

// A claim's body field that bobr writes must hold bobr's value: another value is refused with kind privacy before
// anything is sent, on Chat and ChatStream, never sent without it. stream and service_tier count like any other
// field: a claim's service_tier goes when the route sets none, and a stream's claim must say stream true. A
// caller's own stream and service_tier are still never sent, and the call still goes. A security rule.
func TestClaimBodyConflictIsRefused(t *testing.T) {
	fv := fakevendor.Start(t)
	ad := anthropic.New(http.DefaultClient)
	ctx := context.Background()
	claim := func(kv ...string) core.Target {
		tg := anthTarget(fv)
		tg.ExtraBody = map[string]json.RawMessage{}
		for i := 0; i < len(kv); i += 2 {
			tg.ExtraBody[kv[i]] = json.RawMessage(kv[i+1])
		}
		return tg
	}
	refused := func(what string, err error, key string) {
		t.Helper()
		var ve *core.VendorError
		want := "bobr: the request writes " + key + ", which a privacy claim sets to another value: the call was not sent"
		if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy || !ve.NotSent || ve.Message != want {
			t.Errorf("%s: %v, want a privacy refusal, not sent: %q", what, err, want)
		}
	}
	tg := claim("model", `"other-model"`)
	_, err := ad.Chat(ctx, tg, anthHello())
	refused("chat", err, "model")
	_, err = ad.ChatStream(ctx, tg, anthHello())
	refused("stream", err, "model")
	tg = claim("service_tier", `"standard_only"`)
	tg.ServiceTier = "auto"
	_, err = ad.Chat(ctx, tg, anthHello())
	refused("a route service tier the claim contradicts", err, "service_tier")
	_, err = ad.ChatStream(ctx, claim("stream", `false`), anthHello())
	refused("a stream whose claim says stream false", err, "stream")
	// A claim value that is not JSON cannot be sent as declared, so it is refused too, where it was left out before.
	_, err = ad.Chat(ctx, claim("zdr", `tru`), anthHello())
	if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrPrivacy || !ve.NotSent {
		t.Errorf("a claim value that is not JSON: %v, want a privacy refusal, not sent", err)
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("%d requests sent, want none", n)
	}

	// A claim's service_tier goes when the route sets none; a caller's own stream and service_tier never do.
	req := anthHello()
	req.Format = "anthropic"
	req.Extra = map[string]json.RawMessage{"stream": json.RawMessage(`true`), "service_tier": json.RawMessage(`"auto"`)}
	if _, err := ad.Chat(ctx, claim("service_tier", `"standard_only"`), req); err != nil {
		t.Fatal(err)
	}
	if _, err := ad.Chat(ctx, claim("zdr", `true`), req); err != nil {
		t.Fatal(err)
	}
	reqs := fv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	for i, want := range []any{"standard_only", nil} {
		var body map[string]any
		if err := json.Unmarshal(reqs[i].Body, &body); err != nil {
			t.Fatal(err)
		}
		if body["service_tier"] != want || body["stream"] != nil {
			t.Errorf("request %d body %v: service_tier want %v, and no stream", i, body, want)
		}
	}
}

func TestEncodeExtraBody(t *testing.T) {
	tg := core.Target{VendorModel: "m", ExtraBody: anthPrivacyExtra()}
	// A request of another inbound format gets ExtraBody, and still none of its Extra.
	req := anthHello()
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{"user": json.RawMessage(`"u-1"`)}
	body := anthEncodeFor(t, req, tg)
	anthField(t, body, "zdr", `true`)
	anthField(t, body, "model", `"m"`)
	if _, ok := body["user"]; ok {
		t.Errorf("an OpenAI request's Extra went to an Anthropic vendor: %v", body)
	}

	// An Anthropic request's zdr: false cannot undo bobr's zdr: true; its other Extra still goes.
	req = anthHello()
	req.Format = "anthropic"
	req.Extra = map[string]json.RawMessage{"zdr": json.RawMessage(`false`), "metadata": json.RawMessage(`{"user_id":"u-1"}`)}
	body = anthEncodeFor(t, req, tg)
	anthField(t, body, "zdr", `true`)
	anthField(t, body, "metadata", `{"user_id":"u-1"}`)
	anthField(t, body, "model", `"m"`)

	// With no ExtraBody nothing is added.
	if body := anthEncode(t, anthHello()); body["zdr"] != nil {
		t.Errorf("zdr with no ExtraBody: %v", body)
	}
}

// TestChatSendsPrivacyFields: Chat and ChatStream send ExtraBody in the body and Target.Headers as headers.
func TestChatSendsPrivacyFields(t *testing.T) {
	fv := fakevendor.Start(t)
	tg := anthTarget(fv)
	tg.ExtraBody = anthPrivacyExtra()
	tg.Headers = map[string]string{"X-Privacy-Mode": "zdr"}
	ad := anthropic.New(http.DefaultClient)
	if _, err := ad.Chat(context.Background(), tg, anthHello()); err != nil {
		t.Fatal(err)
	}
	st, err := ad.ChatStream(context.Background(), tg, anthHello())
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := st.Next(context.Background()); err != nil {
			break
		}
	}
	_ = st.Close()
	reqs := fv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	for i, r := range reqs {
		var body map[string]any
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		if body["zdr"] != true || body["model"] != "small-1-vendor" || (i == 1) != (body["stream"] == true) {
			t.Errorf("request %d body: %v", i, body)
		}
		if r.Header.Get("X-Privacy-Mode") != "zdr" || r.Header.Get("x-api-key") != "sk-fake-b" {
			t.Errorf("request %d headers: %v", i, r.Header)
		}
	}
}
