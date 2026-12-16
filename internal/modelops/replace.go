// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelops

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// ReplaceRequest says which models to replace, with which model, and where.
type ReplaceRequest struct {
	From []string // the models to replace; a name given twice counts once
	To   string   // the model that takes their place; added as a copy of From[0] when missing
	// Refs are the place ids to change. Nil changes every place but the follows rows; an empty, non-nil list
	// changes none, so the plan writes only the model it adds, if any.
	Refs     []string
	Thinking map[string]core.ThinkingLevel // place id -> the level to write there instead of the proposed one
	Create   *CreateOptions                // how the copy differs from From[0]; only when To does not exist
}

// CreateOptions says how the copy of From[0] that becomes To differs from it.
type CreateOptions struct {
	Catalog      string            `json:"catalog,omitempty"`
	VendorModels map[string]string `json:"vendor_models,omitempty"`
}

// ModelFacts are what a person compares before a replace.
type ModelFacts struct {
	Name           string               `json:"name"`
	Exists         bool                 `json:"exists"`         // false: the replace adds it
	PriceInput     float64              `json:"price_input"`    // the lowest input rate among Prices, USD per million tokens; 0: none
	PriceOutput    float64              `json:"price_output"`   // the lowest output rate among Prices; 0: none
	Prices         []core.Price         `json:"prices"`         // each price the sync route bills, once, in route order
	ContextWindow  int                  `json:"context_window"` // 0: unknown (the API fills the catalog identity's)
	ThinkingLevels []core.ThinkingLevel `json:"thinking_levels"`
	Vendors        []string             `json:"vendors"` // the route's vendors, in route order
	Tiers          [][]string           `json:"tiers"`   // the sync route's vendors by tier, each once in its tier
}

// Compare holds the facts of each model replaced and of the model that takes their place.
type Compare struct {
	From []ModelFacts `json:"from"`
	To   ModelFacts   `json:"to"`
}

// ReplaceRef is one place a From model is named, and what the replace does there.
type ReplaceRef struct {
	ID             string             `json:"id"`
	Kind           core.Kind          `json:"kind"`
	Name           string             `json:"name"`
	Field          string             `json:"field"`
	Role           string             `json:"role"`                      // the where-used role, or "follows": an operation on a default's model
	Model          string             `json:"model"`                     // the From model named here
	Action         string             `json:"action"`                    // "swap" the name, "add" To to the list, "set" a model of its own
	Ticked         bool               `json:"ticked"`                    // whether this replace changes it
	Thinking       core.ThinkingLevel `json:"thinking,omitempty"`        // the level the block runs now
	NewThinking    core.ThinkingLevel `json:"new_thinking,omitempty"`    // the level it runs on To
	ThinkingNote   string             `json:"thinking_note,omitempty"`   // why the level changes, or why it is set to none or left out
	DroppedVendors []string           `json:"dropped_vendors,omitempty"` // vendors of its order To is not routed to
	Problem        string             `json:"problem,omitempty"`         // why it cannot take To; ticked, it refuses the replace
	Follows        []string           `json:"follows,omitempty"`         // "operation/<name>": operations that take their model from here
	path           string
	blocks         bool // a follows row left out whose default this replace moves under it; Err refuses it
}

// ReplacePlan is a replace worked out on the live objects. It writes nothing: Puts are the writes, and Err says
// whether they may be applied.
type ReplacePlan struct {
	Compare  Compare         `json:"compare"`
	Refs     []ReplaceRef    `json:"refs"`             // every place a From model is named, by ID
	Create   *core.ModelSpec `json:"create,omitempty"` // the model the replace adds; nil when To exists
	Warnings []string        `json:"warnings"`
	to       string
	specs    map[objKey]json.RawMessage // each object the replace changes, as it leaves it
}

type objKey struct {
	kind core.Kind
	name string
}

// actions is what a replace does at each model role: a field that runs the model swaps it; a list that selects calls
// gains To and keeps the old model, so what it counted still counts; a pick list gains To, so stored picks stay valid.
var actions = map[string]string{
	"model": "swap", "budget_model": "swap", "budget_switch_to": "swap", "family_current": "swap", "judge_model": "swap",
	"budget_match": "add", "budget_exclude": "add", "budget_exempt": "add", "rate_limit_match": "add",
	"rate_limit_exclude": "add", "pick": "add",
}

// PlanReplace works out replacing req.From with req.To in objs: every place a From model is named, what changes
// there, the thinking level and vendor order each changed setting takes, and the specs it leaves. snap gives the
// models and families. It reads objs and snap and changes neither.
//
// An ErrInvalid error is a request that cannot be planned. A place that cannot take To is a ReplaceRef.Problem
// instead, so a caller can show the whole plan; Err refuses it when the place is ticked.
func PlanReplace(objs refs.Objects, snap *core.Snapshot, req ReplaceRequest) (*ReplacePlan, error) {
	if err := check(snap, req); err != nil {
		return nil, err
	}
	req.From = unique(req.From)
	p := &ReplacePlan{Warnings: []string{}, to: req.To, specs: map[objKey]json.RawMessage{}}
	to, exists := snap.Models[req.To]
	if !exists {
		opt := DuplicateOptions{From: req.From[0], Name: req.To}
		if req.Create != nil {
			opt.Catalog, opt.VendorModels = req.Create.Catalog, req.Create.VendorModels
		}
		var notes []string
		to, notes = Duplicate(snap.Models[req.From[0]], opt)
		p.Create = &to
		p.Warnings = append(p.Warnings, notes...)
	}
	p.Compare.To = facts(req.To, exists, to)
	for _, f := range req.From {
		p.Compare.From = append(p.Compare.From, facts(f, true, snap.Models[f]))
	}
	p.Refs = found(objs, req)
	byID := map[string]int{}
	for i, r := range p.Refs {
		byID[r.ID] = i
	}
	for _, id := range req.Refs {
		if _, ok := byID[id]; !ok {
			return nil, core.Errorf(core.ErrInvalid, "%s does not name %s", id, strings.Join(req.From, " or "))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(req.Thinking)) {
		i, ok := byID[id]
		switch level := req.Thinking[id]; {
		case !ok || !p.Refs[i].Ticked || !takesThinking(p.Refs[i]):
			return nil, core.Errorf(core.ErrInvalid, "thinking for %s: it is no ticked place that sets a model and its thinking level", id)
		case !slices.Contains(thinking.LevelsOf(to), level):
			return nil, core.Errorf(core.ErrInvalid, "thinking for %s: %s has no level %s; %s",
				id, req.To, level, levelsText(thinking.LevelsOf(to)))
		}
	}
	// Each block is planned after the blocks it inherits from, so it reads them as the replace leaves them: the
	// project defaults, then groups, then operations (own settings before variants, by ID), then the rest.
	idx := make([]int, len(p.Refs))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int { return cmp.Compare(rank(p.Refs[a].Kind), rank(p.Refs[b].Kind)) })
	pl := &planner{p: p, objs: objs, snap: snap, model: to}
	for _, i := range idx {
		if err := pl.plan(&p.Refs[i], req.Thinking[p.Refs[i].ID]); err != nil {
			return nil, err
		}
	}
	if err := pl.keepVariantLevels(); err != nil {
		return nil, err
	}
	pl.inheritedLevels()
	pl.followers()
	return p, nil
}

// Puts are the plan's writes, each a copy of base with its kind, name and spec: the added model first, expecting
// no model of that name yet, then each changed object in kind and name order with no expected version (the
// caller pins the version it planned on). Apply them in one change set, and only when Err is nil.
func (p *ReplacePlan) Puts(base core.PutObject) []core.PutObject {
	var puts []core.PutObject
	put := func(kind core.Kind, name string, spec json.RawMessage, version *int64) {
		in := base
		in.Kind, in.Name, in.Spec, in.ExpectedVersion = kind, name, spec, version
		puts = append(puts, in)
	}
	if p.Create != nil {
		raw, err := json.Marshal(p.Create)
		if err != nil {
			panic(fmt.Sprintf("modelops: a model spec does not survive JSON: %v", err))
		}
		zero := int64(0)
		put(core.KindModel, p.to, raw, &zero)
	}
	for _, k := range slices.SortedFunc(maps.Keys(p.specs), func(a, b objKey) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.name, b.name))
	}) {
		put(k.kind, k.name, p.specs[k], nil)
	}
	return puts
}

// Err refuses the plan when a ticked place cannot take To, or an operation left out blocks it (see followers): an
// ErrInvalid naming each, as "<id>: <problem>" joined by "; ". Any other place left out never refuses.
func (p *ReplacePlan) Err() error {
	var msgs []string
	for _, r := range p.Refs {
		if (r.Ticked || r.blocks) && r.Problem != "" {
			msgs = append(msgs, r.ID+": "+r.Problem)
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return core.Errorf(core.ErrInvalid, "%s", strings.Join(msgs, "; "))
}

// check refuses a request that names no model, names a family, replaces a model with itself or misuses create.
func check(snap *core.Snapshot, req ReplaceRequest) error {
	invalid := func(format string, a ...any) error { return core.Errorf(core.ErrInvalid, format, a...) }
	switch {
	case len(req.From) == 0:
		return invalid("from is required: the models to replace")
	case req.To == "":
		return invalid("to is required: the model that takes their place")
	}
	for _, name := range append(slices.Clone(req.From), req.To) {
		if _, ok := snap.Families[name]; ok {
			return invalid("%s is a family: replace names models", name)
		}
	}
	for _, f := range req.From {
		if _, ok := snap.Models[f]; !ok {
			return invalid("model %s does not exist", f)
		}
	}
	if slices.Contains(req.From, req.To) {
		return invalid("to must differ from %s", req.To)
	}
	_, exists := snap.Models[req.To]
	switch {
	case req.Create == nil:
	case exists:
		return invalid("model %s exists: leave out create", req.To)
	default:
		route := routeVendors(snap.Models[req.From[0]])
		for _, v := range slices.Sorted(maps.Keys(req.Create.VendorModels)) {
			if !slices.Contains(route, v) {
				return invalid("create.vendor_models names %s, which is not in the route of %s", v, req.From[0])
			}
		}
	}
	return nil
}

// found lists every place a From model is named, and each operation that follows a default naming one, by ID.
func found(objs refs.Objects, req ReplaceRequest) []ReplaceRef {
	ticked := map[string]bool{}
	for _, id := range req.Refs {
		ticked[id] = true
	}
	out := []ReplaceRef{}
	add := func(r ReplaceRef) {
		r.ID = core.ReferenceID(r.Kind, r.Name, r.path)
		r.Ticked = ticked[r.ID] || (req.Refs == nil && r.Role != "follows")
		out = append(out, r)
	}
	for _, from := range req.From {
		for _, ref := range refs.Find(objs, core.KindModel, from) {
			action, ok := actions[ref.Role]
			if !ok {
				continue
			}
			add(ReplaceRef{Kind: ref.Kind, Name: ref.Name, Field: ref.Field, Role: ref.Role, Model: from, Action: action,
				Follows: ref.Follows, path: ref.Path})
			words := "the project default"
			if ref.Kind == core.KindGroup {
				words = "group " + ref.Name
			}
			for _, op := range ref.Follows {
				add(ReplaceRef{Kind: core.KindOperation, Name: strings.TrimPrefix(op, "operation/"), Field: "model, from " + words,
					Role: "follows", Model: from, Action: "set", path: "/settings/model"})
			}
		}
	}
	slices.SortFunc(out, func(a, b ReplaceRef) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

type planner struct {
	p     *ReplacePlan
	objs  refs.Objects
	snap  *core.Snapshot
	model core.ModelSpec // To, as it is or as the replace adds it
}

// plan works out one place: what its field becomes, a settings block's vendor order, and a block's thinking level.
// Its problem is worked out whether or not it is ticked, so a preview shows it; it changes the plan's specs only
// when r is ticked and has no problem.
func (pl *planner) plan(r *ReplaceRef, asked core.ThinkingLevel) error {
	k := objKey{r.Kind, r.Name}
	path, value := r.path, any(pl.p.to)
	switch {
	case r.Action == "add":
		path = parent(r.path)
		if r.Role == "pick" {
			path = parent(path) // the path is <base>/picks/models/<i>/model
		}
		items, _ := at(pl.spec(k), path).([]any)
		value = withModel(items, r.Model, pl.p.to, r.Role == "pick")
	case r.Role == "judge_model" && r.path != "/model": // a panel entry
		path = "/panel"
		items, _ := at(pl.spec(k), path).([]any)
		panel := swapped(items, r.Model, pl.p.to)
		if len(panel) < 2 {
			r.Problem = fmt.Sprintf("the panel would hold %s alone: a panel takes 2 to 5 models", pl.p.to)
		}
		value = panel
	case r.Role == "model" || r.Role == "follows":
		if err := pl.vendors(r, k, parent(r.path)); err != nil {
			return err
		}
	}
	if takesThinking(*r) {
		if err := pl.thinking(r, k, parent(r.path), asked); err != nil {
			return err
		}
	}
	if !r.Ticked || r.Problem != "" {
		return nil
	}
	if fam := pl.snap.Families[r.Name]; r.Role == "family_current" && fam.Follow == "latest" {
		pl.p.Warnings = append(pl.p.Warnings, fmt.Sprintf("family %s follows %s: the catalog may move its current model again",
			r.Name, fam.CatalogFamily))
	}
	return pl.put(k, path, value)
}

// vendors checks the vendor order the block at base runs on To (its own, else the one it inherits as the plan leaves
// it) against To's route. A vendor To is not routed to leaves the order, and the block holds the rest as its own;
// none left is a problem.
func (pl *planner) vendors(r *ReplaceRef, k objKey, base string) error {
	order := strs(at(pl.spec(k), base+"/vendors"))
	if len(order) == 0 {
		order = pl.inheritedVendors(k, base)
	}
	var fit []string
	for _, v := range order {
		if _, err := core.EffectiveRoute(pl.p.to, pl.model.Route, []string{v}); err != nil {
			r.DroppedVendors = append(r.DroppedVendors, v)
		} else {
			fit = append(fit, v)
		}
	}
	switch {
	case len(r.DroppedVendors) == 0:
		return nil
	case len(fit) == 0:
		r.Problem = fmt.Sprintf("%s is routed to none of the vendors this setting orders: %s", pl.p.to, strings.Join(order, ", "))
		r.DroppedVendors = nil
		return nil
	case !r.Ticked:
		return nil
	}
	msg := fmt.Sprintf("%s: %s is not routed to %s: the vendor order here is now %s",
		r.ID, pl.p.to, strings.Join(r.DroppedVendors, ", "), strings.Join(fit, ", "))
	if k.kind == core.KindGroup || k.kind == core.KindSettings {
		msg += ", and every operation below it that sets no vendor order takes it"
	}
	pl.p.Warnings = append(pl.p.Warnings, msg)
	return pl.put(k, base+"/vendors", fit)
}

// thinking proposes the level the block at base runs on To: the one asked for, else the level it runs now as To's
// levels map it, the rule a call uses. The block holds it as its own level when what it would otherwise run
// differs, so it is always a level To declares. When To has no level to send for it (no thinking control, or only
// none), an operation's block that would still take a level other than none from above gets none; any other block's
// own level is removed.
func (pl *planner) thinking(r *ReplaceRef, k objKey, base string, asked core.ThinkingLevel) error {
	own := level(at(pl.objs[k.kind][k.name], base+"/thinking"))
	now := own
	if now == "" {
		now = level(pl.inherit(k, base, "thinking", false))
	}
	r.Thinking, r.NewThinking = now, asked
	switch {
	case asked != "":
	case now == "":
		return nil
	default:
		// To's levels are its route entries' (thinking.LevelsOf), as the store's refusal counts them.
		levels := thinking.LevelsOf(pl.model)
		switch r.NewThinking = core.MapThinking(core.Capabilities{ThinkingLevels: levels}, now); r.NewThinking {
		case "":
			// To sends no level for now: it has no thinking control, or only none, which no other level rounds to. An
			// operation's block that would still take a level other than none from above (as the plan leaves the blocks
			// above) is set to none, so nothing is left asking for a level To lacks. A group and the project defaults
			// reach other models, and an override and a judge inherit nothing here: those lose their level.
			why := fmt.Sprintf("%s takes no thinking level", pl.p.to)
			if len(levels) > 0 {
				why = fmt.Sprintf("%s has only none", pl.p.to)
			}
			if up := level(pl.inherit(k, base, "thinking", true)); k.kind == core.KindOperation && up != "" && up != core.ThinkingNone {
				r.NewThinking = core.ThinkingNone
				r.ThinkingNote = fmt.Sprintf("%s: thinking is set to none here, where it would take %s from above", why, up)
			} else {
				r.ThinkingNote = why + ": thinking is left out here"
			}
		case now:
		default:
			r.ThinkingNote = fmt.Sprintf("%s is not a level of %s: it will use %s", now, pl.p.to, r.NewThinking)
		}
	}
	if !r.Ticked || r.Problem != "" {
		return nil
	}
	if r.NewThinking == "" {
		if own == "" {
			return nil
		}
		return pl.remove(k, base+"/thinking")
	}
	runs := own
	if runs == "" {
		runs = level(pl.inherit(k, base, "thinking", true))
	}
	if r.NewThinking == runs {
		return nil
	}
	return pl.put(k, base+"/thinking", string(r.NewThinking))
}

// keepVariantLevels gives each variant of an operation the plan changes that runs a model of its own other than To and
// sets no thinking level the level it took from above before the plan, when the plan changes it: the variant keeps its
// model, and the level it ran with it. A variant on To is left out, as inheritedLevels leaves it out: its level is the
// one To maps the level above to.
func (pl *planner) keepVariantLevels() error {
	for _, name := range slices.Sorted(maps.Keys(pl.objs[core.KindOperation])) {
		k := objKey{core.KindOperation, name}
		if _, changed := pl.p.specs[k]; !changed {
			continue
		}
		variants, _ := at(pl.spec(k), "/variants").([]any)
		for i := range variants {
			base := fmt.Sprintf("/variants/%d/settings", i)
			model, _ := at(pl.spec(k), base+"/model").(string)
			if model == "" || model == pl.p.to || present(at(pl.spec(k), base+"/thinking")) {
				continue
			}
			was, now := level(pl.inherit(k, base, "thinking", false)), level(pl.inherit(k, base, "thinking", true))
			if was == "" || was == now {
				continue
			}
			if err := pl.put(k, base+"/thinking", string(was)); err != nil {
				return err
			}
		}
	}
	return nil
}

// block is one settings block: the object that holds it and its pointer there.
type block struct {
	objKey
	base string
}

// above lists the settings blocks the block at base inherits from, nearest first, in the resolver's order: a
// variant from its operation's settings, an operation from its group, a group from the project defaults. The
// project defaults, an override and a judge inherit nothing here.
func (pl *planner) above(k objKey, base string) []block {
	defaults := block{objKey{core.KindSettings, "project"}, "/defaults"}
	switch k.kind {
	case core.KindOperation:
		var chain []block
		if base != "/settings" {
			chain = append(chain, block{k, "/settings"})
		}
		group, _ := at(pl.spec(k), "/group").(string)
		return append(chain, block{objKey{core.KindGroup, group}, "/settings"}, defaults)
	case core.KindGroup:
		return []block{defaults}
	}
	return nil
}

// inherit is the value of field that the block at base takes from the nearest block above it that sets one. It
// reads the specs as they are (after false) or as the plan leaves them (after true).
func (pl *planner) inherit(k objKey, base, field string, after bool) any {
	for _, b := range pl.above(k, base) {
		spec := pl.objs[b.kind][b.name]
		if after {
			spec = pl.spec(b.objKey)
		}
		if v := at(spec, b.base+"/"+field); present(v) {
			return v
		}
	}
	return nil
}

// inheritedVendors is the vendor order the block at base takes from the blocks above it once it runs To, as the plan
// leaves them. A call merges the blocks from the project defaults down and drops the order it holds so far at each
// block that sets another model (core.MergeSettings: an order belongs to the model it was written for), so the
// block keeps an inherited order only while the model above it is To as well.
func (pl *planner) inheritedVendors(k objKey, base string) []string {
	var model string
	var order []string
	chain := pl.above(k, base)
	for i := len(chain) - 1; i >= 0; i-- {
		spec := pl.spec(chain[i].objKey)
		if m, _ := at(spec, chain[i].base+"/model").(string); m != "" {
			if m != model {
				order = nil
			}
			model = m
		}
		if v := strs(at(spec, chain[i].base+"/vendors")); len(v) > 0 {
			order = v
		}
	}
	if model != pl.p.to {
		return nil
	}
	return order
}

// inheritedLevels warns of each group, operation and variant that the replace leaves on a model other than To with
// no thinking level of its own, whose inherited level the replace changes: it moves with no write of its own. A
// block on To is left out, as the level written above it is the one To maps its old level to. An override is
// left out, as it is everywhere here.
func (pl *planner) inheritedLevels() {
	var blocks []block
	for _, kind := range []core.Kind{core.KindGroup, core.KindOperation} {
		for _, name := range slices.Sorted(maps.Keys(pl.objs[kind])) {
			k := objKey{kind, name}
			blocks = append(blocks, block{k, "/settings"})
			variants, _ := at(pl.objs[kind][name], "/variants").([]any)
			for i := range variants {
				blocks = append(blocks, block{k, fmt.Sprintf("/variants/%d/settings", i)})
			}
		}
	}
	for _, b := range blocks {
		if present(at(pl.objs[b.kind][b.name], b.base+"/thinking")) || present(at(pl.spec(b.objKey), b.base+"/thinking")) {
			continue
		}
		model, _ := at(pl.spec(b.objKey), b.base+"/model").(string)
		if model == "" {
			model, _ = pl.inherit(b.objKey, b.base, "model", true).(string)
		}
		was, now := level(pl.inherit(b.objKey, b.base, "thinking", false)), level(pl.inherit(b.objKey, b.base, "thinking", true))
		if model == "" || model == pl.p.to || was == now {
			continue
		}
		pl.p.Warnings = append(pl.p.Warnings, fmt.Sprintf("%s: it runs %s and inherits its thinking level, which moves from %s to %s",
			core.ReferenceID(b.kind, b.name, b.base+"/thinking"), model, levelWord(was), levelWord(now)))
	}
}

// followers marks each operation left out that takes its model from a default this replace changes (ticked, with no
// problem) and orders, itself, a vendor To is not routed to: the write leaves it on To with that order, which the
// store refuses. It gets a problem that says what to do, and blocks the plan until it is ticked too or its default
// is left out. An operation in group unsorted is left alone, as the store leaves it: a call there names its model.
// So is one that orders no vendor itself: the order it takes is its group's, which the store's check names, and
// ticking the operation would not mend it.
func (pl *planner) followers() {
	moves := map[string]bool{} // "operation/<name>/<model>" of each operation a ticked default moves
	for _, r := range pl.p.Refs {
		if r.Ticked && r.Problem == "" {
			for _, op := range r.Follows {
				moves[op+"/"+r.Model] = true
			}
		}
	}
	for i := range pl.p.Refs {
		r := &pl.p.Refs[i]
		if r.Role != "follows" || r.Ticked || !moves["operation/"+r.Name+"/"+r.Model] {
			continue
		}
		spec := pl.spec(objKey{r.Kind, r.Name})
		order := strs(at(spec, "/settings/vendors"))
		if group, _ := at(spec, "/group").(string); group == core.UnsortedGroup || len(order) == 0 {
			continue
		}
		words, to := strings.TrimPrefix(r.Field, "model, from "), pl.p.to
		switch {
		case r.Problem != "": // no vendor of its order fits
			r.Problem = fmt.Sprintf("it takes its model from %s, which moves to %s, and %s is routed to none of the vendors it orders: %s; "+
				"leave %s out, or change its vendor order first", words, to, to, strings.Join(order, ", "), words)
		case len(r.DroppedVendors) > 0:
			r.Problem = fmt.Sprintf("it takes its model from %s, which moves to %s, and its vendor order names %s, which %s is not routed to; "+
				"change it too, so it keeps only the vendors %s is routed to, or leave %s out",
				words, to, strings.Join(r.DroppedVendors, ", "), to, to, words)
		default:
			continue
		}
		r.blocks = true
	}
}

// spec is k's spec as the plan leaves it so far.
func (pl *planner) spec(k objKey) json.RawMessage {
	if s, ok := pl.p.specs[k]; ok {
		return s
	}
	return pl.objs[k.kind][k.name]
}

// put sets path in k's spec to value, and keeps k among the changed objects when that changes the value.
func (pl *planner) put(k objKey, path string, value any) error {
	spec := pl.spec(k)
	was, _ := json.Marshal(at(spec, path))
	now, _ := json.Marshal(value)
	if bytes.Equal(was, now) {
		return nil
	}
	out, err := refs.Rewrite(spec, path, value)
	if err != nil {
		return fmt.Errorf("%s %s: %w", k.kind, k.name, err)
	}
	pl.p.specs[k] = out
	return nil
}

// remove deletes path from k's spec and keeps k among the changed objects.
func (pl *planner) remove(k objKey, path string) error {
	out, err := refs.Remove(pl.spec(k), path)
	if err != nil {
		return fmt.Errorf("%s %s: %w", k.kind, k.name, err)
	}
	pl.p.specs[k] = out
	return nil
}

// unescape turns a JSON pointer token back into the key it names: "~1" is "/" and "~0" is "~", in that order.
var unescape = strings.NewReplacer("~1", "/", "~0", "~")

// at is the value at JSON pointer path in spec, numbers kept as written; nil when spec or the path holds none.
func at(spec json.RawMessage, path string) any {
	dec := json.NewDecoder(bytes.NewReader(spec))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	for _, tok := range strings.Split(path, "/")[1:] {
		switch n := v.(type) {
		case map[string]any:
			v = n[unescape.Replace(tok)]
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(n) {
				return nil
			}
			v = n[i]
		default:
			return nil
		}
	}
	return v
}

// withModel is list with to added at the end when no entry names it yet. A pick list's entries are objects: the
// new entry copies the one that names from, own_key included.
func withModel(list []any, from, to string, picks bool) []any {
	name := func(item any) any {
		if m, ok := item.(map[string]any); ok && picks {
			return m["model"]
		}
		return item
	}
	for _, item := range list {
		if name(item) == to {
			return list
		}
	}
	if !picks {
		return append(slices.Clone(list), to)
	}
	for _, item := range list {
		if m, ok := item.(map[string]any); ok && m["model"] == from {
			entry := maps.Clone(m)
			entry["model"] = to
			return append(slices.Clone(list), entry)
		}
	}
	return list
}

// swapped is list with from replaced by to, keeping the first to only.
func swapped(list []any, from, to string) []any {
	out, seen := []any{}, false
	for _, item := range list {
		if item == from {
			item = to
		}
		if item == to {
			if seen {
				continue
			}
			seen = true
		}
		out = append(out, item)
	}
	return out
}

// takesThinking reports whether r names the model of a block that holds a thinking level: a settings block or a judge.
func takesThinking(r ReplaceRef) bool {
	return r.Role == "model" || r.Role == "follows" || (r.Role == "judge_model" && r.path == "/model")
}

func facts(name string, exists bool, m core.ModelSpec) ModelFacts {
	f := ModelFacts{Name: name, Exists: exists, Prices: billedPrices(m), Tiers: routeTiers(m),
		ContextWindow: m.Capabilities.ContextWindow, Vendors: routeVendors(m),
		ThinkingLevels: append([]core.ThinkingLevel{}, thinking.LevelsOf(m)...)}
	f.PriceInput, f.PriceOutput = lowest(f.Prices)
	return f
}

// billedPrices are the prices a call on m's sync route bills, each once, in route order: an entry's own price, else
// the model's. A model with no sync entry bills its own. A price that bills nothing is left out, as the models list
// leaves it out.
func billedPrices(m core.ModelSpec) []core.Price {
	out := []core.Price{}
	add := func(p core.Price) {
		if bills(p) && !slices.ContainsFunc(out, func(q core.Price) bool { return reflect.DeepEqual(p, q) }) {
			out = append(out, p)
		}
	}
	sync := false
	for _, tier := range m.Route {
		for _, rv := range tier.Vendors {
			if rv.LaneOf() == core.LaneSync {
				sync = true
				add(rv.PriceOf(m.Price))
			}
		}
	}
	if !sync {
		add(m.Price)
	}
	return out
}

// bills reports whether a call at p costs something or is included: a token or unit rate above 0, a unit rule's, or
// Included.
func bills(p core.Price) bool {
	if p.Included || p.PerUnit > 0 || slices.ContainsFunc(p.UnitRules, func(r core.UnitRule) bool { return r.PerUnit > 0 }) {
		return true
	}
	return slices.ContainsFunc([]float64{p.Input, p.CacheRead, p.CacheWrite, p.CacheWriteLong, p.Reasoning, p.Output,
		p.AudioInput, p.ImageInput, p.AudioOutput, p.ImageOutput}, func(v float64) bool { return v > 0 })
}

// lowest is the lowest input and output rate among prices that set one; 0 when none does.
func lowest(prices []core.Price) (in, out float64) {
	for _, p := range prices {
		if p.Input > 0 && (in == 0 || p.Input < in) {
			in = p.Input
		}
		if p.Output > 0 && (out == 0 || p.Output < out) {
			out = p.Output
		}
	}
	return in, out
}

// routeTiers are the vendors of m's sync route by tier, each once in its tier; a tier with no sync entry is left out.
func routeTiers(m core.ModelSpec) [][]string {
	out := [][]string{}
	for _, tier := range m.Route {
		var vs []string
		for _, rv := range tier.Vendors {
			if rv.LaneOf() == core.LaneSync && !slices.Contains(vs, rv.Vendor) {
				vs = append(vs, rv.Vendor)
			}
		}
		if len(vs) > 0 {
			out = append(out, vs)
		}
	}
	return out
}

// routeVendors are the vendors of m's route, each once, in route order.
func routeVendors(m core.ModelSpec) []string {
	out := []string{}
	for _, tier := range m.Route {
		for _, rv := range tier.Vendors {
			if !slices.Contains(out, rv.Vendor) {
				out = append(out, rv.Vendor)
			}
		}
	}
	return out
}

// unique is names with each later repeat left out.
func unique(names []string) []string {
	out := []string{}
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// rank orders kinds so a block is planned after the blocks it inherits from.
func rank(kind core.Kind) int {
	switch kind {
	case core.KindSettings:
		return 0
	case core.KindGroup:
		return 1
	case core.KindOperation:
		return 2
	}
	return 3
}

// parent is path without its last token: "/settings" for "/settings/model", "" for "/model".
func parent(path string) string { return path[:max(strings.LastIndex(path, "/"), 0)] }

func level(v any) core.ThinkingLevel {
	s, _ := v.(string)
	return core.ThinkingLevel(s)
}

func strs(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// present reports whether v is a value a block sets: not missing, not "", not an empty list.
func present(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	}
	return true
}

// levelWord is l, or "no level" when l is unset.
func levelWord(l core.ThinkingLevel) string {
	if l == "" {
		return "no level"
	}
	return string(l)
}

// levelsText says which levels a model declares: "it has low, medium, high", or "it takes none".
func levelsText(l []core.ThinkingLevel) string {
	if len(l) == 0 {
		return "it takes none"
	}
	s := make([]string, len(l))
	for i, v := range l {
		s[i] = string(v)
	}
	return "it has " + strings.Join(s, ", ")
}
