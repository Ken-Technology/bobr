// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// openTwo opens two stores on one fresh test database, as two processes would.
func openTwo(t *testing.T) (*store.PG, *store.PG) {
	t.Helper()
	u := testdb.New(t)
	open := func() *store.PG {
		st, err := store.Open(context.Background(), u)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(st.Close)
		return st
	}
	return open(), open()
}

func tryLock(t *testing.T, st *store.PG, name string) (func(), bool) {
	t.Helper()
	unlock, ok, err := st.TryLock(context.Background(), name)
	if err != nil {
		t.Fatalf("TryLock %s: %v", name, err)
	}
	if ok == (unlock == nil) {
		t.Fatalf("TryLock %s: ok %v with unlock %v", name, ok, unlock != nil)
	}
	return unlock, ok
}

// A held lock answers false to a second TryLock in the same process and in another; unlock gives it back,
// and two names are independent.
func TestTryLock(t *testing.T) {
	a, b := openTwo(t)
	unlock, ok := tryLock(t, a, "job:sweep")
	if !ok {
		t.Fatal("a free lock answered false")
	}
	if _, ok := tryLock(t, a, "job:sweep"); ok {
		t.Fatal("the process that holds the lock took it again")
	}
	if _, ok := tryLock(t, b, "job:sweep"); ok {
		t.Fatal("a second process took a held lock")
	}
	other, ok := tryLock(t, b, "job:report")
	if !ok {
		t.Fatal("a lock of another name answered false")
	}
	unlock()
	unlock() // safe twice
	again, ok := tryLock(t, b, "job:sweep")
	if !ok {
		t.Fatal("the second process could not take the lock after unlock")
	}
	if _, ok := tryLock(t, a, "job:sweep"); ok {
		t.Fatal("the first process took the lock the second holds")
	}
	if _, ok := tryLock(t, a, "job:report"); ok {
		t.Fatal("the first process took the other lock the second holds")
	}
	again()
	other()
	if u, ok := tryLock(t, a, "job:report"); !ok {
		t.Fatal("the first process could not take the other lock after unlock")
	} else {
		u()
	}
}

// A name Postgres refuses is an error that names it, quoted, and keeps the connection: the locks this
// process holds stay held.
func TestTryLockRefusedNameKeepsTheLocks(t *testing.T) {
	a, b := openTwo(t)
	unlock, ok := tryLock(t, a, "job:held")
	if !ok {
		t.Fatal("a free lock answered false")
	}
	defer unlock()
	const bad = "bad\xff\x00name" // not UTF-8, and a NUL: Postgres refuses it as text
	for range 2 {
		u, ok, err := a.TryLock(context.Background(), bad)
		if err == nil || ok || u != nil {
			t.Fatalf("TryLock of a name Postgres refuses = %v, %v, want an error", ok, err)
		}
		if q := strconv.Quote(bad); !strings.Contains(err.Error(), q) {
			t.Fatalf("error %q does not name the lock as %s", err, q)
		}
	}
	if _, ok := tryLock(t, b, "job:held"); ok {
		t.Fatal("another process took a lock this one still holds, after a name Postgres refused")
	}
	if _, ok := tryLock(t, a, "job:held"); ok {
		t.Fatal("the process that holds the lock took it again")
	}
}

// When the lock connection ends, its locks are gone: the next TryLock opens a new connection, and
// another process can take a lock the old connection held.
func TestTryLockAfterTheConnectionEnds(t *testing.T) {
	ctx := context.Background()
	a, b := openTwo(t)
	oldUnlock, ok := tryLock(t, a, "job:sweep")
	if !ok {
		t.Fatal("a free lock answered false")
	}
	// The backend that holds an advisory lock on this database is a's lock connection.
	var pid int32
	if err := b.Pool().QueryRow(ctx, `SELECT l.pid FROM pg_locks l JOIN pg_database d ON d.oid = l.database
		WHERE l.locktype = 'advisory' AND l.granted AND d.datname = current_database()`).Scan(&pid); err != nil {
		t.Fatalf("find the lock connection: %v", err)
	}
	if _, err := b.Pool().Exec(ctx, "SELECT pg_terminate_backend($1)", pid); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var alive bool
		if err := b.Pool().QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = $1)", pid).Scan(&alive); err != nil {
			t.Fatal(err)
		}
		if !alive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock connection did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}

	report, ok := tryLock(t, a, "job:report")
	if !ok {
		t.Fatal("a free lock answered false after the lock connection ended")
	}
	defer report()
	held, ok := tryLock(t, b, "job:sweep")
	if !ok {
		t.Fatal("the lock of the ended connection is still held")
	}
	defer held()
	oldUnlock() // the old connection's unlock does nothing on the new one
	if _, ok := tryLock(t, a, "job:sweep"); ok {
		t.Fatal("the first process took the lock the second holds")
	}
}

// Close also closes the lock connection, which gives its locks back.
func TestCloseGivesLocksBack(t *testing.T) {
	a, b := openTwo(t)
	if _, ok := tryLock(t, a, "job:sweep"); !ok {
		t.Fatal("a free lock answered false")
	}
	a.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		u, ok := tryLock(t, b, "job:sweep")
		if ok {
			u()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock is still held after Close")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, _, err := a.TryLock(context.Background(), "job:sweep"); err == nil {
		t.Fatal("TryLock on a closed store did not fail")
	}
}
