// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// privacyExtra is what a "request" privacy claim adds to the body: zdr, and a field that names the model, which must
// never replace bobr's own.
func privacyExtra() map[string]json.RawMessage {
	return map[string]json.RawMessage{"zdr": json.RawMessage(`true`), "data_collection": json.RawMessage(`"deny"`),
		"model": json.RawMessage(`"other-model"`)}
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
