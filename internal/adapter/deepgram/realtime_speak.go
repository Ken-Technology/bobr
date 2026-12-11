// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Live text to speech: /v1/speak (Aura), or /v2/speak for a vendor model whose name starts with "flux". The
// caller sends {"type":"Speak","text":...} and control messages; Deepgram answers audio as binary messages and
// JSON text messages.

func init() { relayKinds[core.RealtimeSpeak] = planSpeak }

// speakParams are the caller parameters bobr relays on either speak path.
var speakParams = []string{"encoding", "sample_rate", "mip_opt_out", "tag"}

func planSpeak(t core.Target, caller url.Values) (*core.RelayPlan, error) {
	path := "/v1/speak"
	if strings.HasPrefix(t.VendorModel, "flux") {
		path = "/v2/speak"
	}
	q, err := relayQuery(t, caller, speakParams, map[string]string{"model": t.VendorModel}, true)
	if err != nil {
		return nil, err
	}
	plan, err := relayPlan(t, path, q, newSpeakMeter())
	if plan != nil {
		plan.ExtraBodySent = true // relayQuery put every field of the claim in the query
	}
	return plan, err
}

// speakMeter counts a speak socket's characters: SessionMetadata's total when it came, else the sum of the
// SpeechMetadata counts, else the characters of the caller's Speak texts.
type speakMeter struct {
	counted int64 // runes of the Speak texts
	billed  int64 // the sum of SpeechMetadata.billable_character_count
	total   int64 // SessionMetadata.total_billable_character_count; -1 until it comes
	raw     json.RawMessage
}

func newSpeakMeter() *speakMeter { return &speakMeter{total: -1} }

func (m *speakMeter) Message(fromCaller, text bool, data []byte, _ int64) {
	if !text {
		return
	}
	var msg struct {
		Type  string `json:"type"`
		Text  string `json:"text"`
		Count int64  `json:"billable_character_count"`
		Total *int64 `json:"total_billable_character_count"`
	}
	if json.Unmarshal(data, &msg) != nil {
		return
	}
	switch {
	case fromCaller && msg.Type == "Speak":
		m.counted += int64(utf8.RuneCountInString(msg.Text))
	case !fromCaller && msg.Type == "SpeechMetadata" && msg.Count > 0:
		m.billed += msg.Count
	case !fromCaller && msg.Type == "SessionMetadata" && msg.Total != nil && *msg.Total >= 0:
		m.total, m.raw = *msg.Total, nil
		if len(data) <= maxMetadataRaw {
			m.raw = slices.Clone(data)
		}
	}
}

func (m *speakMeter) Usage(time.Duration) core.Usage {
	u := core.Usage{UnitKind: core.UnitCharacter, Facts: map[string]string{core.FactRealtime: string(core.RealtimeSpeak)}}
	switch {
	case m.total >= 0:
		u.Units, u.Raw = float64(m.total), m.raw
	case m.billed > 0:
		u.Units = float64(m.billed)
	default:
		u.Units, u.UnitsCounted = float64(m.counted), true
	}
	return u
}
