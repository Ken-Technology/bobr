// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The realtime relay (core.Relayer): Deepgram's live sockets, on the vendor's own host (the base URL's, so its
// region), wss:// for https:// and ws:// for http://. Each kind's file adds its planner to relayKinds in init.

// relayKinds plans each realtime kind the adapter relays.
var relayKinds = map[core.RealtimeKind]func(t core.Target, req core.RelayRequest) (*core.RelayPlan, error){}

var _ core.Relayer = (*Adapter)(nil)

// Relay plans one socket for t.
func (a *Adapter) Relay(t core.Target, req core.RelayRequest) (*core.RelayPlan, error) {
	plan := relayKinds[req.Kind]
	if plan == nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, NotSent: true, Message: "bobr: deepgram does not relay " + cutBytes(string(req.Kind), 64) + " sockets yet"}
	}
	return plan(t, req)
}

// repeatable are the parameters Deepgram's live references take more than once (string[]), each value its own:
// keyterm=Ada&keyterm=Brook boosts two terms. Deepgram takes any other parameter once.
var repeatable = []string{"extra", "keyterm", "keywords", "redact", "replace", "search", "tag"}

// metered are the parameters a socket's meter reads, each with the one form of its value bobr relays (a prerecorded
// transcription's meter reads two of them, listenMetered, held to the same forms): Deepgram may
// read other forms the same way (True as true, LINEAR16 as linear16, 016000 as 16000), and the meter would then
// count another usage than Deepgram bills. A boolean is true or false; an encoding is lowercase letters, digits, -
// and _; a number is a whole number of 1 to 9 digits, with no sign and no leading zero.
var metered = map[string]struct {
	form string
	ok   func(string) bool
}{
	"channels":     {"a whole number, such as 2", wholeNumber},
	"diarize":      {"true or false", boolText},
	"encoding":     {"a lowercase encoding name, such as linear16", encodingName},
	"multichannel": {"true or false", boolText},
	"sample_rate":  {"a whole number, such as 16000", wholeNumber},
}

// unmetered is the form k must take when v is not in it, and "" when it is or k is not metered.
func unmetered(k, v string) string {
	if m, ok := metered[k]; ok && !m.ok(v) {
		return m.form
	}
	return ""
}

func boolText(v string) bool { return v == "true" || v == "false" }

func wholeNumber(v string) bool {
	if v == "" || len(v) > 9 || len(v) > 1 && v[0] == '0' {
		return false
	}
	return !strings.ContainsFunc(v, func(r rune) bool { return r < '0' || r > '9' })
}

func encodingName(v string) bool {
	return v != "" && !strings.ContainsFunc(v, func(r rune) bool {
		return !('a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '-' || r == '_')
	})
}

// relayQuery is the query of a socket, each step over the one before: the caller's parameters that allowed names
// (any other is bad_request), set, the vendor's static query, and with claimInQuery the fields of the privacy
// claim the call relies on (Target.ExtraBody), so a claim always reaches the vendor; a field that is not a string,
// number or boolean is privacy_unmet. Neither the static query nor a claim may set a parameter of set, such as
// model, to another value: the socket dials the route's model, the one its row is priced as, so another static one
// is unavailable and a claim's privacy_unmet. The same value (for a claim, see sameValue) is sent once, as on a
// prerecorded call. A repeatable caller parameter keeps every value; any other that comes more than once is
// bad_request, since bobr meters one value (sample_rate, multichannel) and Deepgram might read another.
// A metered parameter must hold its value in the form the meter reads (see metered), so Deepgram gets exactly what
// bobr meters: from the caller anything else is bad_request; from the vendor's static query, its config, it is
// unavailable, and the route tries its next vendor; from a claim, privacy_unmet. Each refusal comes before the
// dial, so it carries NotSent: its row is refused, never a call sent, and never privacy_met.
func relayQuery(t core.Target, caller url.Values, allowed []string, set map[string]string, claimInQuery bool) (url.Values, error) {
	q := url.Values{}
	for _, k := range slices.Sorted(maps.Keys(caller)) {
		if !slices.Contains(allowed, k) {
			return nil, &core.VendorError{Kind: core.ErrBadRequest, NotSent: true,
				Message: "bobr: query parameter " + cutBytes(k, 64) + " is not one bobr relays on this deepgram socket"}
		}
		if len(caller[k]) > 1 && !slices.Contains(repeatable, k) {
			return nil, &core.VendorError{Kind: core.ErrBadRequest, NotSent: true,
				Message: "bobr: query parameter " + k + " comes more than once, and deepgram takes it once"}
		}
		for _, v := range caller[k] {
			if form := unmetered(k, v); form != "" {
				return nil, &core.VendorError{Kind: core.ErrBadRequest, NotSent: true,
					Message: "bobr: query parameter " + k + " must be " + form + " on a deepgram socket, the form bobr meters"}
			}
		}
		q[k] = slices.Clone(caller[k])
	}
	for k, v := range set {
		q.Set(k, v)
	}
	for _, k := range slices.Sorted(maps.Keys(t.VendorSpec.Query)) {
		v := t.VendorSpec.Query[k]
		if own, ok := set[k]; ok {
			if v != own {
				return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
					Message: "bobr: vendor " + t.Vendor + "'s static query sets " + k + " to another value than the route's, the one a deepgram socket dials"}
			}
			continue
		}
		if form := unmetered(k, v); form != "" {
			return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
				Message: "bobr: vendor " + t.Vendor + "'s static query sets " + k + " in a form bobr does not meter on a socket; it must be " + form}
		}
		q.Set(k, v)
	}
	if claimInQuery {
		for _, k := range slices.Sorted(maps.Keys(t.ExtraBody)) {
			s, _, ok := claimScalar(t.ExtraBody[k])
			if !ok {
				return nil, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
					Message: "bobr: the privacy claim's field " + k + " cannot be sent as a query parameter: the socket was not opened"}
			}
			if own, ok := set[k]; ok {
				if !sameValue(own, t.ExtraBody[k], s) {
					return nil, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
						Message: "bobr: the privacy claim's field " + k + " would replace the route's on a deepgram socket: the socket was not opened"}
				}
				continue
			}
			if form := unmetered(k, s); form != "" {
				return nil, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
					Message: "bobr: the privacy claim's field " + k + " must be " + form + " on a deepgram socket, the form bobr meters: the socket was not opened"}
			}
			q.Set(k, s)
		}
	}
	return q, nil
}

// claimScalar is a claim field's JSON as query text s: a string as is, a number as written, a boolean as true or
// false. v is the decoded value (a string, a bool or a json.Number). ok is false for null, an object, an array, or
// anything that is not one JSON value.
func claimScalar(raw json.RawMessage) (s string, v any, ok bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
		return "", nil, false
	}
	switch x := v.(type) {
	case string:
		return x, v, true
	case bool:
		return strconv.FormatBool(x), v, true
	case json.Number:
		return x.String(), v, true
	}
	return "", nil, false
}

// relayPlan is a plan to path on the vendor's host with q and meter: the key as "Authorization: Token <key>", or
// bare in the vendor's key_header, the vendor's headers, dg-request-id copied back, refusals classified as any
// Deepgram error answer.
func relayPlan(t core.Target, path string, q url.Values, meter core.RealtimeMeter) (*core.RelayPlan, error) {
	u, err := url.Parse(strings.TrimRight(t.BaseURL, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	u.Scheme = map[string]string{"https": "wss", "http": "ws"}[u.Scheme]
	u.Path += path
	u.RawPath = ""
	u.RawQuery = q.Encode()
	h := http.Header{}
	if t.APIKey != "" {
		if t.KeyHeader == "" || strings.EqualFold(t.KeyHeader, "Authorization") {
			h.Set("Authorization", "Token "+t.APIKey)
		} else {
			h.Set(t.KeyHeader, t.APIKey)
		}
	}
	for k, v := range t.Headers {
		h.Set(k, v)
	}
	return &core.RelayPlan{URL: u.String(), Header: h, PassHeaders: []string{"dg-request-id"}, Refused: classify, Meter: meter}, nil
}
