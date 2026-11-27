// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// Tenant keys: the /admin/v1/tenants/{tenant}/keys routes and GET /admin/v1/tenant-keys. A tenant key is write-only:
// the handler seals it under its own purpose, bound to its project, tenant, vendor and id, and no answer, log line or
// change row holds it after that. The routes' role is the lowest; each handler checks the rest.

// tenantKeyBody is the body of PUT /admin/v1/tenants/{tenant}/keys/{vendor}.
type tenantKeyBody struct {
	Key     string              `json:"key"`
	Verify  *bool               `json:"verify"` // nil means true
	Privacy *core.VendorPrivacy `json:"privacy"`
	Mode    core.TenantKeyMode  `json:"mode"` // "" keeps the replaced key's mode, else fallback
}

// tenantKeyModeBody is the body of PATCH /admin/v1/tenants/{tenant}/keys/{vendor}.
type tenantKeyModeBody struct {
	Mode core.TenantKeyMode `json:"mode"`
}

// tenantKeyWrite answers a set, a mode change or a revoke. Change is null when nothing changed, and has id 0 on a
// dry run.
type tenantKeyWrite struct {
	TenantKey *core.TenantKey `json:"tenant_key"`
	Change    *core.Change    `json:"change"`
}

// tenantKeyItem is one listed key with its health.
type tenantKeyItem struct {
	core.TenantKey
	Health *core.KeyHealth `json:"health,omitempty"` // left out while TenantKeyHealth is not built
}

// tenantKeyList answers the two list routes.
type tenantKeyList struct {
	Keys       []tenantKeyItem `json:"keys"`
	NextCursor string          `json:"next_cursor"`
}

const (
	msgTenantKeyWriter = "setting or revoking a tenant key needs the admin role or the tenant_keys grant"
	msgTenantKeyReader = "listing a tenant's keys needs the read role or a key bound to that tenant"
	msgTenantPlain     = "tenant must be 1 to 256 bytes of plain text"
	msgTenantStored    = "tenant must be 1 to 256 bytes of plain text, with no space at either end"
	msgVendorName      = "vendor must be a vendor name"
	msgKeyPrintable    = "a tenant key is printable ASCII: no line breaks, tabs or other control characters"

	maxKeyEvidence = 1024 // the most bytes of a tenant key's evidence
)

// tenantKeyWriter answers whether p may set or revoke tenant's keys, or change their mode, and if not, the 403
// message. A key bound to a tenant acts only for that tenant; then it needs admin or the tenant_keys grant: a key
// that could set a tenant's key could send that tenant's prompts to an account it controls.
func tenantKeyWriter(p core.Principal, tenant string) (bool, string) {
	if !tenantAllowed(p, tenant) {
		return false, errTenantBound.Error()
	}
	if p.Role != core.RoleAdmin && !core.HasGrant(p, core.GrantTenantKeys) {
		return false, msgTenantKeyWriter
	}
	return true, ""
}

// tenantKeyReader answers whether p may list tenant's keys, and if not, the 403 message: a key bound to a tenant
// lists only that tenant's keys, and any other key needs read.
func tenantKeyReader(p core.Principal, tenant string) (bool, string) {
	if p.Tenant != "" {
		if p.Tenant == tenant {
			return true, ""
		}
		return false, errTenantBound.Error()
	}
	if RoleAtLeast(p.Role, core.RoleRead) {
		return true, ""
	}
	return false, msgTenantKeyReader
}

// newTenantKeyID returns "tk_" and 26 characters: 16 random bytes in lowercase base32 without padding.
func newTenantKeyID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "tk_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

// keyHint is the key's last 4 characters, so a person can tell keys apart; "" for a key of 4 characters or fewer,
// whose hint would be the whole key.
func keyHint(key string) string {
	if len(key) <= 4 {
		return ""
	}
	return key[len(key)-4:]
}

// validKeyRegion reports whether s is a region a key may declare: 1 to 64 characters of a-z, 0-9 and single dashes,
// starting and ending with a letter or digit.
func validKeyRegion(s string) bool {
	if s == "" || len(s) > 64 || s[0] == '-' || s[len(s)-1] == '-' || strings.Contains(s, "--") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') })
}

// checkTenantKeyPrivacy checks a key's claims and answers nil for no claims at all. A key describes the tenant's own
// account: account-level claims with their evidence, and regions. A "request" claim and its fields are features of
// the vendor's API, so they come from the vendor object, never from a key. core does not export its validator of
// VendorPrivacy, so the rules are here, as strict: the region none is refused as core refuses it.
func checkTenantKeyPrivacy(v *core.VendorPrivacy) (*core.VendorPrivacy, error) {
	if v == nil {
		return nil, nil
	}
	if v.Request != nil {
		return nil, errors.New("a tenant key's claims describe the tenant's own account: request fields come from the vendor object")
	}
	for _, c := range []struct {
		name  string
		level core.PrivacyLevel
	}{{"zdr", v.ZDR}, {"no_training", v.NoTraining}} {
		if c.level != core.PrivacyNone && c.level != core.PrivacyAccount {
			return nil, fmt.Errorf("%s must be account or empty on a tenant key, not %q", c.name, cut(string(c.level), 64))
		}
	}
	if len(v.Regions) > core.MaxPrivacyRegions {
		return nil, fmt.Errorf("a tenant key declares at most %d regions", core.MaxPrivacyRegions)
	}
	for _, r := range v.Regions {
		switch {
		case !validKeyRegion(r):
			return nil, fmt.Errorf("region %q must be lowercase letters, digits and dashes", cut(r, 64))
		case r == "none" || strings.HasPrefix(r, "none-"):
			return nil, fmt.Errorf("region %q is reserved: none is what two requirements with no region in common narrow to", r)
		}
	}
	claim := v.ZDR == core.PrivacyAccount || v.NoTraining == core.PrivacyAccount
	evidence := strings.TrimSpace(v.Evidence) != ""
	switch {
	case !plainText(v.Evidence, maxKeyEvidence):
		return nil, fmt.Errorf("evidence is at most %d bytes of plain text", maxKeyEvidence)
	case claim && !evidence:
		return nil, errors.New("an account claim needs evidence: say why the tenant's account has it")
	case evidence && !claim && len(v.Regions) == 0:
		return nil, errors.New("evidence needs a claim: zdr, no_training or regions")
	case !claim && !evidence && len(v.Regions) == 0:
		return nil, nil
	}
	return v, nil
}

// cut is s cut to its first n bytes, for a message that quotes it.
func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// tenantKeyChangeJSON is what the store's change row of a tenant key holds (store.tenantKeyJSON): never the key.
// A dry run builds its change with it, so the two must keep the same fields and shape.
func tenantKeyChangeJSON(k core.TenantKey) []byte {
	b, _ := json.Marshal(struct {
		ID       string              `json:"id"`
		Tenant   string              `json:"tenant"`
		Vendor   string              `json:"vendor"`
		Hint     string              `json:"hint"`
		Verified string              `json:"verified"`
		Mode     core.TenantKeyMode  `json:"mode"`
		Privacy  *core.VendorPrivacy `json:"privacy,omitempty"`
	}{k.ID, k.Tenant, k.Vendor, k.Hint, k.Verified, k.Mode, k.Privacy})
	return b
}

// tenantKeyTarget reads what every write route takes, in order: the audit headers, the caller's right to write the
// tenant's keys, and the tenant. ok is false when it has answered.
func tenantKeyTarget(w http.ResponseWriter, r *http.Request) (p core.Principal, tenant string, audit core.Audit, dryRun, ok bool) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return p, "", audit, false, false
	}
	p = principal(r)
	tenant = r.PathValue("tenant")
	if allowed, msg := tenantKeyWriter(p, tenant); !allowed {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", msg)
		return p, "", audit, false, false
	}
	if tenant == "" || !plainText(tenant, maxCallField) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgTenantPlain)
		return p, "", audit, false, false
	}
	audit = core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	return p, tenant, audit, dryRun, true
}

// liveTenantKey is the live key of (project, tenant, vendor), or nil.
func (a *API) liveTenantKey(ctx context.Context, project, tenant, vendor string) (*core.TenantKey, error) {
	keys, _, err := a.p.Store.ListTenantKeys(ctx, project, tenant, vendor, 1, "")
	if err != nil || len(keys) == 0 {
		return nil, err
	}
	return &keys[0], nil
}

// tenantKeyDryRun is the change the store would write for tenant/vendor, with ID 0: its version is one more than
// the newest change of that name. It writes nothing.
func (a *API) tenantKeyDryRun(ctx context.Context, project, tenant, vendor string, before, after []byte, audit core.Audit) (*core.Change, error) {
	name := tenant + "/" + vendor
	ch := &core.Change{Project: project, Kind: core.KindTenantKey, Name: name, Version: 1, Before: before, After: after,
		Reason: audit.Reason, Actor: audit.Actor, ActorKind: audit.ActorKind, OnBehalfOf: audit.OnBehalfOf,
		CreatedAt: a.p.Clock.Now()}
	prev, err := a.p.Store.ListChanges(ctx, project, core.KindTenantKey, name, 0, 1)
	if err != nil {
		return nil, err
	}
	if len(prev) > 0 {
		ch.Version = prev[0].Version + 1
	}
	return ch, nil
}

// putTenantKey serves PUT /admin/v1/tenants/{tenant}/keys/{vendor}: sets the tenant's key for a vendor. With verify
// (the default) the vendor must not refuse the key. A dry run checks and verifies everything but the cap on live
// keys, which only the store's count under the project's write lock can hold, and stores nothing.
func (a *API) putTenantKey(w http.ResponseWriter, r *http.Request) {
	p, tenant, audit, dryRun, ok := tenantKeyTarget(w, r)
	if !ok {
		return
	}
	// A key is stored only for a tenant a call can name. Mode and revoke keep tenantKeyTarget's check, so a key
	// stored before this rule can still be revoked.
	if !core.ValidTenant(tenant) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgTenantStored)
		return
	}
	project, vendor := p.Project, r.PathValue("vendor")
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	vs, found := snap.Vendors[vendor]
	if !found {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("vendor %s does not exist", vendor))
		return
	}
	var body tenantKeyBody
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if err := checkKeyModeBody(body.Mode, true); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	switch {
	case len(body.Key) > core.MaxTenantKeyBytes:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", fmt.Sprintf("a tenant key is at most %d bytes", core.MaxTenantKeyBytes))
		return
	case body.Key == "" || strings.ContainsFunc(body.Key, func(r rune) bool { return r < 0x20 || r > 0x7e }):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgKeyPrintable)
		return
	}
	privacy, err := checkTenantKeyPrivacy(body.Privacy)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}

	verified := "unverified"
	if body.Verify == nil || *body.Verify {
		got, err := a.p.KeyVerifier.Verify(r.Context(), vs, body.Key)
		switch {
		case errors.Is(err, core.ErrInvalid):
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", vendor+" "+err.Error()) // "fake-k refused this key (401)"
			return
		case err != nil: // the verifier never puts the key in an error
			a.p.Log.Warn("tenant key check failed", "project", project, "vendor", vendor, "err", err)
		case got == "ok":
			verified = "ok"
		}
	}

	id, err := newTenantKeyID()
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	sealed, err := a.p.TenantKeyBox.Seal([]byte(body.Key), secretbox.TenantKeyAAD(project, tenant, vendor, id))
	if err != nil {
		a.p.Log.Error("tenant key seal failed", "project", project, "vendor", vendor)
		writeError(w, FormatAdmin, http.StatusInternalServerError, "internal", "internal error; the server log has the details")
		return
	}
	k := core.TenantKey{ID: id, Project: project, Tenant: tenant, Vendor: vendor, Hint: keyHint(body.Key), Privacy: privacy,
		Verified: verified, Mode: body.Mode, CreatedAt: a.p.Clock.Now(), CreatedBy: p.Name, Sealed: sealed}

	if dryRun {
		live, err := a.liveTenantKey(r.Context(), project, tenant, vendor)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		var before []byte
		switch {
		case live != nil:
			before = tenantKeyChangeJSON(*live)
			if k.Mode == "" {
				k.Mode = live.Mode
			}
		case k.Mode == "":
			k.Mode = core.KeyModeFallback
		}
		ch, err := a.tenantKeyDryRun(r.Context(), project, tenant, vendor, before, tenantKeyChangeJSON(k), audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		k.Sealed = nil
		writeJSON(w, http.StatusOK, tenantKeyWrite{TenantKey: &k, Change: ch})
		return
	}

	stored, ch, err := a.p.Store.PutTenantKey(r.Context(), k, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.refresh(r, project) // this process routes the tenant's calls on the new key at once
	a.p.Log.Info("tenant key set", "project", project, "tenant", tenant, "vendor", vendor, "id", stored.ID, "verified", stored.Verified)
	writeJSON(w, http.StatusOK, tenantKeyWrite{TenantKey: stored, Change: ch})
}

// checkKeyModeBody refuses a mode other than fallback and exclusive (and "" unless allowEmpty).
func checkKeyModeBody(m core.TenantKeyMode, allowEmpty bool) error {
	if m == core.KeyModeFallback || m == core.KeyModeExclusive || (allowEmpty && m == "") {
		return nil
	}
	return fmt.Errorf("mode must be fallback or exclusive, not %q", cut(string(m), 64))
}

// tenantKeyVendor reads the vendor of a mode change or a revoke: only a valid name, since a key of a vendor that was
// deleted can still be changed and revoked. ok is false when it has answered.
func tenantKeyVendor(w http.ResponseWriter, r *http.Request) (string, bool) {
	vendor := r.PathValue("vendor")
	if !core.ValidName(vendor) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgVendorName)
		return "", false
	}
	return vendor, true
}

// patchTenantKey serves PATCH /admin/v1/tenants/{tenant}/keys/{vendor}: changes the live key's mode in place, with
// the same id and sealed value. An unchanged mode answers change null and writes nothing.
func (a *API) patchTenantKey(w http.ResponseWriter, r *http.Request) {
	p, tenant, audit, dryRun, ok := tenantKeyTarget(w, r)
	if !ok {
		return
	}
	vendor, ok := tenantKeyVendor(w, r)
	if !ok {
		return
	}
	var body tenantKeyModeBody
	if err := readJSON(w, r, 4<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if err := checkKeyModeBody(body.Mode, false); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	project := p.Project

	if dryRun {
		live, err := a.liveTenantKey(r.Context(), project, tenant, vendor)
		switch {
		case err != nil:
			a.writeStoreError(w, FormatAdmin, err)
			return
		case live == nil:
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("this tenant has no live key for %s", vendor))
			return
		case live.Mode == body.Mode:
			writeJSON(w, http.StatusOK, tenantKeyWrite{TenantKey: live})
			return
		}
		next := *live
		next.Mode = body.Mode
		ch, err := a.tenantKeyDryRun(r.Context(), project, tenant, vendor, tenantKeyChangeJSON(*live), tenantKeyChangeJSON(next), audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, tenantKeyWrite{TenantKey: &next, Change: ch})
		return
	}

	key, ch, err := a.p.Store.SetTenantKeyMode(r.Context(), project, tenant, vendor, body.Mode, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if ch != nil {
		a.refresh(r, project)
		a.p.Log.Info("tenant key mode set", "project", project, "tenant", tenant, "vendor", vendor, "id", key.ID, "mode", key.Mode)
	}
	writeJSON(w, http.StatusOK, tenantKeyWrite{TenantKey: key, Change: ch})
}

// deleteTenantKey serves DELETE /admin/v1/tenants/{tenant}/keys/{vendor}: revokes the live key and shreds its
// sealed value.
func (a *API) deleteTenantKey(w http.ResponseWriter, r *http.Request) {
	p, tenant, audit, dryRun, ok := tenantKeyTarget(w, r)
	if !ok {
		return
	}
	vendor, ok := tenantKeyVendor(w, r)
	if !ok {
		return
	}
	project := p.Project

	if dryRun {
		live, err := a.liveTenantKey(r.Context(), project, tenant, vendor)
		switch {
		case err != nil:
			a.writeStoreError(w, FormatAdmin, err)
			return
		case live == nil:
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("this tenant has no live key for %s", vendor))
			return
		}
		ch, err := a.tenantKeyDryRun(r.Context(), project, tenant, vendor, tenantKeyChangeJSON(*live), nil, audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, tenantKeyWrite{TenantKey: live, Change: ch})
		return
	}

	key, ch, err := a.p.Store.RevokeTenantKey(r.Context(), project, tenant, vendor, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.refresh(r, project) // drops the key from this process's snapshot, so no call runs on it here
	a.p.Log.Info("tenant key revoked", "project", project, "tenant", tenant, "vendor", vendor, "id", key.ID)
	writeJSON(w, http.StatusOK, tenantKeyWrite{TenantKey: key, Change: ch})
}

// listTenantKeys serves GET /admin/v1/tenants/{tenant}/keys: one tenant's live keys with their health.
func (a *API) listTenantKeys(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	tenant := r.PathValue("tenant")
	if allowed, msg := tenantKeyReader(p, tenant); !allowed {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", msg)
		return
	}
	if tenant == "" || !plainText(tenant, maxCallField) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgTenantPlain)
		return
	}
	a.writeTenantKeys(w, r, p.Project, tenant)
}

// listProjectTenantKeys serves GET /admin/v1/tenant-keys: every live tenant key of the project. The route's role,
// read, is the whole check.
func (a *API) listProjectTenantKeys(w http.ResponseWriter, r *http.Request) {
	a.writeTenantKeys(w, r, principal(r).Project, "")
}

// writeTenantKeys answers one page of live keys, tenant's or ("") the project's, with the vendor, limit and cursor
// queries, and each key's health over the last 30 days. While TenantKeyHealth is not built (an error wrapping
// core.ErrNotFound) the keys are answered without health.
func (a *API) writeTenantKeys(w http.ResponseWriter, r *http.Request, project, tenant string) {
	q := r.URL.Query()
	vendor := q.Get("vendor")
	if vendor != "" && !core.ValidName(vendor) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgVendorName)
		return
	}
	limit := 100
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 500")
			return
		}
		limit = n
	}
	keys, next, err := a.p.Store.ListTenantKeys(r.Context(), project, tenant, vendor, limit, q.Get("cursor"))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var health map[string]core.KeyHealth
	built := false
	if len(keys) > 0 {
		ids := make([]string, len(keys))
		for i, k := range keys {
			ids[i] = k.ID
		}
		health, err = a.p.Store.TenantKeyHealth(r.Context(), project, ids, a.p.Clock.Now().Add(-30*24*time.Hour))
		switch {
		case errors.Is(err, core.ErrNotFound): // not built yet: the keys are still worth listing
		case err != nil:
			a.writeStoreError(w, FormatAdmin, err)
			return
		default:
			built = true
		}
	}
	items := make([]tenantKeyItem, len(keys))
	for i, k := range keys {
		items[i] = tenantKeyItem{TenantKey: k}
		if built {
			h := health[k.ID] // a key with no calls has the zero health
			items[i].Health = &h
		}
	}
	writeJSON(w, http.StatusOK, tenantKeyList{Keys: items, NextCursor: next})
}
