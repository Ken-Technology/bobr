// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// touchStore is a store whose TouchKeys records each map it is given, or fails with err when it is set.
type touchStore struct {
	core.Store
	err   error
	calls []map[string]time.Time
}

func (s *touchStore) TouchKeys(_ context.Context, used map[string]time.Time) error {
	s.calls = append(s.calls, maps.Clone(used))
	return s.err
}

// The notes keep each key's latest use, whatever order the uses come in, and a round writes them all in one call,
// then starts empty: a round with nothing noted writes nothing.
func TestKeyUseKeepsTheLatestAndWritesOnce(t *testing.T) {
	st := &touchStore{}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Store: st})
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Second)
	a.keyUse.note("k1", t1)
	a.keyUse.note("k1", t2)
	a.keyUse.note("k2", t2)
	a.keyUse.note("k2", t1) // older: kept out
	if err := KeyUseJob().Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{"k1": t2, "k2": t2}
	if len(st.calls) != 1 || !maps.Equal(st.calls[0], want) {
		t.Fatalf("TouchKeys calls %v, want one with %v", st.calls, want)
	}
	if err := KeyUseJob().Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if len(st.calls) != 1 {
		t.Fatalf("a round with nothing noted wrote %v", st.calls[1:])
	}
}

// A write that fails is logged as a warning and dropped: the round answers no error, and the next round writes only
// what was noted after it.
func TestKeyUseDropsAFailedWrite(t *testing.T) {
	var logged bytes.Buffer
	st := &touchStore{err: errors.New("the database is down")}
	a := New(Parts{Log: slog.New(slog.NewJSONHandler(&logged, nil)), Clock: fixedClock{}, Store: st})
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a.keyUse.note("k1", t1)
	if err := KeyUseJob().Run(context.Background(), a); err != nil {
		t.Fatalf("a failed write answered %v, want it logged and dropped", err)
	}
	if log := logged.String(); !strings.Contains(log, `"level":"WARN"`) || !strings.Contains(log, "the database is down") {
		t.Fatalf("the failed write is not logged as a warning: %s", log)
	}
	if left := a.keyUse.take(); len(left) != 0 {
		t.Fatalf("a failed write left %v noted, want none", left)
	}

	st.err = nil
	a.keyUse.note("k2", t1)
	if err := KeyUseJob().Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if want := map[string]time.Time{"k2": t1}; len(st.calls) != 2 || !maps.Equal(st.calls[1], want) {
		t.Fatalf("TouchKeys calls %v, want the second with %v", st.calls, want)
	}
}

// Notes taken while rounds run are never lost: each key's latest use reaches a write, whichever round takes it.
func TestKeyUseLosesNoNoteToARound(t *testing.T) {
	st := &touchStore{}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Store: st})
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	const keys, uses = 8, 2000
	var wg sync.WaitGroup
	for g := range keys {
		wg.Go(func() {
			for i := range uses {
				a.keyUse.note(fmt.Sprintf("k%d", g), base.Add(time.Duration(i)*time.Second))
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		if err := KeyUseJob().Run(context.Background(), a); err != nil {
			t.Fatal(err)
		}
	}
	latest := map[string]time.Time{}
	for _, c := range st.calls {
		for id, at := range c {
			if at.After(latest[id]) {
				latest[id] = at
			}
		}
	}
	for g := range keys {
		id, want := fmt.Sprintf("k%d", g), base.Add((uses-1)*time.Second)
		if !latest[id].Equal(want) {
			t.Errorf("%s: latest written use %v, want %v (in %d rounds)", id, latest[id], want, len(st.calls))
		}
	}
}

// The first use this process sees of a key is written by itself, at once: writeFirstKeyUse sends it and nothing
// else, and leaves the notes of the keys seen before to the round. The key's later uses wait for the round too.
func TestKeyUseWritesAFirstUseAtOnce(t *testing.T) {
	st := &touchStore{}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Store: st})
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2, t3 := t1.Add(time.Second), t1.Add(2*time.Second)
	if !a.keyUse.accept("old", t1) {
		t.Fatal("the first use of a key is not reported as its first")
	}
	a.writeFirstKeyUse()
	if a.keyUse.accept("old", t2) {
		t.Fatal("a key's second use is reported as its first")
	}
	if !a.keyUse.accept("new", t2) {
		t.Fatal("the first use of another key is not reported as its first")
	}
	a.writeFirstKeyUse()
	want := []map[string]time.Time{{"old": t1}, {"new": t2}}
	if len(st.calls) != 2 || !maps.Equal(st.calls[0], want[0]) || !maps.Equal(st.calls[1], want[1]) {
		t.Fatalf("TouchKeys calls %v, want %v: each first use by itself", st.calls, want)
	}
	a.writeFirstKeyUse() // nothing new: no write
	if a.keyUse.accept("new", t3) {
		t.Fatal("a key's second use is reported as its first")
	}
	a.writeFirstKeyUse()
	if len(st.calls) != 2 {
		t.Fatalf("a later use was written before its round: %v", st.calls[2:])
	}
	if err := KeyUseJob().Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if round := map[string]time.Time{"old": t2, "new": t3}; len(st.calls) != 3 || !maps.Equal(st.calls[2], round) {
		t.Fatalf("the round wrote %v, want %v", st.calls[2:], round)
	}
}

// Keys first seen together go in one write, and a first use a round already took is not written again.
func TestKeyUseWritesFirstUsesTogether(t *testing.T) {
	st := &touchStore{}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Store: st})
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a.keyUse.accept("k1", t1)
	a.keyUse.accept("k2", t1)
	a.writeFirstKeyUse()
	if want := map[string]time.Time{"k1": t1, "k2": t1}; len(st.calls) != 1 || !maps.Equal(st.calls[0], want) {
		t.Fatalf("TouchKeys calls %v, want one with %v", st.calls, want)
	}
	a.keyUse.accept("k3", t1)
	if err := KeyUseJob().Run(context.Background(), a); err != nil { // the round comes first and takes the note
		t.Fatal(err)
	}
	a.writeFirstKeyUse()
	if want := map[string]time.Time{"k3": t1}; len(st.calls) != 2 || !maps.Equal(st.calls[1], want) {
		t.Fatalf("TouchKeys calls %v, want the second with %v and no third", st.calls, want)
	}
}

// A first use whose write fails is logged as a warning and kept for the next round, which writes it with the
// key's later uses. The request that brought it is not asked again: the key is no longer new to the process.
func TestKeyUseKeepsAFirstUseItCouldNotWrite(t *testing.T) {
	var logged bytes.Buffer
	st := &touchStore{err: errors.New("the database is down")}
	a := New(Parts{Log: slog.New(slog.NewJSONHandler(&logged, nil)), Clock: fixedClock{}, Store: st})
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Second)
	a.keyUse.accept("k1", t1)
	a.writeFirstKeyUse()
	if log := logged.String(); !strings.Contains(log, `"level":"WARN"`) || !strings.Contains(log, "the database is down") {
		t.Fatalf("the failed write is not logged as a warning: %s", log)
	}
	st.err = nil
	if a.keyUse.accept("k1", t2) {
		t.Fatal("a key whose first write failed is reported as new again")
	}
	if err := KeyUseJob().Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if want := map[string]time.Time{"k1": t2}; len(st.calls) != 2 || !maps.Equal(st.calls[1], want) {
		t.Fatalf("TouchKeys calls %v, want the round's with %v", st.calls, want)
	}

	// With no later use, the round writes the first one.
	st.err = errors.New("the database is down")
	a.keyUse.accept("k2", t1)
	a.writeFirstKeyUse()
	st.err = nil
	if err := KeyUseJob().Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if want := map[string]time.Time{"k2": t1}; len(st.calls) != 4 || !maps.Equal(st.calls[3], want) {
		t.Fatalf("TouchKeys calls %v, want the last with %v", st.calls, want)
	}
}

// A process built with no store logs the first use it cannot write and goes on.
func TestKeyUseFirstWriteWithNoStore(t *testing.T) {
	var logged bytes.Buffer
	a := New(Parts{Log: slog.New(slog.NewJSONHandler(&logged, nil)), Clock: fixedClock{}})
	a.keyUse.accept("k1", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	a.writeFirstKeyUse()
	if log := logged.String(); !strings.Contains(log, `"level":"WARN"`) {
		t.Fatalf("the write with no store is not logged as a warning: %s", log)
	}
	a.keyUse.accept("k2", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	a.writeFirstKeyUse() // the lock was given back: this returns
}

// KeyUseJob runs in every process, every minute, under its name.
func TestKeyUseJob(t *testing.T) {
	j := KeyUseJob()
	if j.Name != "keys.last_used" || j.Every != time.Minute || !j.PerProcess || j.Run == nil {
		t.Fatalf("KeyUseJob: %+v", j)
	}
}
