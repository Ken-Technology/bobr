// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// A held catalog source is a shared source whose newest run that ended ok, not_modified or guarded ended guarded,
// while an open guard item of it still holds a run. It is one catalog_review item with the action that releases it
// (release_source, in the catalog admin project). Its guard items leave the inbox while it is held and stay open in
// the review queue; its source_failing item leaves the inbox too.

func init() {
	addAction(core.InboxActReleaseSource, []string{core.InboxOpen}, core.InboxApplied, releaseSource)
}

// guardDetails are the fields of a guard item's details the held item reads.
type guardDetails struct {
	Source string `json:"source"`
	Guard  string `json:"guard"` // the guard that found it: shrink, churn, price, disagree
	Text   string `json:"text"`
	Scope  string `json:"scope"` // "run" or none: it holds the run; "price" or "kept": about one offer, and the run wrote
}

func guardOf(it core.ReviewItem) guardDetails {
	var d guardDetails
	_ = json.Unmarshal(it.Details, &d) // details bobr did not write read as empty: the item then holds its run
	return d
}

// holdsRun reports whether a guard item holds its source's run: every one does, except one about a single offer's
// price that the run went on without (scope price or kept), and a warning opened while the run kept a stored price.
func holdsRun(d guardDetails) bool {
	return d.Scope != "price" && d.Scope != "kept" && !strings.HasSuffix(d.Text, "the stored price is kept")
}

// heldSource is one held source.
type heldSource struct {
	info  modelcat.SourceInfo
	run   core.CatalogRun   // the guarded run that holds it
	open  []core.ReviewItem // every open guard item of the source: a release accepts them all
	holds []core.ReviewItem // the ones that hold a run, oldest first
}

// heldSources answers the held sources among infos (the project's, from Catalog.Sources), by name. It reads the
// open guard items and a source's runs only when a source's last run is neither ok nor not_modified: a dry run, a
// failed run and a running one say nothing either way, so it looks back for the newest run that wrote or was stopped.
func heldSources(ctx context.Context, d Deps, project string, infos []modelcat.SourceInfo) (map[string]heldSource, error) {
	var maybe []modelcat.SourceInfo
	for _, in := range infos {
		// As sourceFailingCollector reads them: a source that does not run is left out. Vendor lists have no guards.
		if !in.Enabled || in.Skipped != "" || in.Name == "seed" || in.Kind == "vendors" || (!in.BuiltIn && in.Kind != "file") {
			continue
		}
		if in.LastStatus == "" || in.LastStatus == "ok" || in.LastStatus == "not_modified" {
			continue
		}
		maybe = append(maybe, in)
	}
	if len(maybe) == 0 {
		return nil, nil
	}
	open, err := d.Store.ListReview(ctx, core.ReviewQuery{Project: project, Status: "open", Kind: "guard", All: true})
	if err != nil {
		return nil, err
	}
	held := map[string]heldSource{}
	for _, in := range maybe {
		runs, err := d.Store.ListRuns(ctx, in.Name, project, 0, catFailingRuns)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(runs, func(r core.CatalogRun) bool {
			return r.Status == "ok" || r.Status == "not_modified" || r.Status == "guarded"
		})
		if i < 0 || runs[i].Status != "guarded" {
			continue
		}
		h := heldSource{info: in, run: runs[i]}
		for _, it := range open {
			g := guardOf(it)
			if g.Source != in.Name {
				continue
			}
			h.open = append(h.open, it)
			if holdsRun(g) {
				h.holds = append(h.holds, it)
			}
		}
		if len(h.holds) == 0 {
			continue
		}
		slices.SortStableFunc(h.holds, func(a, b core.ReviewItem) int {
			return cmp.Or(a.OpenedAt.Compare(b.OpenedAt), cmp.Compare(a.ID, b.ID))
		})
		held[in.Name] = h
	}
	return held, nil
}

// heldFold wraps the catalog_review collector: every open guard item of a held source leaves the inbox, and one
// item per held source takes their place.
func heldFold(inner func(d Deps) Collector) func(d Deps) Collector {
	return func(d Deps) Collector {
		c := inner(d)
		return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
			items, err := c(ctx, project, now)
			if err != nil || d.Catalog == nil {
				return items, err
			}
			infos, err := d.Catalog.Sources(ctx, project)
			if err != nil {
				return nil, err
			}
			held, err := heldSources(ctx, d, project, infos)
			if err != nil {
				return nil, err
			}
			if len(held) == 0 {
				return items, nil
			}
			admin, err := d.Catalog.AdminProject(ctx)
			if err != nil {
				return nil, err
			}
			folded := map[string]bool{}
			for _, h := range held {
				for _, r := range h.open {
					folded[fmt.Sprintf("%s:%d", core.InboxCatalogReview, r.ID)] = true
				}
			}
			out := make([]core.InboxItem, 0, len(items)+len(held))
			for _, it := range items {
				if !folded[it.ID] {
					out = append(out, it)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(held)) {
				out = append(out, heldItem(held[name], project, admin))
			}
			return out, nil
		}
	}
}

// heldItem is a held source's item. Its key holds the time of the source's last good run (0 when none), so a good
// run and a new hold make a new item; it is dated by its oldest guard item that holds the run.
func heldItem(h heldSource, project, admin string) core.InboxItem {
	name := h.info.Name
	var okUnix int64
	if ok := h.info.State.LastOKAt; !ok.IsZero() {
		okUnix = ok.Unix()
	}
	actions := []string{core.InboxActOpen, core.InboxActDismiss}
	if project == admin {
		actions = append([]string{core.InboxActReleaseSource}, actions...)
	}
	return core.InboxItem{ID: fmt.Sprintf("%s:source:%s:%d", core.InboxCatalogReview, name, okUnix), Kind: core.InboxCatalogReview,
		Title: heldTitle(h), Lines: heldLines(h, project, admin), Subject: core.InboxRef{Kind: "source", Name: name},
		Touches: []core.InboxRef{{Kind: "source", Name: name}}, Actions: actions, CreatedAt: h.holds[0].OpenedAt}
}

// heldKind words what the problems that hold a source are about, by the guard that found them.
type heldKind struct {
	guards []string // nil: any guard the rows before it do not name
	words  string
}

// heldKinds are the kinds a title counts, in this order.
var heldKinds = []heldKind{
	{[]string{"shrink", "churn"}, "about the size of the run"},
	{[]string{"price"}, "about prices out of range or moved more than 3x"},
	{[]string{"disagree"}, "about prices another source disagrees with"},
	{nil, "of another kind"},
}

// heldTitle: "The demo source has written nothing since 2026-11-24 because 43 problems hold it: 3 about the size of
// the run and 40 about prices out of range or moved more than 3x." One problem says its own text.
func heldTitle(h heldSource) string {
	label := cmp.Or(catSourceLabels[h.info.Name], "The "+h.info.Name+" source")
	since := "yet"
	if ok := h.info.State.LastOKAt; !ok.IsZero() {
		since = "since " + ok.UTC().Format(time.DateOnly)
	}
	hold := fmt.Sprintf("%d problems hold it", len(h.holds))
	if len(h.holds) == 1 {
		hold = "1 problem holds it"
		if t := strings.TrimSuffix(guardText(guardOf(h.holds[0]).Text), "."); t != "" {
			return fmt.Sprintf("%s has written nothing %s because %s: %s.", label, since, hold, t)
		}
	}
	counts := make([]int, len(heldKinds))
	for _, it := range h.holds {
		g := guardOf(it).Guard
		counts[slices.IndexFunc(heldKinds, func(k heldKind) bool { return k.guards == nil || slices.Contains(k.guards, g) })]++
	}
	var parts []string
	for i, n := range counts {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, heldKinds[i].words))
		}
	}
	return fmt.Sprintf("%s has written nothing %s because %s: %s.", label, since, hold, catJoin(parts))
}

// heldLines are the item's lines: what the guarded run would have written (when it has counts), then what
// releasing does, said to an admin of the catalog admin project or, anywhere else, who can.
func heldLines(h heldSource, project, admin string) []string {
	var lines []string
	if h.run.Counts != nil {
		lines = append(lines, heldRunLine(h.run))
	}
	accepts := "the one open guard item of this source"
	if n := len(h.open); n != 1 {
		accepts = fmt.Sprintf("all %d open guard items of this source", n)
	}
	how := "runs it once without its guards, writes what it reads then, and accepts " + accepts
	if slices.ContainsFunc(h.open, func(it core.ReviewItem) bool { return guardOf(it).Scope == "price" }) {
		how += "; a held price that can no longer be written is closed instead"
	}
	how += "."
	if project == admin {
		return append(lines, "Release "+how)
	}
	return append(lines, fmt.Sprintf("An admin of project %s can release it: that %s", admin, how))
}

// heldRunLine: "Its run 41 would have created 2 models and 12 offers and changed 40 offers, and it left out 5 of the
// models and offers its last good run had." Parts that are 0 are left out.
func heldRunLine(run core.CatalogRun) string {
	c := run.Counts
	var did []string
	if s := heldPair(c["models_created"], c["offers_created"]); s != "" {
		did = append(did, "created "+s)
	}
	if s := heldPair(c["models_changed"], c["offers_changed"]); s != "" {
		did = append(did, "changed "+s)
	}
	line := fmt.Sprintf("Its run %d would have changed nothing", run.ID)
	if len(did) > 0 {
		line = fmt.Sprintf("Its run %d would have %s", run.ID, strings.Join(did, " and "))
	}
	if n := c["missing"]; n > 0 {
		line += fmt.Sprintf(", and it left out %d of the models and offers its last good run had", n)
	}
	return line + "."
}

// heldPair is "2 models and 12 offers", "1 model", "12 offers", or "" for none.
func heldPair(models, offers int) string {
	var parts []string
	if models > 0 {
		parts = append(parts, catPlural(int64(models), "model"))
	}
	if offers > 0 {
		parts = append(parts, catPlural(int64(offers), "offer"))
	}
	return strings.Join(parts, " and ")
}

// releaseSource runs a held source once without its guards and accepts every open guard item of it (a held price once
// its offer has it, else bobr closes its item), through the review queue's accept of a guard item
// (modelcat.AcceptGuard). Only an admin of the catalog admin project may: the item lists the action only there, and
// this checks the caller's role. It writes no registry change, so the applied item has nothing to undo. It runs under
// the inbox's lock: the catalog's inbox steps after this run skip this project and do their work after the next run.
func releaseSource(ctx context.Context, d Deps, it core.InboxItem, in ActInput) (ActDone, error) {
	if d.Catalog == nil {
		return ActDone{}, core.Errorf(core.ErrConflict, "the model catalog does not run on this server")
	}
	source := it.Subject.Name
	admin, err := d.Catalog.AdminProject(ctx)
	if err != nil {
		return ActDone{}, err
	}
	if in.Project != admin || in.ActorRole != core.RoleAdmin {
		return ActDone{}, core.Errorf(core.ErrForbidden, "releasing catalog source %s needs the admin role in project %s", source, admin)
	}
	infos, err := d.Catalog.Sources(ctx, in.Project)
	if err != nil {
		return ActDone{}, err
	}
	held, err := heldSources(ctx, d, in.Project, infos)
	if err != nil {
		return ActDone{}, err
	}
	h, ok := held[source]
	if !ok {
		return ActDone{}, core.Errorf(core.ErrConflict, "catalog source %s is no longer held; read the inbox again", source)
	}
	item := h.holds[0]
	_, _, err = d.Catalog.AcceptGuard(ctx, modelcat.ReviewAction{Project: in.Project, Role: in.ActorRole, ID: item.ID, Actor: in.Actor,
		ActorKind: in.ActorKind, Reason: cmp.Or(in.Reason, "released from the inbox"), OnBehalfOf: in.OnBehalfOf, DryRun: in.DryRun,
		Prober: d.Prober}, item)
	return ActDone{}, err
}
