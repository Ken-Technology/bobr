// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package elevenlabs speaks ElevenLabs' text-to-speech and Scribe speech-to-text APIs.
//
// Written from ElevenLabs' public API docs. Every request carries the key as "xi-api-key: <key>", or bare in the
// vendor's key_header, and the vendor's static query. An error answer is {"detail": {"status", "message"}},
// {"detail": "<text>"} or, for a 422, {"detail": [{"loc", "msg"}]}.
package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// keyHeader carries the key when the vendor sets no key_header.
const keyHeader = "xi-api-key"

// maxAnswer is the most of a JSON or error answer the adapter reads.
const maxAnswer = 32 << 20

// Adapter calls ElevenLabs over plain net/http.
type Adapter struct {
	base.Base
	hc *http.Client
	// boundary, when set, is the multipart boundary of a transcription body; tests fix it. "" means a random one.
	boundary string
}

var (
	_ core.Adapter     = (*Adapter)(nil)
	_ core.Transcriber = (*Adapter)(nil)
	_ core.Speaker     = (*Adapter)(nil)
)

// New returns the adapter. hc is the outbound client: no redirects, no private or link-local ranges.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "elevenlabs".
func (a *Adapter) Name() string { return "elevenlabs" }

func init() {
	core.RegisterAdapter(core.AdapterInfo{
		Name:      "elevenlabs",
		Types:     []core.OperationType{core.TypeTranscription, core.TypeSpeech},
		Auth:      []string{core.AuthHeader},
		KeyHeader: keyHeader,
	})
}

// errOverCap is send's error for a 2xx answer longer than its cap.
var errOverCap = errors.New("the answer is over the cap")

// send posts body to t.BaseURL (trailing "/" trimmed) + path, with the vendor's static query and extra on top of it
// (a key of extra replaces the static one), the vendor's headers and the key. It reads at most okCap bytes of a 2xx
// answer, and answers errOverCap with the status and headers past it, or 32 MiB of any other answer. Every other
// error is a *core.VendorError, and no message holds the URL or the key.
func (a *Adapter) send(ctx context.Context, t core.Target, path string, extra url.Values, contentType, accept string,
	body []byte, okCap int64) (status int, h http.Header, raw []byte, err error) {
	u := strings.TrimRight(t.BaseURL, "/") + path
	q := url.Values{}
	for k, v := range t.VendorSpec.Query {
		q.Set(k, v)
	}
	for k, v := range extra {
		q[k] = v
	}
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", contentType)
	hr.Header.Set("Accept", accept)
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	if t.APIKey != "" { // the key goes last, so a vendor header cannot replace it; never as a Bearer token
		name := t.KeyHeader
		if name == "" {
			name = keyHeader
		}
		hr.Header.Set(name, t.APIKey)
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	ok := resp.StatusCode >= 200 && resp.StatusCode <= 299
	limit := int64(maxAnswer)
	if ok {
		limit = okCap
	}
	raw, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, true)
	}
	if int64(len(raw)) > limit {
		if ok {
			return resp.StatusCode, resp.Header, nil, errOverCap
		}
		raw = raw[:limit] // an error answer is classified on what was read
	}
	return resp.StatusCode, resp.Header, raw, nil
}

// classify turns an ElevenLabs error answer into a VendorError. The message is detail.message, the detail text or
// the first msg of a detail list, else the status text, cut to 300 bytes.
func classify(status int, h http.Header, raw []byte) *core.VendorError {
	code, msg := detail(raw)
	if msg == "" {
		msg = http.StatusText(status)
	}
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryAfter(h), Message: cleanMessage(msg, 300)}
	switch {
	case code == "quota_exceeded":
		ve.Kind = core.ErrBilling
	case code == "voice_not_found":
		ve.Kind = core.ErrBadRequest // the caller named the voice
	case status == http.StatusTooManyRequests:
		ve.Kind = core.ErrRateLimit
	// After a timeout ElevenLabs may still have done the work: the default for a paid call is to stop.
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
		ve.Kind = core.ErrServer
	}
	return ve
}

// detail reads an error answer's detail: its status code, when it is an object, and its message.
func detail(raw []byte) (code, msg string) {
	var e struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(raw, &e) != nil || len(e.Detail) == 0 {
		return "", ""
	}
	var obj struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if json.Unmarshal(e.Detail, &obj) == nil {
		return obj.Status, obj.Message
	}
	var text string
	if json.Unmarshal(e.Detail, &text) == nil {
		return "", text
	}
	var list []struct {
		Msg string `json:"msg"`
	}
	if json.Unmarshal(e.Detail, &list) == nil && len(list) > 0 {
		return "", list[0].Msg
	}
	return "", ""
}

// transportError turns a request that got no answer, or lost it half way, into a VendorError. Its message is
// fixed text: Go's own names the address bobr dialed, which a caller must never see.
//
// Copied from internal/adapter/openai (transportError), same repository and license.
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

// retryAfter reads Retry-After (seconds or an HTTP date). It is never below 0 and never above one hour, whatever
// the vendor sent.
//
// Copied from internal/adapter/openai (retryAfter), same repository and license, without its retry-after-ms
// header, which ElevenLabs does not send.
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

// duration turns seconds into a Duration between 0 and one hour. The comparison is false for NaN, which gives 0
// too. The cap comes before the conversion, which overflows for a large enough number.
func duration(seconds float64) time.Duration {
	if !(seconds > 0) {
		return 0
	}
	seconds = min(seconds, maxRetryAfter.Seconds())
	return time.Duration(seconds * float64(time.Second))
}

// cleanMessage is s without control characters, cut to at most n bytes on a character boundary.
func cleanMessage(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > n {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// cutRunes returns s cut to its first n characters.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
