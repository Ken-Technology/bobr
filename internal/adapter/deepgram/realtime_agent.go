// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"net/url"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Deepgram's Voice Agent: one socket on /v1/agent/converse. The caller's Settings message picks the agent's
// listen, think and speak models; audio goes both ways. The agent takes no query: its options, mip_opt_out
// included, are top-level fields of Settings, so a privacy claim's fields go there. Deepgram serves it on
// agent.deepgram.com and on its EU host api.eu.deepgram.com: the vendor's base URL picks the host.

func init() { relayKinds[core.RealtimeAgent] = planAgent }

func planAgent(t core.Target, caller url.Values) (*core.RelayPlan, error) {
	if len(caller) > 0 {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: deepgram agent sockets take no query parameters"}
	}
	// A static query would be dropped here, and with it a static mip_opt_out: refuse rather than relay without it.
	if len(t.VendorSpec.Query) > 0 {
		return nil, &core.VendorError{Kind: core.ErrBadRequest,
			Message: "bobr: a deepgram vendor with a static query cannot relay agent sockets; put those fields in a request privacy claim"}
	}
	plan, err := relayPlan(t, "/v1/agent/converse", nil, &agentMeter{})
	if err != nil {
		return nil, err
	}
	if len(t.ExtraBody) > 0 {
		// Every claim field goes in Settings, or the first message is refused and the vendor gets nothing.
		plan.FirstText, plan.ExtraBodySent = agentSettings(t.ExtraBody), true
	}
	return plan, nil
}

// agentSettings returns the rewrite of the caller's first message: it must be a JSON object of type Settings,
// and each claim field is set at its top level, over the caller's own value. Anything else is privacy_unmet,
// and the vendor gets nothing.
func agentSettings(claim map[string]json.RawMessage) func(msg []byte) ([]byte, error) {
	refused := &core.VendorError{Kind: core.ErrPrivacy,
		Message: "bobr: the first message of an agent socket must be its Settings, to carry the privacy claim"}
	return func(msg []byte) ([]byte, error) {
		var top map[string]json.RawMessage
		var kind string
		if json.Unmarshal(msg, &top) != nil || top == nil || json.Unmarshal(top["type"], &kind) != nil || kind != "Settings" {
			return nil, refused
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

// agentMeter counts an agent socket's connected seconds, from the vendor's 101 to the close: Deepgram reports no
// usage on the socket.
type agentMeter struct{}

func (*agentMeter) Message(bool, bool, []byte, int64) {}

func (*agentMeter) Usage(life time.Duration) core.Usage {
	return core.Usage{Units: life.Seconds(), UnitKind: core.UnitSecond, UnitsCounted: true,
		Facts: map[string]string{core.FactRealtime: string(core.RealtimeAgent)}}
}
