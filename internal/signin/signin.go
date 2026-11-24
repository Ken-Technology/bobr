// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package signin is OpenID Connect sign-in for the web app: the authorization
// code flow with PKCE, the ID token check, and the sealed cookies that carry
// the sign-in state and the session.
package signin

import (
	"crypto/rsa"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

const (
	SessionCookie = "bobr_session"
	StateCookie   = "bobr_signin"
	SessionTTL    = 12 * time.Hour
	StateTTL      = 10 * time.Minute
)

// Config is what the sign-in part needs. wire.go fills it from config.Config.
type Config struct {
	Issuer         string
	ClientID       string
	ClientSecret   string
	PublicURL      string       // the redirect URI is PublicURL (one trailing "/" removed) + "/auth/callback"
	AllowedDomains []string     // lowercase; empty means any
	MasterKey      []byte       // 32 bytes; cookies are sealed by secretbox.New(MasterKey, "signin-cookies")
	HTTP           *http.Client // for the identity provider; nil means a client with a 10-second timeout
	Clock          core.Clock
}

// OIDC is OpenID Connect sign-in with the authorization code flow and PKCE.
type OIDC struct {
	cfg   Config
	box   *secretbox.Box
	http  *http.Client
	clock core.Clock

	mu      sync.Mutex
	disc    *discovery // nil until the first fetch that worked
	discAt  time.Time
	keys    map[string]*rsa.PublicKey // the key set by kid; nil until the first fetch that worked
	keysAt  time.Time                 // when the last key set fetch that worked ended: the key set's age
	triedAt time.Time                 // when the last key set fetch started, whether or not it worked

	fetchMu sync.Mutex // held for a whole key set fetch, so one runs at a time
}

// New returns the sign-in part. It errors only on a bad Config: no issuer, client id or public URL, or a master key not 32 bytes.
func New(c Config) (*OIDC, error) {
	switch {
	case c.Issuer == "":
		return nil, errors.New("signin: no issuer")
	case c.ClientID == "":
		return nil, errors.New("signin: no client id")
	case c.PublicURL == "":
		return nil, errors.New("signin: no public URL")
	}
	box, err := secretbox.New(c.MasterKey, cookiePurpose)
	if err != nil {
		return nil, err
	}
	domains := make([]string, 0, len(c.AllowedDomains))
	for _, d := range c.AllowedDomains {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			domains = append(domains, d)
		}
	}
	c.AllowedDomains = domains
	o := &OIDC{cfg: c, box: box, http: c.HTTP, clock: c.Clock}
	if o.http == nil {
		o.http = &http.Client{Timeout: providerTimeout}
	}
	if o.clock == nil {
		o.clock = systemClock{}
	}
	return o, nil
}

// Identity is a person the identity provider vouched for.
type Identity struct {
	Email   string // lowercase, verified
	Subject string // the provider's sub
}

// Session is what a session cookie holds.
type Session struct {
	Project string
	Email   string
	Subject string
	Expires time.Time
}

// Allowed reports whether email's domain may sign in under AllowedDomains.
func (o *OIDC) Allowed(email string) bool {
	if len(o.cfg.AllowedDomains) == 0 {
		return true
	}
	domain, ok := DomainOf(email)
	return ok && slices.Contains(o.cfg.AllowedDomains, domain)
}

// AppURL is PublicURL with one trailing "/" removed, then "/": where the callback sends the browser.
func (o *OIDC) AppURL() string { return strings.TrimSuffix(o.cfg.PublicURL, "/") + "/" }

// redirectURI is where the identity provider sends the browser back to.
func (o *OIDC) redirectURI() string {
	return strings.TrimSuffix(o.cfg.PublicURL, "/") + "/auth/callback"
}

// MemberRole returns the role members give email: its own entry, else its "@<domain>" entry.
func MemberRole(members map[string]core.Role4Key, email string) (core.Role4Key, bool) {
	email = strings.ToLower(email)
	domain, ok := DomainOf(email)
	if !ok {
		return "", false
	}
	if role, ok := members[email]; ok {
		return role, true
	}
	role, ok := members["@"+domain]
	return role, ok
}

// DomainOf returns the lowercase domain of email, the part after its last "@". ok is false when
// email has no "@" with text on both sides. Logs name the domain, never the local part.
func DomainOf(email string) (domain string, ok bool) {
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at == len(email)-1 {
		return "", false
	}
	return strings.ToLower(email[at+1:]), true
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }
