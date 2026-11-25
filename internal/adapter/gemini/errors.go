// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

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

// apiError is Google's error object: {"error": {"code", "message", "status", "details"}}.
type apiError struct {
	Code    int               `json:"code"`
	Message string            `json:"message"`
	Status  string            `json:"status"`
	Details []json.RawMessage `json:"details"`
}

// readError reads a non-2xx body: the object form, or Vertex's array form [{"error": {...}}]. A body in neither
// form is the zero apiError.
func readError(body []byte) apiError {
	var one struct {
		Error apiError `json:"error"`
	}
	if json.Unmarshal(body, &one) == nil {
		return one.Error
	}
	var list []struct {
		Error apiError `json:"error"`
	}
	if json.Unmarshal(body, &list) == nil && len(list) > 0 {
		return list[0].Error
	}
	return apiError{}
}

// statusKinds maps a google.rpc status to an error kind. INVALID_ARGUMENT and FAILED_PRECONDITION read the
// message first (classify).
var statusKinds = map[string]core.ErrorKind{
	"RESOURCE_EXHAUSTED": core.ErrRateLimit,
	"UNAUTHENTICATED":    core.ErrAuth,
	"PERMISSION_DENIED":  core.ErrAuth,
	"NOT_FOUND":          core.ErrUnavailable,
	"DEADLINE_EXCEEDED":  core.ErrTimeout,
	"UNAVAILABLE":        core.ErrServer,
	"INTERNAL":           core.ErrServer,
	"UNKNOWN":            core.ErrServer,
}

// classify turns a vendor's error answer into a VendorError: by its status first, else by the HTTP code.
func classify(status int, h http.Header, body []byte) *core.VendorError {
	e := readError(body)
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	if msg == "" {
		msg = "HTTP " + strconv.Itoa(status)
	}
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryInfo(e.Details), Message: cut(msg, 300)}
	if ve.RetryAfter == 0 {
		ve.RetryAfter = retryAfter(h)
	}
	lower := strings.ToLower(e.Message)
	switch kind, known := statusKinds[e.Status]; {
	case known:
		ve.Kind = kind
	case e.Status == "INVALID_ARGUMENT", e.Status == "FAILED_PRECONDITION":
		switch {
		case strings.Contains(lower, "exceeds the maximum number of tokens"),
			strings.Contains(lower, "input token count") && strings.Contains(lower, "exceeds"):
			ve.Kind = core.ErrContextLength
		case strings.Contains(lower, "location is not supported"):
			ve.Kind = core.ErrUnavailable
		case errorReason(e.Details) == "API_KEY_INVALID": // AI Studio answers a bad or expired key 400
			ve.Kind = core.ErrAuth
		default:
			ve.Kind = core.ErrBadRequest
		}
	case status == 429:
		ve.Kind = core.ErrRateLimit
	case status == 401, status == 403:
		ve.Kind = core.ErrAuth
	case status == 404:
		ve.Kind = core.ErrUnavailable
	case status == 408, status == 504:
		ve.Kind = core.ErrTimeout
	case status >= 400 && status < 500:
		ve.Kind = core.ErrBadRequest
	default:
		ve.Kind = core.ErrServer
	}
	return ve
}

// detail is the part of a google.rpc detail classify reads.
type detail struct {
	Type       string `json:"@type"`
	RetryDelay string `json:"retryDelay"` // google.rpc.RetryInfo, a protobuf Duration: "30s", "1.5s"
	Reason     string `json:"reason"`     // google.rpc.ErrorInfo
}

// details reads each detail of the given type, like google.rpc.RetryInfo.
func details(list []json.RawMessage, typ string) []detail {
	var out []detail
	for _, raw := range list {
		var d detail
		if json.Unmarshal(raw, &d) == nil && strings.HasSuffix(d.Type, "/"+typ) {
			out = append(out, d)
		}
	}
	return out
}

// retryInfo is the retryDelay of the first google.rpc.RetryInfo detail, between 0 and one hour; 0 for none.
func retryInfo(list []json.RawMessage) time.Duration {
	for _, d := range details(list, "google.rpc.RetryInfo") {
		if s, ok := strings.CutSuffix(strings.TrimSpace(d.RetryDelay), "s"); ok {
			if secs, err := strconv.ParseFloat(s, 64); err == nil {
				return duration(secs)
			}
		}
	}
	return 0
}

// errorReason is the reason of the first google.rpc.ErrorInfo detail, or "".
func errorReason(list []json.RawMessage) string {
	if ds := details(list, "google.rpc.ErrorInfo"); len(ds) > 0 {
		return ds[0].Reason
	}
	return ""
}

// The three helpers below are copied from internal/adapter/openai/adapter.go, where they are unexported.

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
