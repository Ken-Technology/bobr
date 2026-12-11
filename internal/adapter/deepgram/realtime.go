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

// relayQuery is the query of a socket, each step over the one before: the caller's parameters that allowed names
// (any other is bad_request), set, the vendor's static query, and with claimInQuery the fields of the privacy
// claim the call relies on (Target.ExtraBody), so a claim always reaches the vendor; a field that is not a string,
// number or boolean is privacy_unmet. A repeatable caller parameter keeps every value; any other that comes more
// than once is bad_request, since bobr meters one value (sample_rate, multichannel) and Deepgram might read another.
// Each refusal comes before the dial, so it carries NotSent: its row is refused, never a call sent.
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
		q[k] = slices.Clone(caller[k])
	}
	for k, v := range set {
		q.Set(k, v)
	}
	for k, v := range t.VendorSpec.Query {
		q.Set(k, v)
	}
	if claimInQuery {
		for _, k := range slices.Sorted(maps.Keys(t.ExtraBody)) {
			s, _, ok := claimScalar(t.ExtraBody[k])
			if !ok {
				return nil, &core.VendorError{Kind: core.ErrPrivacy,
					Message: "bobr: the privacy claim's field " + k + " cannot be sent as a query parameter: the socket was not opened"}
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
