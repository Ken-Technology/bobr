// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package deepgram speaks Deepgram's prerecorded speech-to-text and text-to-speech APIs: POST /v1/listen for
// transcription and POST /v1/speak (Aura voices) or POST /v2/speak (Flux voices) for speech. It is written
// from Deepgram's public API reference; nothing in
// it is ported from other code.
//
// It also relays Deepgram's live sockets for GET /v1/realtime/{kind} (realtime.go).
//
// Every request carries the vendor's static query (VendorSpec.Query), which wins over any key the adapter
// sets, and the key as "Authorization: Token <key>", or bare in the vendor's key_header when that is another
// header. A call that relies on a privacy "request" claim also carries the claim's headers, and its body fields
// as query parameters: Deepgram takes its options in the query, so a claim {"mip_opt_out": true} is sent as
// mip_opt_out=true. A parameter already set to another value fails the call closed (see withClaim).
//
// Deepgram answers an error as {"err_code", "err_msg", "request_id"} or {"category", "message", "details"}.
// The message is err_msg, else message, else the status text, cut to 300 bytes. The kinds:
//
//	402                billing
//	429                rate_limit
//	408, 504           timeout (the vendor may still have done the work)
//	other 5xx          server_error
//	401, 403           auth
//	404                unavailable
//	every other 4xx    bad_request
//
// Retry-After is read as seconds or an HTTP date, from 0 to 1 hour.
package deepgram

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// maxAnswer is the most of a JSON answer, or of any error answer, the adapter reads: the foundation's 32 MiB.
const maxAnswer = 32 << 20

// Adapter calls Deepgram over plain net/http.
type Adapter struct {
	base.Base
	hc *http.Client
}

// New returns the adapter. hc is the outbound client: it follows no redirect and carries no overall timeout,
// so each call's context holds its deadline.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "deepgram".
func (a *Adapter) Name() string { return "deepgram" }

func init() {
	core.RegisterAdapter(core.AdapterInfo{
		Name:      "deepgram",
		Types:     []core.OperationType{core.TypeTranscription, core.TypeSpeech, core.TypeRealtime},
		Auth:      []string{core.AuthHeader},
		KeyHeader: "Authorization",
		Check:     checkSpec,
	})
	// internal/core/privacy.go declares that deepgram sends privacy request fields: send sets Target.Headers,
	// and withClaim adds Target.ExtraBody to the query.
}

// checkSpec refuses a vendor whose static query sets a parameter both listen meters read (listenMetered) in another
// form than they read it: Deepgram reads multichannel=True as true and bills every channel, while bobr would meter
// one. A live socket refuses the other metered parameters (encoding, sample_rate, channels) in another form when it
// opens (relayQuery): only its meter reads them.
func checkSpec(s core.VendorSpec) error {
	var p []string
	for _, k := range listenMetered {
		if v, ok := s.Query[k]; ok {
			if form := unmetered(k, v); form != "" {
				p = append(p, "query."+k+": must be "+form+", the form bobr meters")
			}
		}
	}
	if len(p) == 0 {
		return nil
	}
	return errors.New(strings.Join(p, "; "))
}

var (
	_ core.Adapter     = (*Adapter)(nil)
	_ core.Transcriber = (*Adapter)(nil)
	_ core.Speaker     = (*Adapter)(nil)
)

// errOverCap is what send returns for a 200 answer longer than its cap.
var errOverCap = errors.New("deepgram: the answer is over the cap")

// send posts body to path with the query, the key and the vendor's headers, and reads at most max bytes of a
// 200 answer (errOverCap past it, with the status and headers) or 32 MiB of any other. Every other error is a
// *core.VendorError.
func (a *Adapter) send(ctx context.Context, t core.Target, path string, q url.Values, contentType string,
	body []byte, max int64) (status int, h http.Header, raw []byte, err error) {
	u := strings.TrimRight(t.BaseURL, "/") + path
	if enc := q.Encode(); enc != "" {
		u += "?" + enc
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", contentType)
	accept := "application/json"
	if path == speakPath || path == fluxSpeakPath {
		accept = "*/*" // the answer is the audio
	}
	hr.Header.Set("Accept", accept)
	if t.APIKey != "" {
		if t.KeyHeader == "" || strings.EqualFold(t.KeyHeader, "Authorization") {
			hr.Header.Set("Authorization", "Token "+t.APIKey)
		} else {
			hr.Header.Set(t.KeyHeader, t.APIKey)
		}
	}
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	limit := int64(maxAnswer)
	if resp.StatusCode == http.StatusOK {
		limit = max
	}
	raw, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, transportError(ctx, err, true)
	}
	if int64(len(raw)) > limit {
		if resp.StatusCode == http.StatusOK {
			return resp.StatusCode, resp.Header, nil, errOverCap
		}
		raw = raw[:limit] // an error answer is only read for its message
	}
	return resp.StatusCode, resp.Header, raw, nil
}

// query starts from the vendor's static query and adds each pair only where the static query has no such key.
func query(t core.Target, pairs ...[2]string) url.Values {
	q := url.Values{}
	for k, v := range t.VendorSpec.Query {
		q.Set(k, v)
	}
	for _, p := range pairs {
		if _, static := t.VendorSpec.Query[p[0]]; !static {
			q.Set(p[0], p[1])
		}
	}
	return q
}

// withClaim adds a privacy request claim's body fields (t.ExtraBody) to q as query parameters. Deepgram takes its
// options in the query, so a claim such as {"mip_opt_out": true} is sent as mip_opt_out=true. A string goes
// unquoted, a boolean or number as its JSON text. A parameter q already holds (the vendor's static query, or
// bobr's own) must hold the same value (see sameValue), and is sent once, as q holds it. Any other value (an object,
// an array or null), or another value in q, is kind privacy, before any call: the claim cannot be sent as declared,
// so the route tries its next vendor.
func withClaim(q url.Values, t core.Target) (url.Values, error) {
	for _, k := range slices.Sorted(maps.Keys(t.ExtraBody)) {
		s, _, ok := claimScalar(t.ExtraBody[k])
		if !ok { // the vendor's claim cannot be sent, so this vendor cannot meet it; the next one may
			return nil, &core.VendorError{Kind: core.ErrPrivacy,
				Message: "bobr: a deepgram request claim's body field " + k + " must be a string, number or boolean: the call was not sent"}
		}
		if q.Has(k) {
			if !sameValue(q.Get(k), t.ExtraBody[k], s) {
				return nil, &core.VendorError{Kind: core.ErrPrivacy,
					Message: "bobr: the query sets " + k + ", which a privacy claim sets to another value: the call was not sent"}
			}
			continue
		}
		q.Set(k, s)
	}
	return q, nil
}

// sameValue reports whether have, a query parameter's text, holds the claim's value raw (one JSON scalar, see
// claimScalar), whose query text is s: the same text, a boolean in any case (True is true), or a JSON number of
// the same value (1.0 is 1, 2.5e2 is 250). Any other text, such as 0x10 or +1 for a number, is another value.
func sameValue(have string, raw json.RawMessage, s string) bool {
	if have == s {
		return true
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return false
	}
	switch v.(type) {
	case bool:
		return strings.EqualFold(have, s)
	case json.Number:
		if !json.Valid([]byte(have)) {
			return false
		}
		x, okX := new(big.Rat).SetString(have)
		y, okY := new(big.Rat).SetString(s)
		return okX && okY && x.Cmp(y) == 0
	}
	return false
}

// classify maps an error answer to a VendorError with the table in this package's doc comment.
func classify(status int, h http.Header, raw []byte) *core.VendorError {
	var e struct {
		ErrMsg  string `json:"err_msg"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := cmp.Or(e.ErrMsg, e.Message, http.StatusText(status))
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryAfter(h), Message: cutBytes(msg, 300)}
	switch {
	case status == http.StatusPaymentRequired:
		ve.Kind = core.ErrBilling
	case status == http.StatusTooManyRequests:
		ve.Kind = core.ErrRateLimit
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		ve.Kind = core.ErrTimeout
	case status >= 500:
		ve.Kind = core.ErrServer
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		ve.Kind = core.ErrAuth
	case status == http.StatusNotFound:
		ve.Kind = core.ErrUnavailable
	case status >= 400:
		ve.Kind = core.ErrBadRequest
	default:
		ve.Kind = core.ErrServer // a 1xx, 2xx or 3xx that is not the answer: the client follows no redirect
	}
	return ve
}

// transportError turns a request that got no answer, or lost it half way, into a VendorError. Its message is
// fixed text: Go's own names the address bobr dialed, which a caller must never see.
// Copied from internal/adapter/openai/adapter.go (same repo, same license).
func transportError(ctx context.Context, err error, answered bool) *core.VendorError {
	var ne net.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
	case answered:
		return &core.VendorError{Kind: core.ErrServer, Message: "the answer ended early"}
	}
	return &core.VendorError{Kind: core.ErrServer, Message: "connection failed"}
}

// maxRetryAfter caps the wait a vendor asks for.
const maxRetryAfter = time.Hour

// retryAfter reads Retry-After (seconds or an HTTP date). It is never below 0 and never above one hour,
// whatever the vendor sent. Copied from internal/adapter/openai/adapter.go (same repo, same license), without
// its retry-after-ms header, which Deepgram does not send.
func retryAfter(h http.Header) time.Duration {
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseFloat(v, 64); err == nil {
		return duration(s)
	}
	if at, err := http.ParseTime(v); err == nil {
		return min(maxRetryAfter, max(0, time.Until(at)))
	}
	return 0
}

// duration turns seconds into a Duration between 0 and one hour. The comparison is false for NaN, which
// gives 0 too. The cap comes before the conversion, which overflows for a large enough number.
func duration(seconds float64) time.Duration {
	if !(seconds > 0) {
		return 0
	}
	seconds = min(seconds, maxRetryAfter.Seconds())
	return time.Duration(seconds * float64(time.Second))
}

// cutBytes returns s cut to at most n bytes, never inside a character.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cutRunes returns s cut to its first n characters.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
