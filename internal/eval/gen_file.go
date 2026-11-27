// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"sync"
	"weak"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/registryfile"
)

// The file candidate: file:<path>#<operation> runs the suite's operation as a proposed registry file would
// resolve it after bobr apply. At start the file's operation, group, override and settings documents are
// kept on the run; its models and vendors must equal the live ones, as an override cannot change a route.
// At generation the kept documents replace the live ones in a copy of the snapshot, the operation resolves
// there, and its settings run as a settings candidate's override on the live stable variant.

func init() {
	RegisterStartCheck(fileCandidates)
	RegisterGenerator(core.CandidateFile, fileGenerator{})
}

// fileContextKey is where a run's context keeps the documents of a file: candidate's file.
func fileContextKey(path string) string { return "file:" + path }

// fileCandidates checks each file: candidate's file, which the request sent, and keeps the documents
// that resolve an operation in the run's context, so a resumed run never needs the file again.
func fileCandidates(ctx context.Context, x *Exec, _ core.Principal) error {
	run := x.Run
	var runCtx map[string]json.RawMessage
	for _, c := range run.Candidates {
		if c.Kind != core.CandidateFile {
			continue
		}
		if run.Specs.Suite == nil {
			return core.Errorf(core.ErrInvalid, "candidate %s needs a suite", c.Raw)
		}
		if op := run.Specs.Suite.Operation; c.Operation != op {
			return core.Errorf(core.ErrInvalid, "candidate %s names operation %s, the suite runs %s", c.Raw, c.Operation, op)
		}
		text, ok := x.Files[c.File]
		if !ok {
			return core.Errorf(core.ErrInvalid, "candidate %s names file %s, which the request did not send", c.Raw, c.File)
		}
		docs, err := registryfile.Decode([]byte(text))
		if err != nil {
			return core.Errorf(core.ErrInvalid, "%v", err)
		}
		kept := []registryfile.Document{}
		for _, d := range docs {
			switch d.Kind {
			case core.KindModel, core.KindVendor:
				if _, err := core.DecodeSpec(d.Kind, d.Spec); err != nil {
					return core.Errorf(core.ErrInvalid, "%v", err)
				}
				same, err := sameAsLive(ctx, x, d)
				if err != nil {
					return err
				}
				if !same {
					return core.Errorf(core.ErrInvalid, "file %s changes %s %s; an override cannot change a route", c.File, d.Kind, d.Name)
				}
			case core.KindOperation, core.KindGroup, core.KindOverride, core.KindSettings:
				if d.Kind == core.KindSettings && d.Name != "project" {
					continue
				}
				if _, err := core.DecodeSpec(d.Kind, d.Spec); err != nil {
					return core.Errorf(core.ErrInvalid, "%v", err)
				}
				kept = append(kept, d)
			}
		}
		if runCtx == nil {
			runCtx = map[string]json.RawMessage{}
			if len(run.Context) > 0 {
				if err := json.Unmarshal(run.Context, &runCtx); err != nil {
					return fmt.Errorf("run %s: its context does not decode: %w", run.ID, err)
				}
			}
		}
		if runCtx[fileContextKey(c.File)], err = json.Marshal(kept); err != nil {
			return err
		}
	}
	if runCtx == nil {
		return nil
	}
	b, err := json.Marshal(runCtx)
	run.Context = b
	return err
}

// sameAsLive reports whether a model or vendor document, which decodes, equals the live object, both
// decoded and compared as JSON. A missing object, or a live one that does not decode, is not the same.
func sameAsLive(ctx context.Context, x *Exec, d registryfile.Document) (bool, error) {
	obj, err := x.Svc.store.GetObject(ctx, x.Run.Project, d.Kind, d.Name)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var js [2][]byte
	for i, spec := range []json.RawMessage{d.Spec, obj.Spec} {
		v, err := core.DecodeSpec(d.Kind, spec)
		if err != nil {
			return false, nil
		}
		if js[i], err = json.Marshal(v); err != nil {
			return false, err
		}
	}
	return bytes.Equal(js[0], js[1]), nil
}

// fileGenerator generates a file: candidate's items as the settings generator does, with the operation's
// settings in the file's snapshot as the override.
type fileGenerator struct{}

func (fileGenerator) ConfigHash(ctx context.Context, x *Exec, it *Item) (string, error) {
	g, sit, _, err := asSettings(ctx, x, it)
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return g.ConfigHash(ctx, x, sit)
}

// Generate makes the item's call as a settings candidate. When the file makes the operation sensitive,
// the output is not stored and the call keeps no capture, as for a sensitive operation.
func (fileGenerator) Generate(ctx context.Context, x *Exec, it *Item) (Generation, error) {
	g, sit, sensitive, err := asSettings(ctx, x, it)
	if err != nil {
		if kind := errorKind(err); kind != "error" {
			return Generation{ErrorKind: kind}, nil
		}
		return Generation{}, err
	}
	gen, err := g.Generate(ctx, x, sit)
	gen.NoStore = gen.NoStore || sensitive
	return gen, err
}

// asSettings answers the settings generator and the item with its candidate turned into a settings
// candidate: the override is the operation's settings as the file's snapshot resolves them for the case,
// with capture off when that resolution is sensitive. sensitive is whether it is.
func asSettings(ctx context.Context, x *Exec, it *Item) (_ Generator, _ *Item, sensitive bool, _ error) {
	g, ok := generatorFor(core.CandidateSettings)
	if !ok {
		return nil, nil, false, errors.New("no generator runs settings candidates")
	}
	a := x.Svc.API()
	if a == nil {
		return nil, nil, false, errNotBound
	}
	snap, err := fileSnapshot(ctx, x, it.Candidate.File)
	if err != nil {
		return nil, nil, false, err
	}
	meta := it.Case.Meta
	rs, err := a.Parts().Resolver.Resolve(registry.WithoutRegistering(ctx), snap, core.ResolveInput{
		Project: x.Run.Project, Operation: it.Candidate.Operation,
		Tenant: meta.Tenant, Entity: meta.Entity, UnitKey: meta.Unit, Fallback: true,
	})
	if err != nil {
		return nil, nil, false, err
	}
	set := rs.Settings
	if rs.Sensitive {
		off := false
		set.Capture = &off
	}
	sit := *it
	sit.Candidate = core.Candidate{Kind: core.CandidateSettings, Raw: it.Candidate.Raw, Override: &set}
	return g, &sit, rs.Sensitive, nil
}

// fileSnapshots holds the file snapshot of each file: candidate of a run's execution. The key holds the
// Exec weakly, and the entry goes once the Exec is collected, so a resumed run builds it again.
var fileSnapshots sync.Map // fileSnapshotKey -> *fileSnapshotOnce

type fileSnapshotKey struct {
	x    weak.Pointer[Exec]
	path string
}

type fileSnapshotOnce struct {
	mu   sync.Mutex
	snap *core.Snapshot // nil until a build succeeds
}

// fileSnapshot answers the live snapshot with the documents kept from the file applied, built once
// per execution of the run. A failed build is not kept: the next item builds it again.
func fileSnapshot(ctx context.Context, x *Exec, path string) (*core.Snapshot, error) {
	key := fileSnapshotKey{weak.Make(x), path}
	v, loaded := fileSnapshots.LoadOrStore(key, &fileSnapshotOnce{})
	if !loaded {
		runtime.AddCleanup(x, func(k fileSnapshotKey) { fileSnapshots.Delete(k) }, key)
	}
	f := v.(*fileSnapshotOnce)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.snap == nil {
		snap, err := buildFileSnapshot(ctx, x, path)
		if err != nil {
			return nil, err
		}
		f.snap = snap
	}
	return f.snap, nil
}

// buildFileSnapshot copies the live snapshot and puts the kept documents in the copy: operations, groups
// and settings replace the live ones by name, and overrides replace or join them by name, in the byte
// order of their names as the store loads them. The shared snapshot is never changed.
func buildFileSnapshot(ctx context.Context, x *Exec, path string) (*core.Snapshot, error) {
	run := x.Run
	var runCtx map[string]json.RawMessage
	if err := json.Unmarshal(run.Context, &runCtx); err != nil || runCtx[fileContextKey(path)] == nil {
		return nil, fmt.Errorf("run %s keeps no documents of file %s", run.ID, path)
	}
	var docs []registryfile.Document
	if err := json.Unmarshal(runCtx[fileContextKey(path)], &docs); err != nil {
		return nil, fmt.Errorf("run %s: the documents of file %s do not decode: %w", run.ID, path, err)
	}
	live, err := x.Svc.API().Parts().Registry.Snapshot(run.Project)
	if err != nil {
		return nil, err
	}
	snap := *live
	snap.Operations, snap.Groups = maps.Clone(live.Operations), maps.Clone(live.Groups)
	var overrides map[string]core.OverrideSpec
	for _, d := range docs {
		v, err := core.DecodeSpec(d.Kind, d.Spec)
		if err != nil {
			return nil, fmt.Errorf("run %s: %s %s of file %s: %w", run.ID, d.Kind, d.Name, path, err)
		}
		switch v := v.(type) {
		case *core.OperationSpec:
			snap.Operations[d.Name] = *v
		case *core.GroupSpec:
			snap.Groups[d.Name] = *v
		case *core.SettingsSpec:
			snap.Settings = *v
		case *core.OverrideSpec:
			if overrides == nil {
				overrides = map[string]core.OverrideSpec{}
			}
			overrides[d.Name] = *v
		}
	}
	if overrides == nil {
		return &snap, nil
	}
	objs, err := x.Svc.store.ListObjects(ctx, run.Project, core.KindOverride)
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		if _, ok := overrides[o.Name]; ok {
			continue
		}
		v, err := core.DecodeSpec(core.KindOverride, o.Spec)
		if err != nil {
			continue // the live snapshot skips it too
		}
		overrides[o.Name] = *v.(*core.OverrideSpec)
	}
	snap.Overrides = make([]core.OverrideSpec, 0, len(overrides))
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		snap.Overrides = append(snap.Overrides, overrides[name])
	}
	return &snap, nil
}
