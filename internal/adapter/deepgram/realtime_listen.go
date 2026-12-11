// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Live speech to text: /v1/listen, or /v2/listen for a vendor model whose name starts with "flux". The caller
// sends audio as binary messages and control messages as text (KeepAlive, Finalize, CloseStream); Deepgram
// answers with JSON text messages.

func init() { relayKinds[core.RealtimeListen] = planListen }

// listenV1 and listenV2 are the caller parameters bobr relays, from Deepgram's live API reference. callback is
// left out on purpose: it would send the transcript to a third address.
var (
	listenV1 = []string{"channels", "diarize", "dictation", "encoding", "endpointing", "extra", "filler_words",
		"interim_results", "keyterm", "keywords", "language", "mip_opt_out", "multichannel", "numerals",
		"profanity_filter", "punctuate", "redact", "replace", "sample_rate", "search", "smart_format", "tag",
		"utterance_end_ms", "vad_events", "version"}
	listenV2 = []string{"encoding", "sample_rate", "eager_eot_threshold", "eot_threshold", "eot_timeout_ms",
		"keyterm", "mip_opt_out", "tag"}
)

func planListen(t core.Target, req core.RelayRequest) (*core.RelayPlan, error) {
	path, allowed := "/v1/listen", listenV1
	if strings.HasPrefix(t.VendorModel, "flux") {
		path, allowed = "/v2/listen", listenV2
	}
	q, err := relayQuery(t, req.Query, allowed, map[string]string{"model": t.VendorModel}, true)
	if err != nil {
		return nil, err
	}
	plan, err := relayPlan(t, path, q, newListenMeter(q))
	if plan != nil {
		plan.ExtraBodySent = true // relayQuery put every field of the claim in the query
	}
	return plan, err
}

// maxMetadataRaw is the most of a Metadata message the row keeps as the vendor's usage.
const maxMetadataRaw = 4 << 10

// listenMeter counts a listen socket's seconds: the duration of Deepgram's Metadata message when one came, 0
// seconds included; else the audio bobr relayed, read with the query's encoding (linear16, linear32, mulaw or
// alaw), sample_rate and channels; else the socket's life. With multichannel on, each count is times the
// channels, as Deepgram bills each channel's audio: the channels Metadata reports, else the query's. A Metadata
// message with no duration, or a negative one, is not a count. With diarize=true the usage has the fact diarize,
// as a prerecorded transcription's does, for a price's unit rules: Deepgram tells the speakers apart.
type listenMeter struct {
	bytesPerSecond float64 // of the whole interleaved stream; 0 when the encoding does not say
	channels       float64 // the query's channels, at least 1
	multichannel   bool    // Deepgram bills each channel's audio
	diarize        bool    // the query sent diarize=true
	audio          int64   // binary bytes from the caller
	seen           bool    // a Metadata message came
	duration       float64 // the last Metadata message's duration
	mdChannels     float64 // the last Metadata message's channels; 0 when it had none
	raw            json.RawMessage
}

func newListenMeter(q url.Values) *listenMeter {
	ch, _ := strconv.Atoi(q.Get("channels"))
	m := &listenMeter{channels: float64(max(ch, 1)), multichannel: q.Get("multichannel") == "true", diarize: q.Get("diarize") == "true"}
	rate, _ := strconv.Atoi(q.Get("sample_rate"))
	width := map[string]int{"linear16": 2, "linear32": 4, "mulaw": 1, "alaw": 1}[q.Get("encoding")]
	if rate > 0 && width > 0 {
		m.bytesPerSecond = float64(rate) * float64(width) * m.channels
	}
	return m
}

func (m *listenMeter) Message(fromCaller, text bool, data []byte, size int64) {
	switch {
	case fromCaller && !text:
		m.audio += size
	case !fromCaller && text:
		var msg struct {
			Type     string   `json:"type"`
			Duration *float64 `json:"duration"`
			Channels float64  `json:"channels"`
		}
		if json.Unmarshal(data, &msg) == nil && msg.Type == "Metadata" && msg.Duration != nil && *msg.Duration >= 0 {
			m.seen, m.duration, m.mdChannels, m.raw = true, *msg.Duration, msg.Channels, nil
			if len(data) <= maxMetadataRaw {
				m.raw = slices.Clone(data)
			}
		}
	}
}

func (m *listenMeter) Usage(life time.Duration) core.Usage {
	u := core.Usage{UnitKind: core.UnitSecond, Facts: map[string]string{core.FactRealtime: string(core.RealtimeListen)}}
	if m.diarize { // the query Deepgram was sent, the static query's and a claim's included
		u.Facts[core.FactDiarize] = "true"
	}
	billed := 1.0 // without multichannel, Deepgram mixes the channels into one stream
	if m.multichannel {
		billed = m.channels
		if m.seen && m.mdChannels >= 1 {
			billed = m.mdChannels // the channels Deepgram says it heard
		}
	}
	switch {
	case m.seen:
		u.Units, u.Raw = m.duration*billed, m.raw
	case m.bytesPerSecond > 0:
		u.Units, u.UnitsCounted = float64(m.audio)/m.bytesPerSecond*billed, true
	default:
		u.Units, u.UnitsCounted = life.Seconds()*billed, true
	}
	return u
}
