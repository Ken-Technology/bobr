// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RateLimitTransport wraps rt to read each vendor answer's rate-limit headers into the watch the
// request's context carries (core.ReportRateLimit). It reads only the headers, of every answer,
// errors included: it never reads the body, so a stream flows as before, never changes the request
// or the answer, and never logs a header value. A nil rt means http.DefaultTransport.
func RateLimitTransport(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}
	return &rateLimitTransport{next: rt}
}

type rateLimitTransport struct{ next http.RoundTripper }

// RoundTrip sends req through the inner transport and reports the answer's rate-limit headers.
func (t *rateLimitTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if resp != nil {
		report(req, resp.Header)
	}
	return resp, err
}

// report reports h's rate limits to req's watch. A panic here is dropped: reading headers never
// fails a call.
func report(req *http.Request, h http.Header) {
	defer func() { _ = recover() }()
	if rl, ok := parseRateLimit(h, time.Now()); ok {
		core.ReportRateLimit(req.Context(), rl)
	}
}

// CloseIdleConnections closes the inner transport's idle connections, when it has a way to.
// http.Client.CloseIdleConnections calls it.
func (t *rateLimitTransport) CloseIdleConnections() {
	if c, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
