// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestEncodeNoTemperature(t *testing.T) {
	temp := 0.3
	req := &core.Request{Temperature: &temp,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	if got := anthEncodeFor(t, req, core.Target{VendorModel: "m"})["temperature"]; got != 0.3 {
		t.Errorf("temperature %v, want 0.3", got)
	}
	if got, ok := anthEncodeFor(t, req, core.Target{VendorModel: "m", NoTemperature: true})["temperature"]; ok {
		t.Errorf("temperature %v sent to a target that takes none", got)
	}
}
