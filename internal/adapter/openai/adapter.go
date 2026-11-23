// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxAnswer is the most of a vendor's answer the adapter reads.
const maxAnswer = 32 << 20

// Adapter calls an OpenAI-compatible vendor over plain net/http.
type Adapter struct{ hc *http.Client }

var _ core.Adapter = (*Adapter)(nil)

// New returns the adapter. hc carries no overall timeout: each call's context holds its deadline.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "openai".
func (a *Adapter) Name() string { return "openai" }

// Chat posts to t.BaseURL (trailing "/" trimmed) + "/chat/completions". Every failure is a *core.VendorError.
func (a *Adapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	body, err := EncodeRequest(req, t)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: " + err.Error()}
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	if t.APIKey != "" {
		if t.KeyHeader != "" {
			hr.Header.Set(t.KeyHeader, t.APIKey)
		} else {
			hr.Header.Set("Authorization", "Bearer "+t.APIKey)
		}
	}
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if len(raw) > maxAnswer {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 32 MiB"}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	out, err := DecodeResponse(raw)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// classify turns a vendor's error answer into a VendorError.
func classify(status int, h http.Header, body []byte) *core.VendorError {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	var detail struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil && json.Unmarshal(e.Error, &msg) != nil && json.Unmarshal(e.Error, &detail) == nil {
		msg = detail.Message
	}
	code, _ := detail.Code.(string)
	if msg == "" {
		msg = http.StatusText(status)
	}
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryAfter(h), Message: cut(msg, 300)}
	switch {
	case status == 429 && code == "insufficient_quota", status == 402:
		ve.Kind = core.ErrBilling
	case status == 429:
		ve.Kind = core.ErrRateLimit
	case status == 401, status == 403:
		ve.Kind = core.ErrAuth
	case status == 408, status == 504:
		ve.Kind = core.ErrTimeout
	case (code == "content_filter" || code == "content_policy_violation") &&
		(status == 400 || status == 404 || status == 409 || status == 413 || status == 422):
		ve.Kind = core.ErrRefused
	case status >= 400 && status < 500:
		ve.Kind = core.ErrBadRequest
	default:
		ve.Kind = core.ErrServer
	}
	return ve
}

// transportError turns a request that got no answer into a VendorError.
func transportError(ctx context.Context, err error) *core.VendorError {
	ve := &core.VendorError{Kind: core.ErrServer}
	var ne net.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		ve.Kind = core.ErrTimeout
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		ve.Kind = core.ErrCanceled
	case errors.As(err, &ne) && ne.Timeout():
		ve.Kind = core.ErrTimeout
	}
	// The inner error of a *url.Error, which leaves out the URL.
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	ve.Message = cut("no answer from the vendor: "+err.Error(), 300)
	return ve
}

// retryAfter reads retry-after-ms (milliseconds), else Retry-After (seconds or an HTTP date). It is never below 0.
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
		return max(0, time.Until(at))
	}
	return 0
}

// duration turns seconds into a Duration: 0 for a value below 0 or not finite, at most a day.
func duration(seconds float64) time.Duration {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return 0
	}
	return time.Duration(min(seconds, 86400) * float64(time.Second))
}

// cut returns s cut to its first n runes.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
