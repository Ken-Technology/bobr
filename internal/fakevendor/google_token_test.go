// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// googleTokenRSA is the test key assertions are signed with, made once per run.
var googleTokenRSA = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

// googleTokenAssertion is an assertion with header and claims, signed RS256 by the test key whatever alg says.
func googleTokenAssertion(t *testing.T, header, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signed := enc(header) + "." + enc(claims)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, googleTokenRSA(), crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// googleTokenClaims are good claims, with change applied: a nil value drops the claim.
func googleTokenClaims(change map[string]any) map[string]any {
	now := time.Now().Unix()
	c := map[string]any{"iss": "fake-test@demo-proj.iam.gserviceaccount.com", "scope": "https://www.googleapis.com/auth/cloud-platform",
		"aud": "https://oauth2.googleapis.com/token", "iat": now, "exp": now + 3600}
	for k, v := range change {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return c
}

// googleTokenPost posts a token form and returns the status and the decoded answer.
func googleTokenPost(t *testing.T, fv *fakevendor.Vendor, form url.Values) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(fv.URL+"/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%d %s: %v", resp.StatusCode, body, err)
	}
	return resp.StatusCode, out
}

func googleTokenForm(assertion string) url.Values {
	return url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
}

func TestGoogleTokenFake(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "ya29.fake"
	rs256 := map[string]any{"alg": "RS256", "typ": "JWT", "kid": "kid-1"}
	status, out := googleTokenPost(t, fv, googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(nil))))
	if status != 200 || out["access_token"] != "ya29.fake" || out["expires_in"] != float64(3600) || out["token_type"] != "Bearer" {
		t.Fatalf("%d %v", status, out)
	}
	got := fv.Requests()
	if len(got) != 1 || got[0].Path != "/token" || got[0].Pattern != "POST /token" || got[0].Header.Get("Authorization") != "" {
		t.Fatalf("logged %+v", got)
	}

	// The jwt package of golang.org/x/oauth2, as bobr's signer uses it, gets the vendor's key as its token.
	der, _ := x509.MarshalPKCS8PrivateKey(googleTokenRSA())
	cfg := &jwt.Config{Email: "fake-test@demo-proj.iam.gserviceaccount.com", PrivateKey: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		Scopes: []string{"https://www.googleapis.com/auth/cloud-platform"}, TokenURL: fv.URL + "/token"}
	tok, err := cfg.TokenSource(context.WithValue(context.Background(), oauth2.HTTPClient, http.DefaultClient)).Token()
	if err != nil || tok.AccessToken != "ya29.fake" || time.Until(tok.Expiry) < 59*time.Minute {
		t.Fatalf("jwt exchange: %+v, %v", tok, err)
	}

	// With more keys the first is answered; with none, ya29.fake.
	other := fakevendor.Start(t)
	other.Key, other.Keys = "ya29.first", []string{"ya29.second"}
	if _, out := googleTokenPost(t, other, googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(nil)))); out["access_token"] != "ya29.first" {
		t.Errorf("two keys: %v", out)
	}
	none := fakevendor.Start(t)
	if _, out := googleTokenPost(t, none, googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(nil)))); out["access_token"] != "ya29.fake" {
		t.Errorf("no key: %v", out)
	}

	// A scripted error answers in the endpoint's shape.
	for status, code := range map[int]string{400: "invalid_grant", 401: "unauthorized_client", 503: "server_error"} {
		fv.Script(fakevendor.Reply{Path: "/token", Status: status})
		got, out := googleTokenPost(t, fv, googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(nil))))
		if got != status || out["error"] != code {
			t.Errorf("scripted %d: %d %v", status, got, out)
		}
	}
}

func TestGoogleTokenFakeRefuses(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "ya29.fake"
	rs256 := map[string]any{"alg": "RS256", "typ": "JWT"}
	good := googleTokenAssertion(t, rs256, googleTokenClaims(nil))
	for name, form := range map[string]url.Values{
		"client_credentials": {"grant_type": {"client_credentials"}, "assertion": {good}},
		"no grant_type":      {"assertion": {good}},
		"HS256":              googleTokenForm(googleTokenAssertion(t, map[string]any{"alg": "HS256", "typ": "JWT"}, googleTokenClaims(nil))),
		"no scope":           googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(map[string]any{"scope": nil}))),
		"other scope":        googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(map[string]any{"scope": "https://www.googleapis.com/auth/devstorage.read_only"}))),
		"no iss":             googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(map[string]any{"iss": nil}))),
		"expired":            googleTokenForm(googleTokenAssertion(t, rs256, googleTokenClaims(map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}))),
		"two parts":          googleTokenForm(strings.Join(strings.Split(good, ".")[:2], ".")),
		"not base64url":      googleTokenForm("a+b.c/d.e=f"),
		"no assertion":       {"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}},
	} {
		status, out := googleTokenPost(t, fv, form)
		desc, _ := out["error_description"].(string)
		if status != 400 || out["error"] != "invalid_grant" || desc == "" || out["access_token"] != nil {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}
}
