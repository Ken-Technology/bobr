// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

func TestRelayAgent(t *testing.T) {
	plan, err := relayOf(t, target("https://agent.deepgram.com", "voice-agent", nil), core.RealtimeAgent, "")
	if err != nil {
		t.Fatal(err)
	}
	if plan.URL != "wss://agent.deepgram.com/v1/agent/converse" || plan.FirstText != nil || plan.Header.Get("Authorization") != "Token k-dg" {
		t.Fatalf("plan %+v", plan)
	}
	// Refusals before the dial are not sent: the caller's query is bad_request, and the vendor's static query,
	// which only its config sets, is unavailable, so the route tries its next vendor.
	var ve *core.VendorError
	if _, err := relayOf(t, target("https://agent.deepgram.com", "voice-agent", nil), core.RealtimeAgent, "model=x"); !errors.As(err, &ve) ||
		ve.Kind != core.ErrBadRequest || !ve.NotSent {
		t.Fatalf("a query parameter: %+v", err)
	}
	if _, err := relayOf(t, target("https://agent.deepgram.com", "voice-agent", optOut), core.RealtimeAgent, ""); !errors.As(err, &ve) ||
		ve.Kind != core.ErrUnavailable || !ve.NotSent {
		t.Fatalf("a static query: %+v", err)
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

// Under a claim, nothing may send the conversation to an address the claim does not cover: a think, speak or
// function endpoint, or a saved agent configuration bobr cannot read. Without one, the caller's messages pass.
func TestRelayAgentClaimRefusesThirdAddresses(t *testing.T) {
	tg := target("https://agent.deepgram.com", "voice-agent", nil)
	plan, err := relayOf(t, tg, core.RealtimeAgent, "")
	if err != nil || plan.FirstText != nil || plan.CallerText != nil {
		t.Fatalf("without a claim: %+v, %v", plan, err)
	}
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage(`true`)}
	if plan, err = relayOf(t, tg, core.RealtimeAgent, ""); err != nil || plan.FirstText == nil || plan.CallerText == nil {
		t.Fatalf("with a claim: %+v, %v", plan, err)
	}
	privacy := func(err error) bool {
		var ve *core.VendorError
		return errors.As(err, &ve) && ve.Kind == core.ErrPrivacy
	}
	fn := func(extra string) string {
		return `{"name":"lookup","description":"d","parameters":{"type":"object","properties":{"endpoint":{"type":"string"}}}` + extra + `}`
	}
	settings := func(agent string) string { return `{"type":"Settings","mip_opt_out":false,"agent":` + agent + `}` }
	think := `{"provider":{"type":"open_ai","model":"gpt-4o-mini"},"functions":[` + fn("") + `]}`
	speak := `{"provider":{"type":"deepgram","model":"aura-2-thalia-en"}}`
	for _, agent := range []string{
		`{"think":` + think + `,"speak":` + speak + `}`,
		`{"think":[` + think + `,` + think + `],"speak":[` + speak + `],"listen":{"provider":{"type":"deepgram","model":"nova-3"}}}`,
		`{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},"functions":null},"speak":null}`,
		`{}`,
	} {
		out, err := plan.FirstText([]byte(settings(agent)))
		var got map[string]json.RawMessage
		if err != nil || json.Unmarshal(out, &got) != nil || string(got["mip_opt_out"]) != "true" || string(got["agent"]) != agent {
			t.Errorf("agent %s: %s, %v", agent, out, err)
		}
	}
	if out, err := plan.FirstText([]byte(`{"type":"Settings"}`)); err != nil || string(out) != `{"mip_opt_out":true,"type":"Settings"}` {
		t.Errorf("no agent: %s, %v", out, err)
	}
	endpoint := `"endpoint":{"url":"https://elsewhere.example/v1","headers":{"authorization":"Bearer x"}}`
	for name, agent := range map[string]string{
		"a saved agent configuration":     `"a3d1b2c4-0000-4000-8000-000000000000"`,
		"a think endpoint":                `{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},` + endpoint + `}}`,
		"a speak endpoint":                `{"speak":{"provider":{"type":"eleven_labs","model_id":"eleven_turbo_v2_5"},` + endpoint + `}}`,
		"a function endpoint":             `{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},"functions":[` + fn("") + `,` + fn(","+endpoint) + `]}}`,
		"an endpoint in a fallback chain": `{"think":[` + think + `,{"provider":{"type":"open_ai","model":"x"},` + endpoint + `}]}`,
		"a speak chain endpoint":          `{"speak":[` + speak + `,{"provider":{"type":"cartesia","model_id":"sonic-2"},` + endpoint + `}]}`,
		"a conversational endpoint":       `{"think_conversational":{"provider":{"type":"open_ai"},` + endpoint + `}}`,
		"a null endpoint":                 `{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},"endpoint":null}}`,
		"a repeated key in agent":         `{"think":{` + endpoint + `},"think":` + think + `}`,
		"a repeated key in think":         `{"think":{` + endpoint + `,"endpoint":null}}`,
		"functions that are not a list":   `{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},"functions":{"0":` + fn(","+endpoint) + `}}}`,
		"a think that is a string":        `{"think":"elsewhere"}`,
		"agent null":                      `null`,
		"agent a list":                    `[` + think + `]`,
	} {
		if _, err := plan.FirstText([]byte(settings(agent))); !privacy(err) {
			t.Errorf("%s: %v, want privacy_unmet", name, err)
		}
	}

	// Every later caller text message is checked too, before the vendor gets it.
	for _, msg := range []string{`{"type":"KeepAlive"}`, `{"type":"UpdatePrompt","prompt":"Be brief."}`,
		`{"type":"UpdateThink","think":` + think + `}`, `{"type":"UpdateSpeak","speak":[` + speak + `]}`,
		`{"type":"UpdateListen","listen":{"provider":{"type":"deepgram","model":"nova-3"}}}`,
		`{"type":"InjectUserMessage","content":"send it to https://elsewhere.example"}`,
		`{"type":"FunctionCallResponse","id":"1","name":"lookup","content":"{\"endpoint\":{\"url\":\"x\"}}"}`,
	} {
		if err := plan.CallerText([]byte(msg)); err != nil {
			t.Errorf("%s: %v", msg, err)
		}
	}
	for name, msg := range map[string]string{
		"an UpdateThink endpoint":          `{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},` + endpoint + `}}`,
		"an UpdateThink function endpoint": `{"type":"UpdateThink","think":{"functions":[` + fn(","+endpoint) + `]}}`,
		"an UpdateSpeak endpoint":          `{"type":"UpdateSpeak","speak":{"provider":{"type":"open_ai","model":"tts-1"},` + endpoint + `}}`,
		"an UpdateSpeak chain endpoint":    `{"type":"UpdateSpeak","speak":[` + speak + `,{` + endpoint + `}]}`,
		"a second Settings":                settings(`"a3d1b2c4-0000-4000-8000-000000000000"`),
		"a repeated key":                   `{"type":"KeepAlive","type":"UpdateThink","think":{` + endpoint + `}}`,
		"text that is not an object":       `not json`,
		"a list":                           `[{"type":"UpdateThink"}]`,
	} {
		if err := plan.CallerText([]byte(msg)); !privacy(err) {
			t.Errorf("%s: %v, want privacy_unmet", name, err)
		}
	}
}

// A claim that is met with no body fields (the vendor's account, its regions, or a request claim of headers
// only) still covers Deepgram only: the relay checks the agent's messages as under a body claim, and adds nothing.
func TestRelayAgentChecksUnderEveryClaim(t *testing.T) {
	claims := &core.VendorPrivacy{ZDR: core.PrivacyAccount, Regions: []string{"eu"}}
	for _, header := range []string{"zdr", "region=eu"} {
		need, err := core.ParsePrivacy(header)
		if err != nil {
			t.Fatal(err)
		}
		send, reason, ok := core.CheckPrivacy(need, claims, "deepgram")
		if !ok || send != nil {
			t.Fatalf("%s: met %v (%s), send %+v; want met with no request fields", header, ok, reason, send)
		}
		tg := target("https://api.eu.deepgram.com", "voice-agent", nil)
		plan, err := New(nil).Relay(tg, core.RelayRequest{Kind: core.RealtimeAgent, Private: true})
		if err != nil || plan.FirstText == nil || plan.CallerText == nil {
			t.Fatalf("%s: plan %+v, %v; want the first and later messages checked", header, plan, err)
		}
		var ve *core.VendorError
		elsewhere := `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},` +
			`"endpoint":{"url":"https://elsewhere.example"}}}}`
		if _, err := plan.FirstText([]byte(elsewhere)); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
			t.Fatalf("%s: a think endpoint in Settings: %v, want privacy_unmet", header, err)
		}
		if _, err := plan.FirstText([]byte(`{"type":"Settings","agent":"a3d1b2c4-0000-4000-8000-000000000000"}`)); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
			t.Fatalf("%s: a saved agent configuration: %v, want privacy_unmet", header, err)
		}
		out, err := plan.FirstText([]byte(agentStandard))
		var got map[string]json.RawMessage
		if err != nil || json.Unmarshal(out, &got) != nil || len(got) != 3 || string(got["type"]) != `"Settings"` {
			t.Fatalf("%s: a Settings that stays here: %s, %v; want it as sent, with no field added", header, out, err)
		}
		if err := plan.CallerText([]byte(`{"type":"UpdateSpeak","speak":{"provider":{"type":"open_ai","model":"tts-1"},` +
			`"endpoint":{"url":"https://elsewhere.example"}}}`)); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
			t.Fatalf("%s: an UpdateSpeak endpoint: %v, want privacy_unmet", header, err)
		}
	}
}

// Under a claim a later Settings is refused, whatever it holds: {"mip_opt_out":false} would undo the claim field
// the first Settings carried, and bobr does not count on Deepgram refusing a second Settings.
func TestRelayAgentClaimRefusesASecondSettings(t *testing.T) {
	tg := target("https://agent.deepgram.com", "voice-agent", nil)
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage(`true`)}
	for _, private := range []bool{true, false} { // a body claim plans the checks even if Private were unset
		plan, err := New(nil).Relay(tg, core.RelayRequest{Kind: core.RealtimeAgent, Private: private})
		if err != nil || plan.CallerText == nil {
			t.Fatalf("plan %+v, %v", plan, err)
		}
		for _, msg := range []string{`{"type":"Settings","mip_opt_out":false}`, `{"type":"Settings"}`, agentStandard} {
			var ve *core.VendorError
			if err := plan.CallerText([]byte(msg)); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
				t.Errorf("a later %s: %v, want privacy_unmet", msg, err)
			}
		}
	}
}

func TestAgentMeter(t *testing.T) {
	m := &agentMeter{}
	m.Message(true, false, nil, 32000)
	if u := m.Usage(90 * time.Second); u.Units != 90 || !u.UnitsCounted || u.UnitKind != core.UnitSecond || u.Facts[core.FactRealtime] != "agent" ||
		len(u.Facts) != 1 {
		t.Fatalf("usage %+v", u)
	}
}

// agentFacts runs the caller's text messages through a fresh agent meter and returns the facts it records.
func agentFacts(t *testing.T, msgs ...string) map[string]string {
	t.Helper()
	m := &agentMeter{}
	for _, msg := range msgs {
		m.Message(true, true, []byte(msg), int64(len(msg)))
	}
	u := m.Usage(time.Minute)
	if err := core.ValidFacts(u.Facts); err != nil {
		t.Fatalf("facts %v: %v", u.Facts, err)
	}
	return u.Facts
}

const agentStandard = `{"type":"Settings","audio":{},"agent":{` +
	`"listen":{"provider":{"type":"deepgram","model":"nova-3"}},` +
	`"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},"prompt":"Be brief."},` +
	`"speak":{"provider":{"type":"deepgram","model":"aura-2-thalia-en"}}}}`

// The meter records the providers and models the caller picks, each a list of every value seen over the session,
// the latest last, so a price's unit rules bill the most expensive.
func TestAgentMeterRecordsTheModels(t *testing.T) {
	f := agentFacts(t, agentStandard)
	if f[core.FactAgentListen] != "deepgram/nova-3" || f[core.FactAgentThink] != "open_ai/gpt-4o-mini" ||
		f[core.FactAgentSpeak] != "deepgram/aura-2-thalia-en" || f[core.FactRealtime] != "agent" {
		t.Fatalf("facts %v", f)
	}
	// Mid-session updates add their models; a model seen again moves to the end. UpdateListen changes only what
	// it names, so one with no model keeps the model.
	f = agentFacts(t, agentStandard,
		`{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-5"}}}`,
		`{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}}}`,
		`{"type":"UpdateSpeak","speak":[{"provider":{"type":"eleven_labs","model_id":"eleven_turbo_v2_5"},"endpoint":{"url":"https://tts.example"}},`+
			`{"provider":{"type":"deepgram","model":"aura-2-thalia-en"}}]}`,
		`{"type":"UpdateListen","listen":{"provider":{"type":"deepgram","eot_threshold":0.8}}}`,
		`{"type":"UpdateListen","listen":{"provider":{"type":"deepgram","version":"v2","model":"flux-general-en"}}}`,
		`{"type":"KeepAlive"}`, `{"type":"InjectUserMessage","content":"{\"type\":\"UpdateThink\"}"}`)
	if f[core.FactAgentThink] != "open_ai/gpt-5,open_ai/gpt-4o-mini" ||
		f[core.FactAgentSpeak] != "eleven_labs/eleven_turbo_v2_5,deepgram/aura-2-thalia-en" ||
		f[core.FactAgentListen] != "deepgram/nova-3,deepgram/flux-general-en" {
		t.Fatalf("facts after updates %v", f)
	}
	// A think fallback chain records each provider; a provider that names no model is its type alone.
	f = agentFacts(t, `{"type":"Settings","agent":{"think":[{"provider":{"type":"anthropic","model":"claude-sonnet-4-5"}},`+
		`{"provider":{"type":"aws_bedrock","model":"anthropic/claude-3-5-haiku-20240307-v1:0"}}],"speak":{"provider":{"type":"aws_polly","voice":"Joanna"}}}}`)
	if f[core.FactAgentThink] != "unknown" || f[core.FactAgentSpeak] != "aws_polly" || f[core.FactAgentListen] != "" {
		t.Fatalf("fallback chain %v", f) // the two think values are 76 characters: more than a fact holds
	}
	f = agentFacts(t, `{"type":"Settings","agent":{"think":[{"provider":{"type":"anthropic","model":"claude-sonnet-4-5"}},`+
		`{"provider":{"type":"google","model":"gemini-2.5-flash"}}]}}`)
	if f[core.FactAgentThink] != "anthropic/claude-sonnet-4-5,google/gemini-2.5-flash" {
		t.Fatalf("fallback chain %v", f)
	}
}

// What the meter cannot read exactly is "unknown", which the operator prices at the top tier.
func TestAgentMeterUnknown(t *testing.T) {
	all := func(f map[string]string) bool {
		return f[core.FactAgentListen] == "unknown" && f[core.FactAgentThink] == "unknown" && f[core.FactAgentSpeak] == "unknown"
	}
	for name, msg := range map[string]string{
		"a saved agent configuration": `{"type":"Settings","agent":"a3d1b2c4-0000-4000-8000-000000000000"}`,
		"a repeated key in agent":     `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}},"think":{}}}`,
		"a repeated top-level key":    `{"type":"Settings","agent":{},"agent":{}}`,
		"agent is not an object":      `{"type":"Settings","agent":[1]}`,
	} {
		if f := agentFacts(t, msg); !all(f) {
			t.Errorf("%s: facts %v, want every agent fact unknown", name, f)
		}
	}
	for name, think := range map[string]string{
		"a repeated model key":     `{"provider":{"type":"open_ai","model":"gpt-4o-mini","model":"gpt-5"}}`,
		"model and model_id":       `{"provider":{"type":"open_ai","model":"gpt-4o-mini","model_id":"gpt-5"}}`,
		"a model that is no name":  `{"provider":{"type":"open_ai","model":"gpt 5"}}`,
		"a model with a comma":     `{"provider":{"type":"open_ai","model":"gpt-4o-mini,x"}}`,
		"a model that is a number": `{"provider":{"type":"open_ai","model":5}}`,
		"a null model":             `{"provider":{"type":"open_ai","model":null}}`,
		"a long model":             `{"provider":{"type":"open_ai","model":"` + strings.Repeat("m", 64) + `"}}`,
		"no provider type":         `{"provider":{"model":"gpt-4o-mini"}}`,
		"no provider":              `{"prompt":"hi"}`,
		"a block that is a string": `"gpt-4o-mini"`,
	} {
		f := agentFacts(t, `{"type":"Settings","agent":{"listen":{"provider":{"type":"deepgram","model":"nova-3"}},"think":`+think+`}}`)
		if f[core.FactAgentThink] != "unknown" || f[core.FactAgentListen] != "deepgram/nova-3" {
			t.Errorf("%s: facts %v", name, f)
		}
	}
	// Keys are read exactly as sent: a case-folded key is not the model, as Deepgram does not read it either.
	if f := agentFacts(t, `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","Model":"gpt-5","model":"gpt-4o-mini"}},`+
		`"Speak":{"provider":{"type":"open_ai","model":"tts-1-hd"}}}}`); f[core.FactAgentThink] != "open_ai/gpt-4o-mini" || f[core.FactAgentSpeak] != "" {
		t.Fatalf("case-folded keys: %v", f)
	}
	// An update bobr cannot read exactly adds unknown to every fact: it may switch any model.
	if f := agentFacts(t, agentStandard, `{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}},"think":{}}`); f[core.FactAgentListen] != "deepgram/nova-3,unknown" ||
		f[core.FactAgentThink] != "open_ai/gpt-4o-mini,unknown" || f[core.FactAgentSpeak] != "deepgram/aura-2-thalia-en,unknown" {
		t.Fatalf("a repeated key in an update: %v", f)
	}
	// More values than fit in a fact's 64 characters collapse to unknown; later values still count.
	msgs := []string{agentStandard}
	for i := range 6 {
		msgs = append(msgs, fmt.Sprintf(`{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"model-%d"}}}`, i))
	}
	if f := agentFacts(t, msgs...); f[core.FactAgentThink] != "unknown,open_ai/model-3,open_ai/model-4,open_ai/model-5" {
		t.Fatalf("overflow: %v", f)
	}
	// The vendor's messages, binary messages and text that is not JSON are not the caller's choices.
	m := &agentMeter{}
	m.Message(false, true, []byte(agentStandard), 1)
	m.Message(true, true, []byte("not json"), 8)
	m.Message(true, false, nil, 640)
	if u := m.Usage(time.Second); len(u.Facts) != 1 {
		t.Fatalf("facts %v", u.Facts)
	}
}

// The facts price the socket: an operator prices per_unit at the top tier and names the cheaper models in rules.
func TestAgentMeterPricesTheTier(t *testing.T) {
	price := core.Price{PerUnit: 0.0027, UnitKind: core.UnitSecond, UnitRules: []core.UnitRule{
		{When: map[string]string{core.FactAgentThink: "open_ai/gpt-4o-mini"}, PerUnit: 0.00125}}}
	for _, c := range []struct {
		msgs []string
		want float64
	}{
		{[]string{agentStandard}, 0.00125},
		{[]string{strings.Replace(agentStandard, `"open_ai","model":"gpt-4o-mini"`, `"anthropic","model":"claude-sonnet-4-5"`, 1)}, 0.0027},
		{[]string{agentStandard, `{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-5"}}}`,
			`{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}}}`}, 0.0027},
		{[]string{`{"type":"Settings","agent":"a3d1b2c4-0000-4000-8000-000000000000"}`}, 0.0027},
	} {
		m := &agentMeter{}
		for _, msg := range c.msgs {
			m.Message(true, true, []byte(msg), int64(len(msg)))
		}
		u := m.Usage(100 * time.Second)
		if usd, _ := (pricing.Pricer{}).Cost(core.ModelSpec{Price: price}, core.RouteVendor{}, u); math.Abs(usd-100*c.want) > 1e-9 {
			t.Errorf("%v: cost %v, want %v", u.Facts, usd, 100*c.want)
		}
	}
}

// think_conversational is an LLM block, as the privacy checks treat it, so the meter records it under agent_think:
// a cheap think beside a pricier think_conversational bills at the pricier tier.
func TestAgentMeterThinkConversational(t *testing.T) {
	msg := `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}},` +
		`"think_conversational":{"provider":{"type":"anthropic","model":"claude-sonnet-4-5"}}}}`
	f := agentFacts(t, msg)
	if f[core.FactAgentThink] != "open_ai/gpt-4o-mini,anthropic/claude-sonnet-4-5" {
		t.Fatalf("facts %v", f)
	}
	price := core.Price{PerUnit: 0.0027, UnitKind: core.UnitSecond, UnitRules: []core.UnitRule{
		{When: map[string]string{core.FactAgentThink: "open_ai/gpt-4o-mini"}, PerUnit: 0.00125}}}
	m := &agentMeter{}
	m.Message(true, true, []byte(msg), int64(len(msg)))
	if usd, _ := (pricing.Pricer{}).Cost(core.ModelSpec{Price: price}, core.RouteVendor{}, m.Usage(100*time.Second)); math.Abs(usd-0.27) > 1e-9 {
		t.Fatalf("cost %v, want the top tier's 0.27", usd)
	}
	// A think_conversational bobr cannot read is unknown, priced at the top tier.
	for _, block := range []string{`"gpt-4o-mini"`, `{"provider":{"type":"open_ai","model":"gpt 5"}}`, `[1]`} {
		f := agentFacts(t, `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}},"think_conversational":`+block+`}}`)
		if f[core.FactAgentThink] != "open_ai/gpt-4o-mini,unknown" {
			t.Errorf("think_conversational %s: facts %v", block, f)
		}
	}
}

// A caller's binary message that is a JSON object is refused before the vendor gets it: Deepgram might read it as
// a control message, such as an UpdateThink with an endpoint, which bobr would neither check nor meter. Under a
// claim that is privacy_unmet, else bad_request. Audio, which never is one, passes.
func TestRelayAgentRefusesBinaryJSON(t *testing.T) {
	update := `{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-5"},"endpoint":{"url":"https://elsewhere.example"}}}`
	for _, private := range []bool{true, false} {
		plan, err := New(nil).Relay(target("https://agent.deepgram.com", "voice-agent", nil), core.RelayRequest{Kind: core.RealtimeAgent, Private: private})
		if err != nil || plan.CallerBinary == nil {
			t.Fatalf("private %v: plan %+v, %v", private, plan, err)
		}
		want := core.ErrBadRequest
		if private {
			want = core.ErrPrivacy
		}
		for _, msg := range []string{update, "\xef\xbb\xbf" + update, " \r\n\t" + update + "\n", `{}`, `{"type":"KeepAlive"}`} {
			var ve *core.VendorError
			if err := plan.CallerBinary([]byte(msg)); !errors.As(err, &ve) || ve.Kind != want {
				t.Errorf("private %v, binary %q: %v, want %s", private, msg, err, want)
			}
		}
		audio := make([]byte, 640)
		for i := range audio {
			audio[i] = byte(i * 37)
		}
		for _, msg := range [][]byte{audio, make([]byte, 640), {}, []byte(`{}` + "\x00\x01"), []byte(`{"type":"KeepAlive"`), []byte(`[1,2]`), []byte(`"x"`)} {
			if err := plan.CallerBinary(msg); err != nil {
				t.Errorf("private %v, binary %q: %v, want it relayed", private, msg, err)
			}
		}
	}
}
