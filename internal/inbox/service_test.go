// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func itemIDs(items []core.InboxItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func TestService(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})

	runs := 0
	episode := "alert:slow:all:100"
	s.Register(core.InboxAlert, func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		runs++
		return []core.InboxItem{{ID: episode, Title: "Alert slow is firing.", Subject: core.InboxRef{Kind: "alert", Name: "slow"},
			Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: now.Add(-time.Hour)}}, nil
	})
	s.Register(core.InboxBudget, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		return nil, errors.New("the ledger is away")
	})
	price := core.InboxItem{ID: "price_change:small-1:fake-a:0123456789ab", Kind: core.InboxPriceChange,
		Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Actions: []string{core.InboxActApplyPrice, core.InboxActDismiss}, CreatedAt: clk.Now().Add(-2 * time.Hour)}
	if _, _, err := st.AddInboxItem(ctx, "demo", price); err != nil {
		t.Fatal(err)
	}

	// Stored and derived items in one list, newest first; the derived item gets its kind, group and open state.
	page, err := s.List(ctx, "demo", ListQuery{})
	if err != nil || !slices.Equal(itemIDs(page.Items), []string{episode, price.ID}) {
		t.Fatalf("list: %v %v", itemIDs(page.Items), err)
	}
	if it := page.Items[0]; it.Kind != core.InboxAlert || it.Group != core.InboxGroupQuality || it.State != core.InboxOpen || !it.UpdatedAt.Equal(it.CreatedAt) {
		t.Fatalf("derived item: %+v", it)
	}
	if c := page.Counts; c.Open != 2 || c.ByKind[core.InboxAlert] != 1 || c.ByGroup[core.InboxGroupModels] != 1 || c.Dismissed != 0 {
		t.Fatalf("counts: %+v", c)
	}
	if !slices.Contains(page.Unavailable, core.InboxBudget) || slices.Contains(page.Unavailable, core.InboxAlert) {
		t.Fatalf("unavailable: %v", page.Unavailable)
	}

	// The collectors' answer is kept 20 seconds per project; Forget drops it.
	_, _ = s.List(ctx, "demo", ListQuery{})
	if runs != 1 {
		t.Fatalf("cached: %d runs", runs)
	}
	clk.add(21 * time.Second)
	_, _ = s.List(ctx, "demo", ListQuery{})
	s.Forget("demo")
	_, _ = s.List(ctx, "demo", ListQuery{})
	if runs != 3 {
		t.Fatalf("expired and forgotten: %d runs", runs)
	}

	// Pages: one item, then the next with the cursor; a bad cursor is invalid.
	first, _ := s.List(ctx, "demo", ListQuery{Limit: 1})
	if len(first.Items) != 1 || first.NextCursor == "" {
		t.Fatalf("page 1: %+v", first)
	}
	second, _ := s.List(ctx, "demo", ListQuery{Limit: 1, Cursor: first.NextCursor})
	if !slices.Equal(itemIDs(second.Items), []string{price.ID}) || second.NextCursor != "" {
		t.Fatalf("page 2: %+v", second)
	}
	if _, err := s.List(ctx, "demo", ListQuery{Cursor: "%%%"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("bad cursor: %v", err)
	}
	if _, err := s.List(ctx, "demo", ListQuery{State: "gone"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("bad state: %v", err)
	}

	// All or none: one unknown id dismisses nothing.
	if _, err := s.Dismiss(ctx, "demo", []string{price.ID, "eval_gate:nope"}, false, "ana@example.com"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
	if got, _ := s.Get(ctx, "demo", price.ID); got.State != core.InboxOpen {
		t.Fatalf("all or none: %+v", got)
	}

	// Dismiss a stored and a derived item: both leave the open list and count as dismissed.
	got, err := s.Dismiss(ctx, "demo", []string{price.ID, episode}, false, "ana@example.com")
	if err != nil || len(got) != 2 || got[0].State != core.InboxDismissed || got[1].State != core.InboxDismissed || got[1].ResolvedBy != "ana@example.com" {
		t.Fatalf("dismiss: %+v %v", got, err)
	}
	// Both are dated at the dismissal; the frozen copy keeps the episode's own created_at.
	if !got[0].UpdatedAt.Equal(clk.Now()) || !got[1].UpdatedAt.Equal(clk.Now()) || !got[1].CreatedAt.Equal(clk.Now().Add(-time.Hour)) {
		t.Fatalf("dismissal dates: %+v", got)
	}
	page, _ = s.List(ctx, "demo", ListQuery{})
	if len(page.Items) != 0 || page.Counts.Open != 0 || page.Counts.Dismissed != 2 {
		t.Fatalf("after dismiss: %v %+v", itemIDs(page.Items), page.Counts)
	}
	if dismissed, _ := s.List(ctx, "demo", ListQuery{State: core.InboxDismissed}); len(dismissed.Items) != 2 || len(dismissed.Items[0].Actions) != 0 {
		t.Fatalf("dismissed list: %+v", dismissed.Items)
	}
	if recent, _ := s.List(ctx, "demo", ListQuery{State: core.InboxDismissed, Since: clk.Now().Add(-time.Minute)}); len(recent.Items) != 2 {
		t.Fatalf("dismissed in the last minute: %v", itemIDs(recent.Items)) // the episode started an hour ago
	}
	// Dismissing again is a conflict.
	if _, err := s.Dismiss(ctx, "demo", []string{price.ID}, false, "ana@example.com"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("dismiss twice: %v", err)
	}

	// The same episode stays hidden; a new episode has a new key and shows.
	s.Forget("demo")
	if page, _ = s.List(ctx, "demo", ListQuery{}); len(page.Items) != 0 {
		t.Fatalf("same episode: %v", itemIDs(page.Items))
	}
	episode = "alert:slow:all:200"
	s.Forget("demo")
	if page, _ = s.List(ctx, "demo", ListQuery{}); !slices.Equal(itemIDs(page.Items), []string{episode}) {
		t.Fatalf("new episode: %v", itemIDs(page.Items))
	}

	// Undo: the stored kind opens again; the derived copy is deleted.
	got, err = s.Dismiss(ctx, "demo", []string{price.ID, "alert:slow:all:100"}, true, "ana@example.com")
	if err != nil || got[0].State != core.InboxOpen || got[1].State != core.InboxOpen || got[0].ResolvedBy != "" ||
		got[1].ResolvedBy != "" || !got[1].UpdatedAt.Equal(got[1].CreatedAt) || len(got[1].Actions) != 2 {
		t.Fatalf("undo: %+v %v", got, err)
	}
	if rows, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Keys: []string{"alert:slow:all:100"}}); len(rows) != 0 {
		t.Fatalf("the derived copy stays: %+v", rows)
	}
	if page, _ = s.List(ctx, "demo", ListQuery{}); !slices.Equal(itemIDs(page.Items), []string{price.ID, episode}) {
		t.Fatalf("after undo: %v", itemIDs(page.Items)) // the undo updated the price item now: it is the newest
	}
	// Undo of an open item is a conflict.
	if _, err := s.Dismiss(ctx, "demo", []string{price.ID}, true, "ana@example.com"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("undo open: %v", err)
	}

	// Filters: kind and since.
	if page, _ = s.List(ctx, "demo", ListQuery{Kinds: []string{core.InboxPriceChange}}); !slices.Equal(itemIDs(page.Items), []string{price.ID}) {
		t.Fatalf("kind: %v", itemIDs(page.Items))
	}
	if page, _ = s.List(ctx, "demo", ListQuery{Since: clk.Now().Add(-30 * time.Minute)}); !slices.Equal(itemIDs(page.Items), []string{price.ID}) {
		t.Fatalf("since: %v", itemIDs(page.Items)) // the episode was created an hour ago; the price item was updated now
	}
}

// A list hides every derived item whose key has a stored row, even when more of them have one than one store read
// answers.
func TestListHidesManyDismissed(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	items := make([]core.InboxItem, 0, storedCap+1)
	for i := range storedCap + 1 {
		it := core.InboxItem{ID: fmt.Sprintf("alert:slow:all:%d", i), Kind: core.InboxAlert, Title: "Alert slow is firing.",
			CreatedAt: clk.Now().Add(-time.Duration(i) * time.Minute)}
		items = append(items, it)
		it.State = core.InboxDismissed
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	s.Register(core.InboxAlert, func(context.Context, string, time.Time) ([]core.InboxItem, error) { return items, nil })

	page, err := s.List(ctx, "demo", ListQuery{})
	if err != nil || len(page.Items) != 0 || page.Counts.Open != 0 || page.Counts.Dismissed != storedCap+1 {
		t.Fatalf("list: %v %+v %v", itemIDs(page.Items), page.Counts, err)
	}
}

// A list whose stored read reached storedCap says so; one kind that has fewer does not.
func TestListSaysWhenCut(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	for i := range storedCap {
		it := core.InboxItem{ID: fmt.Sprintf("price_change:small-1:fake-a:%012d", i), Kind: core.InboxPriceChange,
			Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
			CreatedAt: clk.Now().Add(-time.Duration(i+1) * time.Minute)}
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	limits := core.InboxItem{ID: "limits_change:large-1:0123456789ab", Kind: core.InboxLimitsChange,
		Title: "The catalog raised large-1's max output.", Subject: core.InboxRef{Kind: "model", Name: "large-1"}, CreatedAt: clk.Now()}
	if _, _, err := st.AddInboxItem(ctx, "demo", limits); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kinds []string
		cut   bool
	}{
		{nil, true},
		{[]string{core.InboxPriceChange}, true},
		{[]string{core.InboxLimitsChange}, false},
	} {
		page, err := s.List(ctx, "demo", ListQuery{Kinds: tc.kinds})
		if err != nil || page.Truncated != tc.cut {
			t.Fatalf("kinds %v: truncated %v, want %v (%v)", tc.kinds, page.Truncated, tc.cut, err)
		}
	}
	if page, _ := s.List(ctx, "demo", ListQuery{Kinds: []string{core.InboxLimitsChange}}); !slices.Equal(itemIDs(page.Items), []string{limits.ID}) {
		t.Fatalf("one kind: %v", itemIDs(page.Items))
	}
}

// Only the stored rows of the state asked count toward the cut: derived items are never cut, however many, and
// stored rows of another state leave the list whole.
func TestListCutCountsStoredRowsOfTheState(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	for i := range storedCap {
		it := core.InboxItem{ID: fmt.Sprintf("price_change:small-1:fake-a:%012d", i), Kind: core.InboxPriceChange,
			State: core.InboxDismissed, Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
			CreatedAt: clk.Now().Add(-time.Duration(i+1) * time.Minute)}
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	open := core.InboxItem{ID: "price_change:large-1:fake-b:0123456789ab", Kind: core.InboxPriceChange,
		Title: "fake-b raised the price of large-1.", Subject: core.InboxRef{Kind: "model", Name: "large-1"}, CreatedAt: clk.Now()}
	if _, _, err := st.AddInboxItem(ctx, "demo", open); err != nil {
		t.Fatal(err)
	}
	alerts := make([]core.InboxItem, 0, storedCap+1)
	for i := range storedCap + 1 {
		alerts = append(alerts, core.InboxItem{ID: fmt.Sprintf("alert:slow:all:%d", i), Title: "Alert slow is firing.",
			CreatedAt: clk.Now().Add(-time.Duration(i+1) * time.Second)})
	}
	s.Register(core.InboxAlert, func(context.Context, string, time.Time) ([]core.InboxItem, error) { return alerts, nil })

	page, err := s.List(ctx, "demo", ListQuery{Limit: maxLimit})
	if err != nil || page.Truncated || len(page.Items) != maxLimit || page.NextCursor == "" || page.Counts.Open != storedCap+2 {
		t.Fatalf("open: truncated %v, %d items, cursor %q, %+v (%v)", page.Truncated, len(page.Items), page.NextCursor, page.Counts, err)
	}
	if page, err := s.List(ctx, "demo", ListQuery{Kinds: []string{core.InboxAlert}}); err != nil || page.Truncated {
		t.Fatalf("alerts: truncated %v (%v)", page.Truncated, err)
	}
	if page, err := s.List(ctx, "demo", ListQuery{State: core.InboxDismissed}); err != nil || !page.Truncated {
		t.Fatalf("dismissed: truncated %v (%v)", page.Truncated, err)
	}
}

// present leaves an applied item only the undo it can do, and a dismissed item no action.
func TestPresent(t *testing.T) {
	applied := present(core.InboxItem{Kind: core.InboxNewVersion, State: core.InboxApplied, ChangeIDs: []int64{4},
		Actions: []string{core.InboxActReviewSwitch, core.InboxActAddModel, core.InboxActDismiss}})
	if !slices.Equal(applied.Actions, []string{core.InboxActReviewSwitch, core.InboxActUndo}) || applied.Group != core.InboxGroupModels || applied.Touches == nil {
		t.Fatalf("applied: %+v", applied)
	}
	if noIDs := present(core.InboxItem{Kind: core.InboxPriceChange, State: core.InboxAutoApplied, Actions: []string{core.InboxActUndo}}); len(noIDs.Actions) != 0 {
		t.Fatalf("no change ids: %+v", noIDs.Actions)
	}
	if d := present(core.InboxItem{Kind: core.InboxAlert, State: core.InboxDismissed, Actions: []string{core.InboxActOpen}}); d.Actions == nil || len(d.Actions) != 0 {
		t.Fatalf("dismissed: %+v", d.Actions)
	}
	if o := present(core.InboxItem{Kind: core.InboxAlert}); o.State != core.InboxOpen || o.Actions == nil {
		t.Fatalf("open: %+v", o)
	}
}

// The cache keeps a project's derived items only while they are fresh: a read drops the projects nobody read in
// cacheTTL, and a cancelled read keeps nothing. Reads, Forget and Register may run at once.
func TestDerivedCache(t *testing.T) {
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Clock: clk})
	none := func(context.Context, string, time.Time) ([]core.InboxItem, error) { return nil, nil }
	for kind := range collectorBuilders {
		s.Register(kind, none) // no store here
	}
	ctx := context.Background()

	s.derived(ctx, "a")
	clk.add(cacheTTL)
	s.derived(ctx, "b")
	if _, ok := s.cache["a"]; ok || len(s.cache) != 1 {
		t.Fatalf("stale project kept: %v", s.cache)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	s.derived(cancelled, "c")
	if _, ok := s.cache["c"]; ok {
		t.Fatal("a cancelled read was kept")
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				s.derived(ctx, "d")
				s.Forget("d")
				if i == 0 {
					s.Register(core.InboxAlert, none)
				}
			}
		}()
	}
	wg.Wait()
}

// A read that started before Forget keeps nothing: the next read runs the collectors again, so what an action
// changed shows at once.
func TestForgetDuringRead(t *testing.T) {
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Clock: clk})
	for kind := range collectorBuilders {
		s.Register(kind, func(context.Context, string, time.Time) ([]core.InboxItem, error) { return nil, nil }) // no store here
	}
	started, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	runs := 0
	s.Register(core.InboxCatalogReview, func(context.Context, string, time.Time) ([]core.InboxItem, error) {
		mu.Lock()
		runs++
		first := runs == 1
		mu.Unlock()
		if first {
			close(started)
			<-release
		}
		return nil, nil
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.derived(context.Background(), "demo")
	}()
	<-started
	s.Forget("demo")
	close(release)
	<-done
	s.derived(context.Background(), "demo")
	mu.Lock()
	defer mu.Unlock()
	if runs != 2 {
		t.Fatalf("a read from before Forget was kept: %d runs", runs)
	}
}

// A dismiss that names an item in the wrong state changes nothing, a derived one included, and its error names the id.
func TestDismissConflictChangesNothing(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	s.Register(core.InboxCatalogReview, func(context.Context, string, time.Time) ([]core.InboxItem, error) { return nil, nil })
	s.Register(core.InboxAlert, func(_ context.Context, _ string, now time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: "alert:slow:all:1", Title: "Alert slow is firing.", CreatedAt: now.Add(-time.Hour)}}, nil
	})
	auto := core.InboxItem{ID: "price_change:small-1:fake-a:aa", Kind: core.InboxPriceChange, State: core.InboxAutoApplied,
		Title: "bobr applied the new price of small-1.", CreatedAt: clk.Now().Add(-time.Hour)}
	if _, _, err := st.AddInboxItem(ctx, "demo", auto); err != nil {
		t.Fatal(err)
	}
	_, err := s.Dismiss(ctx, "demo", []string{"alert:slow:all:1", auto.ID}, false, "ana@example.com")
	if !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), auto.ID) {
		t.Fatalf("conflict: %v", err)
	}
	if rows, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Keys: []string{"alert:slow:all:1"}}); len(rows) != 0 {
		t.Fatalf("a frozen copy was written: %+v", rows)
	}
	if page, _ := s.List(ctx, "demo", ListQuery{}); !slices.Equal(itemIDs(page.Items), []string{"alert:slow:all:1"}) {
		t.Fatalf("open list: %v", itemIDs(page.Items))
	}
	if _, err := s.Dismiss(ctx, "demo", []string{"eval_gate:nope"}, false, "x"); !errors.Is(err, core.ErrNotFound) || !strings.Contains(err.Error(), "eval_gate:nope") {
		t.Fatalf("unknown id: %v", err)
	}
	for _, ids := range [][]string{nil, make([]string, maxDismiss+1)} {
		if _, err := s.Dismiss(ctx, "demo", ids, false, "x"); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("%d ids: %v", len(ids), err)
		}
	}
}

// auto_applied counts the items updated in the last 7 days only; open, by_kind and by_group count open items only.
func TestCountsAutoAppliedWindow(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	s.Register(core.InboxCatalogReview, func(context.Context, string, time.Time) ([]core.InboxItem, error) { return nil, nil })
	for _, it := range []core.InboxItem{
		{ID: "price_change:a", Kind: core.InboxPriceChange, State: core.InboxAutoApplied, CreatedAt: clk.Now().Add(-6 * 24 * time.Hour)},
		{ID: "price_change:b", Kind: core.InboxPriceChange, State: core.InboxAutoApplied, CreatedAt: clk.Now().Add(-8 * 24 * time.Hour)},
		{ID: "new_model:c", Kind: core.InboxNewModel, State: core.InboxDismissed, CreatedAt: clk.Now().Add(-time.Hour)},
		{ID: "new_model:d", Kind: core.InboxNewModel, CreatedAt: clk.Now().Add(-time.Hour)},
	} {
		it.Title = "x."
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.List(ctx, "demo", ListQuery{State: core.InboxAutoApplied})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("auto_applied list: %v %v", itemIDs(page.Items), err)
	}
	c := page.Counts
	if c.AutoApplied != 1 || c.Open != 1 || c.Dismissed != 1 || c.ByKind[core.InboxNewModel] != 1 || c.ByKind[core.InboxPriceChange] != 0 ||
		c.ByGroup[core.InboxGroupVendors] != 1 || len(c.ByGroup) != 1 {
		t.Fatalf("counts: %+v", c)
	}
}

// Every inbox write waits for the project's inbox lock, then answers busy; it goes ahead once the lock is free.
func TestWritesWaitForTheInboxLock(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	old := lockWait
	lockWait = 100 * time.Millisecond
	t.Cleanup(func() { lockWait = old })
	price := core.InboxItem{ID: "price_change:small-1:fake-a:0123456789ab", Kind: core.InboxPriceChange,
		Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Actions: []string{core.InboxActApplyPrice, core.InboxActDismiss}, CreatedAt: clk.Now()}
	if _, _, err := st.AddInboxItem(ctx, "demo", price); err != nil {
		t.Fatal(err)
	}
	unlock, ok, err := st.TryLock(ctx, core.InboxLock("demo"))
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	const busy = "busy: another inbox change on project demo is still running; try again"
	if _, err := s.Dismiss(ctx, "demo", []string{price.ID}, false, "ana@example.com"); !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), busy) {
		t.Fatalf("dismiss under the lock: %v", err)
	}
	if _, err := s.Act(ctx, ActInput{Project: "demo", ID: price.ID, Action: core.InboxActApplyPrice, DryRun: true}); !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), busy) {
		t.Fatalf("act under the lock: %v", err)
	}
	if it, err := s.Get(ctx, "demo", price.ID); err != nil || it.State != core.InboxOpen {
		t.Fatalf("the refused writes moved the item: %+v %v", it, err)
	}
	// Another project's writes never wait for demo's lock.
	if _, err := s.Dismiss(ctx, "other", []string{price.ID}, false, "ana@example.com"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("another project: %v", err)
	}
	// A lock given back while a write waits lets that write go ahead.
	go func() { time.Sleep(20 * time.Millisecond); unlock() }()
	got, err := s.Dismiss(ctx, "demo", []string{price.ID}, false, "ana@example.com")
	if err != nil || got[0].State != core.InboxDismissed {
		t.Fatalf("dismiss after the lock: %+v %v", got, err)
	}
	// The write gave the lock back.
	if unlock, ok, err := st.TryLock(ctx, core.InboxLock("demo")); err != nil || !ok {
		t.Fatalf("the lock stayed held: %v %v", ok, err)
	} else {
		unlock()
	}
}

// The inbox lock is the database's: a write waits for the lock another process on the same database holds, and a
// failed write gives the lock back as a successful one does.
func TestInboxLockHoldsAcrossProcesses(t *testing.T) {
	ctx := context.Background()
	url := testdb.New(t)
	open := func() *store.PG {
		st, err := store.Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(st.Close)
		return st
	}
	st, other := open(), open()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	old := lockWait
	lockWait = 100 * time.Millisecond
	t.Cleanup(func() { lockWait = old })
	price := core.InboxItem{ID: "price_change:small-1:fake-a:0123456789ab", Kind: core.InboxPriceChange,
		Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Actions: []string{core.InboxActApplyPrice, core.InboxActDismiss}, CreatedAt: clk.Now()}
	if _, _, err := st.AddInboxItem(ctx, "demo", price); err != nil {
		t.Fatal(err)
	}
	unlock, ok, err := other.TryLock(ctx, core.InboxLock("demo"))
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	if _, err := s.Dismiss(ctx, "demo", []string{price.ID}, false, "ana@example.com"); !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), "busy: ") {
		t.Fatalf("dismiss while another process holds the lock: %v", err)
	}
	unlock()
	// A refused write (the item is unknown) gives the lock back too: the next write takes it.
	if _, err := s.Dismiss(ctx, "demo", []string{"price_change:nope"}, false, "ana@example.com"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown item: %v", err)
	}
	if got, err := s.Dismiss(ctx, "demo", []string{price.ID}, false, "ana@example.com"); err != nil || got[0].State != core.InboxDismissed {
		t.Fatalf("dismiss after the lock: %+v %v", got, err)
	}
	if unlock, ok, err := other.TryLock(ctx, core.InboxLock("demo")); err != nil || !ok {
		t.Fatalf("the other process cannot take the lock after the writes: %v %v", ok, err)
	} else {
		unlock()
	}
}

// TestRestoreRefusesBobrsDismissal: a stored item bobr dismissed itself (no resolver), such as a price change a newer
// one replaced, no longer applies. Restoring it answers conflict and changes nothing, all or none; a person's
// dismissal restores.
func TestRestoreRefusesBobrsDismissal(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	older := core.InboxItem{ID: "price_change:small-1:fake-a:00000000000a", Kind: core.InboxPriceChange,
		Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Actions: []string{core.InboxActApplyPrice, core.InboxActDismiss}, CreatedAt: clk.Now().Add(-2 * time.Hour)}
	mine := older
	mine.ID = "price_change:small-1:fake-a:00000000000b"
	for _, it := range []core.InboxItem{older, mine} {
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	// bobr dismisses the older one, as the catalog does when a newer price replaces it: no resolver.
	if _, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{older.ID}, From: []string{core.InboxOpen},
		To: core.InboxDismissed, At: clk.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Dismiss(ctx, "demo", []string{mine.ID}, false, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Dismiss(ctx, "demo", []string{mine.ID, older.ID}, true, "ana@example.com")
	want := `inbox item "` + older.ID + `" was closed by bobr, not dismissed by a person: it no longer applies, such as a price change a newer one replaced, so it cannot be restored`
	if !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), want) {
		t.Fatalf("restore bobr's dismissal: %v", err)
	}
	if got, _ := s.Get(ctx, "demo", mine.ID); got.State != core.InboxDismissed {
		t.Fatalf("all or none: the person's dismissal moved: %+v", got)
	}
	if got, err := s.Dismiss(ctx, "demo", []string{mine.ID}, true, "ana@example.com"); err != nil || got[0].State != core.InboxOpen {
		t.Fatalf("restore the person's dismissal: %+v %v", got, err)
	}
}

// TestRestoreDerivedWithNoResolver: only a stored kind with no resolver counts as bobr's dismissal. A derived item's
// dismissed row restores whatever its resolver, so the refusal never reaches it.
func TestRestoreDerivedWithNoResolver(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	s := New(Deps{Store: st, Clock: clk})
	s.Register(core.InboxAlert, func(_ context.Context, _ string, now time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: "alert:slow:all:1", Title: "Alert slow is firing.", Subject: core.InboxRef{Kind: "alert", Name: "slow"},
			Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: now.Add(-time.Hour)}}, nil
	})
	if got, err := s.Dismiss(ctx, "demo", []string{"alert:slow:all:1"}, false, ""); err != nil || got[0].ResolvedBy != "" {
		t.Fatalf("dismiss with no resolver: %+v %v", got, err)
	}
	if got, err := s.Dismiss(ctx, "demo", []string{"alert:slow:all:1"}, true, "ana@example.com"); err != nil || got[0].State != core.InboxOpen {
		t.Fatalf("restore: %+v %v", got, err)
	}
}
