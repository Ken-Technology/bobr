// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// privacyExtra is what a "request" privacy claim adds to the body: zdr and data_collection.
func privacyExtra() map[string]json.RawMessage {
	return map[string]json.RawMessage{"zdr": json.RawMessage(`true`), "data_collection": json.RawMessage(`"deny"`)}
}

// wantClaimRefused fails unless err is the refusal of a claim whose field key bobr wrote with another value: kind
// privacy, NotSent, so the attempt's row is refused and the route tries its next vendor.
func wantClaimRefused(t *testing.T, what string, err error, key string) {
	t.Helper()
	var ve *core.VendorError
	want := "bobr: the request writes " + key + ", which a privacy claim sets to another value: the call was not sent"
	if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy || !ve.NotSent || ve.Message != want {
		t.Errorf("%s: %v, want a privacy refusal, not sent: %q", what, err, want)
	}
}

// A claim's body field that bobr writes must hold bobr's value: another value is refused with kind privacy before
// anything is sent, on chat, stream, embeddings and rerank, never sent without it. stream and service_tier count
// like any other field: a claim's service_tier goes when the route sets none, and a stream's claim must say
// stream true. The same value is sent once. A security rule.
func TestClaimBodyConflictIsRefused(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	ad := openai.New(http.DefaultClient)
	ctx := context.Background()
	claim := func(kv ...string) core.Target {
		tg := target(fv)
		tg.ExtraBody = map[string]json.RawMessage{}
		for i := 0; i < len(kv); i += 2 {
			tg.ExtraBody[kv[i]] = json.RawMessage(kv[i+1])
		}
		return tg
	}

	tg := claim("model", `"other-model"`)
	_, err := ad.Chat(ctx, tg, hello())
	wantClaimRefused(t, "chat", err, "model")
	_, err = ad.ChatStream(ctx, tg, hello())
	wantClaimRefused(t, "stream", err, "model")
	_, err = ad.Embed(ctx, tg, &core.EmbedRequest{Input: []string{"a"}})
	wantClaimRefused(t, "embed", err, "model")
	_, err = ad.Rerank(ctx, tg, &core.RerankRequest{Query: "q", Documents: []string{"a"}})
	wantClaimRefused(t, "rerank", err, "model")

	tg = claim("service_tier", `"flex"`)
	tg.ServiceTier = "priority"
	_, err = ad.Chat(ctx, tg, hello())
	wantClaimRefused(t, "a route service tier the claim contradicts", err, "service_tier")
	_, err = ad.ChatStream(ctx, claim("stream", `false`), hello())
	wantClaimRefused(t, "a stream whose claim says stream false", err, "stream")
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("%d requests sent, want none", n)
	}

	// A claim's service_tier goes when the route sets none, and the same value as the route's is sent once.
	if _, err := ad.Chat(ctx, claim("service_tier", `"flex"`), hello()); err != nil {
		t.Fatal(err)
	}
	tg = claim("service_tier", `"flex"`, "model", `"small-1"`)
	tg.ServiceTier = "flex"
	if _, err := ad.Chat(ctx, tg, hello()); err != nil {
		t.Fatal(err)
	}
	for _, r := range fv.Requests() {
		if body := decodeBody(t, r.Body); body["service_tier"] != "flex" || body["model"] != "small-1" {
			t.Errorf("body %v, want service_tier flex and model small-1", body)
		}
	}
}

// A caller's own stream and service_tier, in an OpenAI body's Extra, are still never sent, and the call still goes,
// when no claim sets them; another claim field does not change that.
func TestCallerStreamAndServiceTierWithClaim(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	ad := openai.New(http.DefaultClient)
	req := hello()
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{"stream": json.RawMessage(`true`), "service_tier": json.RawMessage(`"priority"`)}
	for _, extra := range []map[string]json.RawMessage{nil, privacyExtra()} {
		tg := target(fv)
		tg.ExtraBody = extra
		if _, err := ad.Chat(context.Background(), tg, req); err != nil {
			t.Fatalf("chat with claim %v: %v", extra, err)
		}
		st, err := ad.ChatStream(context.Background(), tg, req)
		if err != nil {
			t.Fatalf("stream with claim %v: %v", extra, err)
		}
		for {
			if _, err := st.Next(context.Background()); err != nil {
				break
			}
		}
		_ = st.Close()
	}
	reqs := fv.Requests()
	if len(reqs) != 4 {
		t.Fatalf("requests = %d, want 4", len(reqs))
	}
	for i, r := range reqs {
		body := decodeBody(t, r.Body)
		if _, ok := body["service_tier"]; ok || (body["stream"] == true) != (i%2 == 1) {
			t.Errorf("request %d body %v: the caller's service_tier or stream was sent", i, body)
		}
	}
}

func decodeBody(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return m
}

func wantPrivacyFields(t *testing.T, name string, body map[string]any, model string) {
	t.Helper()
	if body["zdr"] != true || body["data_collection"] != "deny" || body["model"] != model {
		t.Errorf("%s: zdr %v, data_collection %v, model %v; want true, deny, %s", name, body["zdr"], body["data_collection"], body["model"], model)
	}
}

func TestEncodeRequestExtraBody(t *testing.T) {
	tg := core.Target{VendorModel: "small-1", ExtraBody: privacyExtra()}
	b, err := openai.EncodeRequest(hello(), tg)
	if err != nil {
		t.Fatal(err)
	}
	wantPrivacyFields(t, "a native request", decodeBody(t, b), "small-1")

	// A caller's own zdr: false in Extra cannot undo bobr's zdr: true.
	req := hello()
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{"zdr": json.RawMessage(`false`), "user": json.RawMessage(`"u-1"`)}
	if b, err = openai.EncodeRequest(req, tg); err != nil {
		t.Fatal(err)
	}
	body := decodeBody(t, b)
	wantPrivacyFields(t, "an OpenAI request with Extra", body, "small-1")
	if body["user"] != "u-1" {
		t.Errorf("the caller's other Extra field is gone: %v", body)
	}

	// With no ExtraBody nothing is added.
	if b, err = openai.EncodeRequest(hello(), core.Target{VendorModel: "small-1"}); err != nil {
		t.Fatal(err)
	}
	if body := decodeBody(t, b); body["zdr"] != nil || body["data_collection"] != nil {
		t.Errorf("fields with no ExtraBody: %v", body)
	}
}

// TestChatSendsPrivacyFields: Chat and ChatStream send ExtraBody in the body and Target.Headers as headers.
func TestChatSendsPrivacyFields(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	tg := target(fv)
	tg.ExtraBody = privacyExtra()
	tg.Headers = map[string]string{"X-Privacy-Mode": "zdr"}
	ad := openai.New(http.DefaultClient)
	if _, err := ad.Chat(context.Background(), tg, hello()); err != nil {
		t.Fatal(err)
	}
	st, err := ad.ChatStream(context.Background(), tg, hello())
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
		body := decodeBody(t, r.Body)
		wantPrivacyFields(t, []string{"chat", "stream"}[i], body, "small-1")
		if r.Header.Get("X-Privacy-Mode") != "zdr" || r.Header.Get("Authorization") != "Bearer sk-fake-a" {
			t.Errorf("request %d headers: %v", i, r.Header)
		}
	}
	if body := decodeBody(t, reqs[1].Body); body["stream"] != true {
		t.Errorf("the stream request does not stream: %v", body)
	}
}

func TestEmbedRerankExtraBody(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	tg := target(fv)
	tg.VendorModel = "embed-v"
	tg.ExtraBody = privacyExtra()
	tg.Headers = map[string]string{"X-Privacy-Mode": "zdr"}
	ad := openai.New(http.DefaultClient)
	if _, err := ad.Embed(context.Background(), tg, &core.EmbedRequest{Input: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	_, _ = ad.Rerank(context.Background(), tg, &core.RerankRequest{Query: "q", Documents: []string{"a", "b"}})
	reqs := fv.Requests()
	if len(reqs) != 2 || reqs[0].Path != "/v1/embeddings" || reqs[1].Path != "/v1/rerank" {
		t.Fatalf("requests = %+v", reqs)
	}
	for _, r := range reqs {
		body := decodeBody(t, r.Body)
		wantPrivacyFields(t, r.Path, body, "embed-v")
		if r.Header.Get("X-Privacy-Mode") != "zdr" {
			t.Errorf("%s headers: %v", r.Path, r.Header)
		}
	}
	if body := decodeBody(t, reqs[0].Body); body["encoding_format"] != "float" || len(body["input"].([]any)) != 1 {
		t.Errorf("the embeddings body lost a field of its own: %v", body)
	}

	// With no ExtraBody the body is bobr's own, field for field.
	tg.ExtraBody = nil
	if _, err := ad.Embed(context.Background(), tg, &core.EmbedRequest{Input: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	reqs = fv.Requests()
	if body := decodeBody(t, reqs[len(reqs)-1].Body); len(body) != 3 || body["zdr"] != nil {
		t.Errorf("a body with no ExtraBody: %v", body)
	}
}
