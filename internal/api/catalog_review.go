// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/inbox"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// The review queue: what bobr would not decide alone, and a person's accept or reject.

// reviewStatuses are the values the list's status query takes; "all" is the default.
var reviewStatuses = []string{"open", "accepted", "rejected", "closed", "all"}

// reviewKinds are the kinds of review item.
var reviewKinds = []string{"unmatched", "conflict", "tie", "hold", "probe", "guard"}

// reviewResult is the answer of an accept or a reject: the item, and the change and run accepting it made.
type reviewResult struct {
	Item     core.ReviewItem    `json:"item"`
	Change   *core.Change       `json:"change"`
	Run      *core.CatalogRun   `json:"run"`
	Warnings []core.CheckResult `json:"warnings,omitempty"` // registry_reload when the reload after an accept failed
}

// catalogReview lists the project's review items and the server's: GET /admin/v1/catalog/review. With source, it
// lists only the guard items of that catalog source, every one, as a held source's inbox item opens it.
func (a *API) catalogReview(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	status, kind, source := q.Get("status"), q.Get("kind"), q.Get("source")
	if status == "" {
		status = "all"
	}
	if !slices.Contains(reviewStatuses, status) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "status must be open, accepted, rejected, closed or all")
		return
	}
	if kind != "" && !slices.Contains(reviewKinds, kind) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "kind must be unmatched, conflict, tie, hold, probe or guard")
		return
	}
	project := principal(r).Project
	query := core.ReviewQuery{Project: project, Status: status, Kind: kind}
	if source != "" {
		// A held source's items, every one. Only a guard item names a source, so the read takes guard items alone,
		// not every unmatched id of every gateway.
		query.All, query.Kind = true, cmp.Or(kind, "guard")
	}
	items, err := a.p.Store.ListReview(r.Context(), query)
	if err == nil && source != "" {
		items = slices.DeleteFunc(items, func(it core.ReviewItem) bool { return it.Kind != "guard" || guardSourceOf(it) != source })
	}
	if err == nil {
		items, err = cat.WithSuggestions(r.Context(), project, items)
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	snap, ok := a.readSnapshot(project)
	if !ok {
		snap = nil // the routes are not known: routed stays unset
	}
	inbox.DescribeReview(items, snap)
	writeJSON(w, http.StatusOK, struct {
		Items []core.ReviewItem `json:"items"`
	}{items})
}

// guardSourceOf is the source a guard item's details name; "" for none.
func guardSourceOf(it core.ReviewItem) string {
	var d struct {
		Source string `json:"source"`
	}
	_ = json.Unmarshal(it.Details, &d)
	return d.Source
}

// reviewAction reads what an accept and a reject share: the id, the audit headers and the body, which it
// returns as read (at most 4 KB). It answers a bad request itself and returns false.
func (a *API) reviewAction(w http.ResponseWriter, r *http.Request) (modelcat.ReviewAction, []byte, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "review item id must be a positive whole number")
		return modelcat.ReviewAction{}, nil, false
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return modelcat.ReviewAction{}, nil, false
	}
	const limit = 4 << 10
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		msg := "the body could not be read: " + err.Error()
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			msg = fmt.Sprintf("the body is larger than %d bytes", limit)
		}
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return modelcat.ReviewAction{}, nil, false
	}
	p := principal(r)
	return modelcat.ReviewAction{Project: p.Project, Role: p.Role, ID: id, Actor: p.Name, ActorKind: p.Kind, Reason: reason,
		OnBehalfOf: onBehalfOf, DryRun: dryRun, Prober: a}, bytes.TrimSpace(body), true
}

// writeReviewError answers a review action's error: ErrForbidden is 403, the rest as the store's.
func (a *API) writeReviewError(w http.ResponseWriter, err error) {
	if errors.Is(err, modelcat.ErrForbidden) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", err.Error())
		return
	}
	a.writeStoreError(w, FormatAdmin, err)
}

// openItem reads the item act names and checks it is open and the caller may act on it. It answers otherwise.
func (a *API) openItem(w http.ResponseWriter, r *http.Request, cat *modelcat.Service, act modelcat.ReviewAction, verb string) (core.ReviewItem, bool) {
	item, err := cat.Item(r.Context(), act.Project, act.ID)
	if err == nil && item.Status != "open" {
		err = core.Errorf(core.ErrConflict, "review item %d is already %s", item.ID, item.Status)
	}
	if err == nil {
		err = cat.CheckScope(r.Context(), act, item, verb)
	}
	if err != nil {
		a.writeReviewError(w, err)
		return core.ReviewItem{}, false
	}
	return item, true
}

// acceptReview does what an item proposes: POST /admin/v1/catalog/review/{id}/accept. An unmatched id gets the
// vendor's map entry (one audited vendor write), a guard runs its source again with the guards skipped (a held
// price's writes that price and answers no run), and any other kind is only closed.
func (a *API) acceptReview(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	act, body, ok := a.reviewAction(w, r)
	if !ok {
		return
	}
	if len(body) > 0 {
		var in struct {
			Identity string `json:"identity"`
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if err := readJSON(w, r, 4<<10, &in); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
			return
		}
		act.Identity = in.Identity
	}
	item, ok := a.openItem(w, r, cat, act, "accepting")
	if !ok {
		return
	}
	if item.Kind == "unmatched" {
		a.acceptUnmatched(w, r, cat, act, item)
		return
	}
	if act.Identity != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "identity is only taken when accepting an unmatched id")
		return
	}
	res := reviewResult{}
	var err error
	if item.Kind == "guard" {
		var run core.CatalogRun
		// A held price's accept writes its price and makes no run: run stays null.
		if run, res.Item, err = cat.AcceptGuard(r.Context(), act, item); err == nil && run.ID != 0 {
			res.Run = &run
		}
	} else {
		res.Item, err = cat.Resolve(r.Context(), act, item, "accepted")
	}
	if err != nil {
		a.writeReviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// acceptUnmatched maps an unmatched listed id to act.Identity in its vendor's catalog.map, then closes the item.
func (a *API) acceptUnmatched(w http.ResponseWriter, r *http.Request, cat *modelcat.Service, act modelcat.ReviewAction, item core.ReviewItem) {
	ctx := r.Context()
	var d struct {
		Vendor string `json:"vendor"`
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(item.Details, &d)
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	switch {
	case d.Reason == "moving alias":
		invalid(item.Subject + " is a moving alias: its target changes without notice, so it cannot be mapped; reject it instead")
		return
	case act.Identity == "":
		invalid("identity is required to accept an unmatched id")
		return
	case !core.ValidIdentity(act.Identity):
		invalid("identity must be <lab>/<model>")
		return
	}
	if _, err := a.p.Store.GetCatalogModel(ctx, act.Identity); errors.Is(err, core.ErrNotFound) {
		invalid("identity " + act.Identity + " is not in the catalog")
		return
	} else if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	vendor, err := a.p.Store.GetObject(ctx, act.Project, core.KindVendor, d.Vendor)
	if errors.Is(err, core.ErrNotFound) {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", "vendor "+d.Vendor+" no longer exists; reject the item instead")
		return
	} else if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// The map is keyed by the id the match rules read: the listing's base id when it has one.
	key := d.ID
	listings, err := a.p.Store.ListListings(ctx, act.Project, d.Vendor)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if i := slices.IndexFunc(listings, func(l core.Listing) bool { return l.VendorModel == d.ID }); i >= 0 && listings[i].BaseID != "" {
		key = listings[i].BaseID
	}
	patch, err := json.Marshal(map[string]any{"catalog": map[string]any{"map": map[string]string{key: act.Identity}}})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	spec, err := mergePatch(vendor.Spec, patch)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	_, change, err := a.p.Store.Put(ctx, core.PutObject{Project: act.Project, Kind: core.KindVendor, Name: d.Vendor, Spec: spec,
		Reason: act.Reason, Actor: act.Actor, ActorKind: act.ActorKind, ActorRole: act.Role, OnBehalfOf: act.OnBehalfOf,
		ExpectedVersion: &vendor.Version, DryRun: act.DryRun})
	switch {
	case errors.Is(err, core.ErrNoChange): // the map already says so: no change row
		change = nil
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	res := reviewResult{Change: change}
	if change != nil && !act.DryRun {
		res.Warnings = a.refresh(r, act.Project)
	}
	if res.Item, err = cat.Resolve(ctx, act, item, "accepted"); err != nil {
		a.writeReviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// rejectReview closes an item and changes nothing else: POST /admin/v1/catalog/review/{id}/reject. With
// undo=true it reopens a rejected unmatched item instead.
func (a *API) rejectReview(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	act, body, ok := a.reviewAction(w, r)
	if !ok {
		return
	}
	if len(body) > 0 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "reject takes no body")
		return
	}
	undo := false
	if v := r.URL.Query().Get("undo"); v != "" {
		var err error
		if undo, err = strconv.ParseBool(v); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "undo must be true or false")
			return
		}
	}
	if !undo {
		item, ok := a.openItem(w, r, cat, act, "rejecting")
		if !ok {
			return
		}
		res := reviewResult{}
		var err error
		if res.Item, err = cat.Resolve(r.Context(), act, item, "rejected"); err != nil {
			a.writeReviewError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	// Unmatched items are projects' today; a server-wide one would need the admin role in the catalog admin project.
	item, err := cat.Item(r.Context(), act.Project, act.ID)
	if err == nil && (item.Kind != "unmatched" || item.Status != "rejected") {
		err = core.Errorf(core.ErrConflict, "review item %d is not a rejected unmatched item, so it cannot be reopened", item.ID)
	}
	if err == nil {
		err = cat.CheckScope(r.Context(), act, item, "reopening")
	}
	if err == nil {
		item, err = cat.Resolve(r.Context(), act, item, "open")
	}
	if err != nil {
		a.writeReviewError(w, err)
		return
	}
	if !act.DryRun {
		a.p.Log.Info("review item reopened", "project", act.Project, "id", act.ID, "by", act.Actor, "reason", act.Reason)
	}
	writeJSON(w, http.StatusOK, reviewResult{Item: item})
}
