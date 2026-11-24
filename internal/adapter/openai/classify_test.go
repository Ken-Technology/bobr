// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestClassifyTable(t *testing.T) {
	filtered := `{"error":{"message":"blocked","code":"content_policy_violation"}}`
	cases := []struct {
		status int
		body   string
		kind   core.ErrorKind
	}{
		{429, `{"error":{"message":"quota","code":"insufficient_quota"}}`, core.ErrBilling},
		{429, `{"error":{"message":"slow down"}}`, core.ErrRateLimit},
		{402, ``, core.ErrBilling},
		{401, ``, core.ErrAuth},
		{403, ``, core.ErrAuth},
		{408, ``, core.ErrTimeout},
		{504, ``, core.ErrTimeout},
		{400, filtered, core.ErrRefused},
		{404, filtered, core.ErrRefused},
		{409, filtered, core.ErrRefused},
		{413, filtered, core.ErrRefused},
		{422, `{"error":{"message":"no","code":"content_filter"}}`, core.ErrRefused},
		{418, filtered, core.ErrBadRequest},
		{422, ``, core.ErrBadRequest},
		{400, `{"error":{"message":"too long","code":"context_length_exceeded"}}`, core.ErrContextLength},
		{404, `{"error":{"message":"The model x does not exist","code":"model_not_found"}}`, core.ErrUnavailable},
		{404, ``, core.ErrUnavailable},
		{400, `{"error":{"message":"The model x has been deprecated"}}`, core.ErrUnavailable},
		{400, `{"error":{"message":"The model x does not exist or you do not have access to it."}}`, core.ErrUnavailable},
		{403, `{"error":{"message":"model x does not exist"}}`, core.ErrAuth},
		{400, `{"error":{"message":"File file-123 does not exist"}}`, core.ErrBadRequest},
		{500, `{"error":{"message":"x does not exist","code":"context_length_exceeded"}}`, core.ErrServer},
		{500, ``, core.ErrServer},
		{503, filtered, core.ErrServer},
	}
	for _, c := range cases {
		ve := classify(c.status, http.Header{}, []byte(c.body))
		if ve.Kind != c.kind || ve.HTTPStatus != c.status {
			t.Errorf("%d %s: got %+v, want %s", c.status, c.body, ve, c.kind)
		}
	}
	if ve := classify(400, http.Header{}, []byte(`{"error":{"message":"no such thing"}}`)); ve.Message != "no such thing" {
		t.Errorf("error message = %q", ve.Message)
	}
	if ve := classify(500, http.Header{}, []byte(`<html>`)); ve.Message != "Internal Server Error" {
		t.Errorf("no JSON message = %q", ve.Message)
	}
	long := `{"error":{"message":"` + strings.Repeat("é", 400) + `"}}`
	if ve := classify(400, http.Header{}, []byte(long)); len([]rune(ve.Message)) != 300 {
		t.Errorf("message has %d runes, want 300", len([]rune(ve.Message)))
	}
}

func TestRetryAfter(t *testing.T) {
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	cases := []struct {
		h    http.Header
		want time.Duration
	}{
		{h(), 0},
		{h("Retry-After", "3"), 3 * time.Second},
		{h("Retry-After", "1.5"), 1500 * time.Millisecond},
		{h("Retry-After", "-4"), 0},
		{h("Retry-After", "soon"), 0},
		{h("Retry-After", "NaN"), 0},
		{h("retry-after-ms", "250", "Retry-After", "9"), 250 * time.Millisecond},
		{h("Retry-After", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)), 0},
		// Capped at one hour, before the conversion that would overflow.
		{h("Retry-After", "7200"), time.Hour},
		{h("Retry-After", "1e300"), time.Hour},
		{h("Retry-After", "+Inf"), time.Hour},
		{h("retry-after-ms", "1e30"), time.Hour},
		{h("Retry-After", time.Now().Add(48*time.Hour).UTC().Format(http.TimeFormat)), time.Hour},
	}
	for _, c := range cases {
		if got := retryAfter(c.h); got != c.want {
			t.Errorf("%v: %v, want %v", c.h, got, c.want)
		}
	}
	future := retryAfter(h("Retry-After", time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)))
	if future < 50*time.Second || future > time.Minute {
		t.Errorf("HTTP date a minute ahead: %v", future)
	}
}

func TestTransportError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
	defer cancel()
	if ve := transportError(ctx, context.DeadlineExceeded, false); ve.Kind != core.ErrTimeout || ve.HTTPStatus != 0 || ve.Message != "timed out" {
		t.Errorf("deadline: %+v", ve)
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if ve := transportError(canceled, context.Canceled, false); ve.Kind != core.ErrCanceled || ve.Message != "canceled" {
		t.Errorf("canceled: %+v", ve)
	}
	// Go's error names the address bobr dialed; the message a caller sees never does.
	dial := errors.New("dial tcp 10.1.2.3:8443: connect: connection refused")
	if ve := transportError(context.Background(), dial, false); ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Errorf("dial: %+v", ve)
	}
	if ve := transportError(context.Background(), errors.New("unexpected EOF"), true); ve.Kind != core.ErrServer || ve.Message != "the answer ended early" {
		t.Errorf("cut answer: %+v", ve)
	}
}
