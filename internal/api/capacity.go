// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Learned capacity: what each process saved of the pools' learned limits, the ledger's 429s and share
// of the last hour, and the billing holds in force.

// defaultCeiling is a pool member's ceiling when its limits set no concurrency.
const defaultCeiling = 256

// circuitLister is a gate that lists its open circuits; internal/gate's does.
type circuitLister interface {
	Open(project string) []core.OpenCircuit
}

// listCapacity answers one member per entry of each pool tier of the project's models (by model name,
// tiers and entries in route order), with what the processes saved of its limits, and the project's
// billing holds. A pool runs only a tier's sync entries, so its flex and batch entries are no members.
// It also lists the circuits the gate of this process holds open on the operator's key. With model=,
// only that model's members (404 when it does not exist), and its circuits and the vendor-wide ones;
// with vendor=, only that vendor's members, holds and circuits.
func (a *API) listCapacity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if msg := textFilters(q, "model", "vendor"); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	model, vendor := q.Get("model"), q.Get("vendor")
	ctx, project := r.Context(), principal(r).Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	models := slices.Sorted(maps.Keys(snap.Models))
	if model != "" {
		if _, ok := snap.Models[model]; !ok {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "model "+model+" does not exist")
			return
		}
		models = []string{model}
	}

	saved, err := a.p.Store.ListCapacity(ctx, project, vendor, "")
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	nodes, err := a.p.Store.LiveNodes(ctx)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	live := map[string]bool{}
	for _, n := range nodes {
		live[n.ID] = true
	}
	usage, err := a.p.Store.CapacityUsage(ctx, project, a.p.Clock.Now().Add(-time.Hour))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	type usageKey struct{ model, vendor, vendorModel string }
	used := map[usageKey]core.CapacityUsage{}
	for _, u := range usage {
		used[usageKey{u.Model, u.Vendor, u.VendorModel}] = u
	}

	members := []core.CapacityMember{}
	for _, name := range models {
		spec := snap.Models[name]
		for _, tier := range spec.Route {
			if tier.Pool == nil {
				continue
			}
			tierTries := 0
			for _, rv := range tier.Vendors {
				if rv.LaneOf() == core.LaneSync {
					tierTries += used[usageKey{name, rv.Vendor, targetModel(name, rv)}].Tries
				}
			}
			for _, rv := range tier.Vendors {
				if rv.LaneOf() != core.LaneSync || (vendor != "" && rv.Vendor != vendor) {
					continue
				}
				m := capacityMember(name, rv, *tier.Pool, saved, live)
				u := used[usageKey{name, rv.Vendor, m.VendorModel}]
				m.RateLimitsLastHour = u.RateLimits
				if tierTries > 0 {
					m.ShareLastHour = float64(u.Tries) / float64(tierTries)
				}
				members = append(members, m)
			}
		}
	}

	holds := []core.VendorHold{}
	all, err := a.p.Store.Holds(ctx)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	default:
		for _, h := range all {
			if h.Project == project && (vendor == "" || h.Vendor == vendor) {
				holds = append(holds, h)
			}
		}
	}
	// The circuits are this process's: each keeps its own. A vendor-wide one stops the model's calls too.
	circuits := []core.OpenCircuit{}
	if g, ok := a.p.Gate.(circuitLister); ok {
		for _, c := range g.Open(project) {
			if (vendor == "" || c.Vendor == vendor) && (model == "" || c.Model == model || c.Model == "") {
				circuits = append(circuits, c)
			}
		}
	}
	writeJSON(w, http.StatusOK, core.CapacityList{Members: members, Holds: holds, Circuits: circuits})
}

// targetModel is the vendor's id of the model the entry serves: its vendor model, or the model's name
// when it sets none, as the route engine's target does.
func targetModel(model string, rv core.RouteVendor) string {
	if rv.VendorModel != "" {
		return rv.VendorModel
	}
	return model
}

// capacityMember is the pool entry rv of model with what the processes saved of it. Of the saved rows of
// its vendor and vendor model, only those of the credential saved most recently count (tenant keys, or a
// key that changed, save under other credentials). The live processes' rows add up, since each saves its
// own share; with none live, the newest row stands, with nothing in flight. With no saved row, the member
// shows what a pool starts it at.
func capacityMember(model string, rv core.RouteVendor, pool core.PoolSpec, saved []core.VendorCapacity, live map[string]bool) core.CapacityMember {
	m := core.CapacityMember{Model: model, Vendor: rv.Vendor, VendorModel: targetModel(model, rv), Ceiling: defaultCeiling}
	if rv.Limits.Concurrency > 0 {
		m.Ceiling = float64(rv.Limits.Concurrency)
	}

	// The credential saved most recently, then its rows.
	var credential string
	var newest time.Time
	for _, c := range saved {
		if c.Vendor != m.Vendor || c.VendorModel != m.VendorModel {
			continue
		}
		if credential == "" || c.UpdatedAt.After(newest) || (c.UpdatedAt.Equal(newest) && c.Credential < credential) {
			credential, newest = c.Credential, c.UpdatedAt
		}
	}
	var rows []core.VendorCapacity
	for _, c := range saved {
		if c.Vendor == m.Vendor && c.VendorModel == m.VendorModel && c.Credential == credential {
			rows = append(rows, c)
		}
	}

	if len(rows) == 0 {
		initial, least := pool.Initial, pool.Min
		if initial == 0 {
			initial = 4
		}
		if least == 0 {
			least = 1
		}
		m.Concurrency = min(max(float64(initial), float64(least)), m.Ceiling)
		m.RPM, m.TPM, m.LimitsSource = rv.Limits.RPM, int64(rv.Limits.TPM), "config"
		return m
	}

	last := slices.MaxFunc(rows, func(x, y core.VendorCapacity) int {
		return cmp.Or(x.UpdatedAt.Compare(y.UpdatedAt), cmp.Compare(y.Node, x.Node))
	})
	anyLive := false
	for _, c := range rows {
		if live[c.Node] {
			anyLive = true
			m.Concurrency += c.Concurrency
			m.RPM += c.RPM
			m.TPM += c.TPM
			m.InFlight += c.InFlight
		}
		if c.LastRateLimitAt != nil && (m.LastRateLimitAt == nil || c.LastRateLimitAt.After(*m.LastRateLimitAt)) {
			at := *c.LastRateLimitAt
			m.LastRateLimitAt = &at
		}
	}
	if !anyLive {
		m.Concurrency, m.RPM, m.TPM = last.Concurrency, last.RPM, last.TPM
	}
	savedAt := last.UpdatedAt
	m.LimitsSource, m.SavedAt = last.LimitsSource, &savedAt
	return m
}

// resetCapacity forgets the limits learned for one vendor, or one vendor model of it, in every process,
// with a change row of kind capacity. The vendor must exist in the project.
func (a *API) resetCapacity(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body core.CapacityReset
	if err := readJSON(w, r, 4<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.Vendor == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "vendor is required")
		return
	}
	p := principal(r)
	snap, err := a.p.Registry.Snapshot(p.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if _, ok := snap.Vendors[body.Vendor]; !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "vendor "+body.Vendor+" does not exist")
		return
	}
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	ch, err := a.p.Store.ResetCapacity(r.Context(), p.Project, body, audit, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun {
		a.p.Log.Info("capacity reset", "project", p.Project, "vendor", body.Vendor, "vendor_model", body.VendorModel, "actor", p.Name)
	}
	writeJSON(w, http.StatusOK, struct {
		Change *core.Change `json:"change"`
	}{ch})
}
