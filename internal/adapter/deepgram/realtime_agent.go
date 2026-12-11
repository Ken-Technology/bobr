// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Deepgram's Voice Agent: one socket on /v1/agent/converse. The caller's Settings message picks the agent's
// listen, think and speak providers and models, and UpdateListen, UpdateThink and UpdateSpeak change them
// mid-session; audio goes both ways. The vendor model is not sent: the caller's messages pick the models, and the
// meter records them as facts, which price the socket's tier (agentMeter). The agent takes no query: its options,
// mip_opt_out included, are top-level fields of Settings, so a privacy claim's fields go there. A claim covers
// Deepgram only, so under one, whichever claim meets the call (the vendor's account, its regions or a request
// claim), bobr also refuses whatever could send the conversation to another address: a saved agent
// configuration, or an endpoint in Settings or a later update (agentStaysHere, agentCallerText). Deepgram serves
// it on agent.deepgram.com and on its EU host api.eu.deepgram.com: the vendor's base URL picks the host.

func init() { relayKinds[core.RealtimeAgent] = planAgent }

func planAgent(t core.Target, req core.RelayRequest) (*core.RelayPlan, error) {
	if len(req.Query) > 0 {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, NotSent: true, Message: "bobr: deepgram agent sockets take no query parameters"}
	}
	// A static query would be dropped here, and with it a static mip_opt_out: refuse rather than relay without it.
	// The vendor's config refuses it, not the caller's request: unavailable, so the route tries its next vendor.
	if len(t.VendorSpec.Query) > 0 {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
			Message: "bobr: a deepgram vendor with a static query cannot relay agent sockets; put those fields in a request privacy claim"}
	}
	plan, err := relayPlan(t, "/v1/agent/converse", nil, &agentMeter{})
	if err != nil {
		return nil, err
	}
	// Under a claim the first message must be a Settings that sends the conversation nowhere else, and so must
	// every later message, whichever claim meets the call. A request claim's fields, when it has any, go in that
	// Settings, or the first message is refused and the vendor gets nothing. ExtraBody has fields only under a
	// claim; it counts too, so a claim's fields are never sent unchecked.
	private := req.Private || len(t.ExtraBody) > 0
	if private {
		plan.FirstText, plan.ExtraBodySent = agentSettings(t.ExtraBody), true
		plan.CallerText = agentCallerText
	}
	plan.CallerBinary = agentCallerBinary(private)
	return plan, nil
}

// agentCallerBinary refuses a caller's binary message that is one JSON object: Deepgram might read it as a control
// message, such as an UpdateThink with an endpoint or a pricier model, which bobr would neither check nor meter, as
// the speak relay refuses binary messages. Audio never is one. The refusal is privacy_unmet under a claim (private),
// else bad_request.
func agentCallerBinary(private bool) func(msg []byte) error {
	kind := core.ErrBadRequest
	if private {
		kind = core.ErrPrivacy
	}
	return func(msg []byte) error {
		if !binaryJSONObject(msg) {
			return nil
		}
		return &core.VendorError{Kind: kind,
			Message: "bobr: an agent socket's binary message cannot be a JSON object: send control messages as text, which bobr checks and meters"}
	}
}

// binaryJSONObject reports whether msg is one JSON object, after a UTF-8 byte order mark and white space, as a
// vendor that reads a binary message as text might parse it.
func binaryJSONObject(msg []byte) bool {
	b := bytes.TrimLeft(bytes.TrimPrefix(msg, []byte("\xef\xbb\xbf")), " \t\r\n")
	return len(b) > 0 && b[0] == '{' && json.Valid(b)
}

// agentSettings returns the rewrite of the caller's first message: it must be a JSON object of type Settings
// whose agent sends the conversation nowhere else (agentStaysHere), and each claim field, if any, is set at its
// top level, over the caller's own value. Anything else is privacy_unmet, and the vendor gets nothing. The
// message is re-encoded either way, so the vendor gets the agent bobr checked even when a key came twice.
func agentSettings(claim map[string]json.RawMessage) func(msg []byte) ([]byte, error) {
	refused := &core.VendorError{Kind: core.ErrPrivacy,
		Message: "bobr: under a privacy claim, the first message of an agent socket must be its Settings, for bobr to check it and carry the claim's fields"}
	return func(msg []byte) ([]byte, error) {
		var top map[string]json.RawMessage
		var kind string
		if json.Unmarshal(msg, &top) != nil || top == nil || json.Unmarshal(top["type"], &kind) != nil || kind != "Settings" {
			return nil, refused
		}
		if err := agentStaysHere(top["agent"]); err != nil { // the agent the vendor gets: the last, as re-encoded below
			return nil, err
		}
		for k, v := range claim {
			top[k] = v
		}
		out, err := json.Marshal(top)
		if err != nil { // a claim field that is not one JSON value
			return nil, &core.VendorError{Kind: core.ErrPrivacy, Message: "bobr: the privacy claim could not be put in the agent's Settings"}
		}
		return out, nil
	}
}

// agentCallerText checks each later caller text message under a claim: it must be one JSON object with no key
// twice, and an UpdateThink or UpdateSpeak must name no endpoint. A later Settings is refused whatever it holds:
// it could undo what the first one carried, such as a claim field (mip_opt_out), and Deepgram refuses a second
// one anyway; bobr does not count on that. Else privacy_unmet, and the vendor gets none of it.
func agentCallerText(msg []byte) error {
	top, ok := jsonObject(msg)
	if !ok {
		return &core.VendorError{Kind: core.ErrPrivacy,
			Message: "bobr: under a privacy claim, each message on an agent socket must be one JSON object with no key twice, for bobr to check it"}
	}
	var kind string
	_ = json.Unmarshal(top["type"], &kind)
	switch kind {
	case "Settings":
		return &core.VendorError{Kind: core.ErrPrivacy,
			Message: "bobr: under a privacy claim, an agent socket takes one Settings, its first message: a later one could undo the claim"}
	case "UpdateThink":
		return blocksStayHere(top["think"])
	case "UpdateSpeak":
		return blocksStayHere(top["speak"])
	}
	return nil
}

// agentElsewhere is privacy_unmet for an agent that could send the conversation (transcripts, function arguments,
// the agent's text) to an address no claim covers, as the listen relay leaves out callback.
func agentElsewhere(what string) error {
	return &core.VendorError{Kind: core.ErrPrivacy,
		Message: "bobr: under a privacy claim, " + what + ": it could send the conversation to an address the claim does not cover"}
}

// agentStaysHere checks a Settings' agent: absent, or an object whose think, think_conversational and speak blocks
// pass blocksStayHere. A string is a saved agent configuration, which bobr cannot read; anything else, or a key
// that comes twice, cannot be checked. Each is privacy_unmet.
func agentStaysHere(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	agent, ok := jsonObject(raw)
	if !ok {
		if json.Unmarshal(raw, new(string)) == nil {
			return agentElsewhere("an agent socket cannot use a saved agent configuration")
		}
		return agentElsewhere("bobr must read the agent's settings exactly to check them, and could not")
	}
	for _, block := range []string{"think", "think_conversational", "speak"} {
		if err := blocksStayHere(agent[block]); err != nil {
			return err
		}
	}
	return nil
}

// blocksStayHere checks a think or speak block (an object, or an array of them): none may hold an endpoint, nor
// may any of its functions. A block bobr cannot read exactly is privacy_unmet too.
func blocksStayHere(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	unread := agentElsewhere("bobr must read the agent's think and speak blocks exactly to check them for endpoints, and could not")
	blocks, ok := agentBlocks(raw)
	if !ok {
		return unread
	}
	for _, b := range blocks {
		if _, has := b["endpoint"]; has {
			return agentElsewhere("an agent's think or speak block cannot name an endpoint")
		}
		fns, has := b["functions"]
		if !has {
			continue
		}
		var list []json.RawMessage
		if json.Unmarshal(fns, &list) != nil {
			return unread
		}
		for _, f := range list {
			fn, ok := jsonObject(f)
			if !ok {
				return unread
			}
			if _, has := fn["endpoint"]; has {
				return agentElsewhere("an agent's function cannot name an endpoint")
			}
		}
	}
	return nil
}

// agentUnknown is an agent fact's value for what bobr cannot read exactly: a saved agent configuration (Settings'
// agent is its id), a provider or model that is not a plain name, a key that comes twice, or more values than fit
// in a fact. The operator prices it at the top tier.
const agentUnknown = "unknown"

// agentFactOf names the fact of each agent block. think_conversational is an LLM Deepgram may run beside think, as
// the privacy checks assume (agentStaysHere), so it counts as think: a socket bills at the priciest model it used.
var agentFactOf = map[string]string{"listen": core.FactAgentListen, "think": core.FactAgentThink,
	"think_conversational": core.FactAgentThink, "speak": core.FactAgentSpeak}

// agentSettingsBlocks are the agent blocks of a Settings the meter reads, in the order it records them.
var agentSettingsBlocks = []string{"listen", "think", "think_conversational", "speak"}

// agentMeter counts an agent socket's connected seconds, from the vendor's 101 to the close: Deepgram reports no
// usage on the socket. Deepgram bills those minutes by tier, by the models the caller picks, so the meter reads the
// caller's Settings and its UpdateListen, UpdateThink and UpdateSpeak messages, and records each provider and model
// as the facts agent_listen, agent_think (think_conversational's too) and agent_speak, for the price's unit rules.
// Each lists every value the socket used, the latest last, so the pricer bills the most expensive.
type agentMeter struct {
	seen map[string][]string // fact key: its values, the latest last
}

func (m *agentMeter) Message(fromCaller, text bool, data []byte, _ int64) {
	if !fromCaller || !text {
		return
	}
	top, ok := jsonObject(data)
	if !ok {
		if json.Unmarshal(data, new(map[string]json.RawMessage)) == nil {
			m.unknown() // an object with a key twice: Deepgram may read a model bobr did not
		}
		return
	}
	var kind string
	if json.Unmarshal(top["type"], &kind) != nil {
		return
	}
	switch kind {
	case "Settings":
		raw, has := top["agent"]
		if !has {
			return
		}
		agent, ok := jsonObject(raw)
		if !ok { // a saved configuration's id, or an agent bobr cannot read exactly
			m.unknown()
			return
		}
		for _, block := range agentSettingsBlocks {
			if raw, has := agent[block]; has {
				m.record(agentFactOf[block], raw, false)
			}
		}
	case "UpdateListen": // changes only what it names
		m.record(core.FactAgentListen, top["listen"], true)
	case "UpdateThink":
		m.record(core.FactAgentThink, top["think"], false)
	case "UpdateSpeak":
		m.record(core.FactAgentSpeak, top["speak"], false)
	}
}

func (m *agentMeter) Usage(life time.Duration) core.Usage {
	facts := map[string]string{core.FactRealtime: string(core.RealtimeAgent)}
	for k, vs := range m.seen {
		facts[k] = strings.Join(vs, ",")
	}
	return core.Usage{Units: life.Seconds(), UnitKind: core.UnitSecond, UnitsCounted: true, Facts: facts}
}

// unknown adds agentUnknown to every agent fact.
func (m *agentMeter) unknown() {
	for _, k := range agentFactOf {
		m.add(k, agentUnknown)
	}
}

// record adds the provider of each item of a listen, think or speak block (an object, or an array of them: a
// fallback chain) to fact. With partial, a provider that names no model leaves the model as it was.
func (m *agentMeter) record(fact string, raw json.RawMessage, partial bool) {
	blocks, ok := agentBlocks(raw)
	if !ok {
		m.add(fact, agentUnknown)
		return
	}
	for _, b := range blocks {
		v, named := providerValue(b["provider"])
		if !partial || named {
			m.add(fact, v)
		}
	}
}

// add puts v last in fact's values. Values that no longer fit in one fact become agentUnknown.
func (m *agentMeter) add(fact, v string) {
	if m.seen == nil {
		m.seen = map[string][]string{}
	}
	vs := append(slices.DeleteFunc(m.seen[fact], func(s string) bool { return s == v }), v)
	if len(strings.Join(vs, ",")) > core.MaxFactLen { // every value is ASCII
		vs = []string{agentUnknown}
	}
	m.seen[fact] = vs
}

// providerValue is a block's provider as a fact value: "<type>/<model>", the model being model or model_id (an
// Eleven Labs or Cartesia voice), or the type alone when it names neither; agentUnknown when bobr cannot read it
// exactly. named reports whether it names a model.
func providerValue(raw json.RawMessage) (v string, named bool) {
	p, ok := jsonObject(raw)
	var kind string
	if !ok || json.Unmarshal(p["type"], &kind) != nil || !plainName(kind) {
		return agentUnknown, true
	}
	model, hasModel := p["model"]
	id, hasID := p["model_id"]
	switch {
	case hasModel && hasID:
		return agentUnknown, true
	case hasID:
		model = id
	case !hasModel:
		return kind, false
	}
	var name string
	if json.Unmarshal(model, &name) != nil || !plainName(name) || len(kind)+1+len(name) > core.MaxFactLen {
		return agentUnknown, true
	}
	return kind + "/" + name, true
}

// plainName reports whether s is 1 to 64 letters, digits and . _ - : / @, as Deepgram's provider types and model
// names are: never a ',', which separates a list fact's values.
func plainName(s string) bool {
	if s == "" || len(s) > core.MaxFactLen {
		return false
	}
	for _, r := range s {
		if !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune("._-:/@", r)) {
			return false
		}
	}
	return true
}

// agentBlocks is a listen, think or speak block as Deepgram takes it: one object, or an array of them (a fallback
// chain); none for null. ok is false for anything else, or an object with a key twice.
func agentBlocks(raw json.RawMessage) (blocks []map[string]json.RawMessage, ok bool) {
	if o, ok := jsonObject(raw); ok {
		return []map[string]json.RawMessage{o}, true
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, false
	}
	for _, item := range items {
		o, ok := jsonObject(item)
		if !ok {
			return nil, false
		}
		blocks = append(blocks, o)
	}
	return blocks, true
}

// jsonObject reads raw as one JSON object, its keys exactly as sent: a key in another case is another key, as
// Deepgram reads them. ok is false when raw is not one object, or a key comes twice: Deepgram might read either
// value.
func jsonObject(raw []byte) (obj map[string]json.RawMessage, ok bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	obj = map[string]json.RawMessage{}
	for d.More() {
		tok, err := d.Token()
		k, isKey := tok.(string)
		var v json.RawMessage
		if err != nil || !isKey || d.Decode(&v) != nil {
			return nil, false
		}
		if _, dup := obj[k]; dup {
			return nil, false
		}
		obj[k] = v
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false
	}
	return obj, true
}
