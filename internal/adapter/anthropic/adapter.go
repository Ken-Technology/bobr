// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package anthropic speaks Anthropic's Messages API: the vendor adapter, and the codec of the inbound route.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Version is the anthropic-version header the adapter sends unless the vendor spec's headers set another.
const Version = "2023-06-01"

// wireMaxAnswer is the most of a vendor's answer the adapter reads.
const wireMaxAnswer = 32 << 20

// Adapter calls a vendor that speaks Anthropic's Messages API, over plain net/http.
type Adapter struct{ hc *http.Client }

var _ core.Adapter = (*Adapter)(nil)

// New returns the adapter. hc carries no overall timeout: each call's context holds its deadline.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "anthropic".
func (a *Adapter) Name() string { return "anthropic" }

// Chat posts to t.BaseURL (trailing "/" trimmed) + "/v1/messages", or to Vertex AI's rawPredict for a vendor
// with platform vertex (platformPost). Every failure is a *core.VendorError.
// A 200 answer the vendor billed but bobr refuses (no text, or a refusal) comes back as the response, which
// carries the usage, together with the error.
func (a *Adapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	body, err := wireEncode(req, t, false)
	if err != nil {
		return nil, err
	}
	resp, err := a.wirePost(ctx, t, body, "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, wireMaxAnswer+1))
	if err != nil {
		ve := wireTransportError(ctx, err, true)
		ve.HTTPStatus = resp.StatusCode
		return nil, ve
	}
	if resp.StatusCode != http.StatusOK { // first, so a huge error answer keeps its kind
		return nil, wireClassify(resp.StatusCode, resp.Header, raw)
	}
	if len(raw) > wireMaxAnswer {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 32 MiB"}
	}
	out, err := DecodeResponse(raw)
	if out == nil {
		return nil, err // never a nil *core.Response beside a nil error
	}
	out.SchemaMode = jsonOutputMode(req, t)
	return out, err
}

// Embed is not part of Anthropic's API.
func (a *Adapter) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	return nil, core.ErrUnsupported
}

// Rerank is not part of Anthropic's API.
func (a *Adapter) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	return nil, core.ErrUnsupported
}

// wirePost sends body to the Messages endpoint of t with the headers of the adapter, in this order:
// Content-Type, Accept, anthropic-version, the key, then t.Headers, so a vendor spec can replace any of
// the first three. A vendor with a platform goes to platformPost instead. The error is a *core.VendorError.
func (a *Adapter) wirePost(ctx context.Context, t core.Target, body []byte, accept string) (*http.Response, error) {
	if t.VendorSpec.Platform != "" {
		return a.platformPost(ctx, t, body, accept)
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", accept)
	hr.Header.Set("anthropic-version", Version)
	if t.APIKey != "" {
		if t.KeyHeader != "" {
			hr.Header.Set(t.KeyHeader, t.APIKey)
		} else {
			hr.Header.Set("x-api-key", t.APIKey)
		}
	}
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, wireTransportError(ctx, err, false)
	}
	return resp, nil
}

// badRequest is a request bobr refuses before it is sent. msg is safe to show the caller.
func badRequest(msg string) *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadRequest, Message: msg}
}

// wireAdaptiveNote ends the message of a 400 about adaptive thinking.
const wireAdaptiveNote = " (bobr sends adaptive thinking only: a model that takes only budget_tokens is not supported)"

// wireClassify turns a vendor's error answer into a VendorError: the phrase table first, then the status table.
func wireClassify(status int, h http.Header, body []byte) *core.VendorError {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	msg := e.Error.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	if msg == "" { // 529 has no standard text
		msg = "HTTP " + strconv.Itoa(status)
	}
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: wireRetryAfter(h), Message: wireCut(msg, 300)}
	lower := strings.ToLower(e.Error.Message)
	switch {
	case status == 400 && (strings.Contains(lower, "credit balance") || strings.Contains(lower, "usage limits")):
		ve.Kind = core.ErrBilling
	case (status == 400 || status == 413) && strings.Contains(lower, "prompt is too long"):
		ve.Kind = core.ErrContextLength
	case status == 404 || e.Error.Type == "not_found_error":
		ve.Kind = core.ErrUnavailable
	// A model that refuses {"type": "disabled"} names adaptive thinking as the way to go: that is not this case.
	// An unknown tag lists 'disabled' among the tags it expects, so only that exact phrase skips the hint.
	case status == 400 && strings.Contains(lower, "adaptive") && !strings.Contains(lower, "thinking.type.disabled"):
		ve.Kind = core.ErrBadRequest
		ve.Message += wireAdaptiveNote
	case status == 429:
		ve.Kind = core.ErrRateLimit
	case status == 402:
		ve.Kind = core.ErrBilling
	case status == 401, status == 403:
		ve.Kind = core.ErrAuth
	case status == 408, status == 504:
		ve.Kind = core.ErrTimeout
	case status >= 400 && status < 500:
		ve.Kind = core.ErrBadRequest
	default: // 529 (overloaded), any other 5xx, and a status no vendor should send
		ve.Kind = core.ErrServer
	}
	return ve
}

// wireKindForType maps an Anthropic error.type to an ErrorKind.
func wireKindForType(errType string) core.ErrorKind {
	switch errType {
	case "invalid_request_error", "request_too_large":
		return core.ErrBadRequest
	case "not_found_error":
		return core.ErrUnavailable
	case "authentication_error", "permission_error":
		return core.ErrAuth
	case "billing_error":
		return core.ErrBilling
	case "rate_limit_error":
		return core.ErrRateLimit
	case "timeout_error":
		return core.ErrTimeout
	}
	return core.ErrServer // api_error, overloaded_error and any other
}

// wireTransportError turns a request that got no answer, or lost it half way, into a VendorError. answered
// is true once the vendor's answer has begun. Its message is fixed text: Go's own names the address bobr
// dialed, which a caller must never see.
func wireTransportError(ctx context.Context, err error, answered bool) *core.VendorError {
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

// wireMaxRetryAfter caps the wait a vendor asks for: the gate waits it out, so an absurd value must not stall a route.
const wireMaxRetryAfter = time.Hour

// wireRetryAfter reads retry-after-ms (milliseconds), else Retry-After (seconds or an HTTP date). It is never
// below 0 and never above one hour, whatever the vendor sent.
func wireRetryAfter(h http.Header) time.Duration {
	if v := h.Get("retry-after-ms"); v != "" {
		if ms, err := strconv.ParseFloat(v, 64); err == nil {
			return wireSeconds(ms / 1000)
		}
	}
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseFloat(v, 64); err == nil {
		return wireSeconds(s)
	}
	if at, err := http.ParseTime(v); err == nil {
		return min(wireMaxRetryAfter, max(0, time.Until(at)))
	}
	return 0
}

// wireSeconds turns seconds into a Duration between 0 and one hour. The comparison is false for NaN, which
// gives 0 too. The cap comes before the conversion, which overflows for a large enough number.
func wireSeconds(seconds float64) time.Duration {
	if !(seconds > 0) {
		return 0
	}
	seconds = min(seconds, wireMaxRetryAfter.Seconds())
	return time.Duration(seconds * float64(time.Second))
}

// wireCut returns s cut to its first n runes.
func wireCut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
