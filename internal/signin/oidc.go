// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package signin

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	providerTimeout = 10 * time.Second // each request to the identity provider
	providerLimit   = 1 << 20          // the most bytes read from one answer
	discoveryTTL    = time.Hour        // how long a discovery document and a key set are kept
	keySetRefetch   = time.Minute      // the least time between two key set fetches
	leeway          = 2 * time.Minute  // for exp and iat
	minRSABits      = 2048
)

// googleIssuer may sign its tokens with iss "accounts.google.com", as Google's OpenID Connect guide says.
const googleIssuer = "https://accounts.google.com"

// discovery is the part of the provider's /.well-known/openid-configuration that sign-in uses.
type discovery struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"` // nil when absent
}

// discover returns the provider's discovery document: the one held when it is less than an hour old,
// else a fresh fetch. A failed fetch is not kept, so the next sign-in tries again.
func (o *OIDC) discover(ctx context.Context) (*discovery, error) {
	o.mu.Lock()
	d, at := o.disc, o.discAt
	o.mu.Unlock()
	if d != nil && o.clock.Now().Sub(at) < discoveryTTL {
		return d, nil
	}
	u := strings.TrimSuffix(o.cfg.Issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("discovery: %w", err)
	}
	var fresh discovery
	if err := o.fetch(req, &fresh); err != nil {
		return nil, fmt.Errorf("discovery: %w", err)
	}
	if fresh.Issuer != o.cfg.Issuer {
		return nil, fmt.Errorf("discovery: the provider's issuer is %q, but BOBR_OIDC_ISSUER is %q; they must be equal", fresh.Issuer, o.cfg.Issuer)
	}
	for name, v := range map[string]string{"authorization_endpoint": fresh.AuthorizationEndpoint,
		"token_endpoint": fresh.TokenEndpoint, "jwks_uri": fresh.JWKSURI} {
		if p, err := url.Parse(v); err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
			return nil, fmt.Errorf("discovery: %s is not an http or https URL: %q", name, v)
		}
	}
	o.mu.Lock()
	o.disc, o.discAt = &fresh, o.clock.Now()
	o.mu.Unlock()
	return &fresh, nil
}

// fetch sends req with a 10-second timeout and decodes a 200 answer of at most 1 MiB into v.
// Its errors never hold the answer's body.
func (o *OIDC) fetch(req *http.Request, v any) error {
	ctx, cancel := context.WithTimeout(req.Context(), providerTimeout)
	defer cancel()
	req.Header.Set("Accept", "application/json")
	resp, err := o.http.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, providerLimit+1))
	switch {
	case err != nil:
		return err
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%s %s answered %d", req.Method, req.URL.Redacted(), resp.StatusCode)
	case len(body) > providerLimit:
		return fmt.Errorf("%s %s answered more than %d bytes", req.Method, req.URL.Redacted(), providerLimit)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%s %s answered JSON this client cannot read", req.Method, req.URL.Redacted())
	}
	return nil
}

// Start begins a sign-in for project ("" for none): the provider URL to redirect to and the state cookie to set.
func (o *OIDC) Start(ctx context.Context, project string) (authURL string, state *http.Cookie, err error) {
	d, err := o.discover(ctx)
	if err != nil {
		return "", nil, err
	}
	p := statePayload{State: random(), Nonce: random(), Verifier: random(), Project: project,
		Exp: o.clock.Now().Add(StateTTL).Unix()}
	if state, err = o.newState(p); err != nil {
		return "", nil, err
	}
	challenge := sha256.Sum256([]byte(p.Verifier))
	u, err := url.Parse(d.AuthorizationEndpoint)
	if err != nil {
		return "", nil, err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", o.cfg.ClientID)
	q.Set("redirect_uri", o.redirectURI())
	q.Set("scope", "openid email")
	q.Set("state", p.State)
	q.Set("nonce", p.Nonce)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), state, nil
}

// random is 32 random bytes in base64url without padding: 43 characters, a valid PKCE code_verifier.
func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails since Go 1.24
	return base64.RawURLEncoding.EncodeToString(b)
}

// Finish checks the callback query against the state cookie's value, exchanges the code and verifies the ID token.
// It returns the person and the project the sign-in asked for. Any error means "unauthorized". No error holds the
// code, a token or the cookie.
func (o *OIDC) Finish(ctx context.Context, query url.Values, stateCookie string) (Identity, string, error) {
	if stateCookie == "" {
		return Identity{}, "", errors.New("no sign-in state cookie")
	}
	st, err := o.openState(stateCookie)
	if err != nil {
		return Identity{}, "", fmt.Errorf("the sign-in state cookie: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(st.State)) != 1 {
		return Identity{}, "", errors.New("the state does not match the sign-in state cookie")
	}
	if e := query.Get("error"); e != "" {
		return Identity{}, "", fmt.Errorf("the identity provider answered error %.64q", e)
	}
	code := query.Get("code")
	if code == "" {
		return Identity{}, "", errors.New("the callback has no code")
	}
	d, err := o.discover(ctx)
	if err != nil {
		return Identity{}, "", err
	}
	raw, err := o.exchange(ctx, d, code, st.Verifier)
	if err != nil {
		return Identity{}, "", fmt.Errorf("the code exchange: %w", err)
	}
	id, err := o.verify(ctx, raw, st.Nonce)
	if err != nil {
		return Identity{}, "", fmt.Errorf("the ID token: %w", err)
	}
	return id, st.Project, nil
}

// exchange trades the code for the ID token at the token endpoint. With a client secret, the client
// authenticates by HTTP Basic (RFC 6749 section 2.3.1) unless the provider lists only client_secret_post.
func (o *OIDC) exchange(ctx context.Context, d *discovery, code, verifier string) (string, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {o.redirectURI()}, "code_verifier": {verifier}}
	basic := false
	switch {
	case o.cfg.ClientSecret == "":
		form.Set("client_id", o.cfg.ClientID)
	case d.TokenAuthMethods == nil, slices.Contains(d.TokenAuthMethods, "client_secret_basic"),
		!slices.Contains(d.TokenAuthMethods, "client_secret_post"):
		basic = true
	default:
		form.Set("client_id", o.cfg.ClientID)
		form.Set("client_secret", o.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic {
		req.SetBasicAuth(url.QueryEscape(o.cfg.ClientID), url.QueryEscape(o.cfg.ClientSecret))
	}
	var answer struct {
		IDToken string `json:"id_token"`
	}
	if err := o.fetch(req, &answer); err != nil {
		return "", err
	}
	if answer.IDToken == "" {
		return "", errors.New("the token endpoint answered no id_token")
	}
	return answer.IDToken, nil
}

// idClaims is what sign-in reads from an ID token.
type idClaims struct {
	jwt.RegisteredClaims
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"` // true, or "true" in Google's example
	Nonce         string `json:"nonce"`
	AZP           string `json:"azp"`
}

// verify checks an ID token by OpenID Connect Core section 3.1.3.7 and returns the person it names:
// RS256 with a key from the provider's key set, the issuer, the audience (the client id alone),
// azp, exp and iat (2 minutes of leeway), the nonce, and a verified email.
func (o *OIDC) verify(ctx context.Context, raw, nonce string) (Identity, error) {
	var c idClaims
	_, err := jwt.ParseWithClaims(raw, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return o.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithAudience(o.cfg.ClientID), jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(), jwt.WithLeeway(leeway), jwt.WithTimeFunc(o.clock.Now))
	if err != nil {
		return Identity{}, err
	}
	switch {
	case !issuerOK(o.cfg.Issuer, c.Issuer):
		return Identity{}, fmt.Errorf("iss is %q, not %q", c.Issuer, o.cfg.Issuer)
	case len(c.Audience) != 1:
		return Identity{}, fmt.Errorf("aud has %d audiences; it must be the client id alone", len(c.Audience))
	case c.AZP != "" && c.AZP != o.cfg.ClientID:
		return Identity{}, fmt.Errorf("azp is %q, not the client id", c.AZP)
	case nonce == "" || c.Nonce != nonce:
		return Identity{}, errors.New("the nonce does not match the sign-in state")
	case c.Email == "":
		return Identity{}, errors.New("no email")
	case c.EmailVerified != true && c.EmailVerified != "true":
		return Identity{}, errors.New("the email is not verified")
	}
	email := strings.ToLower(c.Email)
	if _, ok := DomainOf(email); !ok {
		return Identity{}, errors.New("the email has no domain")
	}
	return Identity{Email: email, Subject: c.Subject}, nil
}

// issuerOK reports whether an ID token's iss matches the configured issuer: exactly, or, for Google,
// the issuer without its scheme.
func issuerOK(configured, iss string) bool {
	return iss == configured || (configured == googleIssuer && iss == strings.TrimPrefix(googleIssuer, "https://"))
}

// key returns the provider's signing key with this kid. The key set is fetched on first use and again when it
// is an hour old; a kid it does not hold refetches it, at most once a minute once a key set is held, so a first
// fetch that failed is tried again by the next sign-in. One fetch runs at a time, and a caller that waited for
// another's fetch looks the kid up again first. When a fetch fails, a kid the held key set has still verifies.
func (o *OIDC) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	if k, ok := o.freshKey(kid); ok {
		return k, nil
	}
	o.fetchMu.Lock()
	defer o.fetchMu.Unlock()
	if k, ok := o.freshKey(kid); ok {
		return k, nil // another caller fetched it while this one waited
	}
	now := o.clock.Now()
	o.mu.Lock()
	held, found := o.keys[kid] // an hour old when found
	limited := o.keys != nil && now.Sub(o.triedAt) < keySetRefetch
	if !limited {
		o.triedAt = now
	}
	o.mu.Unlock()
	switch {
	case limited && found:
		return held, nil
	case limited:
		return nil, fmt.Errorf("the key set has no usable key %q", kid)
	}
	keys, err := o.fetchKeySet(ctx)
	if err != nil {
		if found {
			return held, nil
		}
		return nil, err
	}
	o.mu.Lock()
	o.keys, o.keysAt = keys, o.clock.Now()
	o.mu.Unlock()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("the key set has no usable key %q", kid)
}

// freshKey returns the key with this kid when the held key set has it and is less than an hour old.
func (o *OIDC) freshKey(kid string) (*rsa.PublicKey, bool) {
	now := o.clock.Now()
	o.mu.Lock()
	defer o.mu.Unlock()
	k, found := o.keys[kid]
	return k, found && now.Sub(o.keysAt) < discoveryTTL
}

// fetchKeySet reads the discovery document and fetches the key set it names.
func (o *OIDC) fetchKeySet(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	d, err := o.discover(ctx)
	if err != nil {
		return nil, err
	}
	keys, err := o.fetchKeys(ctx, d.JWKSURI)
	if err != nil {
		return nil, fmt.Errorf("the key set: %w", err)
	}
	return keys, nil
}

// jwk is one key of a JSON Web Key Set (RFC 7517), the fields an RSA signing key uses.
type jwk struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// fetchKeys fetches the key set at uri and keeps its RSA signing keys of at least 2048 bits, by kid.
func (o *OIDC) fetchKeys(ctx context.Context, uri string) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := o.fetch(req, &set); err != nil {
		return nil, err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if pub, err := k.rsa(); err == nil {
			keys[k.Kid] = pub
		}
	}
	return keys, nil
}

// rsa returns k as an RSA public key, or an error when it is not an RSA signing key of at least 2048 bits.
func (k jwk) rsa() (*rsa.PublicKey, error) {
	if k.Kty != "RSA" || (k.Use != "" && k.Use != "sig") {
		return nil, errors.New("not an RSA signing key")
	}
	nb, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(k.N, "="))
	if err != nil {
		return nil, errors.New("n is not base64url")
	}
	eb, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(k.E, "="))
	if err != nil || len(eb) == 0 || len(eb) > 4 {
		return nil, errors.New("e is not a base64url integer of at most 4 bytes")
	}
	e := int(new(big.Int).SetBytes(eb).Int64())
	n := new(big.Int).SetBytes(nb)
	if e < 3 || e%2 == 0 {
		return nil, errors.New("e must be odd and at least 3")
	}
	if n.BitLen() < minRSABits {
		return nil, fmt.Errorf("the modulus has %d bits, fewer than %d", n.BitLen(), minRSABits)
	}
	return &rsa.PublicKey{N: n, E: e}, nil
}
