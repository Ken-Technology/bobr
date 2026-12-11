// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestRelayAgent(t *testing.T) {
	plan, err := relayOf(t, target("https://agent.deepgram.com", "voice-agent", nil), core.RealtimeAgent, "")
	if err != nil {
		t.Fatal(err)
	}
	if plan.URL != "wss://agent.deepgram.com/v1/agent/converse" || plan.FirstText != nil || plan.Header.Get("Authorization") != "Token k-dg" {
		t.Fatalf("plan %+v", plan)
	}
	var ve *core.VendorError
	if _, err := relayOf(t, target("https://agent.deepgram.com", "voice-agent", nil), core.RealtimeAgent, "model=x"); !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest {
		t.Fatalf("a query parameter: %v", err)
	}
	if _, err := relayOf(t, target("https://agent.deepgram.com", "voice-agent", optOut), core.RealtimeAgent, ""); !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest {
		t.Fatalf("a static query: %v", err)
	}
}

func TestRelayAgentPutsTheClaimInSettings(t *testing.T) {
	tg := target("https://api.eu.deepgram.com", "voice-agent", nil)
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage(`true`)}
	plan, err := relayOf(t, tg, core.RealtimeAgent, "")
	if err != nil || plan.FirstText == nil || !plan.ExtraBodySent {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	out, err := plan.FirstText([]byte(`{"type":"Settings","mip_opt_out":false,"audio":{"input":{"encoding":"linear16"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if json.Unmarshal(out, &got) != nil || string(got["mip_opt_out"]) != "true" || string(got["type"]) != `"Settings"` ||
		string(got["audio"]) != `{"input":{"encoding":"linear16"}}` {
		t.Fatalf("rewritten %s", out)
	}
	// A repeated key cannot carry the caller's value past the claim.
	out, err = plan.FirstText([]byte(`{"type":"Settings","mip_opt_out":false,"mip_opt_out":false}`))
	if err != nil || string(out) != `{"mip_opt_out":true,"type":"Settings"}` {
		t.Fatalf("repeated key: %s, %v", out, err)
	}
	for _, first := range []string{`{"type":"KeepAlive"}`, `[1,2]`, `not json`, `null`, `{"type":1}`, `{}`} {
		var ve *core.VendorError
		if _, err := plan.FirstText([]byte(first)); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
			t.Fatalf("first message %s: %v", first, err)
		}
	}
	// A claim field that is not one JSON value fails closed too.
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage(`{`)}
	if plan, err = relayOf(t, tg, core.RealtimeAgent, ""); err != nil {
		t.Fatal(err)
	}
	var ve *core.VendorError
	if _, err := plan.FirstText([]byte(`{"type":"Settings"}`)); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
		t.Fatalf("a broken claim field: %v", err)
	}
}

func TestAgentMeter(t *testing.T) {
	m := &agentMeter{}
	m.Message(true, false, nil, 32000)
	if u := m.Usage(90 * time.Second); u.Units != 90 || !u.UnitsCounted || u.UnitKind != core.UnitSecond || u.Facts[core.FactRealtime] != "agent" {
		t.Fatalf("usage %+v", u)
	}
}
