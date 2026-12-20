// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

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

	"github.com/Ken-Technology/bobr/internal/adapter/base"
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
// A 200 answer the vendor billed but bobr refuses (no text, or a refusal) comes back as the response, which
// carries the usage, together with the error.
//
// On a host whose dialect says upstream stream, the call goes as a stream, read to its end (chatFromStream).
func (a *Adapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	if t.Dialect.Upstream == core.DialectStream {
		return a.chatFromStream(ctx, t, req)
	}
	body, err := EncodeRequest(req, t)
	if err != nil {
		return nil, encodeError(err)
	}
	hr, err := newRequest(ctx, t, body, "application/json")
	if err != nil {
		return nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, transportError(ctx, err, true)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 { // first, so a huge error answer keeps its kind
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	if len(raw) > maxAnswer {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 32 MiB"}
	}
	out, err := DecodeResponse(raw)
	if out == nil {
		return nil, err // never a nil *core.Response beside a nil error
	}
	if t.Dialect.CostField == core.DialectOpenRouter { // dialects: the host's own cost, read from the raw answer
		out.Usage.VendorCostUSD = vendorCost(raw)
	}
	if t.Route.Speed != "" && servedFast(servedSpeed(raw)) { // a fast entry bills its fast price only for an answer served fast
		base.MarkServedFast(&out.Usage)
	}
	out.SchemaMode = jsonOutputMode(req)
	return out, err
}

// newRequest builds the POST of body to t.BaseURL (trailing "/" trimmed) + "/chat/completions", with
// Content-Type, the given Accept, the vendor key and t.Headers. Chat and ChatStream both build their request
// with it, so the two never send different headers. Its error is a *core.VendorError.
func newRequest(ctx context.Context, t core.Target, body []byte, accept string) (*http.Request, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", accept)
	setVendorHeaders(hr.Header, t)
	return hr, nil
}

// setVendorHeaders sets the headers every request to the vendor carries: its key, in t.KeyHeader as it is or
// else as Authorization: Bearer, then t.Headers.
func setVendorHeaders(h http.Header, t core.Target) {
	if t.APIKey != "" {
		if t.KeyHeader != "" {
			h.Set(t.KeyHeader, t.APIKey)
		} else {
			h.Set("Authorization", "Bearer "+t.APIKey)
		}
	}
	for k, v := range t.Headers {
		h.Set(k, v)
	}
}

// billingCodes are the error codes OpenAI answers when the account cannot pay for a call: no credit left, billing
// not set up, or a spend or usage limit reached. Most come on a 429, which waiting does not cure.
var billingCodes = map[string]bool{
	"insufficient_quota":                true,
	"billing_hard_limit_reached":        true,
	"billing_not_active":                true,
	"credit_balance_exhausted":          true,
	"organization_spend_limit_exceeded": true,
	"project_spend_limit_exceeded":      true,
	"api_key_spend_limit_exceeded":      true,
	"organization_usage_limit_exceeded": true,
}

// billingMessage is, in lower case, how the message of OpenAI's answer for an account with no credit starts when the
// answer names no code. "You exceeded your current quota" is not one: Google's Gemini API says it for its
// per-minute rate limit, which a gateway in front of Gemini passes on, and OpenAI's own answers with that text carry
// the code insufficient_quota.
const billingMessage = "you have no credits remaining"

// billingError reports whether an error's code, or its type when it has no code, says the account cannot pay.
// code is the error's code as it came, nil when it is missing or null: a number is a code too, which wins over
// the type.
func billingError(code any, typ string) bool {
	s, _ := code.(string)
	return billingCodes[s] || noCode(code) && typ == "insufficient_quota"
}

// billingByMessage reports whether an error that names no code says, by its message alone, that the account has no
// credit: the last way to tell such an answer from a rate limit. code is the error's code as it came, nil when it
// is missing or null; any code, even a rate limit's or a number, wins over the message.
func billingByMessage(code any, msg string) bool {
	return noCode(code) && strings.HasPrefix(strings.ToLower(strings.TrimSpace(msg)), billingMessage)
}

// noCode reports whether an error's code, as it came, names no code: missing, null or empty.
func noCode(code any) bool { return code == nil || code == "" }

// moderationMessage is, in lower case, what the message of a 400 or 422 says when the vendor's content moderation
// declined the request or its output, such as xAI's "Generated image rejected by content moderation.", which comes
// as a plain-string error.
const moderationMessage = "content moderation"

// errorBody is the error of a vendor's answer: OpenAI's {"error": {"message", "type", "code"}}, with the metadata
// OpenRouter adds, or a plain-string error, such as xAI answers, which is read as its message.
type errorBody struct {
	Message  string                     `json:"message"`
	Type     any                        `json:"type"`
	Code     any                        `json:"code"`
	Metadata map[string]json.RawMessage `json:"metadata"`
}

// readError reads body's error, the zero errorBody when it has none. A field of the wrong type is left zero.
func readError(body []byte) errorBody {
	var top struct {
		Error json.RawMessage `json:"error"`
	}
	var e errorBody
	if json.Unmarshal(body, &top) == nil && json.Unmarshal(top.Error, &e.Message) != nil {
		_ = json.Unmarshal(top.Error, &e)
	}
	return e
}

// declinedOnContent reports whether a 403's error metadata is one of OpenRouter's documented answers for a request
// it declined on its content: the moderation fields reasons or flagged_input (its moderation flagged the input), or
// error_type content_policy_violation (a content filter) or refusal (the model refused). Any other 403, such as a
// guardrail or a key that lacks the permission, is auth.
func declinedOnContent(md map[string]json.RawMessage) bool {
	var typ string
	_ = json.Unmarshal(md["error_type"], &typ)
	return present(md["reasons"]) || present(md["flagged_input"]) || typ == "content_policy_violation" || typ == "refusal"
}

// classify turns a vendor's error answer into a VendorError. A 4xx whose code or type says the account cannot
// pay is billing, as is a 429 with no code whose message says so and any 402: OpenRouter and DeepSeek answer 402
// for no credit. A vendor's content moderation is refused: a 403 that OpenRouter declined on its content
// (declinedOnContent), and a 400 or 422 whose code is a content filter's or whose message names content moderation.
// Every other 401 and 403 is auth.
func classify(status int, h http.Header, body []byte) *core.VendorError {
	e := readError(body)
	msg, code, typ := e.Message, "", ""
	if c, ok := e.Code.(string); ok {
		code = c
	}
	if s, ok := e.Type.(string); ok {
		typ = s
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryAfter(h), Message: cut(msg, 300)}
	lower := strings.ToLower(msg)
	switch {
	case status >= 400 && status < 500 && billingError(e.Code, typ), status == 429 && billingByMessage(e.Code, msg), status == 402:
		ve.Kind = core.ErrBilling
	case status == 429:
		ve.Kind = core.ErrRateLimit
	case status == 403 && declinedOnContent(e.Metadata):
		ve.Kind = core.ErrRefused
	case status == 401, status == 403:
		ve.Kind = core.ErrAuth
	case status == 408, status == 504:
		ve.Kind = core.ErrTimeout
	case (code == "content_filter" || code == "content_policy_violation") &&
		(status == 400 || status == 404 || status == 409 || status == 413 || status == 422):
		ve.Kind = core.ErrRefused
	case (status == 400 || status == 422) && strings.Contains(lower, moderationMessage):
		ve.Kind = core.ErrRefused
	case code == "context_length_exceeded" && status >= 400 && status < 500:
		ve.Kind = core.ErrContextLength
	// The vendor does not serve this model, or not any more: another vendor of the route may.
	// The chat path is the model's path, so any 404 that got this far is one. "does not exist"
	// counts only when the message names a model: "file x does not exist" is the caller's mistake.
	case status == 404,
		status >= 400 && status < 500 && (code == "model_not_found" || strings.Contains(lower, "deprecated") ||
			strings.Contains(lower, "does not exist") && strings.Contains(lower, "model")):
		ve.Kind = core.ErrUnavailable
	case status >= 400 && status < 500:
		ve.Kind = core.ErrBadRequest
	default:
		ve.Kind = core.ErrServer
	}
	return ve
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
