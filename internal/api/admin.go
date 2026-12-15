// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// healthz answers that the server is up and how the web app signs in.
func (a *API) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		OK     bool   `json:"ok"`
		SignIn string `json:"sign_in"`
	}{true, a.p.SignIn})
}

// status reports whether the caller's project is served, its registry position, the stored objects its
// snapshot leaves out because they do not decode, and the circuit breaker's thresholds when the gate tells them.
func (a *API) status(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	skipped := []string{}
	last, err := a.p.Store.LastChangeID(r.Context(), p.Project)
	if err == nil {
		var snap *core.Snapshot
		if snap, err = a.p.Registry.Snapshot(p.Project); err == nil && len(snap.Skipped) > 0 {
			skipped = snap.Skipped
		}
	}
	if err != nil {
		a.p.Log.Warn("status: not ready", "project", p.Project, "err", err)
	}
	type breaker struct {
		Failures         int   `json:"failures"`
		CoolDownMS       int64 `json:"cool_down_ms"`
		VendorCoolDownMS int64 `json:"vendor_cool_down_ms"`
		MaxOpenMS        int64 `json:"max_open_ms"`
		SlowTimeoutMS    int64 `json:"slow_timeout_ms"`
	}
	var b *breaker
	if g, ok := a.p.Gate.(interface{ Rules() core.BreakerRules }); ok {
		rules := g.Rules()
		b = &breaker{rules.Failures, rules.CoolDown.Milliseconds(), rules.VendorCoolDown.Milliseconds(),
			rules.MaxOpen.Milliseconds(), rules.SlowTimeout.Milliseconds()}
	}
	writeJSON(w, http.StatusOK, struct {
		Ready          bool     `json:"ready"`
		Version        string   `json:"version"`
		Project        string   `json:"project"`
		LastChangeID   int64    `json:"last_change_id"`
		SkippedObjects []string `json:"skipped_objects"`
		Breaker        *breaker `json:"breaker,omitempty"`
	}{err == nil, a.p.Version, p.Project, last, skipped, b})
}

// createProject creates a project and its first admin key, under the bootstrap rule.
func (a *API) createProject(w http.ResponseWriter, r *http.Request) {
	withToken := false
	if a.p.BootstrapToken != "" {
		// Digests of both sides have one length, so the compare does not leak the token's length.
		got, want := sha256.Sum256([]byte(bearer(r))), sha256.Sum256([]byte(a.p.BootstrapToken))
		withToken = subtle.ConstantTimeCompare(got[:], want[:]) == 1
		if !withToken {
			writeError(w, FormatAdmin, http.StatusUnauthorized, "unauthorized", "creating a project needs the bootstrap token")
			return
		}
	}
	const projectExists = "a project exists; set BOBR_BOOTSTRAP_TOKEN on the server to create another"
	if !withToken {
		// Once a project exists every request is refused, a malformed one too.
		// The store's onlyIfFirst check below is what makes this safe under races.
		projects, err := a.p.Store.ListProjects(r.Context())
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if len(projects) > 0 {
			writeError(w, FormatAdmin, http.StatusUnauthorized, "unauthorized", projectExists)
			return
		}
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, 1<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	plaintext, prefix, sha256Hex, err := newKey()
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	admin := core.APIKey{ID: core.NewID(), Project: body.Name, Name: "admin", Role: core.RoleAdmin, Prefix: prefix}
	_, err = a.p.Store.CreateProject(r.Context(), body.Name, admin, sha256Hex, !withToken)
	switch {
	case err == nil:
	case !withToken && errors.Is(err, core.ErrExists):
		writeError(w, FormatAdmin, http.StatusUnauthorized, "unauthorized", projectExists)
		return
	default:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.p.Log.Info("project created", "project", body.Name)
	warnings := a.refresh(r, body.Name) // so this process knows the new key at once
	writeJSON(w, http.StatusCreated, struct {
		Project  string             `json:"project"`
		Key      string             `json:"key"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{body.Name, plaintext, warnings})
}

// registryReload is the name of the warning a write's answer carries when the reload after it failed.
const registryReload = "registry_reload"

// refresh reloads the project's snapshot after a write, so this process serves it at once.
// It runs to the end even when the client has gone. When the reload fails, it logs a Warn and returns the
// warning a write's answer carries: the write is stored, and the poll retries the reload. Until a reload
// succeeds the project is stale, and its exporters send no text (registry.Memory.Stale).
func (a *API) refresh(r *http.Request, project string) []core.CheckResult {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := a.p.Registry.Refresh(ctx, project); err != nil {
		a.p.Log.Warn("registry refresh after a write failed; the poll will retry", "project", project, "err", err)
		return []core.CheckResult{{Name: registryReload, Advisory: true,
			Message: "the registry reload failed; this process serves the old registry until the next poll succeeds"}}
	}
	return nil
}
