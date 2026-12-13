// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"unicode"
	"unicode/utf8"
)

// The unit kinds of Price.UnitKind and Usage.UnitKind.
const (
	UnitSecond     = "second"
	UnitCharacter  = "character"
	UnitImage      = "image"
	UnitPage       = "page"
	UnitRequest    = "request"
	UnitItem       = "item"
	UnitVendorUnit = "vendor_unit"
)

// The keys of Usage.Facts. Only adapters set facts, and never from request text.
const (
	FactSize       = "size"
	FactQuality    = "quality"
	FactResolution = "resolution"
	FactVoice      = "voice"
	FactLanguage   = "language"
	FactDiarize    = "diarize"
	FactBridge     = "bridge"
	FactRealtime   = "realtime" // the kind of a realtime socket: listen, speak or agent
	// A voice agent's listen, think and speak providers and models over one socket, such as
	// "open_ai/gpt-4o-mini": each a list fact (ListFacts).
	FactAgentListen = "agent_listen"
	FactAgentSpeak  = "agent_speak"
	FactAgentThink  = "agent_think"
)

// FactDeclined is on the row of an attempt that failed because the vendor does not take a field the caller set
// (VendorError.Declined): the field's name. Such an attempt has nothing to price, so it is not in FactKeys.
const FactDeclined = "declined"

// FactSpeed is on the usage of a fast entry's answer its adapter reads as served in fast mode: SpeedFast. anthropic
// sets it when Anthropic's usage.speed says fast. openai sets it on every answer unless the answer says another
// speed in an AI-SDK gateway's provider_metadata.gateway.routing.speed: its call asked for fast or nothing, and a
// host that will not serve it fast answers a 4xx (DeclineSpeed). A fast route entry bills its own price only when
// its answer has it (RouteVendor.BilledAs); the pipeline sets SpeedStandard on the row of one whose answer has not.
// It prices no units, so it is not in FactKeys.
const FactSpeed = "speed"

// FactKeys is every fact key a unit rule may name, sorted.
var FactKeys = []string{FactAgentListen, FactAgentSpeak, FactAgentThink, FactBridge, FactDiarize, FactLanguage, FactQuality,
	FactRealtime, FactResolution, FactSize, FactVoice}

// ListFacts are the facts whose value lists every value a call used, joined with ',', such as each model a voice
// agent ran over one socket. A unit rule names one value, and the call's units bill at the most expensive rate any
// combination of the listed values gets (see pricing.Pricer).
var ListFacts = []string{FactAgentListen, FactAgentSpeak, FactAgentThink}

const (
	MaxFacts   = 8  // keys in Usage.Facts and in one UnitRule.When
	MaxFactLen = 64 // characters in a fact key or value
)

// UnitRule prices the units of a call whose facts match: every When entry equals the call's fact.
type UnitRule struct {
	When    map[string]string `json:"when"`
	PerUnit float64           `json:"per_unit"`
}

// ValidFacts checks a facts map: at most MaxFacts keys, each key 1 to MaxFactLen characters,
// each value at most MaxFactLen characters, no control characters.
func ValidFacts(f map[string]string) error {
	if len(f) > MaxFacts {
		return fmt.Errorf("facts: at most %d keys", MaxFacts)
	}
	for _, k := range sortedKeys(f) {
		if !factText(k, 1) {
			return fmt.Errorf("facts: a key must be 1 to %d characters with no control characters", MaxFactLen)
		}
		if !factText(f[k], 0) {
			return fmt.Errorf("facts.%s: must be at most %d characters with no control characters", k, MaxFactLen)
		}
	}
	return nil
}

// factText reports whether s is valid UTF-8 of min to MaxFactLen characters with no control characters.
func factText(s string, min int) bool {
	n := utf8.RuneCountInString(s)
	return n >= min && n <= MaxFactLen && plainText(s)
}

// plainText reports whether s is valid UTF-8 with no control characters.
func plainText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
