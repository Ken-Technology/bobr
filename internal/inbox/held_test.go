// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// heldOK is when the demo source last wrote in these tests: a week before catNow.
var heldOK = time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)

const (
	heldShrink = "the source shrank from 4 to 2 models, below 80% of its last good run 6"
	heldPrice  = "offer demo-a/swift-2 price.input would change from 2 to 20: more than 3x"
	heldKept   = "offer demo-a/swift-1: mirror's price differs from the stored one by more than 25% on input (2 against 1); the stored price is kept"
)

// heldEnv is a catEnv whose catalog reads its files from a folder holding demo.yaml (testdata demo-v1), with the
// file source demo, a second project other (demo is the catalog admin project, as the oldest), and the run that holds
// demo: guarded an hour after its last good run, which would have changed 1 offer and left out 2 rows.
func heldEnv(t *testing.T) (*catEnv, core.CatalogRun) {
	t.Helper()
	e := newCatEnv(t)
	ctx := context.Background()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	e.d.Catalog = modelcat.New(modelcat.Options{Store: e.st, Registry: e.reg, Client: outbound.NewClient(false), Clock: catClock{catNow},
		Log: slog.New(slog.DiscardHandler), Config: config.Config{CatalogDir: dir}})
	other := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}
	if _, err := e.st.CreateProject(ctx, "other", other, "hash-other", false); err != nil {
		t.Fatal(err)
	}
	e.put(t, core.KindCatalogSource, "demo", `{"kind":"file","location":"demo.yaml"}`)
	run := heldRun(t, e, "guarded", heldOK.Add(time.Hour), map[string]int{"models": 2, "offers": 4, "offers_changed": 1, "missing": 2})
	heldState(t, e, run.ID, heldOK)
	return e, run
}

// heldRun stores a finished run of demo.
func heldRun(t *testing.T, e *catEnv, status string, at time.Time, counts map[string]int) core.CatalogRun {
	t.Helper()
	run, err := e.st.StartRun(context.Background(), "demo", "", at)
	if err != nil {
		t.Fatal(err)
	}
	run.Status, run.FinishedAt, run.Counts = status, at.Add(time.Minute), counts
	if err := e.st.FinishRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	return run
}

// heldState makes run the last run of demo, with its last good run at ok (zero: none).
func heldState(t *testing.T, e *catEnv, run int64, ok time.Time) {
	t.Helper()
	if err := e.st.PutSourceState(context.Background(), core.SourceState{Name: "demo", LastRun: run, LastOKAt: ok}); err != nil {
		t.Fatal(err)
	}
}

// heldGuard opens a server guard item of source demo, as a run of it would; scope "" writes none.
func heldGuard(t *testing.T, e *catEnv, subject, guard, text, scope string, run int64) core.ReviewItem {
	t.Helper()
	d := map[string]any{"run_id": run, "source": "demo", "guard": guard, "text": text}
	if scope != "" {
		d["scope"] = scope
	}
	raw, _ := json.Marshal(d)
	it, _, err := e.st.AddReview(context.Background(), core.ReviewItem{Kind: "guard", Subject: "demo:" + subject, Details: raw,
		OpenedAt: heldOK.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// heldCollect runs the catalog_review collector, as registered, for project.
func heldCollect(t *testing.T, e *catEnv, project string) []core.InboxItem {
	t.Helper()
	items, err := heldFold(reviewCollector)(e.d)(context.Background(), project, catNow)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// A held source is one item in place of its guard items, with the action that releases it in the catalog admin
// project; a dry run after the guarded run does not end the hold, and a warning item is folded but does not count.
func TestHeldSourceIsOneItem(t *testing.T) {
	e, run := heldEnv(t)
	heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	heldGuard(t, e, "offer:demo-a/swift-2 price.input", "price", heldPrice, "", run.ID)
	heldGuard(t, e, "offer:demo-a/swift-1 disagree", "disagree", heldKept, "", run.ID)
	dry := heldRun(t, e, "dry_run", heldOK.Add(2*time.Hour), nil)
	heldState(t, e, dry.ID, heldOK)

	items := heldCollect(t, e, "demo")
	if len(items) != 1 {
		t.Fatalf("items %v, want the held source alone", catIDs(items))
	}
	got := items[0]
	if !got.CreatedAt.Equal(heldOK.Add(time.Hour)) {
		t.Errorf("created %v, want the oldest guard item's time", got.CreatedAt)
	}
	got.CreatedAt = time.Time{}
	want := core.InboxItem{ID: fmt.Sprintf("catalog_review:source:demo:%d", heldOK.Unix()), Kind: core.InboxCatalogReview,
		Title: "The demo source has written nothing since 2026-11-24 because 2 problems hold it: 1 about the size of the run and " +
			"1 about prices out of range or moved more than 3x.",
		Lines: []string{
			fmt.Sprintf("Its run %d would have changed 1 offer, and it left out 2 of the models and offers its last good run had.", run.ID),
			"Release runs it once without its guards, writes what it reads then, and accepts all 3 open guard items of this source.",
		},
		Subject: core.InboxRef{Kind: "source", Name: "demo"}, Touches: []core.InboxRef{{Kind: "source", Name: "demo"}},
		Actions: []string{core.InboxActReleaseSource, core.InboxActOpen, core.InboxActDismiss}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("held item\n got %+v\nwant %+v", got, want)
	}

	// In another project the item cannot be released there, and says who can.
	other := heldCollect(t, e, "other")
	if len(other) != 1 || !slices.Equal(other[0].Actions, []string{core.InboxActOpen, core.InboxActDismiss}) ||
		other[0].Lines[1] != "An admin of project demo can release it: that runs it once without its guards, writes what it reads then, "+
			"and accepts all 3 open guard items of this source." {
		t.Fatalf("other's items %+v", other)
	}
}

// One problem says its own text; a source that never wrote says "yet"; a run with no counts says nothing of them.
func TestHeldSourceWords(t *testing.T) {
	e, _ := heldEnv(t)
	run := heldRun(t, e, "guarded", heldOK.Add(3*time.Hour), nil)
	heldState(t, e, run.ID, time.Time{})
	heldGuard(t, e, "size", "shrink", heldShrink, "run", run.ID)
	items := heldCollect(t, e, "demo")
	if len(items) != 1 || items[0].ID != "catalog_review:source:demo:0" ||
		items[0].Title != "The demo source has written nothing yet because 1 problem holds it: "+heldShrink+"." ||
		!slices.Equal(items[0].Lines, []string{"Release runs it once without its guards, writes what it reads then, and accepts the one open guard item of this source."}) {
		t.Fatalf("items %+v", items)
	}
}

// A source whose newest run that wrote or was stopped wrote is not held, nor is one whose open guard items are only
// about single prices the run went on without: their guard items stay in the inbox one by one.
func TestHeldSourceEnds(t *testing.T) {
	e, run := heldEnv(t)
	ctx := context.Background()
	size := heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	ok := heldRun(t, e, "ok", heldOK.Add(2*time.Hour), map[string]int{"models": 2, "offers": 4})
	heldState(t, e, ok.ID, heldOK.Add(2*time.Hour))
	if ids := catIDs(heldCollect(t, e, "demo")); !slices.Equal(ids, []string{fmt.Sprintf("catalog_review:%d", size.ID)}) {
		t.Fatalf("after a good run: %v, want the guard item itself", ids)
	}

	if _, err := e.st.ResolveReview(ctx, "", size.ID, "accepted", "ana@example.com", "fine", catNow); err != nil {
		t.Fatal(err)
	}
	again := heldRun(t, e, "guarded", heldOK.Add(3*time.Hour), map[string]int{"models": 2})
	heldState(t, e, again.ID, heldOK.Add(2*time.Hour))
	price := heldGuard(t, e, "offer:demo-a/swift-2 price", "price", heldPrice, "price", again.ID)
	kept := heldGuard(t, e, "offer:demo-a/swift-1 disagree", "disagree", heldKept, "", again.ID)
	ids := catIDs(heldCollect(t, e, "demo"))
	slices.Sort(ids)
	want := []string{fmt.Sprintf("catalog_review:%d", price.ID), fmt.Sprintf("catalog_review:%d", kept.ID)}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("with only single-price items open: %v, want %v", ids, want)
	}
}

// While a source is held its source_failing item leaves the inbox; once it is not, the item shows again.
func TestHeldSourceFoldsItsStaleItem(t *testing.T) {
	e, run := heldEnv(t)
	heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	stale := fmt.Sprintf("source_failing:demo:%d", heldOK.Unix())
	if ids := catIDs(e.collect(t, sourceFailingCollector)); slices.Contains(ids, stale) {
		t.Fatalf("a held source's stale item shows: %v", ids)
	}
	good := heldRun(t, e, "ok", heldOK.Add(2*time.Hour), nil) // the newest run wrote: not held; LastOKAt a week back: stale
	heldState(t, e, good.ID, heldOK)
	if ids := catIDs(e.collect(t, sourceFailingCollector)); !slices.Contains(ids, stale) {
		t.Fatalf("the stale item is missing once the source is not held: %v", ids)
	}
}

// Release runs the source without its guards and accepts every open guard item of it, for an admin of the catalog
// admin project only; a dry run accepts nothing; the applied item has nothing to undo.
func TestReleaseSource(t *testing.T) {
	e, run := heldEnv(t)
	ctx := context.Background()
	size := heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	price := heldGuard(t, e, "offer:demo-a/swift-2 price.input", "price", heldPrice, "", run.ID)
	s := New(e.d)
	in := ActInput{Project: "demo", ID: fmt.Sprintf("catalog_review:source:demo:%d", heldOK.Unix()), Action: core.InboxActReleaseSource,
		Actor: "ana@example.com", ActorKind: "user", ActorRole: core.RoleChange}

	if _, err := s.Act(ctx, in); !errors.Is(err, core.ErrForbidden) ||
		err.Error() != "releasing catalog source demo needs the admin role in project demo" {
		t.Fatalf("an editor: %v", err)
	}
	elsewhere := in
	elsewhere.Project, elsewhere.ActorRole = "other", core.RoleAdmin
	if _, err := s.Act(ctx, elsewhere); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("in project other: %v, want the item not to offer release_source", err)
	}

	in.ActorRole = core.RoleAdmin
	dry := in
	dry.DryRun = true
	if res, err := s.Act(ctx, dry); err != nil || res.Item.State != core.InboxApplied || len(res.Changes) != 0 {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	open, err := e.st.ListReview(ctx, core.ReviewQuery{Project: "demo", Status: "open", Kind: "guard", All: true})
	if err != nil || len(open) != 2 {
		t.Fatalf("after a dry run %d guard items are open (%v), want 2", len(open), err)
	}

	res, err := s.Act(ctx, in)
	if err != nil || res.Item.State != core.InboxApplied || len(res.Item.Actions) != 0 || len(res.Changes) != 0 ||
		res.Item.ResolvedBy != "ana@example.com" {
		t.Fatalf("release: %+v %v", res, err)
	}
	for _, it := range []core.ReviewItem{size, price} {
		got, err := e.d.Catalog.Item(ctx, "demo", it.ID)
		if err != nil || got.Status != "accepted" || got.ResolvedBy != "ana@example.com" {
			t.Errorf("guard item %d: %+v %v, want accepted by ana@example.com", it.ID, got, err)
		}
	}
	if runs, err := e.st.ListRuns(ctx, "demo", "", 0, 1); err != nil || len(runs) != 1 || runs[0].Status != "ok" {
		t.Errorf("the release's run: %+v %v, want it written (ok)", runs, err)
	}
	// The release run's own steps may open other review items; none of them is the held source.
	for _, it := range heldCollect(t, e, "demo") {
		if strings.HasPrefix(it.ID, "catalog_review:source:") || it.ID == fmt.Sprintf("catalog_review:%d", size.ID) {
			t.Errorf("after the release the inbox still has %s", it.ID)
		}
	}
}

// A release whose run fails accepts nothing: it answers 409, the guard items stay open, and the held item stays open
// in the inbox, still offering release_source.
func TestReleaseSourceThatFailsAcceptsNothing(t *testing.T) {
	e, run := heldEnv(t)
	ctx := context.Background()
	size := heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	// The run reads demo.yaml from the catalog's folder: a file that does not parse makes it end failed.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), []byte("version: 1\nmodels:\n  - id: bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.d.Catalog = modelcat.New(modelcat.Options{Store: e.st, Registry: e.reg, Client: outbound.NewClient(false), Clock: catClock{catNow},
		Log: slog.New(slog.DiscardHandler), Config: config.Config{CatalogDir: dir}})
	s := New(e.d)
	id := fmt.Sprintf("catalog_review:source:demo:%d", heldOK.Unix())
	_, err := s.Act(ctx, ActInput{Project: "demo", ID: id, Action: core.InboxActReleaseSource, Actor: "ana@example.com", ActorKind: "user",
		ActorRole: core.RoleAdmin})
	if !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), "ended failed") || !strings.HasSuffix(err.Error(), "; the item stays open") {
		t.Fatalf("a release whose run fails: %v, want a conflict that says the run failed", err)
	}
	if got, err := e.d.Catalog.Item(ctx, "demo", size.ID); err != nil || got.Status != "open" {
		t.Errorf("guard item after a failed release: %+v %v, want open", got, err)
	}
	s.Forget("demo")
	it, err := s.Get(ctx, "demo", id)
	if err != nil || it.State != core.InboxOpen || !slices.Equal(it.Actions, []string{core.InboxActReleaseSource, core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("held item after a failed release: %+v %v, want it open with release_source", it, err)
	}
}

// A failed run and a running one neither start nor end a hold: after the guarded run the source stays held, and
// after a good run a failed one does not hold it again.
func TestHeldSourceFailedAndRunningRuns(t *testing.T) {
	e, run := heldEnv(t)
	ctx := context.Background()
	heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	failed := heldRun(t, e, "failed", heldOK.Add(2*time.Hour), nil)
	heldState(t, e, failed.ID, heldOK)
	if _, err := e.st.StartRun(ctx, "demo", "", heldOK.Add(3*time.Hour)); err != nil { // running: not finished
		t.Fatal(err)
	}
	held := fmt.Sprintf("catalog_review:source:demo:%d", heldOK.Unix())
	if ids := catIDs(heldCollect(t, e, "demo")); !slices.Equal(ids, []string{held}) {
		t.Fatalf("after a failed run and with one running: %v, want the held source alone", ids)
	}

	e2, run2 := heldEnv(t)
	size := heldGuard(t, e2, "size", "shrink", heldShrink, "", run2.ID)
	heldRun(t, e2, "ok", heldOK.Add(2*time.Hour), nil)
	failed2 := heldRun(t, e2, "failed", heldOK.Add(3*time.Hour), nil)
	heldState(t, e2, failed2.ID, heldOK.Add(2*time.Hour))
	if ids := catIDs(heldCollect(t, e2, "demo")); !slices.Equal(ids, []string{fmt.Sprintf("catalog_review:%d", size.ID)}) {
		t.Fatalf("a failed run after a good one: %v, want the guard item itself", ids)
	}
}

// What must not change: while demo is held, a guard item of another source stays its own item, in its own words.
func TestHeldSourceLeavesOtherSourcesItems(t *testing.T) {
	e, run := heldEnv(t)
	ctx := context.Background()
	heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	raw := `{"run_id": 99, "source": "mirror", "guard": "shrink", "text": "the batch is empty: it has no models and no offers"}`
	mirror, _, err := e.st.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: "mirror:size", Details: json.RawMessage(raw), OpenedAt: heldOK})
	if err != nil {
		t.Fatal(err)
	}
	items := heldCollect(t, e, "demo")
	i := slices.IndexFunc(items, func(it core.InboxItem) bool { return it.ID == fmt.Sprintf("catalog_review:%d", mirror.ID) })
	if len(items) != 2 || i < 0 || items[i].Title != "The catalog source mirror needs a check: the batch is empty: it has no models and no offers." ||
		items[i].Lines != nil || !slices.Equal(items[i].Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("items %+v, want the held demo source and mirror's guard item as it was", items)
	}
}

// Apply on many items keeps refusing release_source: its list of actions is unchanged.
func TestActManyRefusesRelease(t *testing.T) {
	e, run := heldEnv(t)
	heldGuard(t, e, "size", "shrink", heldShrink, "", run.ID)
	_, err := New(e.d).ActMany(context.Background(), ActManyInput{Project: "demo", Actor: "ana@example.com", ActorKind: "user",
		ActorRole: core.RoleAdmin, Picks: []ActPick{{ID: fmt.Sprintf("catalog_review:source:demo:%d", heldOK.Unix()), Action: core.InboxActReleaseSource}}})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "action must be one of apply_price, follow_price, add_model, apply_limits" {
		t.Fatalf("act-many with release_source: %v", err)
	}
}

// A release closes a held price it cannot write, never accepting it: the item's line says so beforehand, and each
// closed item says why.
func TestReleaseSourceClosesHeldPricesItCannotWrite(t *testing.T) {
	e, run := heldEnv(t)
	ctx := context.Background()
	size := heldGuard(t, e, "size", "shrink", heldShrink, "run", run.ID)
	other := addHeldPrice(t, e.st, "demo-a/swift-1") // demo.yaml prices swift-1 at 1 / 4, not 10 / 4
	gone := addHeldPrice(t, e.st, "demo-a/swift-h3") // demo.yaml has no swift-h3
	const how = "runs it once without its guards, writes what it reads then, and accepts all 3 open guard items of this source; " +
		"a held price that can no longer be written is closed instead."
	if items := heldCollect(t, e, "demo"); len(items) != 1 || len(items[0].Lines) != 2 || items[0].Lines[1] != "Release "+how {
		t.Fatalf("held item %+v, want its last line %q", items, "Release "+how)
	}
	if items := heldCollect(t, e, "other"); len(items) != 1 || len(items[0].Lines) != 2 ||
		items[0].Lines[1] != "An admin of project demo can release it: that "+how {
		t.Fatalf("held item in project other %+v", items)
	}

	s := New(e.d)
	res, err := s.Act(ctx, ActInput{Project: "demo", ID: fmt.Sprintf("catalog_review:source:demo:%d", heldOK.Unix()),
		Action: core.InboxActReleaseSource, Actor: "ana@example.com", ActorKind: "user", ActorRole: core.RoleAdmin})
	if err != nil || res.Item.State != core.InboxApplied {
		t.Fatalf("release: %+v %v", res, err)
	}
	runs, err := e.st.ListRuns(ctx, "demo", "", 0, 1)
	if err != nil || len(runs) != 1 || runs[0].Status != "ok" {
		t.Fatalf("the release's run: %+v %v", runs, err)
	}
	for id, reason := range map[int64]string{
		other.ID: fmt.Sprintf("run %d of source demo read another price for offer demo-a/swift-1, so its held price was not written", runs[0].ID),
		gone.ID:  fmt.Sprintf("run %d of source demo does not read offer demo-a/swift-h3, so its held price was not written", runs[0].ID),
	} {
		got, err := e.d.Catalog.Item(ctx, "demo", id)
		if err != nil || got.Status != "closed" || got.ResolvedBy != "catalog" || got.Reason != reason {
			t.Errorf("held price item %d: %+v %v, want closed by catalog: %s", id, got, err, reason)
		}
	}
	if got, err := e.d.Catalog.Item(ctx, "demo", size.ID); err != nil || got.Status != "accepted" || got.ResolvedBy != "ana@example.com" {
		t.Errorf("the size item: %+v %v, want accepted by ana@example.com", got, err)
	}
}
