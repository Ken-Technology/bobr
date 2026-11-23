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
		{404, `{"error":"no such model"}`, core.ErrBadRequest},
		{500, ``, core.ErrServer},
		{503, filtered, core.ErrServer},
	}
	for _, c := range cases {
		ve := classify(c.status, http.Header{}, []byte(c.body))
		if ve.Kind != c.kind || ve.HTTPStatus != c.status {
			t.Errorf("%d %s: got %+v, want %s", c.status, c.body, ve, c.kind)
		}
	}
	if ve := classify(404, http.Header{}, []byte(`{"error":"no such model"}`)); ve.Message != "no such model" {
		t.Errorf("string error message = %q", ve.Message)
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
		{h("retry-after-ms", "250", "Retry-After", "9"), 250 * time.Millisecond},
		{h("Retry-After", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)), 0},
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
	if ve := transportError(ctx, context.DeadlineExceeded); ve.Kind != core.ErrTimeout || ve.HTTPStatus != 0 {
		t.Errorf("deadline: %+v", ve)
	}
	if ve := transportError(context.Background(), errors.New("connection reset by peer")); ve.Kind != core.ErrServer {
		t.Errorf("reset: %+v", ve)
	}
}
