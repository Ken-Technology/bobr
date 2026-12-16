// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// objectKind reads {kind}: one of core.AllKinds. Keys and secrets are not objects.
func objectKind(r *http.Request) (core.Kind, error) {
	k := core.Kind(r.PathValue("kind"))
	if !slices.Contains(core.AllKinds, k) {
		return "", fmt.Errorf("unknown kind %q; an object kind is one of %s", k, core.JoinKinds(core.AllKinds))
	}
	return k, nil
}

// maxAuditField is the most bytes X-Bobr-Reason and X-Bobr-On-Behalf-Of may have.
const maxAuditField = 1000

// audited reads what every audited write takes: X-Bobr-Reason (required), X-Bobr-On-Behalf-Of and ?dry_run.
// A write by the change role names who it is for: a key must send X-Bobr-On-Behalf-Of, and a signed-in person
// who sends none acts for themselves. A call key's writes (picks, tenant keys, a budget or prompts grant) need
// none. Each header must be at most 1,000 bytes of valid UTF-8 with no control characters.
func audited(r *http.Request) (reason, onBehalfOf string, dryRun bool, err error) {
	reason = strings.TrimSpace(r.Header.Get(core.HeaderReason))
	onBehalfOf = strings.TrimSpace(r.Header.Get(core.HeaderOnBehalf))
	if reason == "" {
		return "", "", false, errors.New(core.HeaderReason + " is required")
	}
	if p, ok := PrincipalFrom(r.Context()); ok && onBehalfOf == "" && p.Role == core.RoleChange {
		if p.Kind != "user" {
			return "", "", false, errors.New(core.HeaderOnBehalf +
				" is required for a change key: name the person or issue the change is for")
		}
		onBehalfOf = p.Name
	}
	for _, h := range [][2]string{{core.HeaderReason, reason}, {core.HeaderOnBehalf, onBehalfOf}} {
		if !plainText(h[1], maxAuditField) {
			return "", "", false, fmt.Errorf("%s must be at most %d bytes of valid UTF-8, with no control characters", h[0], maxAuditField)
		}
	}
	if v := r.URL.Query().Get("dry_run"); v != "" {
		if dryRun, err = strconv.ParseBool(v); err != nil {
			return "", "", false, errors.New("dry_run must be true or false")
		}
	}
	return reason, onBehalfOf, dryRun, nil
}

func (a *API) listObjects(w http.ResponseWriter, r *http.Request) {
	kind, err := objectKind(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	project := principal(r).Project
	objs, err := a.p.Store.ListObjects(r.Context(), project, kind)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	snap, _ := a.p.Registry.Snapshot(project) // nil when it cannot be read: the objects answer without former names
	for i := range objs {
		objs[i].FormerNames = formerNamesOf(snap, kind, objs[i].Name)
	}
	writeJSON(w, http.StatusOK, objs)
}

// getObject answers one live object with its former names. A former name of a renamed object answers 404 that
// says what it was renamed to.
func (a *API) getObject(w http.ResponseWriter, r *http.Request) {
	kind, err := objectKind(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", err.Error())
		return
	}
	project, name := principal(r).Project, r.PathValue("name")
	obj, err := a.readObject(r.Context(), project, kind, name)
	snap, _ := a.p.Registry.Snapshot(project) // nil when it cannot be read: the object answers without former names
	if errors.Is(err, core.ErrNotFound) {
		if cur, renamed := snap.CurrentName(kind, name); renamed {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found",
				fmt.Sprintf("%s %s does not exist: it was renamed to %s", kind, name, cur))
			return
		}
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	obj.FormerNames = formerNamesOf(snap, kind, obj.Name)
	writeJSON(w, http.StatusOK, obj)
}

// formerNamesOf lists the former names that still stand for the object of kind called name, sorted: a former name
// a live object holds again stands for that object, so it is left out, as CurrentName leaves it. nil when snap is
// nil or none does.
func formerNamesOf(snap *core.Snapshot, kind core.Kind, name string) []string {
	if snap == nil {
		return nil
	}
	var out []string
	for _, former := range snap.FormerNames.Of(kind, name) {
		if cur, renamed := snap.CurrentName(kind, former); renamed && cur == name {
			out = append(out, former)
		}
	}
	return out
}

// readObject reads one live object. The settings object always reads as existing: before its first write,
// or after a delete, it is version 0 with the spec {}, so a GET shows it and a PATCH creates it. Any other
// object that does not exist is core.ErrNotFound.
func (a *API) readObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := a.p.Store.GetObject(ctx, project, kind, name)
	if errors.Is(err, core.ErrNotFound) && kind == core.KindSettings && name == "project" {
		return &core.Object{Project: project, Kind: kind, Name: name, Spec: json.RawMessage(`{}`)}, nil
	}
	return obj, err
}

func (a *API) putObject(w http.ResponseWriter, r *http.Request) {
	in, ok := a.objectWrite(w, r)
	if !ok {
		return
	}
	if in.OriginAt, in.OriginBy, ok = a.headerOrigin(w, r); !ok {
		return
	}
	var body struct {
		Spec            json.RawMessage `json:"spec"`
		ExpectedVersion *int64          `json:"expected_version"`
	}
	if err := readJSON(w, r, 1<<20, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if len(body.Spec) == 0 || string(body.Spec) == "null" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "spec is required")
		return
	}
	in.Spec, in.ExpectedVersion = body.Spec, body.ExpectedVersion
	if in.Kind == core.KindPrompt {
		in.ActorGrants = principal(r).Grants // prompts: a prompts grant writes a version of a prompt it covers
	}
	a.writeObject(w, r, in)
}

func (a *API) deleteObject(w http.ResponseWriter, r *http.Request) {
	in, ok := a.objectWrite(w, r)
	if !ok {
		return
	}
	in.Delete = true
	if v := r.URL.Query().Get("expected_version"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "expected_version must be a whole number, 0 or more")
			return
		}
		in.ExpectedVersion = &n
	}
	a.writeObject(w, r, in)
}

// objectWrite reads the parts a PUT and a DELETE share. It answers the error itself and returns false on a bad request.
func (a *API) objectWrite(w http.ResponseWriter, r *http.Request) (core.PutObject, bool) {
	kind, err := objectKind(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", err.Error())
		return core.PutObject{}, false
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return core.PutObject{}, false
	}
	p := principal(r)
	return core.PutObject{Project: p.Project, Kind: kind, Name: r.PathValue("name"), Reason: reason,
		Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun}, true
}

// writeObject runs one registry write and answers it. Below admin, the write is pinned to the
// version the role check read (checkAdmin already answered conflict for any other expected
// version), so a write that lands in between (an admin turning sensitive on, say) answers
// conflict instead of being undone.
func (a *API) writeObject(w http.ResponseWriter, r *http.Request, in core.PutObject) {
	a.writeObjectWith(w, r, in, "the spec equals the stored one", nil)
}

// writeObjectWith is writeObject with the message of its no_change answer and the warnings its 200 answer starts
// with, which the write's own warnings follow: the label route's "<label> already names v<N>" and the failed
// advisory checks of its move.
func (a *API) writeObjectWith(w http.ResponseWriter, r *http.Request, in core.PutObject, noChange string, warnings []core.CheckResult) {
	version, ok := a.checkAdmin(w, r, movedObject(in))
	if !ok {
		return
	}
	if !RoleAtLeast(principal(r).Role, core.RoleAdmin) {
		in.ExpectedVersion = &version
	}
	obj, ch, err := a.p.Store.Put(ab.CollectWarnings(r.Context(), &warnings), in)
	if errors.Is(err, core.ErrNoChange) {
		writeJSON(w, http.StatusOK, struct {
			Error   errorDetail  `json:"error"`
			Changed bool         `json:"changed"`
			Object  *core.Object `json:"object"`
		}{errorDetail{Code: "no_change", Message: noChange}, false, obj})
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !in.DryRun {
		warnings = append(warnings, a.refresh(r, in.Project)...)
	}
	writeJSON(w, http.StatusOK, struct {
		Object   *core.Object       `json:"object"`
		Change   *core.Change       `json:"change"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{obj, ch, warnings})
}
