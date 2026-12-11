// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestEncodeRequestNoTemperature(t *testing.T) {
	temp := 0.3
	req := hello()
	req.Temperature = &temp
	for _, c := range []struct {
		noTemp bool
		want   any
	}{{false, 0.3}, {true, nil}} {
		b, err := openai.EncodeRequest(req, core.Target{VendorModel: "small-1", NoTemperature: c.noTemp})
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeBody(t, b)["temperature"]; got != c.want {
			t.Errorf("NoTemperature %v: temperature %v, want %v", c.noTemp, got, c.want)
		}
	}
	if req.Temperature == nil {
		t.Error("the caller's request was changed")
	}
}
