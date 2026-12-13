// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base

import (
	"encoding/json"
	"maps"

	"github.com/Ken-Technology/bobr/internal/core"
)

// GatewaySpeed is the providerOptions value that asks an AI-SDK gateway for speed, never letting it fall back to its
// standard speed: a fast-or-fail request, so a call billed at the fast rate was served fast, and the route, not the
// gateway, decides what runs when the fast tier is out.
func GatewaySpeed(speed string) map[string]any {
	return map[string]any{"gateway": map[string]any{"speed": speed, "allowFallbackFromFast": false}}
}

// callerGatewayKeys are the keys of a caller's providerOptions.gateway that reach the vendor: the gateway's prompt
// caching switch, and the user and tags it reports usage by. None of them changes the speed, the model or the
// providers a call runs on, or whose key pays for it.
var callerGatewayKeys = []string{"caching", "user", "tags"}

// CallerProviderOptions is the part of a caller's providerOptions value that may reach a vendor: the gateway keys in
// callerGatewayKeys, and nothing else. Only the route sets the speed, the model and the vendor a call is billed at,
// so every other key goes: the gateway's speed and allowFallbackFromFast, its models list (a -fast slug runs fast
// mode), its provider routing (order, only, sort and the rest), byok, and each model maker's own options, such as
// anthropic.speed. ok is false when nothing is left to send, as for a value that is not an object.
func CallerProviderOptions(v json.RawMessage) (out json.RawMessage, ok bool) {
	var opts struct {
		Gateway map[string]json.RawMessage `json:"gateway"`
	}
	if json.Unmarshal(v, &opts) != nil {
		return nil, false
	}
	gw := map[string]json.RawMessage{}
	for _, k := range callerGatewayKeys {
		if x, has := opts.Gateway[k]; has {
			gw[k] = x
		}
	}
	if len(gw) == 0 {
		return nil, false
	}
	b, err := json.Marshal(map[string]any{"gateway": gw})
	if err != nil {
		return nil, false
	}
	return b, true
}

// MarkServedFast sets the fact speed fast (core.FactSpeed) on u, whose answer says it ran in fast mode. It never
// changes the map u had, which another usage may share.
func MarkServedFast(u *core.Usage) {
	MarkSpeed(u, core.SpeedFast)
}

// MarkSpeed sets the fact speed (core.FactSpeed) on u to speed, as MarkServedFast does: for a stream whose every
// usage says the speed, so the last one it sends wins.
func MarkSpeed(u *core.Usage, speed string) {
	facts := maps.Clone(u.Facts)
	if facts == nil {
		facts = map[string]string{}
	}
	facts[core.FactSpeed] = speed
	u.Facts = facts
}
