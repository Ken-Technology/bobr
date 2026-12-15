// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registryfile"
)

// exportRegistry answers every live object of the project as registry file documents: a YAML stream, or a JSON
// array when Accept names application/json. Objects come in the order of core.AllKinds, then by name.
func (a *API) exportRegistry(w http.ResponseWriter, r *http.Request) {
	project := principal(r).Project
	docs := []registryfile.Document{}
	for _, kind := range core.AllKinds {
		objs, err := a.p.Store.ListObjects(r.Context(), project, kind)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		for _, o := range objs {
			// Through a map, so the JSON form has its keys sorted like the YAML form.
			var spec any
			dec := json.NewDecoder(bytes.NewReader(o.Spec))
			dec.UseNumber()
			if err := dec.Decode(&spec); err != nil {
				a.writeStoreError(w, FormatAdmin, fmt.Errorf("export %s %s: %w", kind, o.Name, err))
				return
			}
			sorted, err := json.Marshal(spec)
			if err != nil {
				a.writeStoreError(w, FormatAdmin, fmt.Errorf("export %s %s: %w", kind, o.Name, err))
				return
			}
			docs = append(docs, registryfile.Document{Kind: kind, Name: o.Name, Spec: sorted})
		}
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, docs)
		return
	}
	out, err := registryfile.Encode(docs)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, fmt.Errorf("export: %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// applyRegistry applies registry file documents in one transaction, and answers the changes it made or, on a dry
// run, would make. A file that leaves a name pointing nowhere is refused whole, by the store.
func (a *API) applyRegistry(w http.ResponseWriter, r *http.Request) {
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		invalid(err.Error())
		return
	}
	prune := false
	if v := r.URL.Query().Get("prune"); v != "" {
		if prune, err = strconv.ParseBool(v); err != nil {
			invalid("prune must be true or false")
			return
		}
	}
	docs, err := readApplyBody(w, r)
	if err != nil {
		invalid(err.Error())
		return
	}
	if prune && len(docs) == 0 {
		invalid("the file holds no documents: with prune it would delete every object")
		return
	}
	seen := map[core.Kind]map[string]bool{}
	for i, d := range docs {
		switch {
		case !slices.Contains(core.AllKinds, d.Kind):
			invalid(fmt.Sprintf("document %d: unknown kind %q", i+1, d.Kind))
			return
		case !core.ValidObjectName(d.Kind, d.Name) && (d.Kind == core.KindPrompt || d.Kind == core.KindPromptLabels):
			invalid(fmt.Sprintf("document %d: %s name %q must be 1-256 characters: segments of a-z, 0-9, '.', '_' and '-', "+
				"each starting with a letter or digit, joined by '/', with no '..'", i+1, d.Kind, d.Name))
			return
		case !core.ValidObjectName(d.Kind, d.Name):
			invalid(fmt.Sprintf("document %d: %s name %q must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit",
				i+1, d.Kind, d.Name))
			return
		case d.Kind == core.KindSettings && d.Name != "project":
			invalid(fmt.Sprintf("document %d: the settings object is named project, not %q", i+1, d.Name))
			return
		case seen[d.Kind][d.Name]:
			invalid(fmt.Sprintf("%s %s appears twice", d.Kind, d.Name))
			return
		}
		if seen[d.Kind] == nil {
			seen[d.Kind] = map[string]bool{}
		}
		seen[d.Kind][d.Name] = true
		if _, err := core.DecodeSpec(d.Kind, d.Spec); err != nil {
			invalid(fmt.Sprintf("%s %s: %v", d.Kind, d.Name, err))
			return
		}
	}

	p := principal(r)
	live := map[core.Kind]map[string]core.Object{}
	for _, kind := range core.AllKinds {
		objs, err := a.p.Store.ListObjects(r.Context(), p.Project, kind)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		live[kind] = map[string]core.Object{}
		for _, o := range objs {
			live[kind][o.Name] = o
		}
	}
	// PutMany refuses a file that leaves a name pointing nowhere (400) or deletes an object something still uses (409).
	puts := applyPuts(docs, live, prune, core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name,
		ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun})

	var changes []core.Change
	if p.Role != core.RoleAdmin || dryRun {
		// A dry run first: it returns exactly the changes the write would make, so the admin check sees those.
		check := slices.Clone(puts)
		for i := range check {
			check[i].DryRun = true
		}
		if _, changes, err = a.p.Store.PutMany(r.Context(), check); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if p.Role != core.RoleAdmin {
			// tenancy: what the project's admin_only setting locks, before NeedsAdmin so its message wins.
			snap, err := a.p.Registry.Snapshot(p.Project)
			if err != nil {
				a.writeStoreError(w, FormatAdmin, err)
				return
			}
			for _, c := range changes {
				if msg := adminOnlyRefusal(snap, c.Kind, c.Name, c.Before, c.After); msg != "" {
					writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", msg)
					return
				}
			}
			for _, c := range changes {
				if core.NeedsAdmin(c.Kind, c.Before, c.After) {
					writeError(w, FormatAdmin, http.StatusForbidden, "forbidden",
						fmt.Sprintf("this change to %s %s needs the admin role", c.Kind, c.Name))
					return
				}
			}
		}
	}
	if !dryRun {
		// Two or more changed objects form one change set, so history shows the file as one entry. A set holds at
		// most core.MaxChangeSetWrites writes; a bigger file still applies whole, in one transaction, with no set.
		if len(puts) <= core.MaxChangeSetWrites {
			_, _, changes, err = core.PutSet(r.Context(), a.p.Store,
				core.ChangeSetInput{Note: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, puts)
		} else {
			_, changes, err = a.p.Store.PutMany(r.Context(), puts)
		}
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if len(changes) > 0 {
			// Its warning is logged only: apply answers a bare list of changes and carries no warnings.
			a.refresh(r, p.Project)
		}
	}
	if changes == nil {
		changes = []core.Change{}
	}
	writeJSON(w, http.StatusOK, changes)
}

// readApplyBody reads apply's body, at most 8 MiB: a JSON array of documents when Content-Type is
// application/json, else a YAML stream. Its error text is safe to answer as a 400 invalid message.
func readApplyBody(w http.ResponseWriter, r *http.Request) ([]registryfile.Document, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, errors.New("the body is larger than 8 MiB")
		}
		return nil, fmt.Errorf("read the body: %v", err)
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		return registryfile.Decode(data)
	}
	var docs []registryfile.Document
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&docs); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the body is empty; send a JSON array of documents")
		}
		return nil, fmt.Errorf("the body is not a JSON array of documents: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the body has data after the JSON array")
	}
	if docs == nil { // the body is null
		return nil, errors.New("the body is not a JSON array of documents")
	}
	return docs, nil
}

// applyPuts returns the writes of an apply: one put per document, in the order of core.AllKinds and then by name,
// each expecting the live object's version (0 when there is none); then, with prune, one delete per live object no
// document names, kinds in reverse order (overrides first, settings last). base carries the project, the reason, the
// actor, on-behalf-of and the dry run flag.
func applyPuts(docs []registryfile.Document, live map[core.Kind]map[string]core.Object, prune bool, base core.PutObject) []core.PutObject {
	sorted := slices.Clone(docs)
	slices.SortStableFunc(sorted, func(x, y registryfile.Document) int {
		if c := slices.Index(core.AllKinds, x.Kind) - slices.Index(core.AllKinds, y.Kind); c != 0 {
			return c
		}
		return strings.Compare(x.Name, y.Name)
	})
	named := map[core.Kind]map[string]bool{}
	puts := make([]core.PutObject, 0, len(sorted))
	for _, d := range sorted {
		if named[d.Kind] == nil {
			named[d.Kind] = map[string]bool{}
		}
		named[d.Kind][d.Name] = true
		put := base
		put.Kind, put.Name, put.Spec = d.Kind, d.Name, d.Spec
		version := live[d.Kind][d.Name].Version // 0 when there is no live object
		put.ExpectedVersion = &version
		puts = append(puts, put)
	}
	if !prune {
		return puts
	}
	for i := len(core.AllKinds) - 1; i >= 0; i-- {
		kind := core.AllKinds[i]
		names := make([]string, 0, len(live[kind]))
		for name := range live[kind] {
			if !named[kind][name] {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		for _, name := range names {
			put := base
			put.Kind, put.Name, put.Delete = kind, name, true
			version := live[kind][name].Version
			put.ExpectedVersion = &version
			puts = append(puts, put)
		}
	}
	return puts
}
