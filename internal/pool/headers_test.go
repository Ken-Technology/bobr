// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func rlHeader(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

func TestParseOpenAIHeaders(t *testing.T) {
	h := rlHeader(
		"x-ratelimit-limit-requests", "6000",
		"x-ratelimit-remaining-requests", "5999",
		"x-ratelimit-reset-requests", "1s",
		"x-ratelimit-limit-tokens", "1000000",
		"x-ratelimit-remaining-tokens", "999000",
		"x-ratelimit-reset-tokens", "6m0s",
	)
	rl, ok := parseRateLimit(h, time.Now())
	want := core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 5999, ResetRequests: time.Second,
		LimitTokens: 1000000, RemainingTokens: 999000, ResetTokens: 6 * time.Minute}
	if !ok || rl != want {
		t.Errorf("parseRateLimit = %+v, %v, want %+v, true", rl, ok, want)
	}

	rl, ok = parseRateLimit(rlHeader("x-ratelimit-reset-tokens", "20ms", "x-ratelimit-remaining-tokens", "5"), time.Now())
	if !ok || rl.ResetTokens != 20*time.Millisecond || rl.RemainingTokens != 5 {
		t.Errorf("tokens only: %+v, %v", rl, ok)
	}
}

func TestParseAnthropicHeaders(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }

	h := rlHeader(
		"anthropic-ratelimit-requests-limit", "4000",
		"anthropic-ratelimit-requests-remaining", "3999",
		"anthropic-ratelimit-requests-reset", at(30*time.Second),
		"anthropic-ratelimit-tokens-limit", "400000",
		"anthropic-ratelimit-tokens-remaining", "390000",
		"anthropic-ratelimit-tokens-reset", at(time.Minute),
		// tokens-* is there, so these are not used
		"anthropic-ratelimit-input-tokens-limit", "100",
		"anthropic-ratelimit-input-tokens-remaining", "1",
		"anthropic-ratelimit-input-tokens-reset", at(5*time.Second),
	)
	rl, ok := parseRateLimit(h, now)
	want := core.VendorRateLimit{LimitRequests: 4000, RemainingRequests: 3999, ResetRequests: 30 * time.Second,
		LimitTokens: 400000, RemainingTokens: 390000, ResetTokens: time.Minute}
	if !ok || rl != want {
		t.Errorf("with tokens-*: %+v, %v, want %+v, true", rl, ok, want)
	}

	// Without tokens-*: the input or output three, whichever has the smaller remaining share.
	h = rlHeader(
		"anthropic-ratelimit-requests-limit", "4000",
		"anthropic-ratelimit-requests-remaining", "3999",
		"anthropic-ratelimit-requests-reset", at(-time.Minute), // in the past: 0
		"anthropic-ratelimit-input-tokens-limit", "100",
		"anthropic-ratelimit-input-tokens-remaining", "10",
		"anthropic-ratelimit-input-tokens-reset", at(20*time.Second),
		"anthropic-ratelimit-output-tokens-limit", "100",
		"anthropic-ratelimit-output-tokens-remaining", "50",
		"anthropic-ratelimit-output-tokens-reset", at(40*time.Second),
	)
	rl, ok = parseRateLimit(h, now)
	want = core.VendorRateLimit{LimitRequests: 4000, RemainingRequests: 3999,
		LimitTokens: 100, RemainingTokens: 10, ResetTokens: 20 * time.Second}
	if !ok || rl != want {
		t.Errorf("input and output: %+v, %v, want the input three %+v", rl, ok, want)
	}
	h.Set("anthropic-ratelimit-output-tokens-remaining", "5")
	rl, _ = parseRateLimit(h, now)
	if rl.LimitTokens != 100 || rl.RemainingTokens != 5 || rl.ResetTokens != 40*time.Second {
		t.Errorf("output with the smaller share: %+v, want the output three", rl)
	}
	h.Del("anthropic-ratelimit-input-tokens-limit")
	h.Del("anthropic-ratelimit-input-tokens-remaining")
	h.Del("anthropic-ratelimit-input-tokens-reset")
	rl, _ = parseRateLimit(h, now)
	if rl.LimitTokens != 100 || rl.RemainingTokens != 5 {
		t.Errorf("output only: %+v, want the output three", rl)
	}
}

func TestParseBadHeaders(t *testing.T) {
	if rl, ok := parseRateLimit(http.Header{}, time.Now()); ok || rl != (core.VendorRateLimit{}) {
		t.Errorf("no headers: %+v, %v, want nothing, false", rl, ok)
	}
	if _, ok := parseRateLimit(rlHeader("content-type", "application/json", "retry-after", "1"), time.Now()); ok {
		t.Error("headers with no rate limit: ok true")
	}
	if _, ok := parseRateLimit(rlHeader("x-ratelimit-reset-requests", "1s"), time.Now()); ok {
		t.Error("only a reset: ok true, want false (no limit or remaining stated)")
	}

	rl, ok := parseRateLimit(rlHeader(
		"x-ratelimit-limit-requests", "lots",
		"x-ratelimit-remaining-requests", "-5",
		"x-ratelimit-reset-requests", "soon",
		"x-ratelimit-limit-tokens", "1000",
		"x-ratelimit-remaining-tokens", "900",
		"x-ratelimit-reset-tokens", "-3s",
	), time.Now())
	want := core.VendorRateLimit{LimitTokens: 1000, RemainingTokens: 900}
	if !ok || rl != want {
		t.Errorf("bad values: %+v, %v, want %+v, true", rl, ok, want)
	}

	rl, _ = parseRateLimit(rlHeader(
		"anthropic-ratelimit-requests-limit", "4000",
		"anthropic-ratelimit-requests-remaining", "x",
		"anthropic-ratelimit-requests-reset", "tomorrow",
	), time.Now())
	if rl != (core.VendorRateLimit{LimitRequests: 4000}) {
		t.Errorf("bad Anthropic values: %+v", rl)
	}
}

// rateLimited starts a fake vendor that sends OpenAI's rate-limit headers.
func rateLimited(t *testing.T, requests, tokens int) *fakevendor.Vendor {
	v := fakevendor.Start(t)
	v.RateLimit.Requests, v.RateLimit.Tokens = requests, tokens
	return v
}

// postChat posts body to url with client and returns the answer and its whole body.
func postChat(t *testing.T, ctx context.Context, client *http.Client, url, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

const chatBody = `{"model":"m-1","messages":[{"role":"user","content":"hi"}]}`

func TestRateLimitTransportReports(t *testing.T) {
	v := rateLimited(t, 6000, 1000000)
	client := &http.Client{Transport: RateLimitTransport(http.DefaultTransport)}

	const answer = `{"id":"chatcmpl-1","object":"chat.completion","choices":[]}`
	v.Script(fakevendor.Reply{Body: answer})
	ctx, read := core.WatchRateLimit(context.Background())
	resp, body := postChat(t, ctx, client, v.URL+"/v1/chat/completions", chatBody)
	rl, ok := read()
	if !ok || rl.LimitRequests != 6000 || rl.LimitTokens != 1000000 || rl.RemainingRequests != 5999 {
		t.Errorf("report = %+v, %v, want 6000 requests and 1000000 tokens", rl, ok)
	}
	if resp.StatusCode != http.StatusOK || body != answer {
		t.Errorf("answer = %d %q, want 200 %q", resp.StatusCode, body, answer)
	}
	if resp.Header.Get("x-ratelimit-limit-requests") != "6000" {
		t.Errorf("the answer lost its headers: %v", resp.Header)
	}

	// A request with no watch works.
	if resp, _ := postChat(t, context.Background(), client, v.URL+"/v1/chat/completions", chatBody); resp.StatusCode != http.StatusOK {
		t.Errorf("with no watch: status %d", resp.StatusCode)
	}

	// The vendor's 429 is reported too.
	busy := rateLimited(t, 6000, 1000000)
	busy.MaxInFlight = 1
	busy.SetDefault(fakevendor.Reply{Delay: 300 * time.Millisecond})
	var wg sync.WaitGroup
	var firstStatus int
	var firstRL core.VendorRateLimit
	var firstOK bool
	wg.Go(func() {
		ctx, read := core.WatchRateLimit(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, busy.URL+"/v1/chat/completions", strings.NewReader(chatBody))
		resp, err := client.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		firstStatus = resp.StatusCode
		firstRL, firstOK = read()
	})
	deadline := time.Now().Add(5 * time.Second)
	for len(busy.Requests()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	ctx, read = core.WatchRateLimit(context.Background())
	resp, _ = postChat(t, ctx, client, busy.URL+"/v1/chat/completions", chatBody)
	rl, ok = read()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("second request at once: status %d, want 429", resp.StatusCode)
	}
	if !ok || rl.LimitRequests != 6000 || rl.RemainingRequests >= rl.LimitRequests {
		t.Errorf("the 429's report = %+v, %v, want 6000 requests with fewer remaining", rl, ok)
	}
	wg.Wait()
	if firstStatus != http.StatusOK || !firstOK || firstRL.LimitRequests != 6000 {
		t.Errorf("first request: status %d, report %+v, %v", firstStatus, firstRL, firstOK)
	}

	// A vendor that sends no rate-limit header reports nothing.
	plain := fakevendor.Start(t)
	ctx, read = core.WatchRateLimit(context.Background())
	if resp, _ := postChat(t, ctx, client, plain.URL+"/v1/chat/completions", chatBody); resp.StatusCode != http.StatusOK {
		t.Errorf("plain vendor: status %d", resp.StatusCode)
	}
	if rl, ok := read(); ok {
		t.Errorf("plain vendor: report %+v, want none", rl)
	}
}

func TestRateLimitTransportStreams(t *testing.T) {
	v := rateLimited(t, 6000, 0)
	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	defer release()
	v.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Pieces: []string{"one", "two", "three"}, Gap: 100 * time.Millisecond, Hold: hold}})

	client := &http.Client{Transport: RateLimitTransport(http.DefaultTransport)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx, read := core.WatchRateLimit(ctx)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, v.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"m-1","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// The headers are reported before the body is read.
	if rl, ok := read(); !ok || rl.LimitRequests != 6000 {
		t.Errorf("report before the body = %+v, %v, want 6000 requests", rl, ok)
	}

	// The vendor holds the stream after the first piece: it arrives through the wrapper before the rest is sent.
	lines := bufio.NewScanner(resp.Body)
	var got []string
	for lines.Scan() {
		line := lines.Text()
		for _, p := range []string{"one", "two", "three"} {
			if strings.Contains(line, `"content":"`+p+`"`) {
				got = append(got, p)
				if p == "one" {
					release()
				}
			}
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatalf("reading the stream: %v (pieces so far %v)", err, got)
	}
	if strings.Join(got, ",") != "one,two,three" {
		t.Errorf("pieces = %v, want one, two, three", got)
	}
}

func TestRateLimitTransportAnthropic(t *testing.T) {
	v := fakevendor.Start(t)
	reset := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	v.Script(fakevendor.Reply{Headers: map[string]string{
		"anthropic-ratelimit-requests-limit":     "4000",
		"anthropic-ratelimit-requests-remaining": "3999",
		"anthropic-ratelimit-requests-reset":     reset,
		"anthropic-ratelimit-tokens-limit":       "400000",
		"anthropic-ratelimit-tokens-remaining":   "399000",
		"anthropic-ratelimit-tokens-reset":       reset,
	}})
	client := &http.Client{Transport: RateLimitTransport(http.DefaultTransport)}
	ctx, read := core.WatchRateLimit(context.Background())
	resp, _ := postChat(t, ctx, client, v.URL+"/v1/messages", `{"model":"m-1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)
	rl, ok := read()
	if resp.StatusCode != http.StatusOK || !ok || rl.LimitRequests != 4000 || rl.RemainingRequests != 3999 ||
		rl.LimitTokens != 400000 || rl.RemainingTokens != 399000 || rl.ResetRequests < 59*time.Minute || rl.ResetRequests > time.Hour {
		t.Errorf("status %d, report %+v, %v", resp.StatusCode, rl, ok)
	}
}

func TestRateLimitTransportNil(t *testing.T) {
	rt := RateLimitTransport(nil)
	if w, ok := rt.(*rateLimitTransport); !ok || w.next != http.DefaultTransport {
		t.Fatalf("RateLimitTransport(nil) = %#v, want a wrapper of http.DefaultTransport", rt)
	}
	v := rateLimited(t, 6000, 0)
	ctx, read := core.WatchRateLimit(context.Background())
	if resp, _ := postChat(t, ctx, &http.Client{Transport: rt}, v.URL+"/v1/chat/completions", chatBody); resp.StatusCode != http.StatusOK {
		t.Errorf("status %d, want 200", resp.StatusCode)
	}
	if rl, ok := read(); !ok || rl.LimitRequests != 6000 {
		t.Errorf("report = %+v, %v", rl, ok)
	}
}

// stubTransport answers every request with resp and err, and counts CloseIdleConnections.
type stubTransport struct {
	resp   *http.Response
	err    error
	closed int
}

func (s *stubTransport) RoundTrip(*http.Request) (*http.Response, error) { return s.resp, s.err }
func (s *stubTransport) CloseIdleConnections()                           { s.closed++ }

// bareTransport has no CloseIdleConnections.
type bareTransport func(*http.Request) (*http.Response, error)

func (f bareTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRateLimitTransportPassesThrough(t *testing.T) {
	// The inner answer and error come back as they are.
	resp := &http.Response{StatusCode: 503, Header: rlHeader("x-ratelimit-limit-requests", "10", "x-ratelimit-remaining-requests", "0"),
		Body: io.NopCloser(strings.NewReader("busy"))}
	failure := errors.New("connection reset")
	stub := &stubTransport{resp: resp, err: failure}
	ctx, read := core.WatchRateLimit(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://vendor.invalid/", nil)
	got, err := RateLimitTransport(stub).RoundTrip(req)
	if got != resp || err != failure {
		t.Errorf("RoundTrip = %v, %v, want the inner answer and error", got, err)
	}
	if rl, ok := read(); !ok || rl.LimitRequests != 10 || rl.RemainingRequests != 0 {
		t.Errorf("report = %+v, %v", rl, ok)
	}

	// No answer: nothing reported.
	stub = &stubTransport{err: failure}
	ctx, read = core.WatchRateLimit(context.Background())
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, "http://vendor.invalid/", nil)
	if got, err := RateLimitTransport(stub).RoundTrip(req); got != nil || err != failure {
		t.Errorf("RoundTrip = %v, %v, want nil and the inner error", got, err)
	}
	if _, ok := read(); ok {
		t.Error("an error with no answer was reported")
	}

	// CloseIdleConnections reaches the inner transport when it has one.
	(&http.Client{Transport: RateLimitTransport(stub)}).CloseIdleConnections()
	if stub.closed != 1 {
		t.Errorf("CloseIdleConnections reached the inner transport %d times, want 1", stub.closed)
	}
	bare := bareTransport(func(*http.Request) (*http.Response, error) { return nil, failure })
	(&http.Client{Transport: RateLimitTransport(bare)}).CloseIdleConnections()
}
