// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func putOperation(t *testing.T, st core.Store, name string) {
	t.Helper()
	_, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindOperation, Name: name,
		Spec: json.RawMessage(`{"group":"support","type":"chat"}`), Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMemoryLoadsPollsAndRefreshes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_test"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash", false); err != nil {
		t.Fatal(err)
	}
	m := registry.New(st, 50*time.Millisecond, slog.New(slog.DiscardHandler))

	snap, err := m.Snapshot("demo")
	if err != nil || len(snap.Operations) != 0 || snap.Project != "demo" {
		t.Fatalf("first snapshot: %+v %v", snap, err)
	}
	if _, err := m.Snapshot("nope"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown project: want ErrNotFound, got %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx)
	}()

	putOperation(t, st, "support.reply")
	deadline := time.Now().Add(time.Second)
	for {
		snap, _ = m.Snapshot("demo")
		if _, ok := snap.Operations["support.reply"]; ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the poll did not pick up the operation within 1 second")
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	<-done // Run returns when its context is done

	putOperation(t, st, "support.summary")
	if err := m.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	snap, _ = m.Snapshot("demo")
	if _, ok := snap.Operations["support.summary"]; !ok {
		t.Fatalf("Refresh did not load the new operation: %+v", snap.Operations)
	}
	if want, _ := st.LastChangeID(context.Background(), "demo"); snap.LastChangeID != want {
		t.Fatalf("snapshot at change %d, want %d", snap.LastChangeID, want)
	}
}

// staleStore returns an older snapshot than the one the registry holds.
type staleStore struct {
	core.Store
	snap *core.Snapshot
	err  error
}

func (s *staleStore) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	return s.snap, s.err
}

func TestMemoryKeepsTheNewerSnapshot(t *testing.T) {
	st := &staleStore{snap: &core.Snapshot{Project: "demo", LastChangeID: 7}}
	m := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	if snap, err := m.Snapshot("demo"); err != nil || snap.LastChangeID != 7 {
		t.Fatalf("first load: %+v %v", snap, err)
	}
	st.snap = &core.Snapshot{Project: "demo", LastChangeID: 3}
	if err := m.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	if snap, _ := m.Snapshot("demo"); snap.LastChangeID != 7 {
		t.Fatalf("an older snapshot replaced the held one: %d", snap.LastChangeID)
	}
	st.err = errors.New("database down")
	if err := m.Refresh(context.Background(), "demo"); err == nil {
		t.Fatal("Refresh hid the load error")
	}
	if snap, err := m.Snapshot("demo"); err != nil || snap.LastChangeID != 7 {
		t.Fatalf("a failed reload dropped the held snapshot: %+v %v", snap, err)
	}
}
