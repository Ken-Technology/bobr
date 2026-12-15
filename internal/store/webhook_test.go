// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// hookProject creates project name with its admin key: one change.
func hookProject(t *testing.T, st *store.PG, name string, n int) {
	t.Helper()
	admin := core.APIKey{ID: core.NewID(), Project: name, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + fmt.Sprintf("%07d", n)}
	if _, err := st.CreateProject(context.Background(), name, admin, fmt.Sprintf("%064x", n), false); err != nil {
		t.Fatal(err)
	}
}

// hookGroup writes group name in project: one change.
func hookGroup(t *testing.T, st *store.PG, project, name string) *core.Change {
	t.Helper()
	_, ch, err := st.Put(context.Background(), core.PutObject{Project: project, Kind: core.KindGroup, Name: name,
		Spec: json.RawMessage(`{}`), Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

// cursor reads project's cursor row.
func cursor(t *testing.T, st *store.PG, project string) (changeID int64, tries int, waits bool) {
	t.Helper()
	err := st.Pool().QueryRow(context.Background(), `SELECT change_id, tries, next_at > now() FROM change_webhook_cursors WHERE project = $1`,
		project).Scan(&changeID, &tries, &waits)
	if err != nil {
		t.Fatalf("cursor of %s: %v", project, err)
	}
	return changeID, tries, waits
}

func due(t *testing.T, st *store.PG) []string {
	t.Helper()
	got, err := st.WebhookDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestWebhookCursorMigration checks that 0003 starts every project that exists at its newest change.
func TestWebhookCursorMigration(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.NewEmpty(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// The schema of 0001, as a server released before 0002 left it, plus the change columns of 0401 and 1120, which
	// today's Put writes when it seeds the changes below. Migrate skips those three and applies the rest.
	for _, m := range []struct {
		file    string
		version int
	}{{"migrations/0001_init.sql", 1}, {"migrations/0401_registry_origin.sql", 401}, {"migrations/1120_change_sets.sql", 1120}} {
		sql, err := store.Migrations.ReadFile(m.file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool().Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool().Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.version); err != nil {
			t.Fatal(err)
		}
	}
	hookProject(t, st, "demo", 1)
	hookGroup(t, st, "demo", "support")
	last := hookGroup(t, st, "demo", "billing")
	hookProject(t, st, "other", 2)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO projects (name) VALUES ('bare')`); err != nil { // no change at all
		t.Fatal(err)
	}

	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if id, tries, waits := cursor(t, st, "demo"); id != last.ID || tries != 0 || waits {
		t.Fatalf("demo's cursor: change %d, tries %d, waits %v; want change %d, 0, false", id, tries, waits, last.ID)
	}
	otherLast, err := st.LastChangeID(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	if id, _, _ := cursor(t, st, "other"); id != otherLast {
		t.Fatalf("other's cursor: change %d, want %d", id, otherLast)
	}
	if id, _, _ := cursor(t, st, "bare"); id != 0 {
		t.Fatalf("bare's cursor: change %d, want 0", id)
	}
	if got := due(t, st); len(got) != 0 {
		t.Fatalf("due after the upgrade: %q, want none", got)
	}
}

func TestWebhookDueAndDeliver(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	hookProject(t, st, "demo", 1)
	hookProject(t, st, "quiet", 2)

	// No cursor yet: each project's first change is due.
	if got := due(t, st); !slices.Equal(got, []string{"demo", "quiet"}) {
		t.Fatalf("due: %q, want demo and quiet", got)
	}
	var got []core.Change
	all := func(changes []core.Change, tries int) (int, time.Duration) {
		got = changes
		return len(changes), 0
	}
	for _, p := range []string{"demo", "quiet"} {
		if claimed, err := st.DeliverWebhook(ctx, p, 20, all); err != nil || !claimed {
			t.Fatalf("deliver %s: claimed %v, err %v", p, claimed, err)
		}
		if len(got) != 1 || got[0].Project != p || got[0].Kind != core.KindKey {
			t.Fatalf("%s delivered %+v, want its key change", p, got)
		}
	}
	if got := due(t, st); len(got) != 0 {
		t.Fatalf("due when caught up: %q", got)
	}
	// Caught up and claimed: deliver is not called.
	got = nil
	if claimed, err := st.DeliverWebhook(ctx, "demo", 20, all); err != nil || !claimed || got != nil {
		t.Fatalf("deliver when caught up: claimed %v, err %v, changes %v", claimed, err, got)
	}

	// Three changes; two are done: the cursor moves past two, and the third comes first next time.
	a, b, c := hookGroup(t, st, "demo", "a"), hookGroup(t, st, "demo", "b"), hookGroup(t, st, "demo", "c")
	if got := due(t, st); !slices.Equal(got, []string{"demo"}) {
		t.Fatalf("due when behind: %q, want demo", got)
	}
	claimed, err := st.DeliverWebhook(ctx, "demo", 20, func(changes []core.Change, tries int) (int, time.Duration) {
		if len(changes) != 3 || changes[0].ID != a.ID || changes[1].ID != b.ID || changes[2].ID != c.ID || tries != 0 {
			t.Errorf("deliver got %d changes, tries %d; want a, b, c and 0", len(changes), tries)
		}
		return 2, 0
	})
	if err != nil || !claimed {
		t.Fatalf("deliver: claimed %v, err %v", claimed, err)
	}
	if id, _, _ := cursor(t, st, "demo"); id != b.ID {
		t.Fatalf("cursor at %d after 2 of 3, want %d", id, b.ID)
	}

	// A failure: tries goes up and the next try waits, so the project is behind but not due.
	fail := func(changes []core.Change, tries int) (int, time.Duration) {
		if len(changes) != 1 || changes[0].ID != c.ID {
			t.Errorf("deliver got %d changes, want c alone", len(changes))
		}
		return 0, time.Hour
	}
	if claimed, err := st.DeliverWebhook(ctx, "demo", 20, fail); err != nil || !claimed {
		t.Fatalf("failed deliver: claimed %v, err %v", claimed, err)
	}
	if id, tries, waits := cursor(t, st, "demo"); id != b.ID || tries != 1 || !waits {
		t.Fatalf("after a failure: change %d, tries %d, waits %v; want %d, 1, true", id, tries, waits, b.ID)
	}
	if got := due(t, st); len(got) != 0 {
		t.Fatalf("due while waiting: %q", got)
	}
	if claimed, err := st.DeliverWebhook(ctx, "demo", 20, fail); err != nil || claimed {
		t.Fatalf("deliver while waiting: claimed %v, err %v; want false", claimed, err)
	}

	// The wait is over: a second failure, then a success that resets tries.
	if _, err := st.Pool().Exec(ctx, `UPDATE change_webhook_cursors SET next_at = now() WHERE project = 'demo'`); err != nil {
		t.Fatal(err)
	}
	if claimed, err := st.DeliverWebhook(ctx, "demo", 20, func(changes []core.Change, tries int) (int, time.Duration) {
		if tries != 1 {
			t.Errorf("tries %d, want 1", tries)
		}
		return 0, time.Hour
	}); err != nil || !claimed {
		t.Fatalf("deliver: claimed %v, err %v", claimed, err)
	}
	if _, tries, _ := cursor(t, st, "demo"); tries != 2 {
		t.Fatalf("tries %d after two failures, want 2", tries)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE change_webhook_cursors SET next_at = now() WHERE project = 'demo'`); err != nil {
		t.Fatal(err)
	}
	if claimed, err := st.DeliverWebhook(ctx, "demo", 20, func(changes []core.Change, tries int) (int, time.Duration) {
		if tries != 2 {
			t.Errorf("tries %d, want 2", tries)
		}
		return len(changes), 0
	}); err != nil || !claimed {
		t.Fatalf("deliver: claimed %v, err %v", claimed, err)
	}
	if id, tries, waits := cursor(t, st, "demo"); id != c.ID || tries != 0 || waits {
		t.Fatalf("after a success: change %d, tries %d, waits %v; want %d, 0, false", id, tries, waits, c.ID)
	}

	// limit caps one pass.
	for i := range 3 {
		hookGroup(t, st, "demo", fmt.Sprintf("more-%d", i))
	}
	if _, err := st.DeliverWebhook(ctx, "demo", 2, func(changes []core.Change, tries int) (int, time.Duration) {
		if len(changes) != 2 {
			t.Errorf("%d changes with limit 2", len(changes))
		}
		return len(changes), 0
	}); err != nil {
		t.Fatal(err)
	}
}

// TestDeliverWebhookOneAtATime checks that a second process cannot claim a project while one delivers it.
func TestDeliverWebhookOneAtATime(t *testing.T) {
	ctx := context.Background()
	u := testdb.New(t)
	st1, err := store.Open(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer st1.Close()
	st2, err := store.Open(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	hookProject(t, st1, "demo", 1)

	inside, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	var claimed1 bool
	var err1 error
	go func() {
		defer wg.Done()
		claimed1, err1 = st1.DeliverWebhook(ctx, "demo", 20, func(changes []core.Change, tries int) (int, time.Duration) {
			close(inside)
			<-release
			return len(changes), 0
		})
	}()
	<-inside
	calls := 0
	claimed2, err2 := st2.DeliverWebhook(ctx, "demo", 20, func(changes []core.Change, tries int) (int, time.Duration) {
		calls++
		return len(changes), 0
	})
	close(release)
	wg.Wait()
	if err1 != nil || err2 != nil || !claimed1 || claimed2 || calls != 0 {
		t.Fatalf("first: claimed %v, err %v; second: claimed %v, err %v, %d calls; want true, then false with none",
			claimed1, err1, claimed2, err2, calls)
	}
}
