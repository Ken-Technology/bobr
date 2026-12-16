// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"sync"
	"time"
)

// keyUse holds, by key id, the last time this process accepted each API key since the last write.
type keyUse struct {
	mu   sync.Mutex
	used map[string]time.Time
}

// note records that key id was used at t.
func (u *keyUse) note(id string, t time.Time) {
	u.mu.Lock()
	if t.After(u.used[id]) {
		u.used[id] = t
	}
	u.mu.Unlock()
}

// take swaps the notes for an empty map and returns them.
func (u *keyUse) take() map[string]time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := u.used
	u.used = map[string]time.Time{}
	return out
}

// KeyUseJob is the PerProcess job "keys.last_used": every minute it writes the last use of each API key this
// process accepted since its last round. A failed write is logged and dropped; the key's next use notes it again.
// The uses of a process's last minute before it stops are lost.
func KeyUseJob() Job {
	return Job{Name: "keys.last_used", Every: time.Minute, PerProcess: true, Run: func(ctx context.Context, a *API) error {
		a.writeKeyUse(ctx)
		return nil
	}}
}

// writeKeyUse writes the notes taken since the last round in one statement.
func (a *API) writeKeyUse(ctx context.Context) {
	used := a.keyUse.take()
	if len(used) == 0 {
		return
	}
	if err := a.p.Store.TouchKeys(ctx, used); err != nil {
		a.p.Log.Warn("keys: could not write when keys were last used", "keys", len(used), "err", err)
	}
}
