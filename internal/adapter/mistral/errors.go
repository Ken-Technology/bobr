// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mistral

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// classify turns a vendor's error answer into a VendorError, one kind per status class: 429 rate_limit; 401 and
// 403 auth; 404 unavailable; 408 and 504 timeout, since the vendor may still have done the work; any other 4xx
// bad_request; anything else server_error.
func classify(status int, h http.Header, body []byte) *core.VendorError {
	msg := vendorMessage(body)
	if msg == "" {
		msg = http.StatusText(status)
	}
	if msg == "" {
		msg = "HTTP " + strconv.Itoa(status)
	}
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryAfter(h), Message: cut(msg, 300)}
	switch {
	case status == http.StatusTooManyRequests:
		ve.Kind = core.ErrRateLimit
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		ve.Kind = core.ErrAuth
	case status == http.StatusNotFound:
		ve.Kind = core.ErrUnavailable
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		ve.Kind = core.ErrTimeout
	case status >= 400 && status < 500:
		ve.Kind = core.ErrBadRequest
	default:
		ve.Kind = core.ErrServer
	}
	return ve
}

// vendorMessage is the first that is set of the error body's message (a string, or the detail of an object, as
// Mistral wraps a 422), error.message, and detail. A detail is a string, or the msg of its first element when it
// is an array; the element's input, which echoes the request, is never read. "" when none is set.
func vendorMessage(body []byte) string {
	var e struct {
		Message json.RawMessage `json:"message"`
		Error   json.RawMessage `json:"error"`
		Detail  json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	var s string
	if json.Unmarshal(e.Message, &s) == nil && s != "" {
		return s
	}
	var wrapped struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(e.Message, &wrapped) == nil {
		if s := detailMessage(wrapped.Detail); s != "" {
			return s
		}
	}
	var nested struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(e.Error, &nested) == nil && nested.Message != "" {
		return nested.Message
	}
	return detailMessage(e.Detail)
}

// detailMessage is a validation detail's text: the detail itself when it is a string, else the msg of its first
// element when it is an array. "" when it is neither.
func detailMessage(detail json.RawMessage) string {
	var s string
	if json.Unmarshal(detail, &s) == nil {
		return s
	}
	var list []struct {
		Msg string `json:"msg"`
	}
	if json.Unmarshal(detail, &list) == nil && len(list) > 0 {
		return list[0].Msg
	}
	return ""
}

// transportError turns a request that got no answer, or lost it half way, into a VendorError. Its message is
// fixed text: Go's own names the address bobr dialed, which a caller must never see.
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

// retryAfter reads retry-after-ms (milliseconds), else Retry-After (seconds or an HTTP date). It is never
// below 0 and never above one hour, whatever the vendor sent.
func retryAfter(h http.Header) time.Duration {
	if v := h.Get("retry-after-ms"); v != "" {
		if ms, err := strconv.ParseFloat(v, 64); err == nil {
			return duration(ms / 1000)
		}
	}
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

// maxRetryAfter caps the wait a vendor asks for.
const maxRetryAfter = time.Hour

// duration turns seconds into a Duration between 0 and one hour. The comparison is false for NaN, which
// gives 0 too. The cap comes before the conversion, which overflows for a large enough number.
func duration(seconds float64) time.Duration {
	if !(seconds > 0) {
		return 0
	}
	seconds = min(seconds, maxRetryAfter.Seconds())
	return time.Duration(seconds * float64(time.Second))
}

// cut returns s cut to its first n runes.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
