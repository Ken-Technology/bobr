// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"reflect"
	"testing"
)

// A fast entry bills its own price only for an answer that says it ran fast; any other bills as a standard entry, at
// the model's price. A standard entry bills as it is. A money rule.
func TestBilledAs(t *testing.T) {
	fast := RouteVendor{Vendor: "v1", VendorModel: "m", Speed: SpeedFast, Price: &Price{Input: 8, Output: 40}}
	model := Price{Input: 4, Output: 20}
	served := Usage{Facts: map[string]string{FactSpeed: SpeedFast}}
	if got := fast.BilledAs(served); !reflect.DeepEqual(got, fast) {
		t.Errorf("served fast: %+v, want the entry", got)
	}
	for name, u := range map[string]Usage{
		"no fact":       {},
		"standard":      {Facts: map[string]string{FactSpeed: SpeedStandard}},
		"another value": {Facts: map[string]string{FactSpeed: "priority"}},
	} {
		got := fast.BilledAs(u)
		if got.Speed != "" || got.Price != nil || !reflect.DeepEqual(got.PriceOf(model), model) || got.Vendor != "v1" {
			t.Errorf("%s: %+v, want the entry as a standard one on the model's price", name, got)
		}
	}
	std := RouteVendor{Vendor: "v1", Price: &Price{Input: 1}}
	if got := std.BilledAs(Usage{}); !reflect.DeepEqual(got, std) {
		t.Errorf("standard entry: %+v, want it as it is", got)
	}
}

// A vendor's 4xx bad_request to a fast entry declines its speed: unavailable, so the route moves on. Anything else,
// on a fast entry or a standard one, comes back as it is.
func TestDeclineSpeed(t *testing.T) {
	fast, std := RouteVendor{Speed: SpeedFast}, RouteVendor{}
	bad := &VendorError{Kind: ErrBadRequest, HTTPStatus: 400, Message: "fast mode is not supported"}
	got := DeclineSpeed(fast, bad)
	if got.Kind != ErrUnavailable || got.Declined != DeclinedSpeed || got.HTTPStatus != 400 || got.Message != bad.Message {
		t.Errorf("fast entry, 400: %+v, want unavailable, declined speed", got)
	}
	if bad.Kind != ErrBadRequest || bad.Declined != "" {
		t.Errorf("the error it was given changed: %+v", bad)
	}
	for name, c := range map[string]struct {
		rv RouteVendor
		e  *VendorError
	}{
		"a standard entry":   {std, bad},
		"not sent":           {fast, &VendorError{Kind: ErrBadRequest, NotSent: true}},
		"bobr's own refusal": {fast, &VendorError{Kind: ErrBadRequest}},
		"a stream's error":   {fast, &VendorError{Kind: ErrBadRequest, HTTPStatus: 200}},
		"a rate limit":       {fast, &VendorError{Kind: ErrRateLimit, HTTPStatus: 429}},
		"a context length":   {fast, &VendorError{Kind: ErrContextLength, HTTPStatus: 400}},
		"a server error":     {fast, &VendorError{Kind: ErrServer, HTTPStatus: 529}},
		"no error":           {fast, nil},
	} {
		if got := DeclineSpeed(c.rv, c.e); got != c.e {
			t.Errorf("%s: %+v, want the error as it is", name, got)
		}
	}
}

// Only https on api.anthropic.com, at its default port, is Anthropic's own API.
func TestAnthropicAPI(t *testing.T) {
	for base, want := range map[string]bool{
		"https://api.anthropic.com":          true,
		"https://api.anthropic.com/":         true,
		"https://API.Anthropic.com:443/v1":   true,
		"http://api.anthropic.com":           false,
		"https://api.anthropic.com:8443":     false,
		"https://api.anthropic.com.evil.dev": false,
		"https://gateway.example.com/v1":     false,
		"http://127.0.0.1:9":                 false,
		"":                                   false,
		"://":                                false,
	} {
		if got := AnthropicAPI(base); got != want {
			t.Errorf("AnthropicAPI(%q) = %v, want %v", base, got, want)
		}
	}
}
