// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"bytes"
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
		// The caller's messages are JSON text, and the meter counts only those: a binary message, whose text a
		// vendor might still read and speak, is refused before it is sent rather than spoken unbilled.
		plan.CallerTextOnly = true
	}
	return plan, err
}

// speakMeter counts a speak socket's characters: SessionMetadata's total when it came, else the larger of the sum
// of the SpeechMetadata counts and the characters of the caller's Speak texts (see speakRunes), marked counted when
// bobr's own count is the larger. Deepgram sends SessionMetadata only after a Close message, and bobr meters a
// vendor message only once it reached the caller, so a turn whose SpeechMetadata never came (the caller dropped,
// or closed without Close) still bills its text. The cost: text cleared or interrupted on such a socket bills too.
type speakMeter struct {
	counted int64 // runes of the caller's Speak texts
	billed  int64 // the sum of SpeechMetadata.billable_character_count
	total   int64 // SessionMetadata.total_billable_character_count; -1 until it comes
	raw     json.RawMessage
}

func newSpeakMeter() *speakMeter { return &speakMeter{total: -1} }

func (m *speakMeter) Message(fromCaller, text bool, data []byte, _ int64) {
	if !text {
		return
	}
	if fromCaller {
		m.counted += speakRunes(data)
		return
	}
	var msg struct { // the vendor's messages only: a caller's go through speakRunes
		Type  string `json:"type"`
		Count int64  `json:"billable_character_count"`
		Total *int64 `json:"total_billable_character_count"`
	}
	if json.Unmarshal(data, &msg) != nil {
		return
	}
	switch {
	case msg.Type == "SpeechMetadata" && msg.Count > 0:
		m.billed += msg.Count
	case msg.Type == "SessionMetadata" && msg.Total != nil && *msg.Total >= 0:
		m.total, m.raw = *msg.Total, nil
		if len(data) <= maxMetadataRaw {
			m.raw = slices.Clone(data)
		}
	}
}

// speakRunes returns the characters a caller's text message could have a vendor speak. JSON readers differ: some
// match keys only exactly, some in any case, and of a repeated key some keep the first and some the last. So the
// message is a Speak when any of its top-level keys named type, in any case, holds "Speak", and it counts its
// longest string under a top-level key named text, in any case. A field the vendor ignores, whatever its JSON type,
// or a repeated key never hides text from the count.
func speakRunes(data []byte) int64 {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return 0
	}
	speak, runes := false, 0
	for d.More() {
		key, err := d.Token()
		var v json.RawMessage
		if err != nil || d.Decode(&v) != nil {
			break
		}
		k, _ := key.(string)
		var s string
		if json.Unmarshal(v, &s) != nil {
			continue
		}
		switch {
		case strings.EqualFold(k, "type"):
			speak = speak || s == "Speak"
		case strings.EqualFold(k, "text"):
			runes = max(runes, utf8.RuneCountInString(s))
		}
	}
	if !speak {
		return 0
	}
	return int64(runes)
}

func (m *speakMeter) Usage(time.Duration) core.Usage {
	u := core.Usage{UnitKind: core.UnitCharacter, Facts: map[string]string{core.FactRealtime: string(core.RealtimeSpeak)}}
	switch {
	case m.total >= 0:
		u.Units, u.Raw = float64(m.total), m.raw
	case m.billed > 0 && m.billed >= m.counted:
		u.Units = float64(m.billed)
	default:
		u.Units, u.UnitsCounted = float64(m.counted), true
	}
	return u
}
