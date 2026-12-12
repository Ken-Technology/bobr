// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A caller's providerOptions keeps only the gateway's caching, user and tags: no key that picks the speed, the
// model, the providers or the key a call runs on reaches the vendor, under the gateway or a model maker's key. One
// left empty, or not an object, is not sent. A money rule.
func TestCallerProviderOptions(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		ok             bool
	}{
		{"the allowed keys stay", `{"gateway":{"caching":"auto","user":"u-1","tags":["a"]}}`, `{"gateway":{"caching":"auto","tags":["a"],"user":"u-1"}}`, true},
		{"the gateway's speed goes", `{"gateway":{"speed":"fast","allowFallbackFromFast":true,"user":"u-1"}}`, `{"gateway":{"user":"u-1"}}`, true},
		{"a fallback model goes", `{"gateway":{"models":["maker/large-1-fast"],"user":"u-1"}}`, `{"gateway":{"user":"u-1"}}`, true},
		{"routing and byok go", `{"gateway":{"order":["a"],"only":["a"],"sort":"tps","byok":{"a":[{"apiKey":"k"}]},"providerTimeouts":{},"tags":["t"]}}`, `{"gateway":{"tags":["t"]}}`, true},
		{"a maker's speed goes", `{"anthropic":{"speed":"fast"},"openai":{"serviceTier":"priority"},"gateway":{"user":"u-1"}}`, `{"gateway":{"user":"u-1"}}`, true},
		{"a maker's options alone are not sent", `{"anthropic":{"speed":"fast"}}`, ``, false},
		{"the speed alone is not sent", `{"gateway":{"speed":"fast"}}`, ``, false},
		{"a gateway that is not an object is not sent", `{"gateway":"x"}`, ``, false},
		{"a value that is not an object is not sent", `[1]`, ``, false},
		{"null is not sent", `null`, ``, false},
	} {
		got, ok := CallerProviderOptions(json.RawMessage(c.in))
		if ok != c.ok || string(got) != c.want {
			t.Errorf("%s: got %s, %v; want %s, %v", c.name, got, ok, c.want, c.ok)
		}
	}
	if got := GatewaySpeed("fast"); mustJSON(t, got) != `{"gateway":{"allowFallbackFromFast":false,"speed":"fast"}}` {
		t.Errorf("GatewaySpeed = %s", mustJSON(t, got))
	}
}

// MarkServedFast sets the fact and leaves the map it was given as it was.
func TestMarkServedFast(t *testing.T) {
	shared := map[string]string{"size": "s"}
	u := core.Usage{Facts: shared}
	MarkServedFast(&u)
	if u.Facts[core.FactSpeed] != core.SpeedFast || u.Facts["size"] != "s" {
		t.Errorf("facts %v, want speed fast and size kept", u.Facts)
	}
	if _, changed := shared[core.FactSpeed]; changed {
		t.Errorf("the shared map changed: %v", shared)
	}
	var none core.Usage
	MarkServedFast(&none)
	if none.Facts[core.FactSpeed] != core.SpeedFast {
		t.Errorf("facts %v, want speed fast", none.Facts)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
