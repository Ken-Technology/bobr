// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// anthPrivacyExtra is what a "request" privacy claim adds to the body: zdr, and a field that names the model, which
// must never replace bobr's own.
func anthPrivacyExtra() map[string]json.RawMessage {
	return map[string]json.RawMessage{"zdr": json.RawMessage(`true`), "model": json.RawMessage(`"other-model"`)}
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
