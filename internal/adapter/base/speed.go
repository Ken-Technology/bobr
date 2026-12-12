// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base

import "encoding/json"

// GatewaySpeed is the providerOptions value that asks an AI-SDK gateway for speed, never letting it fall back to its
// standard speed: a fast-or-fail request, so a call billed at the fast rate was served fast, and the route, not the
// gateway, decides what runs when the fast tier is out.
func GatewaySpeed(speed string) map[string]any {
	return map[string]any{"gateway": map[string]any{"speed": speed, "allowFallbackFromFast": false}}
}

// WithoutCallerSpeed is a caller's providerOptions value with gateway.speed taken out: only the route sets the speed a
// call is billed at. A value with no gateway.speed comes back as it is. ok is false when nothing is left to send.
func WithoutCallerSpeed(v json.RawMessage) (out json.RawMessage, ok bool) {
	var opts map[string]json.RawMessage
	if json.Unmarshal(v, &opts) != nil || opts == nil {
		return v, true
	}
	var gw map[string]json.RawMessage
	if json.Unmarshal(opts["gateway"], &gw) != nil || gw == nil {
		return v, true
	}
	if _, has := gw["speed"]; !has {
		return v, true
	}
	delete(gw, "speed")
	if len(gw) == 0 {
		delete(opts, "gateway")
	} else if b, err := json.Marshal(gw); err == nil {
		opts["gateway"] = b
	}
	if len(opts) == 0 {
		return nil, false
	}
	b, err := json.Marshal(opts)
	if err != nil {
		return nil, false
	}
	return b, true
}
