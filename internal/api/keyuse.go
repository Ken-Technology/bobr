// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// keyFirstUseTimeout is the longest the write of a first use may take. One that fails is left to the next round.
const keyFirstUseTimeout = 5 * time.Second

// keyUse holds, by key id, the last time this process accepted each API key since the last write.
type keyUse struct {
	mu    sync.Mutex
	used  map[string]time.Time
	seen  map[string]struct{} // the keys this process has accepted
	fresh []string            // the keys of seen whose first use here no write has taken yet

	writing sync.Mutex // held by a write: a round's or a first use's, one at a time
}

func newKeyUse() *keyUse {
	return &keyUse{used: map[string]time.Time{}, seen: map[string]struct{}{}}
}

// note records that key id was used at t.
func (u *keyUse) note(id string, t time.Time) {
	u.mu.Lock()
	if t.After(u.used[id]) {
		u.used[id] = t
	}
	u.mu.Unlock()
}

// accept is note for a request the key check let in. It reports whether this is the first use of id this process
// has seen: the caller then starts writeFirstKeyUse.
func (u *keyUse) accept(id string, t time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if t.After(u.used[id]) {
		u.used[id] = t
	}
	if _, ok := u.seen[id]; ok {
		return false
	}
	u.seen[id] = struct{}{}
	u.fresh = append(u.fresh, id)
	return true
}

// take swaps the notes for an empty map and returns them.
func (u *keyUse) take() map[string]time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := u.used
	u.used = map[string]time.Time{}
	return out
}

// takeFresh takes the notes of the keys first seen since its last call, and leaves the other keys' notes to the
// next round. A key whose note a round took meanwhile is not in the answer.
func (u *keyUse) takeFresh() map[string]time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make(map[string]time.Time, len(u.fresh))
	for _, id := range u.fresh {
		if t, ok := u.used[id]; ok {
			out[id] = t
			delete(u.used, id)
		}
	}
	u.fresh = nil
	return out
}

// KeyUseJob is the PerProcess job "keys.last_used": every minute it writes the last use of each API key this
// process accepted since its last round. A failed write is logged and dropped; the key's next use notes it again.
// The uses of a process's last minute before it stops are lost, except each key's first: that one is written as
// the request is accepted (writeFirstKeyUse).
func KeyUseJob() Job {
	return Job{Name: "keys.last_used", Every: time.Minute, PerProcess: true, Run: func(ctx context.Context, a *API) error {
		a.writeKeyUse(ctx)
		return nil
	}}
}

// writeKeyUse writes the notes taken since the last round in one statement. It waits for a first use being
// written, so when a round ends, every use accepted before it started has been sent to the store.
func (a *API) writeKeyUse(ctx context.Context) {
	a.keyUse.writing.Lock()
	defer a.keyUse.writing.Unlock()
	used := a.keyUse.take()
	if len(used) == 0 {
		return
	}
	if err := a.p.Store.TouchKeys(ctx, used); err != nil {
		a.p.Log.Warn("keys: could not write when keys were last used", "keys", len(used), "err", err)
	}
}

// writeFirstKeyUse writes, now, the use of each key this process has just accepted for the first time, so a key
// that made its first call reads as used at once and not a minute later. authenticate starts it in a goroutine
// of its own: no request waits for it. The key check does not read last_used_at, so the process cannot tell a
// key nobody has used from one it has not seen since it started: it writes the first use it sees of each, once
// per key for as long as it runs. Every key waiting goes in one statement, one statement at a time, so a process
// that has just started does not send a write per key. A write that fails is logged and its uses go back to the
// notes, for the next round. A panic, as a store that is not there gives, is logged too.
func (a *API) writeFirstKeyUse() {
	defer func() {
		if v := recover(); v != nil {
			a.p.Log.Warn("keys: the write of a key's first use panicked", "panic", fmt.Sprintf("%T", v))
		}
	}()
	a.keyUse.writing.Lock()
	defer a.keyUse.writing.Unlock()
	used := a.keyUse.takeFresh()
	if len(used) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), keyFirstUseTimeout)
	defer cancel()
	if err := a.p.Store.TouchKeys(ctx, used); err != nil {
		a.p.Log.Warn("keys: could not write a key's first use; the next round writes it", "keys", len(used), "err", err)
		for id, t := range used {
			a.keyUse.note(id, t)
		}
	}
}
