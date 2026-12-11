// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package fakeidp is an OpenID Connect provider that runs in-process, for tests: discovery, the
// authorization endpoint, the token endpoint with PKCE, and an RS256 key set, for one client.
package fakeidp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// IdP is a running fake OpenID Connect provider.
type IdP struct {
	URL string // "http://127.0.0.1:<port>", also the issuer

	mu           sync.Mutex
	key          *rsa.PrivateKey
	kid          string
	clientID     string
	clientSecret string
	email        string
	verified     bool
	deny         bool
	issuer       string // the iss tokens carry; "" means URL
	discIssuer   string // the issuer the discovery document names; "" means URL
	codes        map[string]grant
	keySetGets   int
}

// grant is what one authorization code stands for.
type grant struct {
	nonce, challenge, redirectURI, email string
	verified                             bool
}

// Start runs a fake OpenID Connect provider for one client, closed when the test ends.
func Start(t testing.TB, clientID, clientSecret string) *IdP {
	t.Helper()
	p := &IdP{clientID: clientID, clientSecret: clientSecret, codes: map[string]grant{}}
	p.RotateKey()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	mux.HandleFunc("GET /jwks", p.jwks)
	srv := httptest.NewUnstartedServer(mux)
	p.URL = "http://" + srv.Listener.Addr().String() // before Start, so the handlers read it without a lock
	srv.Start()
	t.Cleanup(srv.Close)
	return p
}

// SetUser sets the person the next authorization signs in.
func (p *IdP) SetUser(email string, verified bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.email, p.verified = email, verified
}

// Deny makes the next authorization answer error=access_denied.
func (p *IdP) Deny() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deny = true
}

// SetIssuer changes the iss the tokens carry ("" means URL); the discovery document's issuer is SetDiscoveryIssuer's.
func (p *IdP) SetIssuer(iss string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.issuer = iss
}

// SetDiscoveryIssuer changes the issuer the discovery document names ("" means URL). The document stays at
// URL + "/.well-known/openid-configuration".
func (p *IdP) SetDiscoveryIssuer(iss string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.discIssuer = iss
}

// Sign returns an RS256 token over claims with the current key and its kid.
func (p *IdP) Sign(claims map[string]any) string {
	p.mu.Lock()
	key, kid := p.key, p.kid
	p.mu.Unlock()
	return p.SignWith(jwt.SigningMethodRS256, key, kid, claims)
}

// SignWith returns a token signed with any method and key, for refusal tests (jwt.SigningMethodNone with
// jwt.UnsafeAllowNoneSignatureType). An empty kid sets none.
func (p *IdP) SignWith(m jwt.SigningMethod, key any, kid string, claims map[string]any) string {
	tok := jwt.NewWithClaims(m, jwt.MapClaims(claims))
	if kid != "" {
		tok.Header["kid"] = kid
	}
	s, err := tok.SignedString(key)
	if err != nil {
		panic(fmt.Sprintf("fakeidp: sign: %v", err))
	}
	return s
}

// RotateKey replaces the signing key and its kid; the key set serves only the new key.
func (p *IdP) RotateKey() {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(fmt.Sprintf("fakeidp: generate a key: %v", err))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.key, p.kid = key, "kid-"+random(8)
}

// KeySetFetches counts GET /jwks requests.
func (p *IdP) KeySetFetches() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.keySetGets
}

func (p *IdP) discovery(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	issuer := p.discIssuer
	p.mu.Unlock()
	if issuer == "" {
		issuer = p.URL
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                p.URL + "/authorize",
		"token_endpoint":                        p.URL + "/token",
		"jwks_uri":                              p.URL + "/jwks",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

// authorize signs the set person in at once and sends the browser back with a one-use code.
func (p *IdP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back, err := url.Parse(q.Get("redirect_uri"))
	switch {
	case err != nil || q.Get("redirect_uri") == "":
		http.Error(w, "redirect_uri is missing or not a URL", http.StatusBadRequest)
		return
	case q.Get("response_type") != "code", q.Get("client_id") != p.clientID,
		q.Get("code_challenge_method") != "S256", q.Get("code_challenge") == "",
		!slices.Contains(strings.Fields(q.Get("scope")), "openid"):
		http.Error(w, "need response_type=code, this client's id, scope openid and an S256 code_challenge", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	out := back.Query()
	if p.deny {
		p.deny = false
		out.Set("error", "access_denied")
	} else {
		code := random(16)
		p.codes[code] = grant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"),
			redirectURI: q.Get("redirect_uri"), email: p.email, verified: p.verified}
		out.Set("code", code)
	}
	p.mu.Unlock()
	out.Set("state", q.Get("state"))
	back.RawQuery = out.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

// token trades a code for an ID token, after checking the client, the redirect URI and the PKCE verifier.
func (p *IdP) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	id, secret, basic := r.BasicAuth()
	if basic {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != p.clientID || secret != p.clientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	p.mu.Lock()
	code := r.PostForm.Get("code")
	g, ok := p.codes[code]
	delete(p.codes, code)
	iss := p.issuer
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("redirect_uri") != g.redirectURI ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	if iss == "" {
		iss = p.URL
	}
	now := time.Now()
	idToken := p.Sign(map[string]any{"iss": iss, "aud": p.clientID, "sub": "sub-" + g.email, "email": g.email,
		"email_verified": g.verified, "nonce": g.nonce, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	writeJSON(w, http.StatusOK, map[string]any{"access_token": "fake", "token_type": "Bearer", "expires_in": 3600,
		"id_token": idToken})
}

// jwks serves the current public key.
func (p *IdP) jwks(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.keySetGets++
	pub, kid := p.key.PublicKey, p.kid
	p.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// random is n random bytes in base64url without padding.
func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
