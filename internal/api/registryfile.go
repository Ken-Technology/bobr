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
// run, would make. A file that leaves a name pointing nowhere is refused whole.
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
		case !core.ValidName(d.Name):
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
	if problems := applyRefs(docs, live, prune); len(problems) > 0 {
		invalid("the file names objects that do not exist: " + strings.Join(problems, "; "))
		return
	}
	puts := applyPuts(docs, live, prune, core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name,
		ActorKind: p.Kind, OnBehalfOf: onBehalfOf, DryRun: dryRun})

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
		if _, changes, err = a.p.Store.PutMany(r.Context(), puts); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if len(changes) > 0 {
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

// applyRefs checks the registry as it would be after the apply (every document, and every live object no document
// names unless prune is set) for names that point nowhere. It returns the problems, sorted; none when every name
// resolves. Every document's spec has been decoded once already.
func applyRefs(docs []registryfile.Document, live map[core.Kind]map[string]core.Object, prune bool) []string {
	after := map[core.Kind]map[string]json.RawMessage{}
	for _, kind := range core.AllKinds {
		after[kind] = map[string]json.RawMessage{}
	}
	for _, d := range docs {
		after[d.Kind][d.Name] = d.Spec
	}
	if !prune {
		for kind, objs := range live {
			for name, o := range objs {
				if _, named := after[kind][name]; !named {
					after[kind][name] = o.Spec
				}
			}
		}
	}
	var (
		vendors   = map[string]bool{}
		groups    = map[string]*core.GroupSpec{}
		models    = map[string]*core.ModelSpec{}
		ops       = map[string]*core.OperationSpec{}
		overrides = map[string]*core.OverrideSpec{}
		settings  = &core.SettingsSpec{}
	)
	for kind, objs := range after {
		for name, spec := range objs {
			decoded, err := core.DecodeSpec(kind, spec)
			if err != nil {
				continue // a live object that no longer decodes; the store refuses it on its own
			}
			switch v := decoded.(type) {
			case *core.VendorSpec:
				vendors[name] = true
			case *core.ModelSpec:
				models[name] = v
			case *core.GroupSpec:
				groups[name] = v
			case *core.OperationSpec:
				ops[name] = v
			case *core.OverrideSpec:
				overrides[name] = v
			case *core.SettingsSpec:
				settings = v
			}
		}
	}

	found := map[string]bool{}
	add := func(format string, args ...any) { found[fmt.Sprintf(format, args...)] = true }
	for name, m := range models {
		for _, tier := range m.Route {
			for _, rv := range tier.Vendors {
				if !vendors[rv.Vendor] {
					add("model %s routes to vendor %s, which does not exist", name, rv.Vendor)
				}
			}
		}
	}
	groupSettings := func(name string) core.Settings {
		if g := groups[name]; g != nil {
			return g.Settings
		}
		return core.Settings{}
	}
	// check reads one settings block of an object: the model it names, and its vendor order against the nearest
	// model set, from the block outwards through wider.
	check := func(kind core.Kind, name string, block core.Settings, wider ...core.Settings) {
		if block.Model != "" && models[block.Model] == nil {
			add("%s %s names model %s, which does not exist", kind, name, block.Model)
		}
		if len(block.Vendors) == 0 {
			return
		}
		model := ""
		for _, level := range append([]core.Settings{block}, wider...) {
			if model = level.Model; model != "" {
				break
			}
		}
		if m := models[model]; m != nil {
			if _, err := core.EffectiveRoute(model, m.Route, block.Vendors); err != nil {
				add("%s %s: %v", kind, name, err)
			}
		}
	}
	defaults := settings.Defaults
	check(core.KindSettings, "project", defaults)
	for name, g := range groups {
		check(core.KindGroup, name, g.Settings, defaults)
	}
	for name, op := range ops {
		if op.Group != core.UnsortedGroup && groups[op.Group] == nil {
			add("operation %s is in group %s, which does not exist", name, op.Group)
		}
		group := groupSettings(op.Group)
		check(core.KindOperation, name, op.Settings, group, defaults)
		for _, vr := range op.Variants {
			check(core.KindOperation, name, vr.Settings, op.Settings, group, defaults)
		}
	}
	for name, ov := range overrides {
		var op core.OperationSpec
		if o := ops[ov.Operation]; o != nil {
			op = *o
		}
		group := ov.Group
		if group == "" {
			group = op.Group
		}
		check(core.KindOverride, name, ov.Settings, op.Settings, groupSettings(group), defaults)
	}
	problems := make([]string, 0, len(found))
	for p := range found {
		problems = append(problems, p)
	}
	slices.Sort(problems)
	return problems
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
