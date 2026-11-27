// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// Unverified is the core.KeyVerifier that never asks the vendor: every key is "unverified". Tests and tools
// use it; the server runs HTTPVerifier.
type Unverified struct{}

var _ core.KeyVerifier = Unverified{}

// Verify answers "unverified".
func (Unverified) Verify(ctx context.Context, vendor core.VendorSpec, key string) (string, error) {
	return "unverified", nil
}

// verifyTimeout bounds a key check when HTTPVerifier.Timeout is 0.
const verifyTimeout = 10 * time.Second

// verifyMaxDrain is the most of a vendor's answer a key check reads, only to free the connection. The body is
// never parsed.
const verifyMaxDrain = 64 << 10

// defaultClient is the client of every verifier built with no Client: made once, so a check reuses its
// connections instead of leaving a new pool behind.
var defaultClient = sync.OnceValue(func() *http.Client { return outbound.NewClient(true) })

// HTTPVerifier checks a tenant key by listing the vendor's models with it: one GET, free at the
// vendors that have the route, never a completion.
//
// The request goes to the vendor object's base URL with its adapter's key header and the vendor's headers: a
// tenant never sets a host, so a check cannot be pointed anywhere new. The key goes only into its header, never
// into the URL, an error or a log line.
type HTTPVerifier struct {
	Client  *http.Client  // the outbound client; it follows no redirect
	Timeout time.Duration // 0 is 10 seconds
}

var _ core.KeyVerifier = HTTPVerifier{}

// Verify answers "ok" when the vendor lists its models for key (2xx), and an error wrapping core.ErrInvalid,
// "refused this key (401)" or "(403)", when it refuses the key. Any other answer, a redirect included, a
// timeout, a network error or a vendor bobr does not know how to send a key to, is "unverified". A nil Client
// is one shared outbound.NewClient(true), so a verifier built by hand never reaches a private address.
func (v HTTPVerifier) Verify(ctx context.Context, vendor core.VendorSpec, key string) (string, error) {
	url, h, ok := modelsRequest(vendor, key)
	if !ok {
		return "unverified", nil
	}
	client := v.client()
	timeout := v.Timeout
	if timeout <= 0 {
		timeout = verifyTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "unverified", nil // a base URL Go cannot parse
	}
	req.Header = h
	// The error is dropped on purpose: a transport error can hold the URL, and a caller could log it.
	resp, err := client.Do(req)
	if err != nil {
		return "unverified", nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, verifyMaxDrain))
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return "ok", nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", core.Errorf(core.ErrInvalid, "refused this key (%d)", resp.StatusCode)
	default:
		return "unverified", nil // 3xx (the client follows no redirect), 404 (no list route), 429, 5xx
	}
}

// client is v.Client, or the shared default when it is nil.
func (v HTTPVerifier) client() *http.Client {
	if v.Client != nil {
		return v.Client
	}
	return defaultClient()
}

// modelsRequest answers the model list's URL and the headers that carry key, and false when bobr
// does not know how this vendor takes a key (another adapter, no key_header), or when the key is not a header
// key (another auth mode, a service-account key say) or the vendor is on a platform: such a secret is never
// sent as a key.
//
// The URL is the base URL, trailing "/" trimmed, + "/v1/models" for anthropic (whose base URL has no /v1, as
// the adapter posts to /v1/messages) and + "/models" for any other adapter (an openai base URL holds /v1). The
// headers are anthropic-version for anthropic, then the vendor's headers, which may replace it as they do on a
// call, then the key, which wins over a vendor header of the same name: "<key_header>: <key>" when key_header
// is set, else "Authorization: Bearer <key>" for openai and "x-api-key: <key>" for anthropic.
func modelsRequest(v core.VendorSpec, key string) (url string, h http.Header, ok bool) {
	if (v.Auth != "" && v.Auth != core.AuthHeader) || v.Platform != "" {
		return "", nil, false
	}
	base := strings.TrimRight(v.BaseURL, "/")
	h = http.Header{}
	url = base + "/models"
	if v.Adapter == "anthropic" {
		url = base + "/v1/models"
		h.Set("anthropic-version", anthropic.Version)
	}
	for name, value := range v.Headers {
		h.Set(name, value)
	}
	switch {
	case v.KeyHeader != "":
		h.Set(v.KeyHeader, key)
	case v.Adapter == "openai":
		h.Set("Authorization", "Bearer "+key)
	case v.Adapter == "anthropic":
		h.Set("x-api-key", key)
	default:
		return "", nil, false
	}
	return url, h, true
}
