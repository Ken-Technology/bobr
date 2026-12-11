// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package signin

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/signin/fakeidp"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClock() *fakeClock { return &fakeClock{t: time.Now().UTC().Truncate(time.Second)} }

func masterKey() []byte {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return k
}

func newOIDC(t *testing.T, issuer string, clock core.Clock, key []byte) *OIDC {
	t.Helper()
	o, err := New(Config{Issuer: issuer, ClientID: "client-1", ClientSecret: "secret-1",
		PublicURL: "https://bobr.example.test/", MasterKey: key, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestNew(t *testing.T) {
	good := Config{Issuer: "https://id.example.test", ClientID: "c", PublicURL: "https://bobr.example.test", MasterKey: masterKey()}
	if _, err := New(good); err != nil {
		t.Fatalf("good config: %v", err)
	}
	for name, change := range map[string]func(*Config){
		"no issuer":     func(c *Config) { c.Issuer = "" },
		"no client id":  func(c *Config) { c.ClientID = "" },
		"no public URL": func(c *Config) { c.PublicURL = "" },
		"short key":     func(c *Config) { c.MasterKey = c.MasterKey[:16] },
	} {
		c := good
		change(&c)
		if _, err := New(c); err == nil {
			t.Errorf("%s: New accepted it", name)
		}
	}
}

func TestURLsAndAllowed(t *testing.T) {
	o, err := New(Config{Issuer: "https://id.example.test", ClientID: "c", PublicURL: "https://bobr.example.test/app/",
		AllowedDomains: []string{"Example.com"}, MasterKey: masterKey()})
	if err != nil {
		t.Fatal(err)
	}
	if got := o.AppURL(); got != "https://bobr.example.test/app/" {
		t.Errorf("AppURL = %q", got)
	}
	if got := o.redirectURI(); got != "https://bobr.example.test/app/auth/callback" {
		t.Errorf("redirectURI = %q", got)
	}
	for email, want := range map[string]bool{"ana@example.com": true, "ana@EXAMPLE.com": true,
		"ana@other.test": false, "ana@sub.example.com": false, "example.com": false, "ana@": false} {
		if got := o.Allowed(email); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", email, got, want)
		}
	}
	anyDomain := newOIDC(t, "https://id.example.test", nil, masterKey())
	if !anyDomain.Allowed("ana@other.test") {
		t.Error("with no allowed domains, every domain is allowed")
	}
}

func TestMemberRole(t *testing.T) {
	members := map[string]core.Role4Key{"ana@example.com": core.RoleChange, "@example.com": core.RoleRead}
	for _, tc := range []struct {
		email string
		role  core.Role4Key
		ok    bool
	}{
		{"ana@example.com", core.RoleChange, true}, // its own entry wins over the domain's
		{"bob@example.com", core.RoleRead, true},   // the domain entry alone
		{"eve@other.test", "", false},              // another domain
		{"ANA@Example.COM", core.RoleChange, true}, // compared lowercase
		{"BOB@EXAMPLE.COM", core.RoleRead, true},
		{"example.com", "", false},
		{"", "", false},
	} {
		role, ok := MemberRole(members, tc.email)
		if role != tc.role || ok != tc.ok {
			t.Errorf("MemberRole(%q) = %q, %v; want %q, %v", tc.email, role, ok, tc.role, tc.ok)
		}
	}
}

func TestCookies(t *testing.T) {
	clock := newClock()
	key := masterKey()
	o := newOIDC(t, "https://id.example.test", clock, key)
	id := Identity{Email: "ana@example.com", Subject: "sub-1"}

	c := o.NewSession("demo", id)
	if c.Name != SessionCookie || c.Path != "/" || c.MaxAge != 43200 || !c.HttpOnly || !c.Secure ||
		c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie: %+v", c)
	}
	if strings.Contains(c.Value, "ana") || strings.Contains(c.Value, "demo") || strings.ContainsAny(c.Value, "+/=") {
		t.Fatalf("the session value is readable or not base64url: %q", c.Value)
	}

	t.Run("round trip", func(t *testing.T) {
		s, err := o.OpenSession(c.Value)
		if err != nil || s.Project != "demo" || s.Email != "ana@example.com" || s.Subject != "sub-1" ||
			!s.Expires.Equal(clock.Now().Add(SessionTTL)) {
			t.Fatalf("OpenSession = %+v, %v", s, err)
		}
	})
	t.Run("a state is not a session", func(t *testing.T) {
		st, err := o.newState(statePayload{State: "s", Nonce: "n", Verifier: "v", Exp: clock.Now().Add(StateTTL).Unix()})
		if err != nil {
			t.Fatal(err)
		}
		if st.Name != StateCookie || st.Path != "/auth/" || st.MaxAge != 600 || !st.HttpOnly || !st.Secure ||
			st.SameSite != http.SameSiteLaxMode {
			t.Fatalf("state cookie: %+v", st)
		}
		if _, err := o.openState(st.Value); err != nil {
			t.Fatalf("the state does not open as a state: %v", err)
		}
		if _, err := o.OpenSession(st.Value); err == nil {
			t.Fatal("a state value opened as a session")
		}
		if _, err := o.openState(c.Value); err == nil {
			t.Fatal("a session value opened as a state")
		}
	})
	t.Run("one byte changed", func(t *testing.T) {
		raw, err := base64.RawURLEncoding.DecodeString(c.Value)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{0, 5, len(raw) / 2, len(raw) - 1} {
			changed := append([]byte(nil), raw...)
			changed[i] ^= 0x01
			if _, err := o.OpenSession(base64.RawURLEncoding.EncodeToString(changed)); err == nil {
				t.Fatalf("a value with byte %d changed opened", i)
			}
		}
	})
	t.Run("another master key", func(t *testing.T) {
		other := newOIDC(t, "https://id.example.test", clock, masterKey())
		if _, err := other.OpenSession(c.Value); err == nil {
			t.Fatal("a session sealed with another master key opened")
		}
	})
	t.Run("not base64url", func(t *testing.T) {
		for _, v := range []string{"", "not base64!", strings.Repeat("A", maxCookieValue+1)} {
			if _, err := o.OpenSession(v); err == nil {
				t.Fatalf("OpenSession(%.20q) opened", v)
			}
		}
	})
	t.Run("clear", func(t *testing.T) {
		for _, cl := range []*http.Cookie{o.ClearSession(), o.ClearState(), (*OIDC)(nil).ClearSession()} {
			if cl.Value != "" || cl.MaxAge >= 0 || !cl.HttpOnly || !cl.Secure {
				t.Fatalf("clearing cookie: %+v", cl)
			}
		}
		if s := o.ClearSession().String(); !strings.Contains(s, "Max-Age=0") || !strings.Contains(s, "SameSite=Strict") {
			t.Fatalf("ClearSession: %s", s)
		}
		if s := o.ClearState().String(); !strings.Contains(s, "Path=/auth/") || !strings.Contains(s, "SameSite=Lax") {
			t.Fatalf("ClearState: %s", s)
		}
	})
	t.Run("expired", func(t *testing.T) {
		st, _ := o.newState(statePayload{State: "s", Nonce: "n", Verifier: "v", Exp: clock.Now().Add(StateTTL).Unix()})
		clock.Add(StateTTL + time.Second)
		if _, err := o.openState(st.Value); err == nil {
			t.Fatal("a state past StateTTL opened")
		}
		clock.Add(SessionTTL - StateTTL - time.Second - time.Second)
		if _, err := o.OpenSession(c.Value); err != nil {
			t.Fatalf("a session one second before SessionTTL: %v", err)
		}
		clock.Add(2 * time.Second)
		if _, err := o.OpenSession(c.Value); err == nil {
			t.Fatal("a session one second past SessionTTL opened")
		}
	})
}

// kidOf returns the kid in a token's header.
func kidOf(t *testing.T, raw string) string {
	t.Helper()
	tok, _, err := jwt.NewParser().ParseUnverified(raw, jwt.MapClaims{})
	if err != nil {
		t.Fatal(err)
	}
	kid, _ := tok.Header["kid"].(string)
	return kid
}

func TestVerifyIDToken(t *testing.T) {
	idp := fakeidp.Start(t, "client-1", "secret-1")
	clock := newClock()
	o := newOIDC(t, idp.URL, clock, masterKey())
	ctx := context.Background()
	now := clock.Now()
	claims := func(change func(map[string]any)) map[string]any {
		c := map[string]any{"iss": idp.URL, "aud": "client-1", "sub": "sub-1", "email": "Ana@Example.com",
			"email_verified": true, "nonce": "n-1", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
		if change != nil {
			change(c)
		}
		return c
	}
	kid := kidOf(t, idp.Sign(claims(nil)))
	otherRSA, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		raw  string
		ok   bool
	}{
		{"good", idp.Sign(claims(nil)), true},
		{"email_verified the string true", idp.Sign(claims(func(c map[string]any) { c["email_verified"] = "true" })), true},
		{"aud a one-element array", idp.Sign(claims(func(c map[string]any) { c["aud"] = []string{"client-1"} })), true},
		{"azp the client", idp.Sign(claims(func(c map[string]any) { c["azp"] = "client-1" })), true},
		{"exp 1 minute ago, within the leeway", idp.Sign(claims(func(c map[string]any) { c["exp"] = now.Add(-time.Minute).Unix() })), true},

		{"wrong iss", idp.Sign(claims(func(c map[string]any) { c["iss"] = "https://other.example.test" })), false},
		{"iss with a trailing slash", idp.Sign(claims(func(c map[string]any) { c["iss"] = idp.URL + "/" })), false},
		{"no iss", idp.Sign(claims(func(c map[string]any) { delete(c, "iss") })), false},
		{"aud another client", idp.Sign(claims(func(c map[string]any) { c["aud"] = "client-2" })), false},
		{"aud the client and another", idp.Sign(claims(func(c map[string]any) { c["aud"] = []string{"client-1", "other"} })), false},
		{"azp another client", idp.Sign(claims(func(c map[string]any) { c["azp"] = "client-2" })), false},
		{"exp 3 minutes ago", idp.Sign(claims(func(c map[string]any) { c["exp"] = now.Add(-3 * time.Minute).Unix() })), false},
		{"iat 3 minutes ahead", idp.Sign(claims(func(c map[string]any) { c["iat"] = now.Add(3 * time.Minute).Unix() })), false},
		{"no exp", idp.Sign(claims(func(c map[string]any) { delete(c, "exp") })), false},
		{"wrong nonce", idp.Sign(claims(func(c map[string]any) { c["nonce"] = "n-2" })), false},
		{"no nonce", idp.Sign(claims(func(c map[string]any) { delete(c, "nonce") })), false},
		{"email_verified false", idp.Sign(claims(func(c map[string]any) { c["email_verified"] = false })), false},
		{"email_verified the string false", idp.Sign(claims(func(c map[string]any) { c["email_verified"] = "false" })), false},
		{"no email_verified", idp.Sign(claims(func(c map[string]any) { delete(c, "email_verified") })), false},
		{"no email", idp.Sign(claims(func(c map[string]any) { delete(c, "email") })), false},
		{"an email with no domain", idp.Sign(claims(func(c map[string]any) { c["email"] = "ana" })), false},
		{"alg HS256 with the client secret", idp.SignWith(jwt.SigningMethodHS256, []byte("secret-1"), kid, claims(nil)), false},
		{"alg none", idp.SignWith(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, kid, claims(nil)), false},
		{"alg ES256", idp.SignWith(jwt.SigningMethodES256, ec, kid, claims(nil)), false},
		{"signed by another key under the kid", idp.SignWith(jwt.SigningMethodRS256, otherRSA, kid, claims(nil)), false},
		{"a kid the key set does not have", idp.SignWith(jwt.SigningMethodRS256, otherRSA, "kid-unknown", claims(nil)), false},
		{"not a token", "abc.def.ghi", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := o.verify(ctx, tc.raw, "n-1")
			if tc.ok != (err == nil) {
				t.Fatalf("verify: %+v, %v; want ok %v", id, err, tc.ok)
			}
			if tc.ok && (id.Email != "ana@example.com" || id.Subject != "sub-1") {
				t.Fatalf("identity: %+v", id)
			}
		})
	}
	if _, err := o.verify(ctx, idp.Sign(claims(func(c map[string]any) { c["nonce"] = "" })), ""); err == nil {
		t.Fatal("an empty nonce on both sides verified")
	}

	t.Run("key rotation", func(t *testing.T) {
		before := idp.KeySetFetches()
		if before != 1 {
			t.Fatalf("key set fetches before rotation: %d, want 1", before)
		}
		clock.Add(61 * time.Second)
		idp.RotateKey()
		if _, err := o.verify(ctx, idp.Sign(claims(nil)), "n-1"); err != nil {
			t.Fatalf("a token under the new key: %v", err)
		}
		if got := idp.KeySetFetches(); got != before+1 {
			t.Fatalf("key set fetches after rotation: %d, want %d", got, before+1)
		}
		// A second unknown kid within a minute does not fetch again.
		clock.Add(30 * time.Second)
		if _, err := o.verify(ctx, idp.SignWith(jwt.SigningMethodRS256, otherRSA, "kid-other", claims(nil)), "n-1"); err == nil {
			t.Fatal("an unknown kid verified")
		}
		if got := idp.KeySetFetches(); got != before+1 {
			t.Fatalf("key set fetches after a second unknown kid: %d, want %d", got, before+1)
		}
	})

	t.Run("google issuer", func(t *testing.T) {
		if !issuerOK(googleIssuer, "accounts.google.com") || !issuerOK(googleIssuer, googleIssuer) {
			t.Fatal("Google's two issuer spellings")
		}
		if issuerOK("https://id.example.test", "id.example.test") || issuerOK(googleIssuer, "https://accounts.google.com/") {
			t.Fatal("only Google's issuer has a second spelling")
		}
		// A full verify, with the discovery document held so nothing leaves the machine.
		g := newOIDC(t, googleIssuer, clock, masterKey())
		g.disc, g.discAt = &discovery{Issuer: googleIssuer, JWKSURI: idp.URL + "/jwks"}, clock.Now()
		for _, iss := range []string{"accounts.google.com", googleIssuer} {
			if _, err := g.verify(ctx, idp.Sign(claims(func(c map[string]any) { c["iss"] = iss })), "n-1"); err != nil {
				t.Fatalf("iss %q: %v", iss, err)
			}
		}
		if _, err := g.verify(ctx, idp.Sign(claims(nil)), "n-1"); err == nil {
			t.Fatal("another iss verified under Google's issuer")
		}
	})
}

// keySetServer serves a key set of one RSA key under kid k1. Each fetch waits delay first; while fail is
// set, it answers 500.
type keySetServer struct {
	*httptest.Server
	key     *rsa.PrivateKey
	delay   time.Duration
	fail    atomic.Bool
	fetches atomic.Int32
}

func startKeySet(t *testing.T, delay time.Duration) *keySetServer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	body := `{"keys":[{"kty":"RSA","use":"sig","kid":"k1","n":"` + b64(k.N.Bytes()) + `","e":"` + b64(big.NewInt(int64(k.E)).Bytes()) + `"}]}`
	ks := &keySetServer{key: k, delay: delay}
	ks.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ks.fetches.Add(1)
		time.Sleep(ks.delay)
		if ks.fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ks.Close)
	return ks
}

// keySetOIDC is sign-in on the key set ks, with the discovery document held so nothing else is fetched.
func keySetOIDC(t *testing.T, ks *keySetServer, clock *fakeClock) *OIDC {
	t.Helper()
	o := newOIDC(t, "https://id.example.test", clock, masterKey())
	o.disc, o.discAt = &discovery{Issuer: "https://id.example.test", JWKSURI: ks.URL + "/jwks"}, clock.Now()
	return o
}

func TestKeySetFetch(t *testing.T) {
	ctx := context.Background()
	same := func(k *rsa.PublicKey, ks *keySetServer) bool { return k != nil && k.N.Cmp(ks.key.N) == 0 }

	t.Run("two sign-ins at once", func(t *testing.T) {
		ks := startKeySet(t, 200*time.Millisecond)
		o := keySetOIDC(t, ks, newClock())
		var wg sync.WaitGroup
		errs := make([]error, 2)
		keys := make([]*rsa.PublicKey, 2)
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				keys[i], errs[i] = o.key(ctx, "k1")
			}()
		}
		wg.Wait()
		for i := range 2 {
			if errs[i] != nil || !same(keys[i], ks) {
				t.Fatalf("sign-in %d: %v", i, errs[i])
			}
		}
		if n := ks.fetches.Load(); n != 1 {
			t.Fatalf("%d key set fetches, want 1", n)
		}
	})

	t.Run("a failed first fetch is tried again", func(t *testing.T) {
		ks := startKeySet(t, 0)
		o := keySetOIDC(t, ks, newClock())
		ks.fail.Store(true)
		if _, err := o.key(ctx, "k1"); err == nil {
			t.Fatal("a key from a key set that answered 500")
		}
		ks.fail.Store(false)
		if k, err := o.key(ctx, "k1"); err != nil || !same(k, ks) {
			t.Fatalf("the next sign-in, at once: %v", err)
		}
		if n := ks.fetches.Load(); n != 2 {
			t.Fatalf("%d key set fetches, want 2", n)
		}
	})

	t.Run("a held key outlives a failed hourly refetch", func(t *testing.T) {
		ks := startKeySet(t, 0)
		clock := newClock()
		o := keySetOIDC(t, ks, clock)
		if _, err := o.key(ctx, "k1"); err != nil {
			t.Fatal(err)
		}
		clock.Add(61 * time.Minute)
		o.mu.Lock()
		o.discAt = clock.Now() // keep the discovery document held
		o.mu.Unlock()
		ks.fail.Store(true)
		for i := range 2 { // the second within the minute: no fetch, the held key
			if k, err := o.key(ctx, "k1"); err != nil || !same(k, ks) {
				t.Fatalf("sign-in %d while the refetch fails: %v", i, err)
			}
		}
		if n := ks.fetches.Load(); n != 2 {
			t.Fatalf("%d key set fetches, want 2", n)
		}
		if _, err := o.key(ctx, "k-other"); err == nil {
			t.Fatal("a kid the held key set does not have verified")
		}
	})
}

func TestJWK(t *testing.T) {
	k2048, _ := rsa.GenerateKey(rand.Reader, 2048)
	k1024, _ := rsa.GenerateKey(rand.Reader, 1024)
	b64 := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	n, e := b64(k2048.N.Bytes()), b64(big.NewInt(int64(k2048.E)).Bytes())
	for _, tc := range []struct {
		name string
		k    jwk
		ok   bool
	}{
		{"good", jwk{Kty: "RSA", Use: "sig", N: n, E: e}, true},
		{"no use", jwk{Kty: "RSA", N: n, E: e}, true},
		{"use enc", jwk{Kty: "RSA", Use: "enc", N: n, E: e}, false},
		{"kty EC", jwk{Kty: "EC", N: n, E: e}, false},
		{"1024 bits", jwk{Kty: "RSA", N: b64(k1024.N.Bytes()), E: e}, false},
		{"e even", jwk{Kty: "RSA", N: n, E: b64([]byte{0x01, 0x00, 0x00})}, false},
		{"e 1", jwk{Kty: "RSA", N: n, E: b64([]byte{0x01})}, false},
		{"e too long", jwk{Kty: "RSA", N: n, E: b64([]byte{1, 0, 0, 0, 1})}, false},
		{"n not base64url", jwk{Kty: "RSA", N: "!!", E: e}, false},
	} {
		pub, err := tc.k.rsa()
		if tc.ok != (err == nil) {
			t.Errorf("%s: %v, want ok %v", tc.name, err, tc.ok)
		}
		if tc.ok && (pub.N.Cmp(k2048.N) != 0 || pub.E != k2048.E) {
			t.Errorf("%s: wrong key", tc.name)
		}
	}
}

// startFlow runs Start and the fake provider's authorization, and returns the callback query and the state cookie's value.
func startFlow(t *testing.T, o *OIDC, idp *fakeidp.IdP, project string) (url.Values, string) {
	t.Helper()
	authURL, state, err := o.Start(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if q.Get("redirect_uri") != "https://bobr.example.test/auth/callback" || q.Get("scope") != "openid email" ||
		q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || q.Get("client_id") != "client-1" ||
		q.Get("response_type") != "code" || q.Get("state") == "" || q.Get("nonce") == "" || q.Get("state") == q.Get("nonce") {
		t.Fatalf("authorization URL: %s", authURL)
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return back.Query(), state.Value
}

func TestFinish(t *testing.T) {
	idp := fakeidp.Start(t, "client-1", "secret-1")
	clock := newClock()
	o := newOIDC(t, idp.URL, clock, masterKey())
	ctx := context.Background()
	idp.SetUser("Ana@Example.com", true)

	query, state := startFlow(t, o, idp, "demo")
	id, project, err := o.Finish(ctx, query, state)
	if err != nil || id.Email != "ana@example.com" || id.Subject != "sub-Ana@Example.com" || project != "demo" {
		t.Fatalf("Finish = %+v, %q, %v", id, project, err)
	}
	if _, _, err := o.Finish(ctx, query, state); err == nil {
		t.Fatal("a code used twice signed in")
	}

	for _, tc := range []struct {
		name  string
		setup func()
		edit  func(q url.Values, state string) (url.Values, string)
	}{
		{"no state cookie", nil, func(q url.Values, _ string) (url.Values, string) { return q, "" }},
		{"a state cookie that does not open", nil, func(q url.Values, s string) (url.Values, string) { return q, "x" + s[1:] }},
		{"state does not match", nil, func(q url.Values, s string) (url.Values, string) { q.Set("state", "other"); return q, s }},
		{"no state in the query", nil, func(q url.Values, s string) (url.Values, string) { q.Del("state"); return q, s }},
		{"the provider refused", idp.Deny, nil},
		{"no code", nil, func(q url.Values, s string) (url.Values, string) { q.Del("code"); return q, s }},
		{"a wrong code", nil, func(q url.Values, s string) (url.Values, string) { q.Set("code", "wrong"); return q, s }},
		{"an expired state", nil, func(q url.Values, s string) (url.Values, string) { clock.Add(StateTTL + time.Second); return q, s }},
		{"an unverified email", func() { idp.SetUser("ana@example.com", false) }, nil},
		{"another iss", func() { idp.SetIssuer("https://other.example.test") }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idp.SetUser("ana@example.com", true)
			idp.SetIssuer("")
			if tc.setup != nil {
				tc.setup()
			}
			q, s := startFlow(t, o, idp, "")
			if tc.edit != nil {
				q, s = tc.edit(q, s)
			}
			if id, _, err := o.Finish(ctx, q, s); err == nil {
				t.Fatalf("Finish signed in %+v", id)
			}
		})
	}
}

func TestDiscovery(t *testing.T) {
	idp := fakeidp.Start(t, "client-1", "secret-1")
	clock := newClock()

	// The issuer with a trailing slash finds the same document, whose issuer then differs.
	o := newOIDC(t, idp.URL+"/", clock, masterKey())
	_, _, err := o.Start(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), idp.URL+`"`) || !strings.Contains(err.Error(), idp.URL+`/"`) {
		t.Fatalf("issuer mismatch: %v", err)
	}

	// Fetched on first use, kept for an hour, and fetched again after a failure.
	var fetches atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		if fail.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		u := "http://" + r.Host
		_, _ = w.Write([]byte(`{"issuer":"` + u + `","authorization_endpoint":"` + u + `/authorize","token_endpoint":"` +
			u + `/token","jwks_uri":"` + u + `/jwks"}`))
	}))
	defer srv.Close()
	o = newOIDC(t, srv.URL, clock, masterKey())
	if fetches.Load() != 0 {
		t.Fatal("New fetched the discovery document")
	}
	if _, _, err := o.Start(context.Background(), ""); err == nil {
		t.Fatal("Start with the provider down")
	}
	fail.Store(false)
	for range 3 {
		if _, _, err := o.Start(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
	}
	if n := fetches.Load(); n != 2 {
		t.Fatalf("fetches: %d, want 2", n)
	}
	clock.Add(time.Hour)
	if _, _, err := o.Start(context.Background(), ""); err != nil || fetches.Load() != 3 {
		t.Fatalf("after an hour: %v, fetches %d", err, fetches.Load())
	}
}

// TestTrailingSlashIssuer pins the exact issuer match for a provider whose issuer ends in "/", as Auth0's does
// ("https://<tenant>.auth0.com/"). The slash is part of the issuer: discovery trims it only to build the
// document's URL, and both compares keep it, so an issuer that differs only by the slash is another issuer.
func TestTrailingSlashIssuer(t *testing.T) {
	idp := fakeidp.Start(t, "client-1", "secret-1")
	issuer := idp.URL + "/"
	idp.SetDiscoveryIssuer(issuer)
	idp.SetIssuer(issuer)
	idp.SetUser("Ana@Example.com", true)
	ctx := context.Background()

	// Configured with the slash: discovery finds the document under the issuer without it, and an ID token
	// whose iss carries the slash signs in.
	o := newOIDC(t, issuer, newClock(), masterKey())
	query, state := startFlow(t, o, idp, "demo")
	if id, project, err := o.Finish(ctx, query, state); err != nil || id.Email != "ana@example.com" || project != "demo" {
		t.Fatalf("Finish = %+v, %q, %v", id, project, err)
	}

	// Under that issuer, an ID token whose iss lacks the slash is refused.
	idp.SetIssuer(idp.URL)
	query, state = startFlow(t, o, idp, "")
	if id, _, err := o.Finish(ctx, query, state); err == nil || !strings.Contains(err.Error(), "iss is") {
		t.Fatalf("an iss without the slash: %+v, %v", id, err)
	}
	idp.SetIssuer(issuer)

	// Configured without the slash: discovery refuses the provider's document, naming both issuers.
	o = newOIDC(t, idp.URL, newClock(), masterKey())
	_, _, err := o.Start(ctx, "")
	if err == nil || !strings.Contains(err.Error(), `"`+issuer+`"`) || !strings.Contains(err.Error(), `"`+idp.URL+`"`) {
		t.Fatalf("an issuer without the slash: %v", err)
	}
}

func TestExchangeClientAuth(t *testing.T) {
	var mu sync.Mutex
	var form url.Values
	var authz http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		form, authz = r.PostForm, r.Header.Clone()
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id_token":"t"}`))
	}))
	defer srv.Close()
	for _, tc := range []struct {
		name    string
		secret  string
		methods []string
		basic   bool
	}{
		{"absent methods", "s e/cret", nil, true},
		{"basic and post", "s e/cret", []string{"client_secret_basic", "client_secret_post"}, true},
		{"post only", "s e/cret", []string{"client_secret_post"}, false},
		{"neither", "s e/cret", []string{"private_key_jwt"}, true},
		{"no secret", "", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := New(Config{Issuer: "https://id.example.test", ClientID: "client 1", ClientSecret: tc.secret,
				PublicURL: "https://bobr.example.test", MasterKey: masterKey()})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := o.exchange(context.Background(), &discovery{TokenEndpoint: srv.URL, TokenAuthMethods: tc.methods}, "c-1", "v-1")
			if err != nil || raw != "t" {
				t.Fatalf("exchange: %q, %v", raw, err)
			}
			mu.Lock()
			f, got := form, &http.Request{Header: authz}
			mu.Unlock()
			if f.Get("grant_type") != "authorization_code" || f.Get("code") != "c-1" || f.Get("code_verifier") != "v-1" ||
				f.Get("redirect_uri") != "https://bobr.example.test/auth/callback" {
				t.Fatalf("form: %v", f)
			}
			user, pass, basic := got.BasicAuth()
			switch {
			case tc.basic && (!basic || user != "client+1" || pass != "s+e%2Fcret" || f.Has("client_secret") || f.Has("client_id")):
				t.Fatalf("want Basic with form-encoded parts: %q %q %v, form %v", user, pass, basic, f)
			case !tc.basic && basic:
				t.Fatal("Basic sent")
			case !tc.basic && (f.Get("client_id") != "client 1" || f.Get("client_secret") != tc.secret || (tc.secret == "" && f.Has("client_secret"))):
				t.Fatalf("form client auth: %v", f)
			}
		})
	}
}
