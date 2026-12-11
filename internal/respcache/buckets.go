// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Buckets: an operation that samples keeps several answers per key. Every slot of a key shares the key's base
// key (the base_key column); slot 0's key is the base key itself, so an entry written before the operation set
// buckets is its slot 0, and an operation that drops buckets keeps serving it.

// WithBuckets turns on buckets: an operation whose cache policy sets buckets keeps that many answers
// per key, fills a free slot while there is one, then serves one at random.
func WithBuckets() Option {
	return func(c *Cache) { c.slots = &bucketPicker{c: c, intN: rand.IntN} }
}

// SlotKey is the key of slot i of a base key: the base key itself for slot 0, else
// SHA-256("bobr-rc-slot" 0x00 base 0x00 <i in decimal>). The base key is already keyed with the cache
// secret, so a plain hash of it reveals nothing more.
func SlotKey(base []byte, i int) []byte {
	if i == 0 {
		return base
	}
	h := sha256.New()
	h.Write([]byte("bobr-rc-slot"))
	h.Write([]byte{0})
	h.Write(base)
	h.Write([]byte{0})
	h.Write([]byte(strconv.Itoa(i)))
	return h.Sum(nil)
}

// bucketPicker is the SlotPicker of WithBuckets.
type bucketPicker struct {
	c    *Cache
	intN func(n int) int // the random choice among filled slots: rand.IntN, which tests replace
}

// Pick reads the slots of base: the table's entries under it, each replaced by an entry of the same key waiting in
// the write-behind buffer (newer, and not in the table yet when calls come one right after another). It reads the
// buffer first: the writer takes an answer out of the buffer only after writing it to the table, so an answer
// written while the list is in flight is still found in one of the two. A slot is
// filled when its entry is fresh. While one is free, it answers the lowest free slot to fill; once all are filled,
// one at random to serve, read whole from the buffer or the table. A slot swept since the list is filled again.
// An entry that is none of the first n slots (left from a larger setting) is ignored and expires on its own.
// A row that does not decode is a bad entry, as on the plain path: its slot is free, and the row is counted and
// deleted as it was listed. A row whose key had an answer in the buffer before the list is neither: that answer
// replaces it, and may have been written and left the buffer while the list was in flight, which still reported
// the row it replaced.
func (b *bucketPicker) Pick(ctx context.Context, project, scope string, base []byte, n int,
	fresh func(*core.CacheEntry) bool) (*core.CacheEntry, []byte, bool, error) {
	n = min(n, core.MaxCacheBuckets)
	if n < 1 {
		return nil, nil, false, nil
	}
	keys, queued := make([][]byte, n), make([]*core.CacheEntry, n)
	for i := range n {
		keys[i] = SlotKey(base, i)
		queued[i] = b.queued(project, scope, keys[i])
	}
	rows, broken, err := b.c.cfg.Store.ListCacheSlots(ctx, project, scope, base)
	if err != nil {
		return nil, nil, true, err
	}
	for _, r := range broken {
		if i := slices.IndexFunc(keys, func(k []byte) bool { return bytes.Equal(k, r.Key) }); i < 0 || queued[i] == nil {
			b.bad(project, r.Key, r.CreatedAt)
		}
	}
	byKey := make(map[string]*core.CacheEntry, len(rows))
	for i := range rows {
		byKey[string(rows[i].Key)] = &rows[i]
	}
	filled := make([][]byte, 0, n)
	for i, k := range keys {
		e := byKey[string(k)]
		if queued[i] != nil {
			e = queued[i]
		}
		if e == nil || !fresh(e) {
			return nil, k, true, nil // the lowest free slot
		}
		filled = append(filled, k)
	}
	k := filled[b.intN(len(filled))]
	if q := b.queued(project, scope, k); q != nil {
		return q, nil, true, nil
	}
	e, err := b.c.cfg.Store.GetCacheEntry(ctx, project, scope, k)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil, k, true, nil // swept since the list: fill it again
	case errors.Is(err, core.ErrInvalid):
		b.bad(project, k, time.Time{})
		return nil, k, true, nil // no longer decodes: fill it again
	case err != nil:
		return nil, nil, true, err
	}
	return e, nil, true, nil
}

// queued is the entry waiting in the write-behind buffer under key, when it is of project and scope. The buffer
// is keyed by key alone; a key already pins both, so this is a guard.
func (b *bucketPicker) queued(project, scope string, key []byte) *core.CacheEntry {
	if e := b.c.queued(key); e != nil && e.Project == project && e.Scope == scope {
		return e
	}
	return nil
}

// bad counts key's row, which does not decode, as a bad entry and deletes it, unless an answer under key waits in
// the buffer: that answer replaces the row. With createdAt set, the delete is of the row created then only, so an
// answer that replaced it and left the buffer since, in this process or another, stays; a zero createdAt deletes
// whatever row is under key.
func (b *bucketPicker) bad(project string, key []byte, createdAt time.Time) {
	if b.c.queued(key) != nil {
		return
	}
	b.c.badEntries.Add(1)
	b.c.enqueue(write{project: project, key: key, createdAt: createdAt})
}
