// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base

import (
	"encoding/json"
	"testing"
)

// A caller's providerOptions loses gateway.speed and keeps everything else; one left empty is not sent.
func TestWithoutCallerSpeed(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		ok             bool
	}{
		{"no speed stays as it is", `{"gateway":{"order":["a"]},"acme":{"x":1}}`, `{"gateway":{"order":["a"]},"acme":{"x":1}}`, true},
		{"speed goes, the rest stays", `{"gateway":{"speed":"fast","order":["a"]},"acme":{"x":1}}`, `{"acme":{"x":1},"gateway":{"order":["a"]}}`, true},
		{"an empty gateway goes", `{"gateway":{"speed":"fast"},"acme":{"x":1}}`, `{"acme":{"x":1}}`, true},
		{"nothing left is not sent", `{"gateway":{"speed":"fast"}}`, ``, false},
		{"a gateway that is not an object stays", `{"gateway":"x"}`, `{"gateway":"x"}`, true},
		{"a value that is not an object stays", `[1]`, `[1]`, true},
	} {
		got, ok := WithoutCallerSpeed(json.RawMessage(c.in))
		if ok != c.ok || string(got) != c.want {
			t.Errorf("%s: got %s, %v; want %s, %v", c.name, got, ok, c.want, c.ok)
		}
	}
	if got := GatewaySpeed("fast"); mustJSON(t, got) != `{"gateway":{"allowFallbackFromFast":false,"speed":"fast"}}` {
		t.Errorf("GatewaySpeed = %s", mustJSON(t, got))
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
