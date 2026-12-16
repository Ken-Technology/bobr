// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Stored picks: PUT, DELETE and GET /admin/v1/picks. Each needs only the call role: a stored pick is bounded by the
// allow-list and gives no more power than a per-call pick. A key bound to a tenant acts only for that tenant.

// pickBody is the body of PUT /admin/v1/picks.
type pickBody struct {
	Operation string `json:"operation"`
	Group     string `json:"group"`
	Tenant    string `json:"tenant"`
	Entity    string `json:"entity"`
	Model     string `json:"model"`
}

// pickWrite is the answer of PUT and DELETE /admin/v1/picks.
type pickWrite struct {
	Pick     *core.Pick         `json:"pick"`
	Change   *core.Change       `json:"change"`             // null when nothing changed
	Warnings []core.CheckResult `json:"warnings,omitempty"` // registry_reload when the reload after the write failed
}

// pickList is the answer of GET /admin/v1/picks.
type pickList struct {
	Picks      []core.Pick `json:"picks"`
	NextCursor string      `json:"next_cursor"`
}

// maxPickBody is the most bytes a PUT /admin/v1/picks body may have.
const maxPickBody = 16 << 10

// pickNameRule is the rule a name breaks, without echoing the name.
const pickNameRule = "must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"

// pickRefusal is a 4xx answer of a picks route.
type pickRefusal struct {
	status        int
	code, message string
}

func (r *pickRefusal) write(w http.ResponseWriter) {
	writeError(w, FormatAdmin, r.status, r.code, r.message)
}

func invalidPick(format string, args ...any) *pickRefusal {
	return &pickRefusal{http.StatusBadRequest, "invalid", fmt.Sprintf(format, args...)}
}

// pickTenant applies a tenant-bound key to the tenant a picks request names: "" becomes the key's tenant,
// and false means the key may not act for that tenant.
func pickTenant(p core.Principal, tenant string) (string, bool) {
	if tenant == "" {
		tenant = p.Tenant
	}
	return tenant, tenantAllowed(p, tenant)
}

// pickInput checks what every picks route takes: the key's tenant rule, then tenant and entity as plain text of at
// most 256 bytes, then operation, group and model as names when given. It sets pk.Tenant from pickTenant. The
// store's checks stay the backstop.
func pickInput(p core.Principal, pk *core.Pick) *pickRefusal {
	tenant, ok := pickTenant(p, pk.Tenant)
	if !ok {
		return &pickRefusal{http.StatusForbidden, "forbidden", errTenantBound.Error()}
	}
	pk.Tenant = tenant
	for _, f := range [][2]string{{"tenant", pk.Tenant}, {"entity", pk.Entity}} {
		if !plainText(f[1], maxCallField) {
			return invalidPick("%s must be at most %d bytes of plain text", f[0], maxCallField)
		}
	}
	for _, f := range [][2]string{{"operation", pk.Operation}, {"group", pk.Group}, {"model", pk.Model}} {
		if f[1] != "" && !core.ValidName(f[1]) {
			return invalidPick("%s %s", f[0], pickNameRule)
		}
	}
	return nil
}

// pickStored checks the tenant and entity of a pick to store with core.ValidTenant, so a pick is stored only for
// values a call can carry. Delete and list keep pickInput's check, so a pick stored before this rule can still be
// found and deleted.
func pickStored(pk core.Pick) *pickRefusal {
	for _, f := range [][2]string{{"tenant", pk.Tenant}, {"entity", pk.Entity}} {
		if !core.ValidTenant(f[1]) {
			return invalidPick("%s must be at most %d bytes of plain text, with no space at either end", f[0], maxCallField)
		}
	}
	return nil
}

// pickScope checks the scope of a pick to write or delete: exactly one of operation and group, and a tenant, an
// entity or both. The messages are the store's.
func pickScope(pk core.Pick) *pickRefusal {
	switch {
	case pk.Operation != "" && pk.Group != "":
		return invalidPick("a pick names an operation or a group, not both")
	case pk.Operation == "" && pk.Group == "":
		return invalidPick("a pick names an operation or a group")
	case pk.Tenant == "" && pk.Entity == "":
		return invalidPick("a pick names a tenant, an entity or both")
	}
	return nil
}

// pickAllowed checks model against the effective allow-list of the pick's scope and answers the 400 message when it
// is not allowed, or an error for a scope that does not exist.
//
// An operation pick is checked against what modelcat.ResolveFrom answers for the operation's stable variant, for
// this tenant and entity: the operation's own model (a family's current model) and merged settings before any
// pick. The resolver chain is not used, since it would apply the stored pick itself. A group pick has no
// operation, so registry.GroupSettings gives its list. Each call checks again against its own variant's list, so a
// registry write between this check and the store write, which can make the pick stale at once, is harmless: a
// stale pick never fails a call.
func (a *API) pickAllowed(snap *core.Snapshot, pk core.Pick) (msg string, err error) {
	var own, scope string
	var policy *core.PickPolicy
	var typ core.OperationType
	if pk.Operation != "" {
		op, ok := snap.Operations[pk.Operation]
		if !ok {
			return "", core.Errorf(core.ErrNotFound, "operation %s does not exist", pk.Operation)
		}
		t := op.Type
		if t == "" {
			t = core.TypeChat
		}
		res, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: snap.Project, Operation: pk.Operation, Type: t,
			Tenant: pk.Tenant, Entity: pk.Entity, Fallback: true})
		if err != nil {
			return "", err
		}
		own, policy, typ, scope = res.ModelName, res.Settings.Picks, res.Type, "operation "+pk.Operation
	} else {
		if _, ok := snap.Groups[pk.Group]; !ok {
			return "", core.Errorf(core.ErrNotFound, "group %s does not exist", pk.Group)
		}
		s := registry.GroupSettings(snap, pk.Group, pk.Tenant, pk.Entity)
		own, policy, scope = s.Model, s.Picks, "group "+pk.Group
	}
	if pk.Model == own {
		return "", nil
	}
	if _, ok := core.AllowedPick(policy, own, pk.Model); !ok {
		if policy == nil || len(policy.Models) == 0 {
			return scope + " allows no picks", nil
		}
		var allowed []string
		if own != "" {
			allowed = append(allowed, own)
		}
		for _, m := range policy.Models {
			if !slices.Contains(allowed, m.Model) {
				allowed = append(allowed, m.Model)
			}
		}
		return fmt.Sprintf("model %s is not allowed for %s; allowed: %s", pk.Model, scope, strings.Join(allowed, ", ")), nil
	}
	spec, ok := snap.Models[pk.Model]
	if !ok {
		return fmt.Sprintf("model %s is not registered", pk.Model), nil
	}
	if typ != "" && !slices.Contains(spec.Types, typ) {
		return fmt.Sprintf("model %s does not serve %s calls", pk.Model, typ), nil
	}
	return "", nil
}

// pickChangeName is the name of a pick's change row, as the store writes it: "operation=support.pickable tenant=t2
// entity=e9", the empty parts left out.
func pickChangeName(p core.Pick) string {
	var parts []string
	for _, f := range [][2]string{{"operation", p.Operation}, {"group", p.Group}, {"tenant", p.Tenant}, {"entity", p.Entity}} {
		if f[1] != "" {
			parts = append(parts, f[0]+"="+f[1])
		}
	}
	return strings.Join(parts, " ")
}

// pickChangeJSON is what a pick's change row holds, as the store writes it: {"operation","group","tenant","entity",
// "model"}, empty ones left out.
func pickChangeJSON(p core.Pick) []byte {
	b, _ := json.Marshal(struct {
		Operation string `json:"operation,omitempty"`
		Group     string `json:"group,omitempty"`
		Tenant    string `json:"tenant,omitempty"`
		Entity    string `json:"entity,omitempty"`
		Model     string `json:"model,omitempty"`
	}{p.Operation, p.Group, p.Tenant, p.Entity, p.Model})
	return b
}

// pickDryRun is the change the store would write for a pick going from before to after (nil for none), with ID 0
// and the version one more than the newest change of that name. It writes nothing.
func (a *API) pickDryRun(ctx context.Context, project string, before, after *core.Pick, audit core.Audit) (*core.Change, error) {
	scope := before
	if scope == nil {
		scope = after
	}
	ch := &core.Change{Project: project, Kind: core.KindPick, Name: pickChangeName(*scope), Version: 1,
		Reason: audit.Reason, Actor: audit.Actor, ActorKind: audit.ActorKind, OnBehalfOf: audit.OnBehalfOf,
		CreatedAt: a.p.Clock.Now().UTC()}
	if before != nil {
		ch.Before = pickChangeJSON(*before)
	}
	if after != nil {
		ch.After = pickChangeJSON(*after)
	}
	prev, err := a.p.Store.ListChanges(ctx, project, core.KindPick, ch.Name, 0, 1)
	if err != nil {
		return nil, err
	}
	if len(prev) > 0 {
		ch.Version = prev[0].Version + 1
	}
	return ch, nil
}

// putPick serves PUT /admin/v1/picks: stores a model for a tenant, an entity or both, on an operation or a group.
// The model must be the scope's own model or in its effective allow-list when written (pickAllowed); the check is
// here, since the store does not build the registry snapshot. A model alias is stored as its model.
func (a *API) putPick(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body pickBody
	if err := readJSON(w, r, maxPickBody, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	snap, err := a.p.Registry.Snapshot(p.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// An alias is stored as its model. A thinking level is the call's: a stored pick takes none.
	model := body.Model
	if strings.Contains(model, "@") {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "model must be a model name or alias with no @level: a stored pick sets no thinking level")
		return
	}
	if m, ok := snap.ModelByName(model); ok {
		model = m
	}
	pk := core.Pick{Project: p.Project, Operation: body.Operation, Group: body.Group, Tenant: body.Tenant, Entity: body.Entity, Model: model}
	if bad := pickInput(p, &pk); bad != nil {
		bad.write(w)
		return
	}
	pickRenamed(w, snap, &pk)
	if bad := pickStored(pk); bad != nil {
		bad.write(w)
		return
	}
	if bad := pickScope(pk); bad != nil {
		bad.write(w)
		return
	}
	if pk.Model == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "model is required")
		return
	}
	msg, err := a.pickAllowed(snap, pk)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, core.CodePickNotAllowed, msg)
		return
	}
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}

	if dryRun {
		// A dry run reads the snapshot and the change log and writes nothing. It does not count against the cap:
		// the store has no count in its interface, and a dry run must not write.
		cur, exists := snap.Picks[core.PickKey(pk.Operation, pk.Group, pk.Tenant, pk.Entity)]
		if exists && cur.Model == pk.Model {
			writeJSON(w, http.StatusOK, pickWrite{Pick: &cur})
			return
		}
		next := pk
		next.SetAt, next.SetBy = a.p.Clock.Now().UTC(), p.Name
		var before *core.Pick
		if exists {
			before = &cur
		}
		ch, err := a.pickDryRun(r.Context(), p.Project, before, &next, audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, pickWrite{Pick: &next, Change: ch})
		return
	}

	stored, ch, err := a.p.Store.PutPick(r.Context(), pk, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var warnings []core.CheckResult
	if ch != nil {
		// The entity stays out of the log.
		a.p.Log.Info("pick set", "project", p.Project, "operation", pk.Operation, "group", pk.Group, "tenant", pk.Tenant, "model", pk.Model)
		warnings = a.refresh(r, p.Project)
	}
	writeJSON(w, http.StatusOK, pickWrite{Pick: stored, Change: ch, Warnings: warnings})
}

// pickQuery reads the scope a DELETE or GET names in its query.
func pickQuery(p core.Principal, q url.Values) core.Pick {
	return core.Pick{Project: p.Project, Operation: q.Get("operation"), Group: q.Get("group"), Tenant: q.Get("tenant"), Entity: q.Get("entity")}
}

// pickRenamed maps the operation and the group a picks request names to their current names, as a call reads them,
// and notes each former name on the answer with X-Bobr-Renamed. A name nothing holds stays as it is, so a delete of
// a pick whose operation is gone still finds it. snap may be nil: the names then stay as they are.
func pickRenamed(w http.ResponseWriter, snap *core.Snapshot, pk *core.Pick) {
	for _, f := range []struct {
		kind core.Kind
		name *string
	}{{core.KindOperation, &pk.Operation}, {core.KindGroup, &pk.Group}} {
		if *f.name == "" {
			continue
		}
		if cur, renamed := snap.CurrentName(f.kind, *f.name); renamed {
			w.Header().Add(core.HeaderRenamed, core.RenamedNote(f.kind, *f.name, cur))
			*f.name = cur
		}
	}
}

// deletePick serves DELETE /admin/v1/picks: deletes one stored pick. The operation or group need not exist any more.
// A former name of a renamed operation or group finds the pick under its current name (pickRenamed).
func (a *API) deletePick(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	pk := pickQuery(p, r.URL.Query())
	if bad := pickInput(p, &pk); bad != nil {
		bad.write(w)
		return
	}
	// A snapshot that cannot be read leaves the names as given, so the delete still runs; a dry run needs it.
	snap, snapErr := a.p.Registry.Snapshot(p.Project)
	pickRenamed(w, snap, &pk)
	if bad := pickScope(pk); bad != nil {
		bad.write(w)
		return
	}
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}

	if dryRun {
		if snapErr != nil {
			a.writeStoreError(w, FormatAdmin, snapErr)
			return
		}
		cur, ok := snap.Picks[core.PickKey(pk.Operation, pk.Group, pk.Tenant, pk.Entity)]
		if !ok {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "there is no stored pick for this scope")
			return
		}
		ch, err := a.pickDryRun(r.Context(), p.Project, &cur, nil, audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, pickWrite{Pick: &cur, Change: ch})
		return
	}

	gone, ch, err := a.p.Store.DeletePick(r.Context(), pk, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.p.Log.Info("pick deleted", "project", p.Project, "operation", pk.Operation, "group", pk.Group, "tenant", pk.Tenant, "model", gone.Model)
	writeJSON(w, http.StatusOK, pickWrite{Pick: gone, Change: ch, Warnings: a.refresh(r, p.Project)})
}

// listPicks serves GET /admin/v1/picks: the stored picks, a page at a time. A key bound to a tenant lists only its
// own tenant's picks. A former name of a renamed operation or group lists the picks under its current name
// (pickRenamed).
func (a *API) listPicks(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	q := r.URL.Query()
	pk := pickQuery(p, q)
	if bad := pickInput(p, &pk); bad != nil {
		bad.write(w)
		return
	}
	snap, _ := a.p.Registry.Snapshot(p.Project) // nil when it cannot be read: the names filter as given
	pickRenamed(w, snap, &pk)
	limit := 100
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 500")
			return
		}
		limit = n
	}
	picks, next, err := a.p.Store.ListPicks(r.Context(), p.Project, core.PickFilter{Operation: pk.Operation, Group: pk.Group,
		Tenant: pk.Tenant, Entity: pk.Entity, Limit: limit, Cursor: q.Get("cursor")})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if picks == nil {
		picks = []core.Pick{}
	}
	writeJSON(w, http.StatusOK, pickList{Picks: picks, NextCursor: next})
}
