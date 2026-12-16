// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// The kinds the model catalog feeds: a model in use that retires, an id a vendor no longer serves, a catalog source or
// a vendor's model list that keeps failing, and a vendor that bills off its list price. Each is read from the
// catalog's own tables on every list and never stored here.

func init() {
	addCollector(core.InboxRetiring, retiringCollector)
	addCollector(core.InboxGone, goneCollector)
	addCollector(core.InboxSourceFailing, sourceFailingCollector)
	addCollector(core.InboxPriceDrift, priceDriftCollector)
}

const (
	catRetiringDays = 90                  // a retirement shows this many days ahead
	catDriftDays    = 7                   // the window price drift reads, as the catalog's drift pass does
	catDriftSeen    = 30 * 24 * time.Hour // how far back a drift item looks for the notice that dates it
	catErrorRunes   = 120                 // the characters of a source's last error a title keeps

	// From internal/modelcat: staleFailures and staleAfter (schedule.go:21-22) and defaultEvery (admin.go:40). This
	// package cannot call modelcat's unexported isStale (schedule.go:54); catStale is its rule.
	catStaleFailures = 3
	catStaleAfter    = 24 * time.Hour
	catDefaultEvery  = 21600 // seconds
)

// retiringCollector answers each model that retires within 90 days, or retired already, and that something in the
// registry names. Retirements always show: no rule turns them off.
func retiringCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		if d.Catalog == nil {
			return nil, nil
		}
		r, err := d.Catalog.Retiring(ctx, project, catRetiringDays)
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for _, m := range r.Models {
			if len(m.NamedBy) == 0 {
				continue
			}
			touches := make([]core.InboxRef, len(m.NamedBy))
			for i, ref := range m.NamedBy {
				touches[i] = core.InboxRef{Kind: ref.Kind, Name: ref.Name}
			}
			it := core.InboxItem{ID: "retiring:" + m.Model + ":" + m.RetiresAt, Kind: core.InboxRetiring,
				Title: catRetiringTitle(m), Subject: core.InboxRef{Kind: "model", Name: m.Model}, Touches: touches,
				Actions: []string{core.InboxActReviewSwitch, core.InboxActDismiss}, Model: m.Model, Due: m.RetiresAt,
				CreatedAt: catRetiringSince(m.RetiresAt, now)}
			if m.Successor != nil {
				it.NewModel = m.Successor.Model
			}
			out = append(out, it)
		}
		return out, nil
	}
}

// catRetiringTitle says when the model retires and, when known, what the catalog says it moves to. The days come
// from the catalog's own clock, as its date does.
func catRetiringTitle(m modelcat.RetiringModel) string {
	var s string
	switch {
	case m.DaysLeft > 0:
		s = fmt.Sprintf("%s retires on %s, in %s.", m.Model, m.RetiresAt, catPlural(int64(m.DaysLeft), "day"))
	case m.DaysLeft == 0:
		s = fmt.Sprintf("%s retires today, %s.", m.Model, m.RetiresAt)
	default:
		s = fmt.Sprintf("%s retired on %s, %s ago.", m.Model, m.RetiresAt, catPlural(int64(-m.DaysLeft), "day"))
	}
	if succ := m.Successor; succ != nil {
		name := cmp.Or(succ.Model, succ.Identity)
		if succ.Rule == "named" {
			s += fmt.Sprintf(" The catalog names %s as its successor.", name)
		} else {
			s += fmt.Sprintf(" The newest version its vendors serve is %s.", name)
		}
	}
	return s
}

// catRetiringSince is when the retirement came into the 90-day window, never after now.
func catRetiringSince(retiresAt string, now time.Time) time.Time {
	at, err := time.Parse(time.DateOnly, retiresAt)
	if err != nil {
		return now
	}
	if start := at.AddDate(0, 0, -catRetiringDays); start.Before(now) {
		return start
	}
	return now
}

// goneCollector answers each id a vendor no longer serves that a registry model's route sends to. It needs no
// catalog source: the listings are the project's own.
func goneCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		if d.Registry == nil {
			return nil, nil
		}
		snap, err := d.Registry.Snapshot(project)
		if err != nil {
			return nil, err
		}
		routed := routedModels(snap)
		if len(routed) == 0 {
			return nil, nil
		}
		listings, err := d.Store.ListListings(ctx, project, "")
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for _, l := range listings {
			models := routed[[2]string{l.Vendor, l.VendorModel}]
			if l.GoneSince.IsZero() || len(models) == 0 {
				continue
			}
			slices.Sort(models)
			touches := make([]core.InboxRef, len(models))
			for i, m := range models {
				touches[i] = core.InboxRef{Kind: "model", Name: m}
			}
			out = append(out, core.InboxItem{ID: fmt.Sprintf("gone:%s/%s:%d", l.Vendor, l.VendorModel, l.GoneSince.Unix()),
				Kind: core.InboxGone, Title: catGoneTitle(l, models), Subject: core.InboxRef{Kind: "model", Name: models[0]},
				Touches: touches, Actions: []string{core.InboxActReviewSwitch, core.InboxActDismiss}, Vendor: l.Vendor,
				Model: models[0], VendorModel: l.VendorModel, CreatedAt: l.GoneSince})
		}
		return out, nil
	}
}

// routedModels maps each vendor and vendor model id a route entry of snap sends to (core.RouteVendor.SentID, as a
// call sends it) to the models whose route sends it, in no order.
func routedModels(snap *core.Snapshot) map[[2]string][]string {
	routed := map[[2]string][]string{}
	for name, m := range snap.Models {
		for _, tier := range m.Route {
			for _, rv := range tier.Vendors {
				k := [2]string{rv.Vendor, rv.SentID(name)}
				if !slices.Contains(routed[k], name) {
					routed[k] = append(routed[k], name)
				}
			}
		}
	}
	return routed
}

// catGoneTitle: "fake-a no longer lists small-1-v, which the model small-1 routes to." A ledger mark says the vendor
// answered that it does not serve the id.
func catGoneTitle(l core.Listing, models []string) string {
	what := fmt.Sprintf("%s no longer lists %s", l.Vendor, l.VendorModel)
	if l.GoneReason == "ledger" {
		what = fmt.Sprintf("%s answers that it no longer serves %s", l.Vendor, l.VendorModel)
	}
	if len(models) == 1 {
		return fmt.Sprintf("%s, which the model %s routes to.", what, models[0])
	}
	return fmt.Sprintf("%s, which the models %s route to.", what, catJoin(models))
}

// sourceFailingCollector answers each catalog source this project sees that runs and is stale, and, while the
// vendors source runs, each vendor it lists whose own model list is stale.
func sourceFailingCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		if d.Catalog == nil {
			return nil, nil
		}
		infos, err := d.Catalog.Sources(ctx, project)
		if err != nil {
			return nil, err
		}
		held, err := heldSources(ctx, d, project, infos) // a held source's stale notice is part of its held item
		if err != nil {
			return nil, err
		}
		var out []core.InboxItem
		for _, in := range infos {
			// As the fetch round's candidates (internal/modelcat/schedule.go:65): a source that does not run is left out.
			if !in.Enabled || in.Skipped != "" || in.Name == "seed" || (!in.BuiltIn && in.Kind != "file") {
				continue
			}
			every := time.Duration(cmp.Or(max(in.EverySeconds, 0), catDefaultEvery)) * time.Second
			if _, isHeld := held[in.Name]; !isHeld && catStale(in.State, now, every) {
				since, err := catFailingSince(ctx, d.Store, in.Name, project, in.State, now)
				if err != nil {
					return nil, err
				}
				out = append(out, catSourceItem("source", in.Name, in.Name, in.State, since))
			}
			if in.Kind != "vendors" {
				continue
			}
			vendors, err := catVendorLists(ctx, d, project, in.Name, now, every)
			if err != nil {
				return nil, err
			}
			out = append(out, vendors...)
		}
		return out, nil
	}
}

// catVendorLists answers the items of the vendors of project whose own list is stale, by name. A vendor the vendors
// source does not list (modelcat.ListsVendor: its list is off, or no lister serves its adapter) or that is gone is
// left out, so its open item goes from the next read on: its old state stays as it was, and nothing would clear it.
// source is the vendors source's name, whose runs date a list that never worked (catFailingSince).
func catVendorLists(ctx context.Context, d Deps, project, source string, now time.Time, every time.Duration) ([]core.InboxItem, error) {
	if d.Registry == nil {
		return nil, nil
	}
	snap, err := d.Registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	var out []core.InboxItem
	for _, vendor := range slices.Sorted(maps.Keys(snap.Vendors)) {
		if !modelcat.ListsVendor(snap.Vendors[vendor]) {
			continue
		}
		st, err := d.Store.GetSourceState(ctx, modelcat.VendorStateName(project, vendor))
		if err != nil {
			return nil, err
		}
		if catStale(st, now, every) {
			since, err := catFailingSince(ctx, d.Store, source, project, st, now)
			if err != nil {
				return nil, err
			}
			out = append(out, catSourceItem("vendor", vendor, "vendors/"+vendor, st, since))
		}
	}
	return out, nil
}

// catStale is internal/modelcat's isStale (schedule.go:54).
func catStale(st core.SourceState, now time.Time, every time.Duration) bool {
	return st.Failures >= catStaleFailures || (!st.LastOKAt.IsZero() && now.Sub(st.LastOKAt) >= max(catStaleAfter, 2*every))
}

// catFailingRuns is the most runs catFailingSince reads back.
const catFailingRuns = 200

// catFailingSince dates the item of a source or vendor list that never had a good run: the start of the oldest of
// its source's newest st.Failures runs that finished (one run of the vendors source reads each vendor's list once),
// at most catFailingRuns back. now when it had a good run (catSourceItem dates it by that run), has no failure, or
// no run is found.
func catFailingSince(ctx context.Context, store core.Store, source, project string, st core.SourceState, now time.Time) (time.Time, error) {
	if !st.LastOKAt.IsZero() || st.Failures < 1 {
		return now, nil
	}
	runs, err := store.ListRuns(ctx, source, project, 0, catFailingRuns)
	if err != nil {
		return time.Time{}, err
	}
	at, n := now, 0
	for _, r := range runs {
		if r.Status == "running" || r.Status == "dry_run" {
			continue
		}
		at, n = r.StartedAt, n+1
		if n == st.Failures {
			break
		}
	}
	return at, nil
}

// catSourceItem is the item of one stale source (kind "source") or vendor list (kind "vendor"); keyName is the
// <source> part of its key. The episode is the last good run: a good run, then failures again, is a new item. It is
// dated by that run; since dates an item with no good run (catFailingSince).
func catSourceItem(kind, name, keyName string, st core.SourceState, since time.Time) core.InboxItem {
	var okUnix int64
	created := since
	if !st.LastOKAt.IsZero() {
		okUnix, created = st.LastOKAt.Unix(), st.LastOKAt
	}
	it := core.InboxItem{ID: fmt.Sprintf("source_failing:%s:%d", keyName, okUnix), Kind: core.InboxSourceFailing,
		Title: catSourceTitle(kind, name, st), Subject: core.InboxRef{Kind: kind, Name: name},
		Touches: []core.InboxRef{{Kind: kind, Name: name}}, Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: created}
	if kind == "vendor" {
		it.Vendor = name
	}
	return it
}

// catSourceTitle: "The models.dev catalog has failed 3 times in a row since its last good run on 2026-11-20: <error>."
// A built-in source goes by its label (catSourceLabels), any other by its name.
func catSourceTitle(kind, name string, st core.SourceState) string {
	what, good := cmp.Or(catSourceLabels[name], "The "+name+" source"), "good run"
	if kind == "vendor" {
		what, good = "Listing "+name+"'s models", "good list"
	}
	last := catErrorText(catErrorWords(st.LastError, kind == "vendor" || name == "vendors"))
	switch {
	case st.Failures >= catStaleFailures && !st.LastOKAt.IsZero():
		return catSentence(fmt.Sprintf("%s has failed %d times in a row since its last %s on %s%s", what, st.Failures, good,
			st.LastOKAt.UTC().Format(time.DateOnly), last))
	case st.Failures >= catStaleFailures:
		return catSentence(fmt.Sprintf("%s has failed %d times in a row and never worked%s", what, st.Failures, last))
	}
	return catSentence(fmt.Sprintf("%s has had no %s since %s%s", what, good, st.LastOKAt.UTC().Format("2006-01-02 15:04 UTC"), last))
}

// catErrorText is ": " and a source's last error on one line, cut to 120 characters with "..." and without a closing
// period; "" when there is none.
func catErrorText(e string) string {
	e = strings.TrimRight(strings.Join(strings.Fields(e), " "), ".")
	if e == "" {
		return ""
	}
	if r := []rune(e); len(r) > catErrorRunes {
		e = strings.TrimRight(string(r[:catErrorRunes]), " .") + "..." // a cut after a period ends in "...", not "...."
	}
	return ": " + e
}

// catSourceLabels name the built-in sources as Settings > Upstream changes does (web/src/screens/upstream/sources.ts,
// KINDS). A source item is a built-in source, whose name is its kind, or a file source.
var catSourceLabels = map[string]string{
	"modelsdev": "The models.dev catalog", "litellm": "The LiteLLM catalog", "openrouter": "The OpenRouter catalog",
	"vercel": "The Vercel AI Gateway catalog", "vendors": "The check of your vendors' lists",
}

// catHTTPAnswer is how bobr keeps a fetch that answered other than 200 (internal/modelcat/fetch.go, statusError).
var catHTTPAnswer = regexp.MustCompile(`GET \S+: HTTP (\d{3})`)

// catErrorWords is e with each HTTP answer in words: 401 and 403 are "the key was refused (HTTP 401)" for a vendor's
// list (key), else "access was refused (HTTP 401)"; any other code is "could not be read (HTTP 503)". Other text
// stays as written. The web says the same (errorWords in web/src/screens/upstream/sources.ts).
func catErrorWords(e string, key bool) string {
	return catHTTPAnswer.ReplaceAllStringFunc(e, func(m string) string {
		code := m[len(m)-3:]
		switch {
		case (code == "401" || code == "403") && key:
			return "the key was refused (HTTP " + code + ")"
		case code == "401" || code == "403":
			return "access was refused (HTTP " + code + ")"
		}
		return "could not be read (HTTP " + code + ")"
	})
}

// catSentence ends s with a period, unless it ends with "...".
func catSentence(s string) string {
	if strings.HasSuffix(s, "...") {
		return s
	}
	return s + "."
}

// catDriftSince answers, by "<vendor>/<model>:<version>", the time of the oldest price.drift notice of the 30 days
// before now about that vendor, model and version: when the drift pass first told a person. It reads one page of
// the newest 500 such notices; the pass sends at most one per vendor and model a week.
func catDriftSince(ctx context.Context, st core.Store, project string, now time.Time) (map[string]time.Time, error) {
	notices, err := st.ListNotices(ctx, core.NoticeQuery{Project: project, Type: "price.drift", Since: now.Add(-catDriftSeen), Limit: 500})
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for _, n := range notices {
		var d struct {
			Vendor       string `json:"vendor"`
			Model        string `json:"model"`
			ModelVersion int64  `json:"model_version"`
		}
		if json.Unmarshal(n.Data, &d) != nil {
			continue
		}
		key := fmt.Sprintf("%s/%s:%d", d.Vendor, d.Model, d.ModelVersion)
		if at, ok := out[key]; !ok || n.CreatedAt.Before(at) {
			out[key] = n.CreatedAt
		}
	}
	return out, nil
}

// priceDriftCollector answers, per vendor and model, the newest model version whose reported cost drifts from its list
// price over the last 7 days, as the catalog's drift pass sends one notice (internal/modelcat/drift.go:177). Each item
// is dated by the first price.drift notice about it in the last 30 days, else by the start of the 7-day window, so it
// keeps its place in the list instead of reading as new on every pass.
func priceDriftCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		if d.Catalog == nil {
			return nil, nil
		}
		rep, err := d.Catalog.Drift(ctx, project, catDriftDays)
		if err != nil {
			return nil, err
		}
		since, err := catDriftSince(ctx, d.Store, project, now)
		if err != nil {
			return nil, err
		}
		newest := map[[2]string]modelcat.DriftRow{}
		var keys [][2]string
		for _, r := range rep.Rows {
			if !r.Drifting {
				continue
			}
			k := [2]string{r.Vendor, r.Model}
			old, ok := newest[k]
			if !ok {
				keys = append(keys, k)
			}
			if !ok || r.ModelVersion > old.ModelVersion {
				newest[k] = r
			}
		}
		var out []core.InboxItem
		for _, k := range keys {
			r := newest[k]
			key := fmt.Sprintf("%s/%s:%d", r.Vendor, r.Model, r.ModelVersion)
			at, ok := since[key]
			if !ok {
				at = now.Add(-catDriftDays * 24 * time.Hour) // no notice yet: the start of the window the drift is read over
			}
			out = append(out, core.InboxItem{ID: "price_drift:" + key,
				Kind: core.InboxPriceDrift, Title: catDriftTitle(r, rep.Days), Subject: core.InboxRef{Kind: "model", Name: r.Model},
				Touches: []core.InboxRef{{Kind: "model", Name: r.Model}}, Actions: []string{core.InboxActOpen, core.InboxActDismiss},
				Vendor: r.Vendor, Model: r.Model, CreatedAt: at})
		}
		return out, nil
	}
}

// catDriftTitle: "fake-a charged 18% more than its list price for small-1 over 7 days (240 calls)."
func catDriftTitle(r modelcat.DriftRow, days int) string {
	more := "more"
	if r.Ratio < 1 {
		more = "less"
	}
	return fmt.Sprintf("%s charged %.0f%% %s than its list price for %s over %s (%s).", r.Vendor, math.Round(math.Abs(r.Ratio-1)*100),
		more, r.Model, catPlural(int64(days), "day"), catPlural(r.Calls, "call"))
}

// catPlural is "1 day" or "31 days".
func catPlural(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// catJoin is "a", "a and b" or "a, b and c".
func catJoin(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
