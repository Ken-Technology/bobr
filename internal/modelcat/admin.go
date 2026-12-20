// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// builtinSource is one source every server has.
type builtinSource struct {
	Name, Kind, Location string
	Enabled              bool
	Every                int  // seconds between runs
	Public               bool // fetched from the internet
}

// builtinSources are the built-in sources, in the order they are listed.
var builtinSources = []builtinSource{
	{Name: "seed", Kind: "seed", Enabled: true, Every: 3600},
	{Name: "modelsdev", Kind: "modelsdev", Location: "https://models.dev/api.json", Enabled: true, Every: 21600, Public: true},
	{Name: "litellm", Kind: "litellm", Location: "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json",
		Enabled: true, Every: 21600, Public: true},
	{Name: "openrouter", Kind: "openrouter", Location: "https://openrouter.ai/api/v1/models", Every: 21600, Public: true},
	{Name: "vercel", Kind: "vercel", Location: "https://ai-gateway.vercel.sh/v1/models", Every: 21600, Public: true},
	{Name: "vendors", Kind: "vendors", Enabled: true, Every: 3600},
}

// defaultEvery is the seconds between runs of a source that is not built in and sets none: 6 hours, as for a
// public catalog.
const defaultEvery = 21600

func builtin(name string) (builtinSource, bool) {
	i := slices.IndexFunc(builtinSources, func(b builtinSource) bool { return b.Name == name })
	if i < 0 {
		return builtinSource{}, false
	}
	return builtinSources[i], true
}

// AdminProject is the catalog admin project: the project BOBR_CATALOG_ADMIN_PROJECT names, else the oldest
// project. Only its catalog_source objects count.
func (s *Service) AdminProject(ctx context.Context) (string, error) {
	name := s.cfg.CatalogAdminProject
	if name == "" {
		return s.store.OldestProject(ctx)
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	if !slices.Contains(projects, name) {
		return "", core.Errorf(core.ErrNotFound, "BOBR_CATALOG_ADMIN_PROJECT names %s, which does not exist", name)
	}
	return name, nil
}

// adminObjects reads the catalog admin project's catalog_source objects from the store, by name: never from a
// snapshot, so a sync right after a write sees it, and never from another project. It answers the admin
// project too.
func (s *Service) adminObjects(ctx context.Context) (string, map[string]core.Object, error) {
	admin, err := s.AdminProject(ctx)
	if err != nil {
		return "", nil, err
	}
	objs, err := s.store.ListObjects(ctx, admin, core.KindCatalogSource)
	if err != nil {
		return "", nil, err
	}
	out := make(map[string]core.Object, len(objs))
	for _, o := range objs {
		out[o.Name] = o
	}
	return admin, out, nil
}

// resolveSource is one source's effective settings from the admin project's objects: a built-in source's
// defaults with its object's location, enabled and every_seconds over them; another source's object. Enabled
// and EverySeconds are always set in the answer.
func (s *Service) resolveSource(name string, objs map[string]core.Object) (spec core.CatalogSourceSpec, builtIn bool, version int64, err error) {
	obj, hasObj := objs[name]
	var stored core.CatalogSourceSpec
	if hasObj {
		if err := json.Unmarshal(obj.Spec, &stored); err != nil {
			s.log.Warn("catalog source object does not decode; it is ignored", "source", name, "err", err)
			hasObj = false
		}
	}
	if b, ok := builtin(name); ok {
		spec = core.CatalogSourceSpec{Kind: b.Kind, Location: b.Location, Enabled: &b.Enabled, EverySeconds: b.Every}
		if hasObj && stored.Kind != b.Kind {
			s.log.Warn("a catalog_source object of a built-in source has another kind; it is ignored",
				"source", name, "kind", stored.Kind, "built_in_kind", b.Kind)
			hasObj = false
		}
		if hasObj {
			version = obj.Version
			if stored.Location != "" {
				spec.Location = stored.Location
			}
			if stored.Enabled != nil {
				spec.Enabled = stored.Enabled
			}
			if stored.EverySeconds > 0 {
				spec.EverySeconds = stored.EverySeconds
			}
		}
		return spec, true, version, nil
	}
	if !hasObj {
		return core.CatalogSourceSpec{}, false, 0, core.Errorf(core.ErrNotFound, "catalog source %s does not exist", name)
	}
	spec = stored
	if spec.Enabled == nil {
		on := true
		spec.Enabled = &on
	}
	if spec.EverySeconds <= 0 {
		spec.EverySeconds = defaultEvery
	}
	return spec, false, obj.Version, nil
}

// sourceSpec is one source's effective settings: a built-in source, or a catalog_source object of the catalog
// admin project. A name that is neither is ErrNotFound.
func (s *Service) sourceSpec(ctx context.Context, name string) (spec core.CatalogSourceSpec, builtIn bool, err error) {
	_, objs, err := s.adminObjects(ctx)
	if err != nil {
		return core.CatalogSourceSpec{}, false, err
	}
	spec, builtIn, _, err = s.resolveSource(name, objs)
	return spec, builtIn, err
}

// isPublic reports whether a source of kind is fetched from the internet: its registered reader says, else
// the built-in source of that kind does.
func isPublic(kind string) bool {
	if k, ok := sourceKinds[kind]; ok {
		return k.Public
	}
	i := slices.IndexFunc(builtinSources, func(b builtinSource) bool { return b.Kind == kind })
	return i >= 0 && builtinSources[i].Public
}

// skipReason is why a source does not run, or "".
func (s *Service) skipReason(spec core.CatalogSourceSpec) string {
	_, registered := sourceKinds[spec.Kind]
	switch {
	case isPublic(spec.Kind) && s.cfg.CatalogOffline:
		return "offline"
	case spec.Enabled != nil && !*spec.Enabled:
		return "disabled"
	case !registered:
		return "not built yet"
	}
	return ""
}

// stateName is the name a source's fetch state and lock go by: its name, or vendors:<project> for the
// vendors source, which runs once per project.
func stateName(name string, spec core.CatalogSourceSpec, project string) string {
	if spec.Kind == "vendors" {
		return "vendors:" + project
	}
	return name
}

// SourceInfo is one source, its settings and its fetch state.
type SourceInfo struct {
	Name         string            `json:"name"`
	Kind         string            `json:"kind"`
	Location     string            `json:"location"`
	Enabled      bool              `json:"enabled"`
	EverySeconds int               `json:"every_seconds"`
	BuiltIn      bool              `json:"built_in"`
	Version      int64             `json:"version"` // the catalog_source object's version; 0 with no object
	State        core.SourceState  `json:"state"`
	LastStatus   string            `json:"last_status"`       // the status of its last run (State.LastRun); "" when it never ran
	Skipped      string            `json:"skipped"`           // "" when it runs; else offline, disabled or not built yet
	Editable     bool              `json:"editable"`          // the caller may change it (PUT /admin/v1/catalog/sources/{name}); set by GET /admin/v1/catalog/sources only
	Vendors      []VendorListState `json:"vendors,omitempty"` // the vendors source in GET /admin/v1/catalog/sources only: VendorStates
}

// Sources lists the built-in sources, then the catalog admin project's other sources by name, each with its
// state and its last run's status; vendors with project's. A project other than the catalog admin project sees a
// URL location without its query.
func (s *Service) Sources(ctx context.Context, project string) ([]SourceInfo, error) {
	admin, objs, err := s.adminObjects(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, b := range builtinSources {
		names = append(names, b.Name)
	}
	var others []string
	for name := range objs {
		if _, ok := builtin(name); !ok {
			others = append(others, name)
		}
	}
	slices.Sort(others)
	out := make([]SourceInfo, 0, len(names)+len(others))
	for _, name := range append(names, others...) {
		spec, builtIn, version, err := s.resolveSource(name, objs)
		if err != nil {
			return nil, err
		}
		st, err := s.store.GetSourceState(ctx, stateName(name, spec, project))
		if err != nil {
			return nil, err
		}
		last := ""
		if st.LastRun > 0 {
			run, err := s.store.GetRun(ctx, st.LastRun)
			if err != nil && !errors.Is(err, core.ErrNotFound) {
				return nil, err
			}
			last = run.Status
		}
		location := spec.Location
		if project != admin {
			location = sharedLocation(location)
		}
		out = append(out, SourceInfo{Name: name, Kind: spec.Kind, Location: location, Enabled: *spec.Enabled,
			EverySeconds: spec.EverySeconds, BuiltIn: builtIn, Version: version, State: st, LastStatus: last, Skipped: s.skipReason(spec)})
	}
	return out, nil
}

// VendorListState is how one vendor's own model list went.
type VendorListState struct {
	Vendor    string    `json:"vendor"`
	LastRun   time.Time `json:"last_run,omitzero"`   // when its list was last tried: that run's start
	LastOKAt  time.Time `json:"last_ok_at,omitzero"` // when it last listed
	Failures  int       `json:"failures"`            // failed lists in a row
	LastError string    `json:"last_error"`          // empty when its last list was good
	Listed    int       `json:"listed"`              // its listings not gone
}

// VendorStates is each vendor of project that the vendors source lists, by name, with its own state.
func (s *Service) VendorStates(ctx context.Context, project string) ([]VendorListState, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	out := []VendorListState{}
	for _, name := range slices.Sorted(maps.Keys(snap.Vendors)) {
		if !ListsVendor(snap.Vendors[name]) {
			continue
		}
		st, err := s.store.GetSourceState(ctx, VendorStateName(project, name))
		if err != nil {
			return nil, err
		}
		v := VendorListState{Vendor: name, LastOKAt: st.LastOKAt, Failures: st.Failures, LastError: st.LastError}
		if st.LastRun > 0 {
			run, err := s.store.GetRun(ctx, st.LastRun)
			switch {
			case err == nil:
				v.LastRun = run.StartedAt
			case !errors.Is(err, core.ErrNotFound):
				return nil, err
			}
		}
		listings, err := s.store.ListListings(ctx, project, name)
		if err != nil {
			return nil, err
		}
		for _, l := range listings {
			if l.GoneSince.IsZero() {
				v.Listed++
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// sharedLocation is a source's location as a project other than the catalog admin project sees it: a URL
// without its query, where a mirror may keep a token. A file's path is shown as it is. A catalog_source spec
// has no URL with user info or a fragment.
func sharedLocation(loc string) string {
	if !strings.Contains(loc, "://") {
		return loc
	}
	u, err := url.Parse(loc)
	if err != nil {
		return ""
	}
	u.RawQuery, u.ForceQuery = "", false
	return u.String()
}

// SourcePatch is the fields of a catalog_source object to set; nil leaves one as it is.
type SourcePatch struct {
	Kind         *string `json:"kind,omitempty"`
	Location     *string `json:"location,omitempty"`
	Enabled      *bool   `json:"enabled,omitempty"`
	EverySeconds *int    `json:"every_seconds,omitempty"`
}

// MergeSource is the spec a patch makes: its set fields over the stored object's spec, else over the built-in
// source's defaults, else over nothing. A built-in source keeps its kind; a new source has kind file. The
// result is a valid catalog_source spec.
func (s *Service) MergeSource(ctx context.Context, name string, p SourcePatch) (json.RawMessage, error) {
	_, objs, err := s.adminObjects(ctx)
	if err != nil {
		return nil, err
	}
	var spec core.CatalogSourceSpec
	b, isBuiltin := builtin(name)
	obj, hasObj := objs[name]
	if hasObj {
		if err := json.Unmarshal(obj.Spec, &spec); err != nil {
			return nil, core.Errorf(core.ErrInvalid, "catalog source %s: the stored spec does not decode: %v", name, err)
		}
	}
	if isBuiltin && (!hasObj || spec.Kind != b.Kind) {
		enabled := b.Enabled
		spec = core.CatalogSourceSpec{Kind: b.Kind, Location: b.Location, Enabled: &enabled, EverySeconds: b.Every}
	}
	if p.Kind != nil {
		if isBuiltin && *p.Kind != b.Kind {
			return nil, core.Errorf(core.ErrInvalid, "catalog source %s is built in, with kind %s", name, b.Kind)
		}
		spec.Kind = *p.Kind
	}
	if !isBuiltin && (!hasObj || p.Kind != nil) && spec.Kind != "file" {
		return nil, core.Errorf(core.ErrInvalid, "a catalog source that is not built in has kind file")
	}
	if p.Location != nil {
		spec.Location = *p.Location
	}
	if p.Enabled != nil {
		spec.Enabled = p.Enabled
	}
	if p.EverySeconds != nil {
		spec.EverySeconds = *p.EverySeconds
	}
	merged, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	if _, err := core.DecodeSpec(core.KindCatalogSource, merged); err != nil {
		return nil, core.Errorf(core.ErrInvalid, "%v", err)
	}
	return merged, nil
}
