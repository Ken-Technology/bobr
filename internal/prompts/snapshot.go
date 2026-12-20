// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// state is one project's prompts and bindings, as the snapshot or the guard sees them.
type state struct {
	project  string
	st       core.Store                           // where versions are read
	objects  map[core.Kind]map[string]core.Object // the live objects of guardedKinds, after edit
	prompts  map[string]*promptState              // live prompts by name
	bindings []binding                            // every Settings.Prompt in the live objects
	settings *core.PromptSettings                 // the project's prompts settings; nil when unset
}

// promptState is one live prompt.
type promptState struct {
	newest int64                     // the prompt object's version
	labels map[string]int64          // from its prompt_labels object; nil when it has none
	specs  map[int64]core.PromptSpec // the versions read so far; always holds newest
}

// binding is one settings block that binds a prompt.
type binding struct {
	from    string // the block's object as checkRefs names it: "operation support.reply", "group support", "settings project", "override t0"
	kind    core.Kind
	name    string
	variant string // the variant, for a variant's block; "" otherwise
	ref     core.PromptRef
}

// lookupFunc finds the spec and version a reference names.
type lookupFunc func(ref core.PromptRef) (core.PromptSpec, int64, error)

// loadState reads the live objects of guardedKinds of project from st, lets edit change them (the guard applies a
// batch there; nil for none), decodes them, and reads every version the snapshot holds: each label's version, each
// pinned version, and every version their includes name. An object that does not decode is skipped.
func loadState(ctx context.Context, st core.Store, project string, edit func(objs map[core.Kind]map[string]core.Object)) (*state, error) {
	s, err := listState(ctx, st, project, guardedKinds, edit)
	if err != nil {
		return nil, err
	}
	var refs []core.PromptVersionRef
	for _, name := range sortedKeys(s.prompts) {
		p := s.prompts[name]
		for _, label := range sortedKeys(p.labels) {
			refs = append(refs, core.PromptVersionRef{Name: name, Version: p.labels[label]})
		}
		refs = append(refs, s.includeVersions(p.specs[p.newest])...)
	}
	for _, b := range s.bindings {
		if b.ref.Version > 0 {
			refs = append(refs, core.PromptVersionRef{Name: b.ref.Name, Version: b.ref.Version})
		}
	}
	if err := s.read(ctx, refs); err != nil {
		return nil, err
	}
	return s, nil
}

// listState reads the live objects of kinds of project from st, lets edit change them (nil for none) and decodes
// them, reading no version but each prompt's newest. An object that does not decode is skipped.
func listState(ctx context.Context, st core.Store, project string, kinds []core.Kind, edit func(objs map[core.Kind]map[string]core.Object)) (*state, error) {
	s := &state{project: project, st: st, objects: map[core.Kind]map[string]core.Object{}, prompts: map[string]*promptState{}}
	for _, kind := range kinds {
		objs, err := st.ListObjects(ctx, project, kind)
		if err != nil {
			return nil, err
		}
		s.objects[kind] = make(map[string]core.Object, len(objs))
		for _, o := range objs {
			s.objects[kind][o.Name] = o
		}
	}
	if edit != nil {
		edit(s.objects)
		for _, objs := range s.objects {
			maps.DeleteFunc(objs, func(_ string, o core.Object) bool { return o.Deleted })
		}
	}

	for _, name := range sortedKeys(s.objects[core.KindPrompt]) {
		obj := s.objects[core.KindPrompt][name]
		if spec, ok := decode[core.PromptSpec](core.KindPrompt, obj.Spec); ok {
			s.prompts[name] = &promptState{newest: obj.Version, specs: map[int64]core.PromptSpec{obj.Version: spec}}
		}
	}
	for name, obj := range s.objects[core.KindPromptLabels] {
		if p := s.prompts[name]; p != nil {
			if spec, ok := decode[core.PromptLabelsSpec](core.KindPromptLabels, obj.Spec); ok && len(spec.Labels) > 0 {
				p.labels = maps.Clone(spec.Labels)
			}
		}
	}
	for _, obj := range s.objects[core.KindSettings] {
		if spec, ok := decode[core.SettingsSpec](core.KindSettings, obj.Spec); ok {
			s.settings = spec.Prompts
			s.bind(core.KindSettings, obj.Name, "", spec.Defaults)
		}
	}
	for _, name := range sortedKeys(s.objects[core.KindGroup]) {
		if spec, ok := decode[core.GroupSpec](core.KindGroup, s.objects[core.KindGroup][name].Spec); ok {
			s.bind(core.KindGroup, name, "", spec.Settings)
		}
	}
	for _, name := range sortedKeys(s.objects[core.KindOperation]) {
		if spec, ok := decode[core.OperationSpec](core.KindOperation, s.objects[core.KindOperation][name].Spec); ok {
			s.bind(core.KindOperation, name, "", spec.Settings)
			for _, v := range spec.Variants {
				s.bind(core.KindOperation, name, v.Name, v.Settings)
			}
		}
	}
	for _, name := range sortedKeys(s.objects[core.KindOverride]) {
		if spec, ok := decode[core.OverrideSpec](core.KindOverride, s.objects[core.KindOverride][name].Spec); ok {
			s.bind(core.KindOverride, name, "", spec.Settings)
		}
	}
	return s, nil
}

// bind records the binding of one settings block, when it binds a prompt.
func (s *state) bind(kind core.Kind, name, variant string, set core.Settings) {
	if set.Prompt != nil {
		s.bindings = append(s.bindings, binding{from: string(kind) + " " + name, kind: kind, name: name, variant: variant, ref: *set.Prompt})
	}
}

// read loads the versions refs name into specs, then the versions their includes name, until nothing new is named.
// A version already held (each prompt's newest is) is not read again, but its includes are named too. A ref to a
// prompt that is not live or a version above its newest is dropped; a version the store does not return (a delete)
// stays absent.
func (s *state) read(ctx context.Context, refs []core.PromptVersionRef) error {
	asked := map[core.PromptVersionRef]bool{}
	for len(refs) > 0 {
		var want []core.ObjectVersionRef
		var next []core.PromptVersionRef
		for _, r := range refs {
			p := s.prompts[r.Name]
			if p == nil || r.Version < 1 || r.Version > p.newest || asked[r] {
				continue
			}
			asked[r] = true
			if spec, ok := p.specs[r.Version]; ok {
				next = append(next, s.includeVersions(spec)...)
				continue
			}
			want = append(want, core.ObjectVersionRef{Name: r.Name, Version: r.Version})
		}
		if len(want) > 0 {
			changes, err := s.st.GetObjectVersions(ctx, s.project, core.KindPrompt, want)
			if err != nil {
				return err
			}
			for _, c := range changes {
				p := s.prompts[c.Name]
				if p == nil || !asked[core.PromptVersionRef{Name: c.Name, Version: c.Version}] {
					continue
				}
				v, err := core.DecodeSpec(core.KindPrompt, c.After)
				if err != nil {
					continue
				}
				spec := *v.(*core.PromptSpec)
				p.specs[c.Version] = spec
				next = append(next, s.includeVersions(spec)...)
			}
		}
		refs = next
	}
	return nil
}

// includeVersions turns the includes of spec into versions; an include that names nothing is skipped.
func (s *state) includeVersions(spec core.PromptSpec) []core.PromptVersionRef {
	var out []core.PromptVersionRef
	for _, inc := range includeRefs(spec) {
		if v, err := s.version(inc); err == nil {
			out = append(out, core.PromptVersionRef{Name: inc.Name, Version: v})
		}
	}
	return out
}

// version is the version ref names: its pinned version, the newest for latest, or its label's (production for
// an empty label). A prompt that is not live, a version above the newest, or a label the prompt lacks is an error
// wrapping core.ErrNotFound.
func (s *state) version(ref core.PromptRef) (int64, error) {
	p := s.prompts[ref.Name]
	if p == nil {
		return 0, core.Errorf(core.ErrNotFound, "prompt %s does not exist", ref.Name)
	}
	if ref.Version > 0 {
		if ref.Version > p.newest {
			return 0, core.Errorf(core.ErrNotFound, "prompt %s has no version %d", ref.Name, ref.Version)
		}
		return ref.Version, nil
	}
	label := ref.Label
	switch label {
	case core.LatestLabel:
		return p.newest, nil
	case "":
		label = core.DefaultPromptLabel
	}
	v, ok := p.labels[label]
	if !ok {
		return 0, core.Errorf(core.ErrNotFound, "prompt %s has no label %s", ref.Name, label)
	}
	return v, nil
}

// lookup is the spec and version ref names, from the versions read so far. It is a lookupFunc.
func (s *state) lookup(ref core.PromptRef) (core.PromptSpec, int64, error) {
	v, err := s.version(ref)
	if err != nil {
		return core.PromptSpec{}, 0, err
	}
	spec, ok := s.prompts[ref.Name].specs[v]
	if !ok {
		return core.PromptSpec{}, 0, core.Errorf(core.ErrNotFound, "prompt %s has no version %d", ref.Name, v)
	}
	return spec, v, nil
}

// resolve expands one version of prompt name into the prompt the call path serves.
func (s *state) resolve(name string, version int64, spec core.PromptSpec) (*core.ResolvedPrompt, error) {
	// One walk expands spec and merges the included prompts' variables in; the hash covers them.
	text, messages, includes, vars, err := expandWithVariables(versionName(name, version), spec, s.lookup)
	if err != nil {
		return nil, err
	}
	p := buildResolved(name, version, spec, text, messages, includes)
	p.Variables = vars
	p.Hash = hashPrompt(p)
	return p, nil
}

// fill sets the snapshot's three prompt maps: every version read, expanded, under "name@vN", and each label and
// latest under "name@label", pointing at its version's entry. A version that fails to expand is left out and
// logged once at error level, by name and version, never its text.
func (s *state) fill(snap *core.Snapshot, log *slog.Logger) {
	snap.Prompts = map[string]*core.ResolvedPrompt{}
	snap.PromptLatest = map[string]int64{}
	snap.PromptLabels = map[string]map[string]int64{}
	for _, name := range sortedKeys(s.prompts) {
		p := s.prompts[name]
		snap.PromptLatest[name] = p.newest
		if len(p.labels) > 0 {
			snap.PromptLabels[name] = maps.Clone(p.labels)
		}
		for _, v := range sortedKeys(p.specs) {
			rp, err := s.resolve(name, v, p.specs[v])
			if err != nil {
				log.Error("prompt left out of the snapshot", "project", s.project, "prompt", name, "version", v, "err", err)
				continue
			}
			snap.Prompts[core.PromptKey(core.PromptRef{Name: name, Version: v})] = rp
		}
		at := func(v int64) *core.ResolvedPrompt {
			return snap.Prompts[core.PromptKey(core.PromptRef{Name: name, Version: v})]
		}
		for label, v := range p.labels {
			if rp := at(v); rp != nil {
				snap.Prompts[core.PromptKey(core.PromptRef{Name: name, Label: label})] = rp
			}
		}
		if rp := at(p.newest); rp != nil {
			snap.Prompts[core.PromptKey(core.PromptRef{Name: name, Label: core.LatestLabel})] = rp
		}
	}
}

// operationsUsing returns the chat operations whose calls may fill prompt name at label (an empty label means
// production), sorted, never nil. A binding counts when it names the prompt at that label, an empty label read as
// production; a pinned version never counts. An operation is in the answer when a counting binding sits in the
// project defaults, its group, the operation or one of its variants, or an override on it, on its group, or on
// neither. This is wider than the merge order on purpose: a move that may change an operation's calls names it.
func (s *state) operationsUsing(name, label string) []string {
	if label == "" {
		label = core.DefaultPromptLabel
	}
	var defaults bool
	groups, ops := map[string]bool{}, map[string]bool{}
	var overrides []core.OverrideSpec
	for _, b := range s.bindings {
		bl := b.ref.Label
		if bl == "" {
			bl = core.DefaultPromptLabel
		}
		if b.ref.Name != name || b.ref.Version > 0 || bl != label {
			continue
		}
		switch b.kind {
		case core.KindSettings:
			defaults = true
		case core.KindGroup:
			groups[b.name] = true
		case core.KindOperation:
			ops[b.name] = true
		case core.KindOverride:
			if ov, ok := decode[core.OverrideSpec](core.KindOverride, s.objects[core.KindOverride][b.name].Spec); ok {
				overrides = append(overrides, ov)
			}
		}
	}
	out := []string{}
	for _, opName := range sortedKeys(s.objects[core.KindOperation]) {
		op, ok := decode[core.OperationSpec](core.KindOperation, s.objects[core.KindOperation][opName].Spec)
		if !ok || op.Type != "" && op.Type != core.TypeChat {
			continue
		}
		if defaults || groups[op.Group] || ops[opName] || slices.ContainsFunc(overrides, func(ov core.OverrideSpec) bool {
			return (ov.Operation == "" || ov.Operation == opName) && (ov.Group == "" || ov.Group == op.Group)
		}) {
			out = append(out, opName)
		}
	}
	return out
}

// buildResolved is one expanded version of a prompt, hashed. Label stays empty: the snapshot's Prompt sets the
// label asked.
func buildResolved(name string, version int64, spec core.PromptSpec, text string, messages []core.PromptMessage, includes []core.PromptVersionRef) *core.ResolvedPrompt {
	rp := &core.ResolvedPrompt{Name: name, Version: version, Type: spec.Type, Text: text, Messages: messages,
		Variables: ownVariables(spec), Includes: includes}
	rp.Hash = hashPrompt(rp)
	return rp
}

// ownVariables are spec's variables: a copy of its variables list when it has one, else every variable its
// template uses, each required. Never nil.
func ownVariables(spec core.PromptSpec) []core.PromptVariable {
	if len(spec.Variables) > 0 {
		return slices.Clone(spec.Variables)
	}
	out := []core.PromptVariable{}
	for _, name := range spec.UsedVariables() {
		out = append(out, core.PromptVariable{Name: name})
	}
	return out
}

// hashPrompt is the first 16 lowercase hex characters of the SHA-256 of p's type, text, messages and variables
// as JSON. The name, version, label and includes are not in it, so equal content has one hash.
func hashPrompt(p *core.ResolvedPrompt) string {
	b, err := json.Marshal(struct {
		Type      string                `json:"type"`
		Text      string                `json:"text,omitempty"`
		Messages  []core.PromptMessage  `json:"messages,omitempty"`
		Variables []core.PromptVariable `json:"variables"`
	}{p.Type, p.Text, p.Messages, p.Variables})
	if err != nil {
		return "" // strings and slices of them always marshal
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// Load reads any saved version, a label's version or the newest (label "latest") of one prompt from st and
// expands it as the snapshot does. For routes and trial runs, never the call path. A prompt, label or version that
// does not exist is an error wrapping core.ErrNotFound. Label is set as the snapshot's Prompt sets it. It lists the
// project's prompts and labels and reads only that version and the versions its includes name.
func Load(ctx context.Context, st core.Store, project string, ref core.PromptRef) (*core.ResolvedPrompt, error) {
	s, err := listState(ctx, st, project, []core.Kind{core.KindPrompt, core.KindPromptLabels}, nil)
	if err != nil {
		return nil, err
	}
	v, err := s.version(ref)
	if err != nil {
		return nil, err
	}
	if err := s.read(ctx, []core.PromptVersionRef{{Name: ref.Name, Version: v}}); err != nil {
		return nil, err
	}
	spec, _, err := s.lookup(core.PromptRef{Name: ref.Name, Version: v})
	if err != nil {
		return nil, err
	}
	rp, err := s.resolve(ref.Name, v, spec)
	if err != nil {
		return nil, err
	}
	if ref.Version <= 0 {
		rp.Label = ref.Label
		if rp.Label == "" {
			rp.Label = core.DefaultPromptLabel
		}
	}
	return rp, nil
}

// decode decodes spec of kind as a T; false when it does not decode as one.
func decode[T any](kind core.Kind, spec json.RawMessage) (T, bool) {
	var zero T
	v, err := core.DecodeSpec(kind, spec)
	if err != nil {
		return zero, false
	}
	out, ok := v.(*T)
	if !ok {
		return zero, false
	}
	return *out, true
}

func sortedKeys[K interface{ ~string | ~int64 }, V any](m map[K]V) []K {
	return slices.Sorted(maps.Keys(m))
}
