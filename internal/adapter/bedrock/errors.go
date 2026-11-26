// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// errorKinds maps a Bedrock error type to its kind. ValidationException is read by its message (classify).
var errorKinds = map[string]core.ErrorKind{
	"ThrottlingException":                 core.ErrRateLimit,
	"ServiceQuotaExceededException":       core.ErrRateLimit,
	"TooManyRequestsException":            core.ErrRateLimit,
	"ServiceUnavailableException":         core.ErrServer,
	"InternalServerException":             core.ErrServer,
	"ModelErrorException":                 core.ErrServer,
	"ModelNotReadyException":              core.ErrUnavailable,
	"ResourceNotFoundException":           core.ErrUnavailable,
	"ModelTimeoutException":               core.ErrTimeout,
	"AccessDeniedException":               core.ErrAuth,
	"UnrecognizedClientException":         core.ErrAuth,
	"InvalidSignatureException":           core.ErrAuth,
	"IncompleteSignatureException":        core.ErrAuth,
	"MissingAuthenticationTokenException": core.ErrAuth,
	"ExpiredTokenException":               core.ErrAuth,
}

// classify turns a Bedrock error answer into a VendorError. The type is the X-Amzn-ErrorType header up to its
// first ':', else the body's __type after its last '#'; the message is the body's message or Message, else the
// status text. A type it does not know is read by the status: 429 rate_limit; 401 and 403 auth; 404
// unavailable; 408 and 504 timeout, since the vendor may still have done the work; any other 4xx bad_request;
// anything else server_error.
func classify(status int, h http.Header, body []byte) *core.VendorError {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(body, &fields)
	str := func(name string) string {
		var s string
		_ = json.Unmarshal(fields[name], &s)
		return s
	}
	typ, _, _ := strings.Cut(h.Get("X-Amzn-ErrorType"), ":")
	if typ == "" {
		t := str("__type")
		typ = t[strings.LastIndex(t, "#")+1:]
	}
	msg := str("message")
	if msg == "" {
		msg = str("Message")
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	if msg == "" {
		msg = "HTTP " + strconv.Itoa(status)
	}
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryAfter(h), Message: cut(msg, 300)}
	lower := strings.ToLower(msg)
	kind, known := errorKinds[typ]
	switch {
	case known:
		ve.Kind = kind
	case typ == "ValidationException" && strings.Contains(lower, "too long"):
		ve.Kind = core.ErrContextLength
	// The vendor does not serve this model, or not this way: another vendor of the route may.
	case typ == "ValidationException" && (strings.Contains(lower, "model identifier is invalid") || strings.Contains(lower, "on-demand throughput isn")):
		ve.Kind = core.ErrUnavailable
	case typ == "ValidationException":
		ve.Kind = core.ErrBadRequest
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

// The helpers below are copied from internal/adapter/openai/adapter.go, where they are unexported.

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
