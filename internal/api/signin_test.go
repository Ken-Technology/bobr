// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/signin"
	"github.com/Ken-Technology/bobr/internal/signin/fakeidp"
)

const publicURL = "https://bobr.example.test"

// signInServer boots bobr with sign-in against a fake provider, allowing domains,
// with members ana@example.com (change) and @example.com (read) on project demo.
func signInServer(t *testing.T, domains ...string) (*servertest.Server, *fakeidp.IdP) {
	t.Helper()
	idp := fakeidp.Start(t, "client-1", "secret-1")
	key := make([]byte, 32)
	rand.Read(key)
	srv := servertest.Start(t, func(p *api.Parts) {
		o, err := signin.New(signin.Config{Issuer: idp.URL, ClientID: "client-1", ClientSecret: "secret-1",
			PublicURL: publicURL, AllowedDomains: domains, MasterKey: key, Clock: p.Clock})
		if err != nil {
			t.Fatal(err)
		}
		p.OIDC, p.SignIn = o, "oidc"
	})
	setMembers(t, srv, `{"ana@example.com":"change","@example.com":"read"}`)
	return srv, idp
}

func setMembers(t *testing.T, srv *servertest.Server, members string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/settings/project", `{"spec":{"members":`+members+`}}`,
		"X-Bobr-Reason", "test members")
	if resp.StatusCode != 200 {
		t.Fatalf("set members: %d %s", resp.StatusCode, body)
	}
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func get(t *testing.T, u string, cookies ...*http.Cookie) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", u, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func cookieNamed(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// signIn plays the browser: login, the provider's sign-in, then the callback. It returns the callback's answer.
func signIn(t *testing.T, srv *servertest.Server, idp *fakeidp.IdP, email string) *http.Response {
	t.Helper()
	idp.SetUser(email, true)
	login := get(t, srv.URL+"/auth/login")
	if login.StatusCode != 302 || !strings.HasPrefix(login.Header.Get("Location"), idp.URL+"/authorize?") {
		t.Fatalf("login: %d %q", login.StatusCode, login.Header.Get("Location"))
	}
	state := cookieNamed(login, signin.StateCookie)
	if state == nil || !state.HttpOnly || !state.Secure || state.SameSite != http.SameSiteLaxMode {
		t.Fatalf("state cookie: %+v", state)
	}
	authz := get(t, login.Header.Get("Location"))
	back, err := url.Parse(authz.Header.Get("Location"))
	if err != nil || back.Scheme+"://"+back.Host != publicURL || back.Path != "/auth/callback" {
		t.Fatalf("provider redirect: %q", authz.Header.Get("Location"))
	}
	return get(t, srv.URL+back.Path+"?"+back.RawQuery, state)
}

func TestSignInEndToEnd(t *testing.T) {
	srv, idp := signInServer(t, "example.com")

	_, body := srv.Do(t, "GET", "/healthz", "", "Authorization", "")
	if !strings.Contains(string(body), `"sign_in":"oidc"`) {
		t.Fatalf("healthz: %s", body)
	}
	out, outBody := srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "")
	wantError(t, out, outBody, 401, "unauthorized", "sign in or send an API key")
	// A gateway route takes no session, so it still asks for the key.
	out, outBody = srv.Do(t, "GET", "/v1/models", "", "Authorization", "")
	wantError(t, out, outBody, 401, "unauthorized", "missing API key")

	// Outside the allowed domains: refused, no session.
	cb := signIn(t, srv, idp, "eve@other.test")
	if cb.Header.Get("Location") != publicURL+"/?error=forbidden" || cookieNamed(cb, signin.SessionCookie) != nil {
		t.Fatalf("outside domain: %q %v", cb.Header.Get("Location"), cb.Cookies())
	}

	// Allowed: a session cookie with the right attributes.
	cb = signIn(t, srv, idp, "ana@example.com")
	if cb.StatusCode != 302 || cb.Header.Get("Location") != publicURL+"/" {
		t.Fatalf("callback: %d %q", cb.StatusCode, cb.Header.Get("Location"))
	}
	session := cookieNamed(cb, signin.SessionCookie)
	if session == nil || !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteStrictMode ||
		session.Path != "/" || session.MaxAge != 43200 {
		t.Fatalf("session cookie: %+v", session)
	}
	withSession := []string{"Authorization", "", "Cookie", signin.SessionCookie + "=" + session.Value}

	resp, body := srv.Do(t, "GET", "/admin/v1/status", "", withSession...)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"project":"demo"`) {
		t.Fatalf("status with the session: %d %s", resp.StatusCode, body)
	}

	// A write with the session is audited as the person.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/group/web", `{"spec":{}}`,
		append(withSession, "X-Bobr-Reason", "made in the app", "Sec-Fetch-Site", "same-origin")...)
	var write struct {
		Change struct {
			Actor     string `json:"actor"`
			ActorKind string `json:"actor_kind"`
		} `json:"change"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(body, &write) != nil ||
		write.Change.Actor != "ana@example.com" || write.Change.ActorKind != "user" {
		t.Fatalf("write with the session: %d %s", resp.StatusCode, body)
	}

	// The same write from another site: refused.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/group/web2", `{"spec":{}}`,
		append(withSession, "X-Bobr-Reason", "forged", "Sec-Fetch-Site", "cross-site")...)
	if resp.StatusCode != 403 || !strings.Contains(string(body), "cross-site request refused") {
		t.Fatalf("cross-site write: %d %s", resp.StatusCode, body)
	}

	// The cookie never authenticates a gateway route.
	if resp, _ := srv.Do(t, "GET", "/v1/models", "", withSession...); resp.StatusCode != 401 {
		t.Fatalf("gateway route with the session: %d", resp.StatusCode)
	}

	// Removed from members: refused at the next request.
	setMembers(t, srv, `{"@example.org":"read"}`)
	if resp, _ := srv.Do(t, "GET", "/admin/v1/status", "", withSession...); resp.StatusCode != 401 {
		t.Fatalf("status after removal: %d", resp.StatusCode)
	}

	// Logout clears the cookie.
	resp, _ = srv.Do(t, "POST", "/auth/logout", "", withSession...)
	cleared := cookieNamed(resp, signin.SessionCookie)
	if resp.StatusCode != 204 || cleared == nil || cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("logout: %d %+v", resp.StatusCode, cleared)
	}
}

func TestSignInRefusals(t *testing.T) {
	srv, idp := signInServer(t, "example.com", "example.org")

	// Allowed domain, but no members entry gives bob@example.org a role.
	if cb := signIn(t, srv, idp, "bob@example.org"); cb.Header.Get("Location") != publicURL+"/?error=forbidden" {
		t.Fatalf("no members entry: %q", cb.Header.Get("Location"))
	}
	// The provider refused.
	idp.Deny()
	if cb := signIn(t, srv, idp, "ana@example.com"); cb.Header.Get("Location") != publicURL+"/?error=unauthorized" {
		t.Fatalf("provider refused: %q", cb.Header.Get("Location"))
	}
	// A callback without the state cookie.
	if cb := get(t, srv.URL+"/auth/callback?code=x&state=y"); cb.Header.Get("Location") != publicURL+"/?error=unauthorized" {
		t.Fatalf("no state cookie: %q", cb.Header.Get("Location"))
	}
	// A session cookie that was changed.
	tampered := []string{"Authorization", "", "Cookie", signin.SessionCookie + "=AAAA" + strings.Repeat("x", 60)}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/status", "", tampered...); resp.StatusCode != 401 {
		t.Fatalf("tampered session: %d", resp.StatusCode)
	}
}

func TestSignInOff(t *testing.T) {
	srv := servertest.Start(t)
	if resp := get(t, srv.URL+"/auth/login"); resp.StatusCode != 404 {
		t.Fatalf("login with sign-in off: %d", resp.StatusCode)
	}
	_, body := srv.Do(t, "GET", "/healthz", "", "Authorization", "")
	if !strings.Contains(string(body), `"sign_in":"key"`) {
		t.Fatalf("healthz: %s", body)
	}
}

// signInAt is signIn with a query on /auth/login, such as "?project=demo".
func signInAt(t *testing.T, srv *servertest.Server, idp *fakeidp.IdP, email, query string) *http.Response {
	t.Helper()
	idp.SetUser(email, true)
	login := get(t, srv.URL+"/auth/login"+query)
	if login.StatusCode != 302 {
		t.Fatalf("login%s: %d", query, login.StatusCode)
	}
	authz := get(t, login.Header.Get("Location"))
	back, err := url.Parse(authz.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return get(t, srv.URL+back.Path+"?"+back.RawQuery, cookieNamed(login, signin.StateCookie))
}

// projectOf signs email in and returns the project GET /admin/v1/status names for the session, or "" when refused.
func projectOf(t *testing.T, srv *servertest.Server, idp *fakeidp.IdP, email, query string) string {
	t.Helper()
	cb := signInAt(t, srv, idp, email, query)
	session := cookieNamed(cb, signin.SessionCookie)
	if session == nil {
		return ""
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "", "Cookie", signin.SessionCookie+"="+session.Value)
	var status struct {
		Project string `json:"project"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(body, &status) != nil {
		t.Fatalf("status with the session of %s: %d %s", email, resp.StatusCode, body)
	}
	return status.Project
}

func TestSignInProjects(t *testing.T) {
	idp := fakeidp.Start(t, "client-1", "secret-1")
	key := make([]byte, 32)
	rand.Read(key)
	srv := servertest.Start(t, func(p *api.Parts) {
		o, err := signin.New(signin.Config{Issuer: idp.URL, ClientID: "client-1", ClientSecret: "secret-1",
			PublicURL: publicURL, MasterKey: key, Clock: p.Clock})
		if err != nil {
			t.Fatal(err)
		}
		p.OIDC, p.SignIn, p.BootstrapToken = o, "oidc", "boot-1"
	})
	setMembers(t, srv, `{"ana@example.com":"change"}`)
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"alpha"}`, "Authorization", "Bearer boot-1")
	var alpha struct {
		Key string `json:"key"`
	}
	if resp.StatusCode != 201 || json.Unmarshal(body, &alpha) != nil {
		t.Fatalf("create alpha: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/settings/project", `{"spec":{"members":{"@example.com":"read"}}}`,
		"Authorization", "Bearer "+alpha.Key, "X-Bobr-Reason", "test members")
	if resp.StatusCode != 200 {
		t.Fatalf("alpha members: %d %s", resp.StatusCode, body)
	}

	for _, tc := range []struct{ email, query, project string }{
		{"ana@example.com", "", "alpha"},               // the first project by name whose members give a role
		{"ana@example.com", "?project=demo", "demo"},   // the project asked for
		{"bob@example.com", "?project=alpha", "alpha"}, // by the domain entry
		{"bob@example.com", "?project=demo", ""},       // demo gives bob no role
		{"ana@example.com", "?project=nope", ""},       // a project that does not exist gives none
		{"eve@other.test", "", ""},                     // no project gives a role
	} {
		if got := projectOf(t, srv, idp, tc.email, tc.query); got != tc.project {
			t.Errorf("%s%s: signed in to %q, want %q", tc.email, tc.query, got, tc.project)
		}
	}
	cb := signInAt(t, srv, idp, "bob@example.com", "?project=demo")
	if cb.Header.Get("Location") != publicURL+"/?error=forbidden" {
		t.Fatalf("refused project: %q", cb.Header.Get("Location"))
	}

	if resp := get(t, srv.URL+"/auth/login?project=Not_A_Name!"); resp.StatusCode != 400 {
		t.Fatalf("login with a bad project: %d", resp.StatusCode)
	}
}

func TestSignInSessionLimits(t *testing.T) {
	srv, idp := signInServer(t, "example.com")
	cb := signIn(t, srv, idp, "ana@example.com")
	if st := cookieNamed(cb, signin.StateCookie); st == nil || st.Value != "" || st.MaxAge >= 0 || st.Path != "/auth/" {
		t.Fatalf("the callback does not clear the state cookie: %+v", st)
	}
	session := cookieNamed(cb, signin.SessionCookie)
	if session == nil {
		t.Fatal("no session")
	}
	cookie := signin.SessionCookie + "=" + session.Value

	for _, tc := range []struct {
		name, method, path string
		header             []string
		status             int
		message            string
	}{
		{"a bad key with the cookie", "GET", "/admin/v1/status", []string{"Authorization", "Bearer bobr_bad"}, 401, "invalid API key"},
		{"another scheme with the cookie", "GET", "/admin/v1/status", []string{"Authorization", "Basic YTpi"}, 401, "missing API key"},
		{"mcp with the cookie", "POST", "/mcp", []string{"Authorization", ""}, 401, "missing API key"},
		{"a cross-site read", "GET", "/admin/v1/status", []string{"Authorization", "", "Sec-Fetch-Site", "cross-site"}, 200, ""},
		{"a same-site write", "PUT", "/admin/v1/objects/group/web3", []string{"Authorization", "", "Sec-Fetch-Site", "same-site", "X-Bobr-Reason", "r"}, 403, "cross-site request refused"},
		{"a write from another origin", "PUT", "/admin/v1/objects/group/web4", []string{"Authorization", "", "Origin", "https://evil.example.test", "X-Bobr-Reason", "r"}, 403, "cross-site request refused"},
	} {
		resp, body := srv.Do(t, tc.method, tc.path, `{"spec":{}}`, append(tc.header, "Cookie", cookie)...)
		if resp.StatusCode != tc.status || !strings.Contains(string(body), tc.message) {
			t.Errorf("%s: %d %s", tc.name, resp.StatusCode, body)
		}
	}

	// Each request checks the session again: the email's domain must still be allowed, even when the
	// members give it a role, and the project must exist.
	setMembers(t, srv, `{"@elsewhere.test":"read","ana@example.com":"read"}`)
	for name, c := range map[string]*http.Cookie{
		"a domain no longer allowed":    srv.Parts.OIDC.NewSession("demo", signin.Identity{Email: "zed@elsewhere.test"}),
		"a project that does not exist": srv.Parts.OIDC.NewSession("nope", signin.Identity{Email: "ana@example.com"}),
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "", "Cookie", signin.SessionCookie+"="+c.Value)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d %s, want 401", name, resp.StatusCode, body)
		}
	}
}

// The session serves only a request that sent no Authorization: one that sent it empty is refused, as one
// that sent another scheme is.
func TestSignInEmptyAuthorization(t *testing.T) {
	srv, _ := signInServer(t, "example.com")
	session := srv.Parts.OIDC.NewSession("demo", signin.Identity{Email: "ana@example.com"})
	for _, tc := range []struct {
		name   string
		auth   []string
		status int
	}{
		{"no Authorization", nil, http.StatusOK},
		{"an empty Authorization", []string{""}, http.StatusUnauthorized},
	} {
		req, _ := http.NewRequest("GET", srv.URL+"/admin/v1/status", nil)
		req.AddCookie(session)
		if tc.auth != nil {
			req.Header["Authorization"] = tc.auth
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Errorf("%s: %d, want %d", tc.name, resp.StatusCode, tc.status)
		}
	}
}

func TestSignInProviderDown(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	key := make([]byte, 32)
	rand.Read(key)
	srv := servertest.Start(t, func(p *api.Parts) {
		o, err := signin.New(signin.Config{Issuer: down.URL, ClientID: "client-1", PublicURL: publicURL + "/",
			MasterKey: key, Clock: p.Clock})
		if err != nil {
			t.Fatal(err)
		}
		p.OIDC, p.SignIn = o, "oidc"
	})
	resp := get(t, srv.URL+"/auth/login")
	if resp.StatusCode != 302 || resp.Header.Get("Location") != publicURL+"/?error=unauthorized" ||
		cookieNamed(resp, signin.StateCookie) != nil {
		t.Fatalf("login with the provider down: %d %q %v", resp.StatusCode, resp.Header.Get("Location"), resp.Cookies())
	}
}

func TestSignInOffCookie(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/auth/callback?code=x&state=y", "", "Authorization", "")
	if resp.StatusCode != 404 || !strings.Contains(string(body), "sign-in is off on this server") {
		t.Fatalf("callback with sign-in off: %d %s", resp.StatusCode, body)
	}
	resp, _ = srv.Do(t, "POST", "/auth/logout", "", "Authorization", "")
	if cleared := cookieNamed(resp, signin.SessionCookie); resp.StatusCode != 204 || cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("logout with sign-in off: %d %+v", resp.StatusCode, cleared)
	}
	key := make([]byte, 32)
	rand.Read(key)
	o, err := signin.New(signin.Config{Issuer: "https://id.example.test", ClientID: "c", PublicURL: publicURL, MasterKey: key})
	if err != nil {
		t.Fatal(err)
	}
	session := o.NewSession("demo", signin.Identity{Email: "ana@example.com", Subject: "s"})
	if resp, _ := srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "", "Cookie", signin.SessionCookie+"="+session.Value); resp.StatusCode != 401 {
		t.Fatalf("a session cookie with sign-in off: %d", resp.StatusCode)
	}
}
