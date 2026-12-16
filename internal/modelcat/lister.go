// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// listers are the registered listers, by name. A vendor's lister is its catalog.list, else its adapter's name.
var listers = map[string]func(s *Service) core.Lister{}

// registerLister adds a lister, and its name to core's (core.RegisterLister), which a vendor write checks its
// catalog.list against. The factory gets the service, so the lister fetches with s.fetchListing.
// Call it from init(); a second registration of one name panics.
func registerLister(name string, f func(s *Service) core.Lister) {
	if _, ok := listers[name]; ok {
		panic("modelcat: registerLister called twice for " + name)
	}
	listers[name] = f
	core.RegisterLister(name)
}

// listerName is the lister a listed vendor uses: its catalog.list when set ("off" means none), else its adapter.
func listerName(spec core.VendorSpec) string {
	if spec.Catalog != nil && spec.Catalog.List != "" {
		return spec.Catalog.List
	}
	return spec.Adapter
}

// vendorTarget is what a lister needs to reach vendor, with no key.
func vendorTarget(project, vendor string, spec core.VendorSpec) core.Target {
	return core.Target{Project: project, Vendor: vendor, Adapter: spec.Adapter, BaseURL: spec.BaseURL,
		KeyHeader: spec.KeyHeader, Headers: spec.Headers, VendorSpec: spec}
}

// ListsVendor reports whether the vendors source lists a vendor with this spec. A vendor with a catalog block is
// listed by the lister its catalog.list names, unless that is off; with no catalog.list, only when a lister is
// named like its adapter: a vendor whose adapter cannot list models (its block may set only prices) is not listed,
// so it never fails a run. A vendor with no catalog block is listed when it is on the openai adapter, whose
// GET <base_url>/models gives its ids, its key goes in a header and it is on no platform: another adapter opts in
// with catalog.list openai.
func ListsVendor(spec core.VendorSpec) bool {
	if spec.Catalog != nil {
		switch spec.Catalog.List {
		case "off":
			return false
		case "":
			_, ok := listers[spec.Adapter]
			return ok
		}
		return true
	}
	return spec.Adapter == "openai" && (spec.Auth == "" || spec.Auth == core.AuthHeader) && spec.Platform == ""
}

// NotListedReason says why the vendors source does not list a vendor with this spec, as a phrase for a person; ""
// when ListsVendor lists it. A vendor refused with an adapter a lister serves and a list that is not off has no
// catalog block: with one, the lister named like its adapter lists it.
func NotListedReason(spec core.VendorSpec) string {
	switch {
	case ListsVendor(spec):
		return ""
	case spec.Catalog != nil && spec.Catalog.List == "off":
		return "its catalog.list is off"
	case listers[spec.Adapter] == nil:
		return "this vendor's adapter cannot list models; set catalog.list to a lister it serves, such as openai, to list it"
	default:
		return "it has no catalog block; add one to list it"
	}
}

// VendorStateName is the catalog_source_state row of one vendor's own list: vendors:<project>/<vendor>.
func VendorStateName(project, vendor string) string {
	return "vendors:" + project + "/" + vendor
}

// target is what a lister needs to reach one vendor of the snapshot: its address, headers and key. The key is
// opened from the snapshot's sealed secrets, as for a call; a vendor with no key_ref has none.
func (s *Service) target(snap *core.Snapshot, vendor string) (core.Target, error) {
	spec, ok := snap.Vendors[vendor]
	if !ok {
		return core.Target{}, core.Errorf(core.ErrNotFound, "vendor %s does not exist", vendor)
	}
	t := vendorTarget(snap.Project, vendor, spec)
	if spec.KeyRef == "" {
		return t, nil
	}
	sealed, ok := snap.Secrets[spec.KeyRef]
	if !ok {
		return t, nil
	}
	if s.box == nil {
		return core.Target{}, fmt.Errorf("vendor %s: no secret box to open its key with", vendor)
	}
	plain, err := s.box.Open(sealed, secretbox.SecretAAD(snap.Project, spec.KeyRef))
	if err != nil {
		return core.Target{}, fmt.Errorf("vendor %s: its key %s does not open", vendor, spec.KeyRef)
	}
	t.APIKey = string(plain)
	return t, nil
}

func init() {
	registerSource("vendors", sourceKind{Public: false, New: func(s *Service, name string, _ core.CatalogSourceSpec, project string) (core.SourceReader, error) {
		if project == "" {
			return nil, core.Errorf(core.ErrInvalid, "catalog source %s lists one project's vendors: name the project", name)
		}
		return &vendorsSource{s: s, name: name, project: project}, nil
	}})
}

// vendorsSource lists what each vendor of one project that ListsVendor names serves today.
type vendorsSource struct {
	s       *Service
	name    string
	project string
}

func (v *vendorsSource) Name() string { return v.name }

// Fetch lists every vendor ListsVendor names, one after another, each with its own 20-second limit.
// A vendor whose list fails, or whose catalog.list names no lister, goes into Failed with the error.
func (v *vendorsSource) Fetch(ctx context.Context, _ core.SourceState) (core.SourceBatch, error) {
	s := v.s
	if err := s.registry.Refresh(ctx, v.project); err != nil {
		return core.SourceBatch{}, err
	}
	snap, err := s.registry.Snapshot(v.project)
	if err != nil {
		return core.SourceBatch{}, err
	}
	b := core.SourceBatch{Listed: map[string][]core.ListedModel{}, Failed: map[string]string{}, URL: "vendors:" + v.project}
	var names []string
	for name, spec := range snap.Vendors {
		if ListsVendor(spec) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		listed, err := v.list(ctx, snap, name)
		if err != nil {
			b.Failed[name] = err.Error()
			continue
		}
		b.Listed[name] = listed
	}
	return b, nil
}

// list lists one vendor, the first entry of each id kept.
func (v *vendorsSource) list(ctx context.Context, snap *core.Snapshot, vendor string) ([]core.ListedModel, error) {
	s := v.s
	ln := listerName(snap.Vendors[vendor])
	newLister, ok := listers[ln]
	if !ok { // a catalog.list stored before vendor writes refused one that names no lister
		return nil, errors.New(core.CatalogListProblem(ln))
	}
	t, err := s.target(snap, vendor)
	if err != nil {
		return nil, err
	}
	lctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	listed, err := newLister(s).List(lctx, t)
	if err != nil {
		return nil, scrubKey(err, t.APIKey)
	}
	seen := map[string]bool{}
	out := make([]core.ListedModel, 0, len(listed))
	for _, l := range listed {
		if !seen[l.ID] {
			seen[l.ID] = true
			out = append(out, l)
		}
	}
	return out, nil
}
