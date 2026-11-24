// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/signin"
)

// crossOrigin refuses a state-changing request a browser marks as coming from another site.
var crossOrigin = http.NewCrossOriginProtection()

var errCrossSite = errors.New("cross-site request refused")

// signInOff answers the sign-in routes on a server without BOBR_OIDC_ISSUER.
func signInOff(w http.ResponseWriter) {
	writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "sign-in is off on this server")
}

// authLogin is GET /auth/login: the redirect to the identity provider, with the state cookie.
func (a *API) authLogin(w http.ResponseWriter, r *http.Request) {
	o := a.p.OIDC
	if o == nil {
		signInOff(w)
		return
	}
	project := r.URL.Query().Get("project")
	if project != "" && !core.ValidName(project) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "project must be a project name: 1-128 chars of [a-z0-9._-], starting with a letter or digit")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	authURL, state, err := o.Start(r.Context(), project)
	if err != nil {
		a.p.Log.Warn("sign-in: cannot reach the identity provider", "err", err)
		http.Redirect(w, r, o.AppURL()+"?error=unauthorized", http.StatusFound)
		return
	}
	http.SetCookie(w, state)
	http.Redirect(w, r, authURL, http.StatusFound)
}

// authCallback is GET /auth/callback: it finishes the sign-in and always redirects to the app root, with the
// session cookie on success or ?error=unauthorized, ?error=forbidden or, when no project has members yet,
// ?error=no_members. It clears the state cookie on every answer.
// Its logs name the email's domain, never its local part, the code, a token or a cookie.
func (a *API) authCallback(w http.ResponseWriter, r *http.Request) {
	o := a.p.OIDC
	if o == nil {
		signInOff(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, o.ClearState())
	var state string
	if c, err := r.Cookie(signin.StateCookie); err == nil {
		state = c.Value
	}
	id, asked, err := o.Finish(r.Context(), r.URL.Query(), state)
	if err != nil {
		a.p.Log.Warn("sign-in refused", "error", "unauthorized", "reason", err.Error())
		http.Redirect(w, r, o.AppURL()+"?error=unauthorized", http.StatusFound)
		return
	}
	domain, _ := signin.DomainOf(id.Email)
	if !o.Allowed(id.Email) {
		a.p.Log.Warn("sign-in refused", "error", "forbidden", "reason", "the email domain is not allowed", "domain", domain)
		http.Redirect(w, r, o.AppURL()+"?error=forbidden", http.StatusFound)
		return
	}
	project, ok := a.projectFor(r.Context(), asked, id)
	if !ok && NoMembers(r.Context(), a.p) {
		a.p.Log.Warn("sign-in refused", "error", "no_members", "reason", noMembersHint, "domain", domain)
		http.Redirect(w, r, o.AppURL()+"?error=no_members", http.StatusFound)
		return
	}
	if !ok {
		a.p.Log.Warn("sign-in refused", "error", "forbidden", "reason", "no project's members give the email a role",
			"domain", domain, "project", asked)
		http.Redirect(w, r, o.AppURL()+"?error=forbidden", http.StatusFound)
		return
	}
	http.SetCookie(w, o.NewSession(project, id))
	a.p.Log.Info("sign-in", "project", project, "domain", domain)
	http.Redirect(w, r, o.AppURL(), http.StatusFound)
}

// noMembersHint is why a sign-in is refused when no project has members, and what fixes it.
const noMembersHint = "no project has members yet; run: bobr member set <email or @domain> --role admin"

// NoMembers reports whether no project's settings give anyone a role, so nobody can sign in with OpenID
// Connect. It reads the store, not the registry, so it works before the registry has loaded. A read error
// counts as members, so the hint it gates is never wrong.
func NoMembers(ctx context.Context, p Parts) bool {
	projects, err := p.Store.ListProjects(ctx)
	if err != nil {
		return false
	}
	for _, name := range projects {
		obj, err := p.Store.GetObject(ctx, name, core.KindSettings, "project")
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		var settings core.SettingsSpec
		if err == nil {
			err = json.Unmarshal(obj.Spec, &settings)
		}
		if err != nil || len(settings.Members) > 0 {
			return false
		}
	}
	return true
}

// projectFor returns the project id may sign in to: asked, when set, else the first project by name whose
// members give id a role. ok is false when none does.
func (a *API) projectFor(ctx context.Context, asked string, id signin.Identity) (project string, ok bool) {
	candidates := []string{asked}
	if asked == "" {
		names, err := a.p.Store.ListProjects(ctx)
		if err != nil {
			a.p.Log.Warn("sign-in: list projects", "err", err)
			return "", false
		}
		candidates = names
	}
	for _, name := range candidates {
		snap, err := a.p.Registry.Snapshot(name)
		if err != nil {
			continue
		}
		if _, ok := signin.MemberRole(snap.Settings.Members, id.Email); ok {
			return name, true
		}
	}
	return "", false
}

// authLogout is POST /auth/logout: it clears the session cookie, with sign-in on or off.
func (a *API) authLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, a.p.OIDC.ClearSession()) // ClearSession works on a nil *OIDC
	w.WriteHeader(http.StatusNoContent)
}

// fromSession is authenticate's fallback on an admin path with no Authorization header. It checks the session
// cookie at every request: it opens and has not expired, its email's domain is still allowed, its project exists,
// and that project's members still give the email a role. ok is false when there is no valid session. err is set,
// and ok false, for a session request that must be refused with 403 (cross-site).
func (a *API) fromSession(r *http.Request) (p core.Principal, ok bool, err error) {
	o := a.p.OIDC
	if o == nil {
		return core.Principal{}, false, nil
	}
	c, err := r.Cookie(signin.SessionCookie)
	if err != nil {
		return core.Principal{}, false, nil
	}
	s, err := o.OpenSession(c.Value)
	if err != nil || !o.Allowed(s.Email) {
		return core.Principal{}, false, nil
	}
	snap, err := a.p.Registry.Snapshot(s.Project)
	if err != nil {
		return core.Principal{}, false, nil
	}
	role, found := signin.MemberRole(snap.Settings.Members, s.Email)
	if !found {
		return core.Principal{}, false, nil
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && crossOrigin.Check(r) != nil {
		return core.Principal{}, false, errCrossSite
	}
	return core.Principal{Project: s.Project, Name: s.Email, Kind: "user", Role: role}, true, nil
}
