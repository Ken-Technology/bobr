// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// A writer that took a change id waits on the project's change lock, so no
// later id of that project commits before it. A poll that reads max(id) then
// never skips a change.
func TestChangeIDsCommitInOrder(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	revokable := core.APIKey{ID: core.NewID(), Project: "demo", Name: "old", Role: core.RoleRead, Prefix: "bobr_old"}
	if _, err := st.CreateKey(ctx, revokable, "hash-old", audit); err != nil {
		t.Fatal(err)
	}
	group := func(project, name string) core.PutObject {
		return core.PutObject{Project: project, Kind: core.KindGroup, Name: name, Spec: json.RawMessage(`{}`),
			Reason: "test", Actor: "admin", ActorKind: "key"}
	}

	// A raw transaction takes demo's change lock, as a writer does, and a change id.
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('bobr.changes'), hashtext($1))", "demo"); err != nil {
		t.Fatal(err)
	}
	var heldID int64
	if err := tx.QueryRow(ctx, `INSERT INTO registry_changes (project, kind, name, version, reason, actor, actor_kind)
		VALUES ('demo', 'group', 'held', 1, 'test', 'admin', 'key') RETURNING id`).Scan(&heldID); err != nil {
		t.Fatal(err)
	}

	// A write in another project does not wait.
	done := make(chan error, 1)
	go func() {
		_, _, err := st.Put(ctx, group("other", "free"))
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a Put in another project waited on demo's change lock")
	}

	// Every write in demo that writes a change row waits.
	type result struct {
		what string
		id   int64
		err  error
	}
	results := make(chan result, 5)
	writers := map[string]func() (*core.Change, error){
		"Put": func() (*core.Change, error) {
			_, ch, err := st.Put(ctx, group("demo", "a"))
			return ch, err
		},
		"PutMany": func() (*core.Change, error) {
			_, chs, err := st.PutMany(ctx, []core.PutObject{group("other", "b"), group("demo", "b")})
			if err != nil {
				return nil, err
			}
			return &chs[1], nil
		},
		"CreateKey": func() (*core.Change, error) {
			k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "new", Role: core.RoleRead, Prefix: "bobr_new"}
			return st.CreateKey(ctx, k, "hash-new", audit)
		},
		"RevokeKey": func() (*core.Change, error) {
			_, ch, err := st.RevokeKey(ctx, "demo", revokable.ID, audit)
			return ch, err
		},
		"PutSecret": func() (*core.Change, error) {
			return st.PutSecret(ctx, "demo", "fake-a", []byte("sealed"), audit)
		},
	}
	for what, write := range writers {
		go func() {
			ch, err := write()
			r := result{what: what, err: err}
			if ch != nil {
				r.id = ch.ID
			}
			results <- r
		}()
	}
	select {
	case r := <-results:
		t.Fatalf("%s returned while demo's change lock was held: %+v", r.what, r)
	case <-time.After(200 * time.Millisecond):
	}

	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range writers {
		select {
		case r := <-results:
			if r.err != nil {
				t.Fatalf("%s: %v", r.what, r.err)
			}
			if r.id <= heldID {
				t.Errorf("%s got change id %d, not after the held change %d", r.what, r.id, heldID)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a writer did not return after the lock was released")
		}
	}
}
