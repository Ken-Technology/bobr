// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// openItem opens one review item at the given time.
func (e *dbEnv) openItem(t *testing.T, project, kind, subject, details string, at time.Time) core.ReviewItem {
	t.Helper()
	it, ok, err := e.st.AddReview(context.Background(), core.ReviewItem{Project: project, Kind: kind, Subject: subject,
		Details: json.RawMessage(details), OpenedAt: at})
	if err != nil || !ok {
		t.Fatalf("AddReview(%s %s): %+v %v %v", kind, subject, it, ok, err)
	}
	return it
}

func TestCheckScope(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	createProject(t, e.st, "other") // newer, so demo stays the catalog admin project
	ctx := context.Background()
	projectItem := core.ReviewItem{ID: 1, Project: "demo", Kind: "unmatched"}
	serverItem := core.ReviewItem{ID: 2, Kind: "guard"}
	for _, role := range []core.Role4Key{core.RoleRead, core.RoleChange, core.RoleAdmin} {
		if err := e.s.CheckScope(ctx, ReviewAction{Project: "demo", Role: role}, projectItem, "accepting"); err != nil {
			t.Errorf("a project item, role %s: %v", role, err)
		}
	}
	for _, c := range []struct {
		act  ReviewAction
		verb string
		want string
	}{
		{ReviewAction{Project: "other", Role: core.RoleAdmin}, "accepting", "accepting a guard needs the admin role in project demo"},
		{ReviewAction{Project: "demo", Role: core.RoleChange}, "rejecting", "rejecting a guard needs the admin role in project demo"},
	} {
		err := e.s.CheckScope(ctx, c.act, serverItem, c.verb)
		if !errors.Is(err, ErrForbidden) || err.Error() != c.want {
			t.Errorf("%+v: %v, want ErrForbidden %q", c.act, err, c.want)
		}
	}
	if err := e.s.CheckScope(ctx, ReviewAction{Project: "demo", Role: core.RoleAdmin}, serverItem, "accepting"); err != nil {
		t.Errorf("admin of the admin project: %v", err)
	}
}

// notices are the project's review.opened notices.
func (e *dbEnv) reviewNotices(t *testing.T, project string) []core.Notice {
	t.Helper()
	n, err := e.st.ListNotices(context.Background(), core.NoticeQuery{Project: project, Type: "review.opened"})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestReviewOpenedOnePerRun(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	createProject(t, e.st, "other")
	ctx := context.Background()

	// A vendors run whose window holds three new unmatched items, and one item from before it.
	e.openItem(t, "demo", "unmatched", "fake-a/old", `{}`, now.Add(-time.Hour))
	for _, id := range []string{"Swift-2", "swift-2-0611", "swift-latest"} {
		e.openItem(t, "demo", "unmatched", "fake-a/"+id, `{}`, now)
	}
	rr := RunResult{Run: core.CatalogRun{ID: 41, Source: "vendors", Project: "demo", StartedAt: now, Status: "ok"}}
	if err := reviewOpened(ctx, e.s, "demo", &rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(rr.Notices) != 1 {
		t.Fatalf("notices %+v, want one", rr.Notices)
	}
	n := rr.Notices[0]
	var data map[string]any
	if err := json.Unmarshal(n.Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"run_id": 41.0, "source": "vendors", "opened": 3.0, "kinds": map[string]any{"unmatched": 3.0}}
	if n.Project != "demo" || n.Type != "review.opened" || n.Subject != "run:41" || !reflect.DeepEqual(data, want) ||
		n.Text != "Run 41 of source vendors opened 3 review items: 3 unmatched.\nSee them: bobr catalog review list" {
		t.Fatalf("notice %+v, data %v", n, data)
	}
	if got := e.reviewNotices(t, "demo"); len(got) != 1 || got[0].ID != n.ID {
		t.Fatalf("stored notices %+v", got)
	}

	// A run that opened none sends none.
	e.clock.Add(time.Minute)
	rr = RunResult{Run: core.CatalogRun{ID: 42, Source: "vendors", Project: "demo", StartedAt: e.clock.Now(), Status: "ok"}}
	if err := reviewOpened(ctx, e.s, "demo", &rr, RunOptions{}); err != nil || len(rr.Notices) != 0 {
		t.Fatalf("a run that opened nothing: %+v %v", rr.Notices, err)
	}

	// A server run: the runner calls the step once per project; the admin project, demo, gets one notice for the
	// server's items and its own, and other, which got none, gets none.
	e.clock.Add(time.Minute)
	started := e.clock.Now()
	e.openItem(t, "", "conflict", "offer:demo-a/swift-2", `{}`, started)
	e.openItem(t, "", "guard", "demo:source:demo", `{}`, started)
	e.openItem(t, "demo", "hold", "family:swift", `{}`, started)
	rr = RunResult{Run: core.CatalogRun{ID: 43, Source: "demo", StartedAt: started, Status: "ok"}}
	for _, p := range []string{"demo", "other"} {
		if err := reviewOpened(ctx, e.s, p, &rr, RunOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(rr.Notices) != 1 || rr.Notices[0].Project != "demo" ||
		rr.Notices[0].Text != "Run 43 of source demo opened 3 review items: 1 conflict, 1 guard, 1 hold.\nSee them: bobr catalog review list" {
		t.Fatalf("server run notices %+v", rr.Notices)
	}
	if got := e.reviewNotices(t, "other"); len(got) != 0 {
		t.Fatalf("other got %+v", got)
	}
}

// TestReviewOpenedForProjectItemsAfterAServerRun: the planner opens items in every project after a server run, and
// each project whose items the run opened gets its own review.opened.
func TestReviewOpenedForProjectItemsAfterAServerRun(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	createProject(t, e.st, "other")
	ctx := context.Background()
	e.openItem(t, "other", "hold", "family:swift", `{}`, now)
	e.openItem(t, "other", "probe", "family:swift:acme/swift-3", `{}`, now)
	rr := RunResult{Run: core.CatalogRun{ID: 7, Source: "demo", StartedAt: now, Status: "ok"}}
	for _, p := range []string{"demo", "other"} {
		if err := reviewOpened(ctx, e.s, p, &rr, RunOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	got := e.reviewNotices(t, "other")
	if len(got) != 1 || got[0].Subject != "run:7" ||
		got[0].Text != "Run 7 of source demo opened 2 review items: 1 hold, 1 probe.\nSee them: bobr catalog review list" {
		t.Fatalf("other's notices %+v, want one for its two items", got)
	}
	if got := e.reviewNotices(t, "demo"); len(got) != 0 {
		t.Errorf("demo's notices %+v, want none: the run opened nothing there", got)
	}
}

// TestReviewOpenedCountsPast500: the count is not ListReview's page of 500.
func TestReviewOpenedCountsPast500(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	for i := range 501 {
		if _, ok, err := e.st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: fmt.Sprintf("fake-a/m-%d", i),
			Details: json.RawMessage(`{}`), OpenedAt: now}); err != nil || !ok {
			t.Fatalf("AddReview %d: %v %v", i, ok, err)
		}
	}
	rr := RunResult{Run: core.CatalogRun{ID: 9, Source: "vendors", Project: "demo", StartedAt: now, Status: "ok"}}
	if err := reviewOpened(ctx, e.s, "demo", &rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(rr.Notices) != 1 || !strings.HasPrefix(rr.Notices[0].Text, "Run 9 of source vendors opened 501 review items: 501 unmatched.") {
		t.Fatalf("notices %+v, want one counting 501 items", rr.Notices)
	}
}

// cancelAfterRunStore cancels the caller's context once a run's source state is written: the caller has gone
// while the run ends.
type cancelAfterRunStore struct {
	core.Store
	cancel context.CancelFunc
}

func (c cancelAfterRunStore) PutSourceState(ctx context.Context, st core.SourceState) error {
	err := c.Store.PutSourceState(ctx, st)
	c.cancel()
	return err
}

// TestAcceptGuardAfterTheCallerHasGone: the run is written, so the items it accepts are written too.
func TestAcceptGuardAfterTheCallerHasGone(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	item := e.openItem(t, "", "guard", "demo:source:demo", `{"run_id": 1, "source": "demo", "guard": "churn"}`, now)
	e.s.store = cancelAfterRunStore{Store: e.st, cancel: cancel}
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: item.ID, Actor: "admin", ActorKind: "key", Reason: "the churn is real"}
	run, it, err := e.s.AcceptGuard(ctx, act, item)
	if err != nil || run.Status != "ok" || it.Status != "accepted" {
		t.Fatalf("accept: %+v %+v %v, want the run ok and the item accepted", run, it, err)
	}
	if ctx.Err() == nil {
		t.Fatal("the caller's context was not canceled: the test proves nothing")
	}
}

// Accepting a guard item accepts every open guard item of its source, however many newer guard items of other
// sources are open: more than the 500 a list without All reads. The other sources' items stay open.
func TestAcceptGuardAcceptsEveryOpenItemOfItsSource(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	details := `{"run_id": 1, "source": "demo", "guard": "shrink", "text": "the batch is empty: it has no models and no offers"}`
	oldest := e.openItem(t, "", "guard", "demo:size", details, now)
	for i := range 500 {
		e.openItem(t, "", "guard", fmt.Sprintf("mirror:offer:demo-a/m-%d price.input", i), `{"run_id": 2, "source": "mirror", "guard": "price"}`, now)
	}
	newest := e.openItem(t, "", "guard", "demo:offer:demo-a/swift-2 price.input", details, now)
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: newest.ID, Actor: "admin", ActorKind: "key", Reason: "the file is right"}
	if run, it, err := e.s.AcceptGuard(ctx, act, newest); err != nil || run.Status != "ok" || it.Status != "accepted" {
		t.Fatalf("accept: %+v %+v %v", run, it, err)
	}
	if got, err := e.s.Item(ctx, "demo", oldest.ID); err != nil || got.Status != "accepted" || got.ResolvedBy != "admin" {
		t.Errorf("the oldest guard item of demo, 501 items back: %+v %v, want accepted by admin", got, err)
	}
	if n := e.count(t, "review_items", "status = 'open'"); n != 500 {
		t.Errorf("%d items are open, want mirror's 500", n)
	}
}

func TestAcceptGuard(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	if _, err := e.s.Run(ctx, "demo", "", RunOptions{}); err != nil {
		t.Fatal(err)
	}
	details := `{"run_id": 1, "source": "demo", "guard": "price", "text": "a price fell by 90%"}`
	first := e.openItem(t, "", "guard", "demo:offer:demo-a/swift-2", details, now)
	second := e.openItem(t, "", "guard", "demo:source:demo", details, now)
	otherSource := e.openItem(t, "", "guard", "mirror:source:mirror", `{"source": "mirror"}`, now)
	act := ReviewAction{Project: "demo", Role: core.RoleAdmin, ID: first.ID, Actor: "admin", ActorKind: "key", Reason: "the price is right"}

	unlock, ok, err := e.st.TryLock(ctx, "catalog.source:demo")
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	_, _, err = e.s.AcceptGuard(ctx, act, first)
	unlock()
	if !errors.Is(err, core.ErrConflict) || err.Error() != "source demo is running; try again when its run ends" {
		t.Fatalf("while the source runs: %v", err)
	}

	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), []byte("version: 1\nmodels:\n  - id: bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(time.Minute)
	run, _, err := e.s.AcceptGuard(ctx, act, first)
	if want := fmt.Sprintf("run %d of source demo ended failed: ", run.ID); !errors.Is(err, core.ErrConflict) || run.ID == 0 ||
		len(err.Error()) < len(want) || err.Error()[:len(want)] != want {
		t.Fatalf("a failed run: %v, want %q...", err, want)
	}
	if it, _ := e.s.Item(ctx, "demo", first.ID); it.Status != "open" {
		t.Fatalf("after a failed run the item is %s", it.Status)
	}

	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), demoFile(t, "demo-v2.yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(time.Minute)
	dry := act
	dry.DryRun = true
	run, it, err := e.s.AcceptGuard(ctx, dry, first)
	if err != nil || run.Status != "dry_run" || it.Status != "accepted" {
		t.Fatalf("dry run: %+v %+v %v", run, it, err)
	}
	if n := e.count(t, "review_items", "status = 'open'"); n != 3 {
		t.Fatalf("a dry run left %d items open, want 3", n)
	}

	e.clock.Add(time.Minute)
	run, it, err = e.s.AcceptGuard(ctx, act, first)
	if err != nil || run.Status != "ok" || run.Source != "demo" || it.ID != first.ID || it.Status != "accepted" ||
		it.ResolvedBy != "admin" || it.Reason != "the price is right" {
		t.Fatalf("accept: %+v %+v %v", run, it, err)
	}
	for id, want := range map[int64]string{second.ID: "accepted", otherSource.ID: "open"} {
		if got, err := e.s.Item(ctx, "demo", id); err != nil || got.Status != want {
			t.Errorf("item %d: %+v %v, want %s", id, got, err, want)
		}
	}
	if _, err := e.s.Item(ctx, "demo", 999999); !errors.Is(err, core.ErrNotFound) || err.Error() != "review item 999999 does not exist" {
		t.Errorf("Item of no item: %v", err)
	}
}
