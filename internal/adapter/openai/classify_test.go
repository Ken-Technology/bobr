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

// TestClassifyModeration: a vendor's content moderation is refused, so the route stops rather than send the same
// content to the next vendor. OpenRouter answers it 403 with error.metadata: the moderation fields reasons and
// flagged_input, or error_type content_policy_violation or refusal. xAI answers it as a plain-string error, whose
// text is the message. Every other 401 and 403 stays auth, so a bad key is still held.
func TestClassifyModeration(t *testing.T) {
	flagged := `{"error":{"code":403,"message":"Input flagged","metadata":{"reasons":["violence"],"flagged_input":"a...b","provider_name":"p","model_slug":"m"}}}`
	xai := `{"code":"Client specified an invalid argument","error":"Generated image rejected by content moderation."}`
	cases := []struct {
		status int
		body   string
		kind   core.ErrorKind
		msg    string
	}{
		{403, flagged, core.ErrRefused, "Input flagged"},
		{403, `{"error":{"code":403,"message":"x","metadata":{"flagged_input":"a...b"}}}`, core.ErrRefused, "x"},
		{403, `{"error":{"code":403,"message":"x","metadata":{"error_type":"content_policy_violation","provider_name":"p"}}}`, core.ErrRefused, "x"},
		{403, `{"error":{"code":403,"message":"x","metadata":{"error_type":"refusal"}}}`, core.ErrRefused, "x"},
		{400, xai, core.ErrRefused, "Generated image rejected by content moderation."},
		{422, `{"error":"Rejected by Content Moderation"}`, core.ErrRefused, "Rejected by Content Moderation"},
		{400, `{"error":{"message":"Generated image rejected by content moderation."}}`, core.ErrRefused, "Generated image rejected by content moderation."},
		// Any other 401 or 403 is auth: a guardrail, a key's own limit, a key without the permission, a bad key.
		{401, strings.Replace(flagged, "403", "401", 1), core.ErrAuth, "Input flagged"},
		{401, `{"error":"Generated image rejected by content moderation."}`, core.ErrAuth, "Generated image rejected by content moderation."},
		{403, `{"error":"Generated image rejected by content moderation."}`, core.ErrAuth, "Generated image rejected by content moderation."},
		{403, `{"error":{"code":403,"message":"Key limit exceeded"}}`, core.ErrAuth, "Key limit exceeded"},
		{403, `{"error":{"code":403,"message":"Request blocked","metadata":{"error_type":"permission_denied","patterns":["x"]}}}`, core.ErrAuth, "Request blocked"},
		{403, `{"error":{"code":403,"message":"x","metadata":{"reasons":null,"flagged_input":null}}}`, core.ErrAuth, "x"},
		{403, `{"error":{"code":403,"message":"x","metadata":"reasons"}}`, core.ErrAuth, "x"},
		// A plain-string error is read as the message: every other rule then reads it as it reads OpenAI's.
		{400, `{"error":"Invalid argument"}`, core.ErrBadRequest, "Invalid argument"},
		{400, `{"error":"The model x does not exist or your team does not have access to it."}`, core.ErrUnavailable,
			"The model x does not exist or your team does not have access to it."},
		{429, `{"error":"You have no credits remaining."}`, core.ErrBilling, "You have no credits remaining."},
		{500, `{"error":"The content moderation service failed"}`, core.ErrServer, "The content moderation service failed"},
		{400, `{"error":null}`, core.ErrBadRequest, "Bad Request"},
		{400, `{"error":7}`, core.ErrBadRequest, "Bad Request"},
	}
	for _, c := range cases {
		ve := classify(c.status, http.Header{}, []byte(c.body))
		if ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.Message != c.msg {
			t.Errorf("%d %s: got %+v, want %s %q", c.status, c.body, ve, c.kind, c.msg)
		}
	}
}

// TestClassifyBilling: OpenAI answers an account that cannot pay with one of several codes, with the type
// insufficient_quota and no code, or on a 429 with only a message. Each is billing, never a rate limit.
func TestClassifyBilling(t *testing.T) {
	body := func(msg, typ, code string) string {
		e := `{"error":{"message":"` + msg + `","type":`
		if typ == "" {
			e += `null`
		} else {
			e += `"` + typ + `"`
		}
		if code == "" {
			return e + `,"param":null,"code":null}}`
		}
		return e + `,"param":null,"code":"` + code + `"}}`
	}
	noCredits := "You have no credits remaining. Add credits to continue using the API."
	cases := []struct {
		status int
		body   string
		kind   core.ErrorKind
	}{
		// Each billing code, whatever the message and type.
		{429, body("quota", "", "insufficient_quota"), core.ErrBilling},
		{429, body("limit", "insufficient_quota", "billing_hard_limit_reached"), core.ErrBilling},
		{400, body("Billing hard limit has been reached", "invalid_request_error", "billing_hard_limit_reached"), core.ErrBilling},
		{429, body("inactive", "insufficient_quota", "billing_not_active"), core.ErrBilling},
		{403, body("inactive", "", "billing_not_active"), core.ErrBilling},
		{429, body(noCredits, "insufficient_quota", "credit_balance_exhausted"), core.ErrBilling},
		{429, body("spent", "insufficient_quota", "organization_spend_limit_exceeded"), core.ErrBilling},
		{429, body("spent", "insufficient_quota", "project_spend_limit_exceeded"), core.ErrBilling},
		{429, body("spent", "insufficient_quota", "api_key_spend_limit_exceeded"), core.ErrBilling},
		{429, body("limit", "insufficient_quota", "organization_usage_limit_exceeded"), core.ErrBilling},
		// The type, when the code is missing.
		{429, body("Slow down", "insufficient_quota", ""), core.ErrBilling},
		{400, body("Slow down", "insufficient_quota", ""), core.ErrBilling},
		// The message, on a 429 with no code and no billing type: a prefix, in any case.
		{429, body(noCredits, "", ""), core.ErrBilling},
		{429, body(noCredits, "invalid_request_error", ""), core.ErrBilling},
		{429, body("you have NO credits remaining", "", ""), core.ErrBilling},
		// Not billing.
		{429, body("Rate limit reached for requests", "requests", "rate_limit_exceeded"), core.ErrRateLimit},
		{429, body("Slow down", "insufficient_quota", "rate_limit_exceeded"), core.ErrRateLimit},
		// A bobr gateway's own spent budget: a window that resets, not an account that cannot pay.
		{429, body("vendor fake-a: budget: budget trial-calls is spent", "insufficient_quota", "budget_exceeded"), core.ErrRateLimit},
		{429, body("Sorry: you have no credits remaining", "", ""), core.ErrRateLimit},
		// A numeric code is a code too: it wins over the billing type and over the message.
		{429, `{"error":{"code":429,"type":"insufficient_quota","message":"Rate limit reached, retry in 20s"}}`, core.ErrRateLimit},
		{429, `{"error":{"code":429,"message":"You have no credits remaining."}}`, core.ErrRateLimit},
		{400, `{"error":{"code":400,"type":"insufficient_quota","message":"Bad request"}}`, core.ErrBadRequest},
		{400, body(noCredits, "", ""), core.ErrBadRequest},
		{500, body(noCredits, "insufficient_quota", "insufficient_quota"), core.ErrServer},
	}
	for _, c := range cases {
		ve := classify(c.status, http.Header{}, []byte(c.body))
		if ve.Kind != c.kind || ve.HTTPStatus != c.status {
			t.Errorf("%d %s: got %+v, want %s", c.status, c.body, ve, c.kind)
		}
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
