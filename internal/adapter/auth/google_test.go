// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// googleTestRSA is the RSA key every test service account signs with, made once per run.
var googleTestRSA = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

const googleTestEmail = "bobr-test@demo-proj.iam.gserviceaccount.com"

// googleTestPEM is the test RSA key in PEM, PKCS#8.
func googleTestPEM(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(googleTestRSA())
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// googleTestKey is a pretty-printed service-account key, as Google hands it out, with change applied: a nil
// value drops the field.
func googleTestKey(t *testing.T, change map[string]any) []byte {
	t.Helper()
	k := map[string]any{
		"type": "service_account", "project_id": "demo-proj", "private_key_id": "kid-1", "private_key": googleTestPEM(t),
		"client_email": googleTestEmail, "client_id": "1234567890", "auth_uri": "https://accounts.google.com/o/oauth2/auth",
		"token_uri": "https://oauth2.googleapis.com/token", "universe_domain": "googleapis.com",
	}
	for name, v := range change {
		if v == nil {
			delete(k, name)
		} else {
			k[name] = v
		}
	}
	b, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

// googleTestEndpoint is a token endpoint on 127.0.0.1 that logs each form it gets.
type googleTestEndpoint struct {
	URL string
	mu  sync.Mutex
	got []url.Values
}

// forms returns the forms received so far.
func (e *googleTestEndpoint) forms() []url.Values {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.got)
}

// googleTestStart starts a token endpoint. answer writes the answer to the n-th request (from 1); nil answers
// googleTestGrant.
func googleTestStart(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, form url.Values, n int)) *googleTestEndpoint {
	t.Helper()
	if answer == nil {
		answer = googleTestGrant(3600)
	}
	e := &googleTestEndpoint{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		e.mu.Lock()
		e.got = append(e.got, form)
		n := len(e.got)
		e.mu.Unlock()
		answer(w, r, form, n)
	}))
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	return e
}

// googleTestGrant checks a JWT-bearer form as Google does (without the signature) and answers the token
// "ya29.t<n>", valid for expiresIn seconds (0 sends no expires_in); a failed check answers 400 invalid_grant.
func googleTestGrant(expiresIn int) func(w http.ResponseWriter, r *http.Request, form url.Values, n int) {
	return func(w http.ResponseWriter, r *http.Request, form url.Values, n int) {
		if problem := googleTestCheckForm(form); problem != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": problem})
			return
		}
		out := map[string]any{"access_token": fmt.Sprintf("ya29.t%d", n), "token_type": "Bearer"}
		if expiresIn > 0 {
			out["expires_in"] = expiresIn
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

// googleTestAssertion is a decoded assertion.
type googleTestAssertion struct {
	Header map[string]any
	Claims map[string]any
}

func googleTestDecode(assertion string) (googleTestAssertion, error) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return googleTestAssertion{}, errors.New("not three parts")
	}
	var a googleTestAssertion
	for i, into := range []*map[string]any{&a.Header, &a.Claims} {
		raw, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil {
			return googleTestAssertion{}, err
		}
		if err := json.Unmarshal(raw, into); err != nil {
			return googleTestAssertion{}, err
		}
	}
	return a, nil
}

// googleTestCheckForm returns what is wrong with a token request's form, or "".
func googleTestCheckForm(form url.Values) string {
	if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		return "grant_type"
	}
	a, err := googleTestDecode(form.Get("assertion"))
	if err != nil {
		return "assertion: " + err.Error()
	}
	exp, _ := a.Claims["exp"].(float64)
	scope, _ := a.Claims["scope"].(string)
	switch {
	case a.Header["alg"] != "RS256":
		return "alg"
	case a.Claims["iss"] == "" || a.Claims["iss"] == nil:
		return "iss"
	case !slices.Contains(strings.Fields(scope), googleScope):
		return "scope"
	case int64(exp) <= time.Now().Unix():
		return "exp"
	}
	return ""
}

// googleTestTarget is a target of vendor that signs with the service account key on base.
func googleTestTarget(vendor, base string, key []byte) core.Target {
	return core.Target{Project: "demo", Vendor: vendor, Adapter: "anthropic", BaseURL: base, APIKey: string(key),
		VendorSpec: core.VendorSpec{Adapter: "anthropic", BaseURL: base, Auth: core.AuthGoogleServiceAccount}}
}

// googleTestSign signs a fresh request for t and returns its headers.
func googleTestSign(ctx context.Context, t core.Target) (http.Header, error) {
	req, err := http.NewRequest("POST", t.BaseURL+"/v1/x", nil)
	if err != nil {
		return nil, err
	}
	err = signGoogle(ctx, http.DefaultClient, req, t)
	return req.Header, err
}

// googleTestJSONEqual reports whether a and b hold the same JSON value.
func googleTestJSONEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return bytes.Equal(xb, yb)
}

func TestGoogleCheckSecret(t *testing.T) {
	base := core.VendorSpec{Adapter: "anthropic", BaseURL: "https://us-east5-aiplatform.googleapis.com", Auth: core.AuthGoogleServiceAccount}
	pemKey := googleTestPEM(t)

	in := googleTestKey(t, nil)
	out, err := checkGoogleSecret(base, in)
	if err != nil {
		t.Fatalf("a valid key: %v", err)
	}
	var want bytes.Buffer
	_ = json.Compact(&want, in)
	if !bytes.Equal(out, want.Bytes()) || !googleTestJSONEqual(t, in, out) {
		t.Errorf("stored %s, want the input compacted", out)
	}
	if bytes.ContainsFunc(out, func(r rune) bool { return r < 0x20 }) {
		t.Errorf("the stored key holds a control character: %q", out)
	}
	if !bytes.Contains(out, []byte(`"universe_domain":"googleapis.com"`)) {
		t.Errorf("an unknown field was dropped: %s", out)
	}

	pkcs1 := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(googleTestRSA())}))
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecDER, _ := x509.MarshalPKCS8PrivateKey(ecKey)
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))
	local := core.VendorSpec{Adapter: "anthropic", BaseURL: "http://127.0.0.1:9935", Auth: core.AuthGoogleServiceAccount}
	withProject := base
	withProject.Project = "other-proj"

	const tokenURIMsg = "token_uri must be https://oauth2.googleapis.com/... or on the vendor's base_url (same scheme, host and port)"
	if googleTokenURIMsg != tokenURIMsg {
		t.Fatalf("googleTokenURIMsg is %q", googleTokenURIMsg)
	}
	for _, tc := range []struct {
		name   string
		spec   core.VendorSpec
		secret []byte
		want   string // "" passes
	}{
		{"array", base, []byte(`[1, 2]`), "the service-account key must be a JSON object"},
		{"string", base, []byte(`"key"`), "the service-account key must be a JSON object"},
		{"null", base, []byte(`null`), "the service-account key must be a JSON object"},
		{"not json", base, []byte(`sk-plain-key`), "the service-account key must be a JSON object"},
		{"trailing data", base, append(googleTestKey(t, nil), '}'), "the service-account key must be a JSON object"},
		{"type user", base, googleTestKey(t, map[string]any{"type": "authorized_user"}), "type must be service_account"},
		{"no type", base, googleTestKey(t, map[string]any{"type": nil}), "type must be service_account"},
		{"no client_email", base, googleTestKey(t, map[string]any{"client_email": nil}), "client_email is required"},
		{"client_email a number", base, googleTestKey(t, map[string]any{"client_email": 7}), "client_email is required"},
		{"no private_key", base, googleTestKey(t, map[string]any{"private_key": nil}), "private_key must be an RSA private key in PEM"},
		{"private_key not pem", base, googleTestKey(t, map[string]any{"private_key": "MIIEvQIBADANBg"}), "private_key must be an RSA private key in PEM"},
		{"private_key EC", base, googleTestKey(t, map[string]any{"private_key": ecPEM}), "private_key must be an RSA private key in PEM"},
		{"private_key broken", base, googleTestKey(t, map[string]any{"private_key": strings.Replace(pemKey, "MII", "XII", 1)}), "private_key must be an RSA private key in PEM"},
		{"private_key PKCS#1", base, googleTestKey(t, map[string]any{"private_key": pkcs1}), ""},
		{"token_uri absent", base, googleTestKey(t, map[string]any{"token_uri": nil}), ""},
		{"token_uri google", base, googleTestKey(t, map[string]any{"token_uri": "https://oauth2.googleapis.com/token"}), ""},
		{"token_uri google 443", base, googleTestKey(t, map[string]any{"token_uri": "https://OAUTH2.googleapis.com:443/token"}), ""},
		{"token_uri elsewhere", base, googleTestKey(t, map[string]any{"token_uri": "https://evil.example/token"}), tokenURIMsg},
		{"token_uri google http", base, googleTestKey(t, map[string]any{"token_uri": "http://oauth2.googleapis.com/token"}), tokenURIMsg},
		{"token_uri google port", base, googleTestKey(t, map[string]any{"token_uri": "https://oauth2.googleapis.com:8443/token"}), tokenURIMsg},
		{"token_uri user info", base, googleTestKey(t, map[string]any{"token_uri": "https://u:p@oauth2.googleapis.com/token"}), tokenURIMsg},
		{"token_uri relative", base, googleTestKey(t, map[string]any{"token_uri": "/token"}), tokenURIMsg},
		{"token_uri a number", base, googleTestKey(t, map[string]any{"token_uri": 5}), tokenURIMsg},
		{"token_uri null", base, googleTestKey(t, map[string]any{"token_uri": json.RawMessage("null")}), tokenURIMsg},
		{"token_uri an object", base, googleTestKey(t, map[string]any{"token_uri": map[string]string{"u": "x"}}), tokenURIMsg},
		{"token_uri on base", local, googleTestKey(t, map[string]any{"token_uri": "http://127.0.0.1:9935/token"}), ""},
		{"token_uri other port", local, googleTestKey(t, map[string]any{"token_uri": "http://127.0.0.1:9901/token"}), tokenURIMsg},
		{"token_uri other scheme", local, googleTestKey(t, map[string]any{"token_uri": "https://127.0.0.1:9935/token"}), tokenURIMsg},
		{"token_uri on base default port", core.VendorSpec{BaseURL: "https://Vertex.Example.com"}, googleTestKey(t, map[string]any{"token_uri": "https://vertex.example.com:443/token"}), ""},
		{"no project", base, googleTestKey(t, map[string]any{"project_id": nil}), "project_id is required when the vendor sets no project"},
		{"no project_id but a vendor project", withProject, googleTestKey(t, map[string]any{"project_id": nil}), ""},
	} {
		out, err := checkGoogleSecret(tc.spec, tc.secret)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			} else if !googleTestJSONEqual(t, tc.secret, out) {
				t.Errorf("%s: stored %s", tc.name, out)
			}
			continue
		}
		if err == nil || err.Error() != tc.want || !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: err %v, want %q wrapping ErrInvalid", tc.name, err, tc.want)
			continue
		}
		if out != nil {
			t.Errorf("%s: a refused key returned %q", tc.name, out)
		}
		body := strings.Join(strings.Split(pemKey, "\n")[1:3], "")
		for _, secret := range []string{"PRIVATE KEY", body[:16], googleTestEmail, "kid-1"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: the message %q holds part of the secret", tc.name, err)
			}
		}
	}
}

func TestGoogleSignerExchangesOnce(t *testing.T) {
	ep := googleTestStart(t, nil)
	key := googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"})
	target := googleTestTarget("google-once", ep.URL, key)
	for i := range 2 {
		h, err := googleTestSign(context.Background(), target)
		if err != nil {
			t.Fatalf("sign %d: %v", i, err)
		}
		if len(h) != 1 || h.Get("Authorization") != "Bearer ya29.t1" {
			t.Fatalf("sign %d: headers %v", i, h)
		}
	}
	forms := ep.forms()
	if len(forms) != 1 {
		t.Fatalf("%d token requests, want 1", len(forms))
	}
	if g := forms[0].Get("grant_type"); g != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Errorf("grant_type %q", g)
	}
	a, err := googleTestDecode(forms[0].Get("assertion"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Header["alg"] != "RS256" || a.Header["kid"] != "kid-1" {
		t.Errorf("assertion header %v", a.Header)
	}
	if a.Claims["iss"] != googleTestEmail || a.Claims["scope"] != googleScope || a.Claims["aud"] != ep.URL+"/token" {
		t.Errorf("assertion claims %v", a.Claims)
	}
}

func TestGoogleSignerRefreshesBeforeExpiry(t *testing.T) {
	t.Cleanup(func() { googleNow = time.Now })
	ep := googleTestStart(t, nil)
	target := googleTestTarget("google-expiry", ep.URL, googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"}))
	sign := func(ahead time.Duration, wantToken string, wantRequests int) {
		t.Helper()
		googleNow = func() time.Time { return time.Now().Add(ahead) }
		h, err := googleTestSign(context.Background(), target)
		if err != nil {
			t.Fatal(err)
		}
		if got := h.Get("Authorization"); got != "Bearer "+wantToken {
			t.Errorf("%v ahead: Authorization %q, want Bearer %s", ahead, got, wantToken)
		}
		if n := len(ep.forms()); n != wantRequests {
			t.Errorf("%v ahead: %d token requests, want %d", ahead, n, wantRequests)
		}
	}
	sign(0, "ya29.t1", 1)
	sign(54*time.Minute, "ya29.t1", 1)
	sign(56*time.Minute, "ya29.t2", 2)
	sign(0, "ya29.t2", 2) // the new token is kept

	// A token is kept at most an hour, whatever expires_in says: refreshed 55 minutes on.
	ep3 := googleTestStart(t, googleTestGrant(10*365*24*3600))
	googleNow = time.Now
	t3 := googleTestTarget("google-ten-years", ep3.URL, googleTestKey(t, map[string]any{"token_uri": ep3.URL + "/token"}))
	for _, step := range []struct {
		ahead time.Duration
		want  int
	}{{0, 1}, {54 * time.Minute, 1}, {56 * time.Minute, 2}} {
		googleNow = func() time.Time { return time.Now().Add(step.ahead) }
		if _, err := googleTestSign(context.Background(), t3); err != nil {
			t.Fatal(err)
		}
		if n := len(ep3.forms()); n != step.want {
			t.Errorf("expires_in ten years, %v ahead: %d token requests, want %d", step.ahead, n, step.want)
		}
	}
	// An expires_in that overflows a time.Duration is kept an hour too, not dropped.
	ep4 := googleTestStart(t, googleTestGrant(10_000_000_000))
	googleNow = time.Now
	t4 := googleTestTarget("google-overflow", ep4.URL, googleTestKey(t, map[string]any{"token_uri": ep4.URL + "/token"}))
	for range 2 {
		if _, err := googleTestSign(context.Background(), t4); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(ep4.forms()); n != 1 {
		t.Errorf("expires_in 1e10: %d token requests, want 1", n)
	}

	// A token with no expiry is never kept.
	ep2 := googleTestStart(t, googleTestGrant(0))
	googleNow = time.Now
	t2 := googleTestTarget("google-no-expiry", ep2.URL, googleTestKey(t, map[string]any{"token_uri": ep2.URL + "/token"}))
	for i := range 2 {
		if _, err := googleTestSign(context.Background(), t2); err != nil {
			t.Fatal(err)
		}
		if n := len(ep2.forms()); n != i+1 {
			t.Errorf("no expiry, sign %d: %d token requests", i, n)
		}
	}
}

func TestGoogleSignerOneRefreshInFlight(t *testing.T) {
	grant := googleTestGrant(3600)
	ep := googleTestStart(t, func(w http.ResponseWriter, r *http.Request, form url.Values, n int) {
		time.Sleep(200 * time.Millisecond)
		grant(w, r, form, n)
	})
	target := googleTestTarget("google-in-flight", ep.URL, googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"}))
	start := make(chan struct{})
	got := make([]string, 20)
	errs := make([]error, 20)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			<-start
			h, err := googleTestSign(context.Background(), target)
			got[i], errs[i] = h.Get("Authorization"), err
		})
	}
	close(start)
	wg.Wait()
	for i := range 20 {
		if errs[i] != nil || got[i] != "Bearer ya29.t1" {
			t.Errorf("caller %d: %q, %v", i, got[i], errs[i])
		}
	}
	if n := len(ep.forms()); n != 1 {
		t.Errorf("%d token requests, want 1", n)
	}
}

func TestGoogleSignerNewSecretNewToken(t *testing.T) {
	ep := googleTestStart(t, nil)
	keyA := googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"})
	keyB := googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token", "client_email": "other@demo-proj.iam.gserviceaccount.com", "private_key_id": "kid-2"})
	for i, step := range []struct {
		key   []byte
		token string
	}{{keyA, "ya29.t1"}, {keyA, "ya29.t1"}, {keyB, "ya29.t2"}, {keyB, "ya29.t2"}, {keyA, "ya29.t3"}} {
		h, err := googleTestSign(context.Background(), googleTestTarget("google-rotate", ep.URL, step.key))
		if err != nil {
			t.Fatal(err)
		}
		if got := h.Get("Authorization"); got != "Bearer "+step.token {
			t.Errorf("step %d: Authorization %q, want Bearer %s", i, got, step.token)
		}
	}
	if n := len(ep.forms()); n != 3 {
		t.Errorf("%d token requests, want 3", n)
	}
	a, _ := googleTestDecode(ep.forms()[1].Get("assertion"))
	if a.Claims["iss"] != "other@demo-proj.iam.gserviceaccount.com" {
		t.Errorf("the second exchange signed as %v", a.Claims["iss"])
	}
	// Storing the entry of a new secret dropped the vendor's other entries.
	googleCache.mu.Lock()
	entries := 0
	for k := range googleCache.m {
		if k.slot.vendor == "google-rotate" {
			entries++
		}
	}
	googleCache.mu.Unlock()
	if entries != 1 {
		t.Errorf("vendor google-rotate has %d cache entries, want 1", entries)
	}

	// Another project with the same vendor name keeps its own token.
	other := googleTestTarget("google-rotate", ep.URL, keyB)
	other.Project = "other"
	if h, err := googleTestSign(context.Background(), other); err != nil || h.Get("Authorization") != "Bearer ya29.t4" {
		t.Errorf("other project: %v, %v", h, err)
	}
	if h, err := googleTestSign(context.Background(), googleTestTarget("google-rotate", ep.URL, keyA)); err != nil || h.Get("Authorization") != "Bearer ya29.t3" {
		t.Errorf("project demo after project other: %v, %v", h, err)
	}
}

// TestGoogleCacheDropsIdleEntries: making an entry drops every entry unused for googleIdle (a deleted vendor's,
// say), parsed key and all, and keeps the ones in use.
func TestGoogleCacheDropsIdleEntries(t *testing.T) {
	t.Cleanup(func() { googleNow = time.Now })
	ep := googleTestStart(t, nil)
	key := googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"})
	entries := func(vendor string) int {
		googleCache.mu.Lock()
		defer googleCache.mu.Unlock()
		n := 0
		for k := range googleCache.m {
			if k.slot.vendor == vendor {
				n++
			}
		}
		return n
	}
	sign := func(ahead time.Duration, vendor string) {
		t.Helper()
		googleNow = func() time.Time { return time.Now().Add(ahead) }
		if _, err := googleTestSign(context.Background(), googleTestTarget(vendor, ep.URL, key)); err != nil {
			t.Fatal(err)
		}
	}
	sign(0, "google-idle-gone")
	sign(0, "google-idle-kept")
	sign(googleIdle-time.Minute, "google-idle-kept") // used again: not idle
	sign(googleIdle+time.Minute, "google-idle-new")  // a new entry sweeps
	if n := entries("google-idle-gone"); n != 0 {
		t.Errorf("the idle vendor has %d cache entries, want 0", n)
	}
	if entries("google-idle-kept") != 1 || entries("google-idle-new") != 1 {
		t.Errorf("entries in use were dropped: kept %d, new %d", entries("google-idle-kept"), entries("google-idle-new"))
	}
}

func TestGoogleSignerErrors(t *testing.T) {
	answer := func(status int, body string) func(http.ResponseWriter, *http.Request, url.Values, int) {
		return func(w http.ResponseWriter, _ *http.Request, form url.Values, _ int) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, strings.ReplaceAll(body, "ASSERTION", form.Get("assertion")))
		}
	}
	check := func(name string, ep *googleTestEndpoint, err error, kind core.ErrorKind, msg string) {
		t.Helper()
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != kind || msg != "" && ve.Message != msg {
			t.Errorf("%s: err %v, want %s %q", name, err, kind, msg)
			return
		}
		leaks := []string{"PRIVATE KEY", "ya29."}
		if ep != nil {
			for _, f := range ep.forms() {
				leaks = append(leaks, f.Get("assertion"))
			}
		}
		for _, s := range leaks {
			if s != "" && strings.Contains(err.Error(), s) {
				t.Errorf("%s: the error %q holds %.20s", name, err, s)
			}
		}
	}
	for _, tc := range []struct {
		name, body string
		status     int
		kind       core.ErrorKind
		msg        string
	}{
		{"400", `{"error":"invalid_grant","error_description":"bad ASSERTION"}`, 400, core.ErrAuth, "the token exchange was refused: invalid_grant"},
		{"401", `{"error":"unauthorized_client"}`, 401, core.ErrAuth, "the token exchange was refused: unauthorized_client"},
		{"403", `{"error":"access_denied"}`, 403, core.ErrAuth, "the token exchange was refused: access_denied"},
		{"400 odd code", `{"error":"ya29.leak ASSERTION"}`, 400, core.ErrAuth, "the token exchange was refused: unknown"},
		{"429", `{"error":"rate_limit_exceeded"}`, 429, core.ErrRateLimit, ""},
		{"503", `{"error":"backend_error"}`, 503, core.ErrServer, "the token exchange failed"},
		{"200 with no token", `{"token_type":"Bearer","expires_in":3600}`, 200, core.ErrServer, "the token exchange failed"},
		{"200 not json", `ya29.half ASSERTION`, 200, core.ErrServer, "the token exchange failed"},
		{"200 token over 8 KiB", `{"access_token":"ya29.` + strings.Repeat("a", 8<<10) + `","expires_in":3600}`, 200, core.ErrServer, "the token exchange failed"},
		{"200 token with a newline", `{"access_token":"ya29.a\nX-Evil: 1","expires_in":3600}`, 200, core.ErrServer, "the token exchange failed"},
		{"200 token not ASCII", `{"access_token":"ya29.é","expires_in":3600}`, 200, core.ErrServer, "the token exchange failed"},
	} {
		ep := googleTestStart(t, answer(tc.status, tc.body))
		target := googleTestTarget("google-err-"+tc.name, ep.URL, googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"}))
		_, err := googleTestSign(context.Background(), target)
		check(tc.name, ep, err, tc.kind, tc.msg)
		// The status is the token endpoint's, not the vendor's: the error carries none.
		var ve *core.VendorError
		if errors.As(err, &ve) && ve.HTTPStatus != 0 {
			t.Errorf("%s: HTTPStatus %d, want 0", tc.name, ve.HTTPStatus)
		}
		// A failed exchange is tried again by the next caller.
		_, _ = googleTestSign(context.Background(), target)
		if n := len(ep.forms()); n != 2 {
			t.Errorf("%s: %d token requests after two failed signs, want 2", tc.name, n)
		}
	}

	// A closed endpoint.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	_, err := googleTestSign(context.Background(), googleTestTarget("google-err-closed", closed.URL, googleTestKey(t, map[string]any{"token_uri": closed.URL + "/token"})))
	check("closed", nil, err, core.ErrServer, "the token exchange failed")

	// A caller whose context ends while another holds the slot gives up with its context's error.
	started, release := make(chan struct{}), make(chan struct{})
	grant := googleTestGrant(3600)
	ep := googleTestStart(t, func(w http.ResponseWriter, r *http.Request, form url.Values, n int) {
		close(started)
		<-release
		grant(w, r, form, n)
	})
	target := googleTestTarget("google-err-slot", ep.URL, googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"}))
	first := make(chan error, 1)
	go func() {
		_, err := googleTestSign(context.Background(), target)
		first <- err
	}()
	<-started
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = googleTestSign(canceled, target)
	check("canceled while the slot is held", ep, err, core.ErrCanceled, "")
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	_, err = googleTestSign(expired, target)
	check("deadline while the slot is held", ep, err, core.ErrTimeout, "")
	close(release)
	if err := <-first; err != nil {
		t.Errorf("the caller holding the slot: %v", err)
	}

	// The deadline reaches the exchange itself: a token endpoint that hangs is a timeout.
	hang := googleTestStart(t, func(w http.ResponseWriter, r *http.Request, _ url.Values, _ int) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	})
	ctx, cancel3 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel3()
	began := time.Now()
	_, err = googleTestSign(ctx, googleTestTarget("google-err-hang", hang.URL, googleTestKey(t, map[string]any{"token_uri": hang.URL + "/token"})))
	check("hanging endpoint", hang, err, core.ErrTimeout, "")
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("the hanging exchange took %v", d)
	}

	// A token_uri the vendor's base_url no longer allows: no exchange.
	moved := googleTestStart(t, nil)
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	_, err = googleTestSign(context.Background(), googleTestTarget("google-err-moved", other.URL, googleTestKey(t, map[string]any{"token_uri": moved.URL + "/token"})))
	check("token_uri on another port", moved, err, core.ErrServer, "bobr: the service account's token_uri is not allowed for this vendor's base_url")
	if n := len(moved.forms()); n != 0 {
		t.Errorf("token_uri on another port: %d token requests", n)
	}

	// A secret that is not a service-account key.
	for _, secret := range []string{"", "sk-plain", `{"type":"service_account"}`} {
		_, err = googleTestSign(context.Background(), googleTestTarget("google-err-secret", moved.URL, []byte(secret)))
		check("secret "+secret, nil, err, core.ErrServer, "bobr: the vendor's secret is not a service-account key")
	}
}

func TestGoogleRegistered(t *testing.T) {
	if !core.KnownAuth("google_service_account") {
		t.Fatal("google_service_account is not a known auth mode")
	}
	spec := core.VendorSpec{Adapter: "anthropic", BaseURL: "https://us-east5-aiplatform.googleapis.com", Auth: core.AuthGoogleServiceAccount}
	if _, err := core.CheckSecret(spec, googleTestKey(t, map[string]any{"type": "user"})); err == nil || err.Error() != "type must be service_account" || !errors.Is(err, core.ErrInvalid) {
		t.Errorf("CheckSecret of a bad key: %v", err)
	}
	in := googleTestKey(t, nil)
	if out, err := core.CheckSecret(spec, in); err != nil || bytes.Contains(out, []byte("\n  ")) || !googleTestJSONEqual(t, in, out) {
		t.Errorf("CheckSecret of a good key: %q, %v", out, err)
	}

	// Apply signs with the mode.
	ep := googleTestStart(t, nil)
	target := googleTestTarget("google-apply", ep.URL, googleTestKey(t, map[string]any{"token_uri": ep.URL + "/token"}))
	req, _ := http.NewRequest("POST", ep.URL+"/v1/x", nil)
	if err := Apply(context.Background(), http.DefaultClient, req, target); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer ya29.t1" {
		t.Errorf("Apply: Authorization %q", got)
	}
}
