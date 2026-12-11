// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestEncodeNoTemperature(t *testing.T) {
	temp := 0.3
	req := &core.Request{Temperature: &temp,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	for _, c := range []struct {
		noTemp bool
		want   bool
	}{{false, true}, {true, false}} {
		b, _, err := encodeRequest(req, core.Target{NoTemperature: c.noTemp})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(b), `"temperature"`); got != c.want {
			t.Errorf("NoTemperature %v: body %s", c.noTemp, b)
		}
	}
}
