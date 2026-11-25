// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The google token format: POST /token, a Google service account's token endpoint (the JWT-bearer grant of
// RFC 7523). The request carries no key; the access token it answers is the vendor's key, so a test signs
// with a service account and then calls the vendor's other paths with the token as their key. The assertion's
// signature is not checked: the fake has no public key.

func init() {
	addFormat("POST /token", format{answer: googleTokenAnswer, fail: googleTokenFail, carries: func(*http.Request, string) bool { return true }})
}

const (
	googleTokenGrant = "urn:ietf:params:oauth:grant-type:jwt-bearer"
	googleTokenScope = "https://www.googleapis.com/auth/cloud-platform"
	// googleTokenNoKey is the token answered when the vendor has no key set.
	googleTokenNoKey = "ya29.fake"
)

// googleTokenAnswer checks the form and answers the vendor's first key as the access token, valid an hour. A
// failed check answers 400 invalid_grant, naming the check.
func googleTokenAnswer(w http.ResponseWriter, req Request, _ Reply) {
	if problem := googleTokenCheck(req.Body, time.Now()); problem != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": problem})
		return
	}
	req.v.mu.Lock()
	keys := req.v.accepted()
	req.v.mu.Unlock()
	token := googleTokenNoKey
	if len(keys) > 0 {
		token = keys[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "expires_in": 3600, "token_type": "Bearer"})
}

// googleTokenCheck returns what is wrong with a token request's form body, or "": grant_type must be the
// JWT-bearer grant, and the assertion three base64url parts whose header has alg RS256 and whose claims have a
// non-empty iss, a scope holding cloud-platform and an exp after now.
func googleTokenCheck(body []byte, now time.Time) string {
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return "the body is not a form"
	}
	if form.Get("grant_type") != googleTokenGrant {
		return "grant_type must be " + googleTokenGrant
	}
	parts := strings.Split(form.Get("assertion"), ".")
	if len(parts) != 3 {
		return "the assertion must be three base64url parts"
	}
	var raw [3][]byte
	for i, p := range parts {
		if raw[i], err = base64.RawURLEncoding.DecodeString(p); err != nil || len(raw[i]) == 0 {
			return "the assertion must be three base64url parts"
		}
	}
	var head struct {
		Alg string `json:"alg"`
	}
	var claims struct {
		Iss   string  `json:"iss"`
		Scope string  `json:"scope"`
		Exp   float64 `json:"exp"`
	}
	switch {
	case json.Unmarshal(raw[0], &head) != nil || head.Alg != "RS256":
		return "the assertion's alg must be RS256"
	case json.Unmarshal(raw[1], &claims) != nil:
		return "the assertion's claims must be a JSON object"
	case claims.Iss == "":
		return "the assertion has no iss"
	case !slices.Contains(strings.Fields(claims.Scope), googleTokenScope):
		return "the assertion's scope must hold " + googleTokenScope
	case int64(claims.Exp) <= now.Unix():
		return "the assertion has expired"
	}
	return ""
}

// googleTokenFail is the token endpoint's error answer: invalid_grant for 400, unauthorized_client for 401,
// server_error for any other status.
func googleTokenFail(w http.ResponseWriter, status int) {
	code := "server_error"
	switch status {
	case http.StatusBadRequest:
		code = "invalid_grant"
	case http.StatusUnauthorized:
		code = "unauthorized_client"
	}
	writeJSON(w, status, map[string]string{"error": code})
}
