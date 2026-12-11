// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"net/http"
	"net/url"
	"time"
)

// TypeRealtime is a live websocket bobr relays to a vendor, frame for frame: speech to text, text to speech or a
// voice agent. GET /v1/realtime/{kind} serves it; an adapter that carries it implements Relayer.
const TypeRealtime OperationType = "realtime"

// RealtimeKind is what a realtime socket carries: the {kind} of GET /v1/realtime/{kind}.
type RealtimeKind string

const (
	RealtimeListen RealtimeKind = "listen" // speech to text: audio in, transcripts out
	RealtimeSpeak  RealtimeKind = "speak"  // text to speech: text in, audio out
	RealtimeAgent  RealtimeKind = "agent"  // a voice agent: audio both ways on one socket
)

// RealtimeKinds is every kind.
var RealtimeKinds = []RealtimeKind{RealtimeListen, RealtimeSpeak, RealtimeAgent}

// RelayRequest is one socket a caller opened, as the adapter sees it.
type RelayRequest struct {
	Kind  RealtimeKind
	Query url.Values // the caller's query, model left out; the adapter keeps what its allow-list names
	// Private says the call has a privacy requirement (Resolved.Privacy), whatever claim meets it: the vendor's
	// account, its regions, or a request claim (whose body fields are Target.ExtraBody, and may be none). The plan
	// keeps the socket within the claim, such as refusing what would send the conversation to another address.
	Private bool
}

// RelayPlan is how bobr relays one socket to the vendor.
type RelayPlan struct {
	URL    string      // ws:// or wss:// on the vendor's own host, with the query bobr sends
	Header http.Header // the key header; bobr adds Target.Headers (the vendor's and a privacy claim's) over it
	// ExtraBodySent says the plan sends every field of Target.ExtraBody, the body fields of the privacy claim the
	// call relies on, where the vendor takes them: the URL's query or the first message. When Target.ExtraBody has
	// fields and it is false, bobr refuses the attempt with kind privacy before it dials, so a claim is never lost.
	ExtraBodySent bool
	// PassHeaders are headers of the vendor's 101 that bobr copies onto its own 101, such as a request id.
	PassHeaders []string
	// FirstText, when set, takes the caller's first data message, which must be text, and returns what the vendor
	// gets instead. Its error, a *VendorError, closes the socket with 1008 and is the row's error; a binary first
	// message is privacy_unmet, as only a plan under a privacy claim (RelayRequest.Private) sets FirstText.
	FirstText func(msg []byte) ([]byte, error)
	// CallerText, when set, checks each later whole text message from the caller (each one, when FirstText is
	// nil) before the vendor gets it. Its error, a *VendorError, closes the socket with 1008 and is the row's error.
	CallerText func(msg []byte) error
	// CallerBinary, when set, checks each whole binary data message from the caller before the vendor gets it,
	// such as one a vendor might read as text. Its error, a *VendorError, closes the socket with 1008 and is the
	// row's error.
	CallerBinary func(msg []byte) error
	// CallerTextOnly refuses a binary data message from the caller before the vendor gets any of it: the socket
	// closes with 1008 and the row is bad_request. A plan whose meter reads only the caller's text sets it, so a
	// message the meter cannot count never reaches the vendor.
	CallerTextOnly bool
	// Refused maps a handshake answer other than 101 to the attempt's error; nil makes it server_error.
	Refused func(status int, h http.Header, body []byte) *VendorError
	// Meter counts what the socket carries; nil counts nothing.
	Meter RealtimeMeter
}

// RealtimeMeter counts one socket's usage. bobr never calls it from two goroutines at once.
type RealtimeMeter interface {
	// Message is one whole data message from the caller or the vendor: data holds a text message's bytes and is
	// nil for a binary one; size is the message's length. A rewritten first message is seen as the vendor got it.
	Message(fromCaller, text bool, data []byte, size int64)
	// Usage is what the socket used, after it closed; life is the time from the vendor's 101 to the close.
	Usage(life time.Duration) Usage
}

// Relayer is an adapter that relays TypeRealtime sockets.
type Relayer interface {
	// Relay plans one socket for t: the URL, the headers, the meter. Its error is a *VendorError: bad_request for a
	// kind or a query the adapter does not relay, unavailable for a vendor whose config cannot serve the socket (the
	// route then tries its next vendor), privacy_unmet for a claim field it cannot send. Nothing was sent, so a
	// bad_request or unavailable refusal carries NotSent, and its row is refused.
	Relay(t Target, req RelayRequest) (*RelayPlan, error)
}
