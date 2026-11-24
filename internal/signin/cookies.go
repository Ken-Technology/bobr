// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package signin

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// cookiePurpose is the secretbox purpose of both cookies, so their key is never the key that seals vendor secrets.
const cookiePurpose = "signin-cookies"

// maxCookieValue bounds what open decodes; a real cookie of either kind is far shorter.
const maxCookieValue = 4096

// statePayload is what the state cookie holds between /auth/login and /auth/callback.
type statePayload struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Project  string `json:"project"`
	Exp      int64  `json:"exp"` // Unix seconds
}

// sessionPayload is what the session cookie holds.
type sessionPayload struct {
	Project string `json:"project"`
	Email   string `json:"email"`
	Sub     string `json:"sub"`
	Exp     int64  `json:"exp"` // Unix seconds
}

// seal returns v as JSON sealed with the cookie's name as the associated data, in base64url without padding.
func (o *OIDC) seal(name string, v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sealed, err := o.box.Seal(plain, []byte(name))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// open reverses seal for the cookie named name. A value sealed for another name does not open.
func (o *OIDC) open(name, value string, v any) error {
	if value == "" || len(value) > maxCookieValue {
		return errors.New("no cookie value, or one too long")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return errors.New("the cookie is not base64url")
	}
	plain, err := o.box.Open(sealed, []byte(name))
	if err != nil {
		return errors.New("the cookie does not open")
	}
	if err := json.Unmarshal(plain, v); err != nil {
		return fmt.Errorf("the cookie does not hold its payload: %w", err)
	}
	return nil
}

// expired reports whether a payload's exp (Unix seconds) has passed.
func (o *OIDC) expired(exp int64) bool { return !o.clock.Now().Before(time.Unix(exp, 0)) }

// NewSession seals a session cookie for id in project, expiring SessionTTL from now.
func (o *OIDC) NewSession(project string, id Identity) *http.Cookie {
	value, err := o.seal(SessionCookie, sessionPayload{Project: project, Email: id.Email, Sub: id.Subject,
		Exp: o.clock.Now().Add(SessionTTL).Unix()})
	if err != nil {
		// Sealing fails only when crypto/rand does, which never returns an error since Go 1.24.
		panic(fmt.Sprintf("signin: seal a session: %v", err))
	}
	return sessionCookie(value, int(SessionTTL/time.Second))
}

// OpenSession opens a session cookie's value. A value that does not open, is not a session, or has expired is an error.
func (o *OIDC) OpenSession(value string) (Session, error) {
	var p sessionPayload
	if err := o.open(SessionCookie, value, &p); err != nil {
		return Session{}, err
	}
	if p.Project == "" || p.Email == "" || p.Exp == 0 {
		return Session{}, errors.New("the cookie is not a session")
	}
	if o.expired(p.Exp) {
		return Session{}, errors.New("the session has expired")
	}
	return Session{Project: p.Project, Email: p.Email, Subject: p.Sub, Expires: time.Unix(p.Exp, 0).UTC()}, nil
}

// ClearSession is the cookie that removes the session: an empty value, Max-Age 0, the same attributes.
// It reads nothing from o, so it works on a nil *OIDC: logout answers the same with sign-in off.
func (o *OIDC) ClearSession() *http.Cookie { return sessionCookie("", -1) }

// ClearState is the cookie that removes the sign-in state: an empty value, Max-Age 0, the same attributes.
func (o *OIDC) ClearState() *http.Cookie { return stateCookie("", -1) }

// newState seals the state cookie for Start.
func (o *OIDC) newState(p statePayload) (*http.Cookie, error) {
	value, err := o.seal(StateCookie, p)
	if err != nil {
		return nil, err
	}
	return stateCookie(value, int(StateTTL/time.Second)), nil
}

// openState opens the state cookie's value. A value that does not open, is not a state, or has expired is an error.
func (o *OIDC) openState(value string) (statePayload, error) {
	var p statePayload
	if err := o.open(StateCookie, value, &p); err != nil {
		return statePayload{}, err
	}
	if p.State == "" || p.Nonce == "" || p.Verifier == "" || p.Exp == 0 {
		return statePayload{}, errors.New("the cookie is not a sign-in state")
	}
	if o.expired(p.Exp) {
		return statePayload{}, errors.New("the sign-in state has expired")
	}
	return p, nil
}

// sessionCookie is the session cookie with value. maxAge -1 sends Max-Age=0.
func sessionCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: SessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
}

// stateCookie is the sign-in state cookie with value. It is Lax because the identity provider's redirect
// back to /auth/callback is a cross-site navigation, which carries no Strict cookie.
func stateCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: StateCookie, Value: value, Path: "/auth/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
}
