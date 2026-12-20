// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Registry is the objects of one project the level rules read, decoded, by name.
type Registry struct {
	Defaults   core.Settings
	Groups     map[string]core.GroupSpec
	Operations map[string]core.OperationSpec
	Overrides  map[string]core.OverrideSpec
	Models     map[string]core.ModelSpec
	Families   map[string]core.FamilySpec
}

// readKinds is the kinds a Registry holds.
var readKinds = []core.Kind{core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride, core.KindModel, core.KindFamily}

// FromObjects decodes one project's objects. A deleted object, one of another kind, and one that does not decode
// are left out, as a snapshot leaves them out.
func FromObjects(objs []core.Object) Registry {
	r := Registry{Groups: map[string]core.GroupSpec{}, Operations: map[string]core.OperationSpec{},
		Overrides: map[string]core.OverrideSpec{}, Models: map[string]core.ModelSpec{}, Families: map[string]core.FamilySpec{}}
	for _, o := range objs {
		if o.Deleted || !slices.Contains(readKinds, o.Kind) {
			continue
		}
		decoded, err := core.DecodeSpec(o.Kind, o.Spec)
		if err != nil {
			continue
		}
		switch v := decoded.(type) {
		case *core.SettingsSpec:
			if o.Name == "project" {
				r.Defaults = v.Defaults
			}
		case *core.GroupSpec:
			r.Groups[o.Name] = *v
		case *core.OperationSpec:
			r.Operations[o.Name] = *v
		case *core.OverrideSpec:
			r.Overrides[o.Name] = *v
		case *core.ModelSpec:
			r.Models[o.Name] = *v
		case *core.FamilySpec:
			r.Families[o.Name] = *v
		}
	}
	return r
}

// ModelOf is the model object name stands for: the model of that name, or a family's current model, with the
// family's name. ok is false when neither exists.
func (reg Registry) ModelOf(name string) (model string, spec core.ModelSpec, family string, ok bool) {
	if m, ok := reg.Models[name]; ok {
		return name, m, "", true
	}
	if f, ok := reg.Families[name]; ok {
		if m, ok := reg.Models[f.Current]; ok {
			return f.Current, m, name, true
		}
	}
	return "", core.ModelSpec{}, "", false
}

// Run is one chain of settings whose calls run one model: an operation with no variants, one variant, or an
// override that sets its own model or names an operation with no variants. Each field is the nearest level of the
// chain that sets it (variant, operation, group, project defaults; for an override: override, its operation, its
// group, project defaults), the order internal/registry merges a call's settings in, without the call's own.
type Run struct {
	Kind    core.Kind // core.KindOperation or core.KindOverride
	Name    string
	Variant string
	// Model is as written: a model's or a family's name; "" when no level of the chain sets one, or when the run is
	// in group unsorted and only the group or the project defaults set one (a call there names its own model).
	Model     string
	ModelFrom string // "operation support.reply", "variant b", "group support", "override t0", "the project defaults"
	Level     core.ThinkingLevel
	LevelFrom string
	MaxTokens int
	// OwnLevel and OwnModel report whether the object itself sets them: the operation's or the variant's settings
	// for an operation's run, the override's for an override's.
	OwnLevel bool
	OwnModel bool
}

// Subject is the run in words: "operation support.reply", "operation agents.plan variant b", "override t0".
func (r Run) Subject() string {
	s := string(r.Kind) + " " + r.Name
	if r.Variant != "" {
		s += " variant " + r.Variant
	}
	return s
}

// link is one level of a run's chain.
type link struct {
	from string
	own  bool
	s    core.Settings
}

// chainRun fills r from chain, nearest first. In group unsorted a call names its own model, which wins over the
// group's and the project defaults' (the last two links), so a model found only there is none.
func chainRun(r Run, group string, chain []link) Run {
	for i, l := range chain {
		if r.Model == "" && l.s.Model != "" && !(group == core.UnsortedGroup && i >= len(chain)-2) {
			r.Model, r.ModelFrom, r.OwnModel = l.s.Model, l.from, l.own
		}
		if r.Level == core.ThinkingUnset && l.s.Thinking != core.ThinkingUnset {
			r.Level, r.LevelFrom, r.OwnLevel = l.s.Thinking, l.from, l.own
		}
		if r.MaxTokens == 0 && l.s.MaxTokens > 0 {
			r.MaxTokens = l.s.MaxTokens
		}
	}
	return r
}

// Runs is every run of reg, sorted by kind, name and variant. An override that names a group or nothing and sets
// no model reaches several models, and so does one that names an operation with variants: neither is a run.
func Runs(reg Registry) []Run {
	defaults := link{from: "the project defaults", s: reg.Defaults}
	group := func(name string) link { return link{from: "group " + name, s: reg.Groups[name].Settings} }
	var out []Run
	for name, op := range reg.Operations {
		own := link{from: "operation " + name, own: true, s: op.Settings}
		if len(op.Variants) == 0 {
			out = append(out, chainRun(Run{Kind: core.KindOperation, Name: name}, op.Group, []link{own, group(op.Group), defaults}))
			continue
		}
		for _, v := range op.Variants {
			vl := link{from: "variant " + v.Name, own: true, s: v.Settings}
			out = append(out, chainRun(Run{Kind: core.KindOperation, Name: name, Variant: v.Name}, op.Group,
				[]link{vl, own, group(op.Group), defaults}))
		}
	}
	for name, ov := range reg.Overrides {
		op, hasOp := reg.Operations[ov.Operation]
		hasOp = hasOp && ov.Operation != ""
		if ov.Settings.Model == "" && (!hasOp || len(op.Variants) > 0) {
			continue // it reaches several models
		}
		g := cmp.Or(ov.Group, op.Group)
		chain := []link{{from: "override " + name, own: true, s: ov.Settings}}
		if hasOp {
			chain = append(chain, link{from: "operation " + ov.Operation, s: op.Settings})
		}
		out = append(out, chainRun(Run{Kind: core.KindOverride, Name: name}, g, append(chain, group(g), defaults)))
	}
	slices.SortFunc(out, func(a, b Run) int {
		return cmp.Or(strings.Compare(string(a.Kind), string(b.Kind)), strings.Compare(a.Name, b.Name), strings.Compare(a.Variant, b.Variant))
	})
	return out
}

// LevelsOf is the levels model m has, lowest first: each ladder level that at least one entry of its route takes as
// it is, by the capabilities a call at that entry runs by (core.RouteVendor.CapabilitiesOf). A model with no route
// entry has the levels its own capabilities declare. Empty means no thinking control.
func LevelsOf(m core.ModelSpec) []core.ThinkingLevel {
	has, entries := map[core.ThinkingLevel]bool{}, 0
	for _, t := range m.Route {
		for _, rv := range t.Vendors {
			entries++
			for _, l := range rv.CapabilitiesOf(m.Capabilities).ThinkingLevels {
				has[l] = true
			}
		}
	}
	if entries == 0 {
		for _, l := range m.Capabilities.ThinkingLevels {
			has[l] = true
		}
	}
	var out []core.ThinkingLevel
	for _, l := range core.ThinkingLadder {
		if has[l] {
			out = append(out, l)
		}
	}
	return out
}

// Sent is the level one route entry is sent.
type Sent struct {
	Vendor      string
	VendorModel string
	Tier        int // 0 for the route's first tier, as call rows count it
	Lane        string
	Level       core.ThinkingLevel // "" sends no thinking control
}

// SentAt is what each entry of m's route, in route order, is sent for a run that asks for level with maxTokens
// (0 for none): core.RouteVendor.Shape, the function every chat send at an entry runs.
func SentAt(m core.ModelSpec, level core.ThinkingLevel, maxTokens int) []Sent {
	var out []Sent
	for i, t := range m.Route {
		for _, rv := range t.Vendors {
			req := core.Request{MaxTokens: maxTokens}
			rv.Shape(&req, level, m.Capabilities, Ladder{})
			out = append(out, Sent{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Tier: i, Lane: rv.LaneOf(), Level: req.Thinking})
		}
	}
	return out
}

// Mismatch is a run with a level and a known model whose levels (LevelsOf) lack it. Asking none of a model with no
// thinking control is not one: no thinking is what it gets.
type Mismatch struct {
	Run
	Resolved string               // the model object the run runs
	Family   string               // the family Model names; "" when it names a model
	Levels   []core.ThinkingLevel // LevelsOf(Resolved)
	Nearest  core.ThinkingLevel   // the level a call rounds to (core.MapThinking on Levels); "" when Levels is empty
	Sent     []Sent               // SentAt(Resolved, Level, MaxTokens)
}

// Key names the mismatch: its kind and name, the model it runs and the level it asks for, so a write can tell one
// it adds from one already stored.
func (m Mismatch) Key() string {
	return string(m.Kind) + " " + m.Name + "\x00" + m.Resolved + "\x00" + string(m.Level)
}

// Refusal is the sentence a write that sets the level is refused with.
func (m Mismatch) Refusal() string {
	if len(m.Levels) == 0 {
		return m.asks() + " has no thinking control: leave the level unset"
	}
	return m.asks() + " has only " + levelWords(m.Levels)
}

// Refusals is the message a write is refused with for ms, mismatches of reg in Mismatches order: their sentences
// (Refusal) joined by "; ", once for the variants of one operation whose sentences differ only in the variant. When
// those are all of its variants the sentence names the operation alone ("operation support.reply asks for thinking
// max, but model small-1 has only low and high"), else the variants after it ("operation support.reply (variants b
// and default) asks for thinking max, ...").
func Refusals(reg Registry, ms []Mismatch) string {
	type sentence struct {
		kind     core.Kind
		name     string
		rest     string // the sentence after the run's subject
		variants []string
	}
	var out []*sentence
	for _, m := range ms {
		rest := strings.TrimPrefix(m.Refusal(), m.Subject())
		i := slices.IndexFunc(out, func(s *sentence) bool {
			return m.Variant != "" && len(s.variants) > 0 && s.kind == m.Kind && s.name == m.Name && s.rest == rest
		})
		if i < 0 {
			out = append(out, &sentence{kind: m.Kind, name: m.Name, rest: rest})
			i = len(out) - 1
		}
		if m.Variant != "" {
			out[i].variants = append(out[i].variants, m.Variant)
		}
	}
	ws := make([]string, len(out))
	for i, s := range out {
		subject := string(s.kind) + " " + s.name
		switch n := len(s.variants); {
		case n == 1:
			subject += " variant " + s.variants[0]
		case n > 1 && n < len(reg.Operations[s.name].Variants):
			subject += " (variants " + joinWords(s.variants) + ")"
		}
		ws[i] = subject + s.rest
	}
	return strings.Join(ws, "; ")
}

// Warning is the sentence that tells a stored mismatch, with what a call sends in its place.
func (m Mismatch) Warning() string {
	if len(m.Levels) == 0 {
		return m.asks() + " has no thinking control: no level is sent"
	}
	return m.asks() + " has only " + levelWords(m.Levels) + ": " + m.sentWords()
}

// asks is the sentences' common start: "operation support.reply asks for thinking max, but model small-1", or, for a
// level the run takes from above, "operation agents.plan takes thinking low from the project defaults, but model mid-1".
func (m Mismatch) asks() string {
	if !m.OwnLevel && m.LevelFrom != "" {
		return m.Subject() + " takes thinking " + string(m.Level) + " from " + m.LevelFrom + ", but " + m.modelWords()
	}
	return m.Subject() + " asks for thinking " + string(m.Level) + ", but " + m.modelWords()
}

// modelWords is the model in words: "model small-1", or "family large (now model large-1)".
func (m Mismatch) modelWords() string {
	if m.Family != "" {
		return "family " + m.Family + " (now model " + m.Resolved + ")"
	}
	return "model " + m.Resolved
}

// sentWords is what the entries are sent: "it is sent high" when every entry is sent the same level, else per
// vendor in route order, each named once at its first entry: "it is sent low at fake-a and high at fake-b".
func (m Mismatch) sentWords() string {
	if !slices.ContainsFunc(m.Sent, func(s Sent) bool { return s.Level != m.Sent[0].Level }) {
		if len(m.Sent) == 0 || m.Sent[0].Level == core.ThinkingUnset {
			return "no level is sent"
		}
		return "it is sent " + string(m.Sent[0].Level)
	}
	var ws, seen []string
	for _, s := range m.Sent {
		if slices.Contains(seen, s.Vendor) {
			continue
		}
		seen = append(seen, s.Vendor)
		if s.Level == core.ThinkingUnset {
			ws = append(ws, "no level at "+s.Vendor)
		} else {
			ws = append(ws, string(s.Level)+" at "+s.Vendor)
		}
	}
	return "it is sent " + joinWords(ws)
}

// Mismatches is every run of reg that asks for a level its model lacks, sorted as Runs.
func Mismatches(reg Registry) []Mismatch {
	var out []Mismatch
	for _, r := range Runs(reg) {
		if r.Level == core.ThinkingUnset || r.Model == "" {
			continue
		}
		name, spec, family, ok := reg.ModelOf(r.Model)
		if !ok {
			continue
		}
		levels := LevelsOf(spec)
		if slices.Contains(levels, r.Level) || (len(levels) == 0 && r.Level == core.ThinkingNone) {
			continue
		}
		out = append(out, Mismatch{Run: r, Resolved: name, Family: family, Levels: levels,
			Nearest: core.MapThinking(core.Capabilities{ThinkingLevels: levels}, r.Level),
			Sent:    SentAt(spec, r.Level, r.MaxTokens)})
	}
	return out
}

// levelWords is levels in words: "low", "low and high", "low, medium and high".
func levelWords(levels []core.ThinkingLevel) string {
	ws := make([]string, len(levels))
	for i, l := range levels {
		ws[i] = string(l)
	}
	return joinWords(ws)
}

// joinWords joins words as a sentence lists them: "a", "a and b", "a, b and c".
func joinWords(ws []string) string {
	if len(ws) <= 1 {
		return strings.Join(ws, "")
	}
	return strings.Join(ws[:len(ws)-1], ", ") + " and " + ws[len(ws)-1]
}
