// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The google_service_account auth mode. The vendor's secret is a Google service-account key (the JSON file
// Google hands out). It is checked and stored compact when it is set. At call time it is turned into an OAuth
// access token: a signed RS256 assertion for the cloud-platform scope, exchanged at the key's token_uri. The
// token is kept in memory only, until 5 minutes before it expires (an hour at most), and only one exchange runs
// at a time for each vendor and secret.
//
// Only the jwt package of golang.org/x/oauth2 is used, never its google package, which reads the machine's
// metadata server and default credentials. The outbound client's rules (no redirects, no private ranges unless
// the operator allows them) apply to the token exchange too.

func init() {
	core.RegisterAuth(core.AuthGoogleServiceAccount, checkGoogleSecret)
	Register(core.AuthGoogleServiceAccount, signGoogle)
}

const (
	// googleDefaultTokenURL is where a key with no token_uri exchanges its assertion.
	googleDefaultTokenURL = "https://oauth2.googleapis.com/token"
	// googleTokenHost is the one host besides the vendor's own that a token_uri may name.
	googleTokenHost = "oauth2.googleapis.com"
	// googleScope is the scope every token asks for.
	googleScope = "https://www.googleapis.com/auth/cloud-platform"
	// googleEarly is how long before its expiry a token is refreshed.
	googleEarly = 5 * time.Minute
	// googleMaxAge is the longest a token is kept, whatever expires_in says.
	googleMaxAge = time.Hour
	// googleMaxToken is the longest access token taken, in bytes.
	googleMaxToken = 8 << 10
	// googleIdle is how long an entry may go unused before a new entry drops it.
	googleIdle = 2 * time.Hour
	// googleTokenURIMsg refuses a token_uri the rule does not allow.
	googleTokenURIMsg = "token_uri must be https://oauth2.googleapis.com/... or on the vendor's base_url (same scheme, host and port)"
)

// googleNow is the clock the token cache reads. A test moves it.
var googleNow = time.Now

// googleKey is the part of a service-account key bobr reads. The stored secret keeps every other field too.
type googleKey struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	TokenURI     string `json:"token_uri"`
}

// googleInvalid is a refusal of the secret check: an error wrapping core.ErrInvalid with a fixed message.
func googleInvalid(msg string) error { return core.Errorf(core.ErrInvalid, "%s", msg) }

// googleParse reads a service-account key and checks the fields every use needs: a JSON object, type
// service_account, a client_email, an RSA private key in PEM, and a token_uri that is a string when it is
// there. Any other field that is not a string counts as missing. The error never holds any part of the secret.
func googleParse(secret []byte) (googleKey, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(secret, &fields); err != nil || fields == nil {
		return googleKey{}, googleInvalid("the service-account key must be a JSON object")
	}
	str := func(name string) string {
		var s string
		_ = json.Unmarshal(fields[name], &s)
		return s
	}
	k := googleKey{Type: str("type"), ProjectID: str("project_id"), PrivateKeyID: str("private_key_id"),
		PrivateKey: str("private_key"), ClientEmail: str("client_email"), TokenURI: str("token_uri")}
	uri, hasURI := fields["token_uri"]
	switch {
	case k.Type != "service_account":
		return googleKey{}, googleInvalid("type must be service_account")
	case k.ClientEmail == "":
		return googleKey{}, googleInvalid("client_email is required")
	case !googleRSAKey(k.PrivateKey):
		return googleKey{}, googleInvalid("private_key must be an RSA private key in PEM")
	case hasURI && (len(uri) == 0 || uri[0] != '"'): // a number or null would quietly mean Google's endpoint
		return googleKey{}, googleInvalid(googleTokenURIMsg)
	}
	return k, nil
}

// googleRSAKey reports whether s is a PEM block holding an RSA private key, PKCS#8 or PKCS#1, as the jwt
// package reads it.
func googleRSAKey(s string) bool {
	block, _ := pem.Decode([]byte(s))
	if block == nil {
		return false
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		_, ok := key.(*rsa.PrivateKey)
		return ok
	}
	_, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	return err == nil
}

// checkGoogleSecret is the mode's secret check (core.RegisterAuth): it refuses a value that is not a usable
// service-account key for spec, and returns the value compact, every field kept.
func checkGoogleSecret(spec core.VendorSpec, secret []byte) ([]byte, error) {
	k, err := googleParse(secret)
	if err != nil {
		return nil, err
	}
	if _, ok := googleTokenURL(k.TokenURI, spec.BaseURL); !ok {
		return nil, googleInvalid(googleTokenURIMsg)
	}
	if spec.Project == "" && k.ProjectID == "" {
		return nil, googleInvalid("project_id is required when the vendor sets no project")
	}
	var out bytes.Buffer
	if err := json.Compact(&out, secret); err != nil {
		return nil, googleInvalid("the service-account key must be a JSON object")
	}
	return out.Bytes(), nil
}

// googleTokenURL returns the URL a key exchanges its assertion at, and whether it may: "" means Google's
// token endpoint. An absolute https URL on oauth2.googleapis.com (port absent or 443) is allowed, and so is one
// whose scheme and host:port (default ports made explicit, compared without case) are those of baseURL. A URL
// with user info is never allowed.
func googleTokenURL(uri, baseURL string) (string, bool) {
	if uri == "" {
		uri = googleDefaultTokenURL
	}
	u, err := url.Parse(uri)
	if err != nil || !u.IsAbs() || u.Host == "" || u.User != nil {
		return "", false
	}
	if strings.EqualFold(u.Scheme, "https") && strings.EqualFold(u.Hostname(), googleTokenHost) && (u.Port() == "" || u.Port() == "443") {
		return uri, true
	}
	b, err := url.Parse(baseURL)
	if err != nil || b.Host == "" {
		return "", false
	}
	if strings.EqualFold(u.Scheme, b.Scheme) && googleHostPort(u) == googleHostPort(b) {
		return uri, true
	}
	return "", false
}

// googleHostPort is u's host:port in lower case, with the scheme's default port when u names none.
func googleHostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// googleSlot names the cache entries of one vendor: an entry for a new secret drops the others of its slot.
// Project and the tenant key id are part of it, so two projects (or two tenants' keys) on one vendor name
// keep a token each.
type googleSlot struct{ project, vendor, credential string }

// googleCacheKey is one cache entry's key: the slot and the SHA-256 of the secret.
type googleCacheKey struct {
	slot googleSlot
	sum  [sha256.Size]byte
}

// googleEntry is the token of one vendor and secret.
type googleEntry struct {
	key  googleKey     // the secret, parsed once
	lock chan struct{} // one slot: who holds it may exchange
	used time.Time     // the last time a caller looked it up; guarded by googleCache.mu

	mu     sync.Mutex
	token  string
	expiry time.Time
}

// googleCache holds the tokens, in memory only.
var googleCache = struct {
	mu sync.Mutex
	m  map[googleCacheKey]*googleEntry
}{m: map[googleCacheKey]*googleEntry{}}

// googleEntryFor returns the cache entry of t's vendor and secret, making it when there is none. A secret
// that does not parse makes no entry. Making an entry drops the other entries of its slot, and every entry
// unused for googleIdle (a deleted vendor's, project's or tenant key's), so the parsed keys do not pile up.
func googleEntryFor(t core.Target) (*googleEntry, error) {
	key := googleCacheKey{slot: googleSlot{t.Project, t.Vendor, t.Route.Credential}, sum: sha256.Sum256([]byte(t.APIKey))}
	googleCache.mu.Lock()
	e, ok := googleCache.m[key]
	if ok {
		e.used = googleNow()
	}
	googleCache.mu.Unlock()
	if ok {
		return e, nil
	}
	k, err := googleParse([]byte(t.APIKey))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's secret is not a service-account key"}
	}
	googleCache.mu.Lock()
	defer googleCache.mu.Unlock()
	now := googleNow()
	if e, ok := googleCache.m[key]; ok { // another caller made it meanwhile
		e.used = now
		return e, nil
	}
	for other, oe := range googleCache.m {
		if other.slot == key.slot || now.Sub(oe.used) > googleIdle {
			delete(googleCache.m, other)
		}
	}
	e = &googleEntry{key: k, lock: make(chan struct{}, 1), used: now}
	googleCache.m[key] = e
	return e, nil
}

// fresh returns the entry's token while it is more than 5 minutes from its expiry.
func (e *googleEntry) fresh() (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.token == "" || !googleNow().Before(e.expiry.Add(-googleEarly)) {
		return "", false
	}
	return e.token, true
}

// signGoogle is the mode's signer: it sets "Authorization: Bearer <access token>" on req and nothing else.
func signGoogle(ctx context.Context, hc *http.Client, req *http.Request, t core.Target) error {
	e, err := googleEntryFor(t)
	if err != nil {
		return err
	}
	tokenURL, ok := googleTokenURL(e.key.TokenURI, t.BaseURL)
	if !ok { // the vendor's base_url changed after the key was set
		return &core.VendorError{Kind: core.ErrServer, Message: "bobr: the service account's token_uri is not allowed for this vendor's base_url"}
	}
	token, err := e.get(ctx, hc, tokenURL)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return nil
}

// get returns a fresh token, exchanging the assertion for one when the token is stale. A caller that finds it
// stale takes the entry's slot (or gives up with its context's error), looks again, and exchanges only when
// the token is still stale: so one exchange runs at a time, a caller that waited out a good exchange uses its
// token, and after a failed one the next caller tries again.
func (e *googleEntry) get(ctx context.Context, hc *http.Client, tokenURL string) (string, error) {
	if token, ok := e.fresh(); ok {
		return token, nil
	}
	select {
	case e.lock <- struct{}{}:
	case <-ctx.Done():
		return "", googleExchangeError(ctx, ctx.Err())
	}
	defer func() { <-e.lock }()
	if token, ok := e.fresh(); ok {
		return token, nil
	}
	tok, err := googleExchange(ctx, hc, e.key, tokenURL)
	if err != nil {
		return "", err
	}
	if expiry := googleExpiry(tok); !expiry.IsZero() { // a token with no expiry is used once, never kept
		e.mu.Lock()
		e.token, e.expiry = tok.AccessToken, expiry
		e.mu.Unlock()
	}
	return tok.AccessToken, nil
}

// googleExpiry is when tok expires: its expires_in from now, at most googleMaxAge, or zero when the answer gave
// no positive expires_in. It reads expires_in from the answer, not tok.Expiry, which overflows for a value of
// centuries.
func googleExpiry(tok *oauth2.Token) time.Time {
	secs, _ := tok.Extra("expires_in").(float64)
	if secs <= 0 {
		return time.Time{}
	}
	return googleNow().Add(time.Duration(min(secs, googleMaxAge.Seconds())) * time.Second)
}

// googleExchange trades a signed assertion for an access token at tokenURL, through hc. The error is a
// *core.VendorError that never holds the assertion, the key or the token.
func googleExchange(ctx context.Context, hc *http.Client, k googleKey, tokenURL string) (*oauth2.Token, error) {
	cfg := &jwt.Config{Email: k.ClientEmail, PrivateKey: []byte(k.PrivateKey), PrivateKeyID: k.PrivateKeyID,
		Scopes: []string{googleScope}, TokenURL: tokenURL}
	tok, err := cfg.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, googleClient(ctx, hc))).Token()
	if err != nil {
		return nil, googleExchangeError(ctx, err)
	}
	// The token goes in a header: refuse an empty one, one over googleMaxToken, and one with a byte outside
	// printable ASCII.
	if tok.AccessToken == "" || len(tok.AccessToken) > googleMaxToken ||
		strings.ContainsFunc(tok.AccessToken, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "the token exchange failed"}
	}
	return tok, nil
}

// googleClient is hc with ctx put on every request it sends. The jwt package posts without a context, so
// without this a deadline or a cancel would not reach the exchange. Redirects stay hc's (the outbound client
// follows none).
func googleClient(ctx context.Context, hc *http.Client) *http.Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	base := hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return &http.Client{Transport: googleCtxTransport{ctx: ctx, base: base}, CheckRedirect: hc.CheckRedirect, Jar: hc.Jar, Timeout: hc.Timeout}
}

// googleCtxTransport sends each request with ctx.
type googleCtxTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (t googleCtxTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.base.RoundTrip(req.WithContext(t.ctx))
}

// googleExchangeError maps a failed exchange onto the foundation's kinds: a token endpoint that refused (400,
// 401, 403) is auth, naming its error code; 429 is rate_limit; any other status server_error. With no answer, a
// context past its deadline is timeout, a cancelled one canceled, anything else server_error.
//
// HTTPStatus stays 0: the status is the token endpoint's, not the vendor's, so the ledger keeps the message as
// bobr's own text and the pool does not read it as the vendor's answer.
func googleExchangeError(ctx context.Context, err error) *core.VendorError {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) && re.Response != nil {
		switch re.Response.StatusCode {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
			return &core.VendorError{Kind: core.ErrAuth, Message: "the token exchange was refused: " + googleErrorCode(re)}
		case http.StatusTooManyRequests:
			return &core.VendorError{Kind: core.ErrRateLimit, Message: "the token exchange was rate limited"}
		}
		return &core.VendorError{Kind: core.ErrServer, Message: "the token exchange failed"}
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "the token exchange timed out"}
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
	}
	return &core.VendorError{Kind: core.ErrServer, Message: "the token exchange failed"}
}

// googleErrorCode is the OAuth error code of a refused exchange ("invalid_grant", say), read from the answer
// when the jwt package left it out: at most 64 characters of A-Z, a-z, 0-9, '_', '.' and '-', else "unknown".
func googleErrorCode(re *oauth2.RetrieveError) string {
	code := re.ErrorCode
	if code == "" {
		var body struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(re.Body, &body)
		code = body.Error
	}
	ok := code != "" && len(code) <= 64 && !strings.ContainsFunc(code, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-')
	})
	if !ok {
		return "unknown"
	}
	return code
}
