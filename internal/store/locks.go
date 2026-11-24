// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// lockWait bounds connecting and each query on the lock connection, so a connection that died
// silently does not hold the mutex, and every job's round, until TCP gives up.
const lockWait = 5 * time.Second

// locks is the one connection TryLock takes its locks on. An advisory lock belongs to the session that
// took it, so it cannot live on the pool: a pooled connection goes back to whoever asks next. The lock
// needs a real session: a direct connection to Postgres, or a pooler in session mode. A pooler in
// transaction mode hands the session to others and the lock means nothing.
type locks struct {
	mu     sync.Mutex // a pgx.Conn takes one query at a time
	conn   *pgx.Conn  // nil until the first TryLock, and after a query on it failed
	gen    uint64     // counts the connections opened, so an unlock knows whether its connection is still this one
	held   map[string]uint64
	closed bool
}

// TryLock takes the lock named name if no process on this database holds it, and returns the func that
// gives it back. ok is false when another process, or this one, holds it.
func (s *PG) TryLock(ctx context.Context, name string) (unlock func(), ok bool, err error) {
	l := &s.locks
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, false, fmt.Errorf("lock %q: the store is closed", name)
	}
	if _, held := l.held[name]; held {
		return nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, false, fmt.Errorf("lock %q: %w", name, err)
	}
	// A query fails on a connection that broke since the last one, so a failure gets one more try on a
	// new connection.
	for try := 0; ; try++ {
		if l.conn == nil {
			cctx, cancel := context.WithTimeout(ctx, lockWait)
			conn, err := pgx.ConnectConfig(cctx, s.pool.Config().ConnConfig.Copy())
			cancel()
			if err != nil {
				return nil, false, fmt.Errorf("lock %q: connect: %w", name, err)
			}
			l.conn, l.held = conn, map[string]uint64{} // the old locks died with the old connection
			l.gen++
		}
		qctx, cancel := context.WithTimeout(ctx, lockWait)
		err = l.conn.QueryRow(qctx, "SELECT pg_try_advisory_lock(hashtext('bobr.lock'), hashtext($1))", name).Scan(&ok)
		cancel()
		if err == nil {
			break
		}
		// Postgres refused the name (a data exception, such as bytes that are not UTF-8) before taking
		// anything, over a connection that still works: keep it, and the locks on it.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
			return nil, false, fmt.Errorf("lock %q: %w", name, err)
		}
		l.drop()
		if try > 0 || ctx.Err() != nil {
			return nil, false, fmt.Errorf("lock %q: %w", name, err)
		}
	}
	if !ok {
		return nil, false, nil
	}
	gen := l.gen
	l.held[name] = gen
	var once sync.Once
	return func() { once.Do(func() { l.unlock(name, gen) }) }, true, nil
}

// unlock gives back the lock taken on connection gen, when that connection is still open.
func (l *locks) unlock(name string, gen uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if g, ok := l.held[name]; l.conn == nil || !ok || g != gen || l.gen != gen {
		return
	}
	delete(l.held, name)
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	if _, err := l.conn.Exec(ctx, "SELECT pg_advisory_unlock(hashtext('bobr.lock'), hashtext($1))", name); err != nil {
		// Closing the connection is the one sure way to give the lock back: an unlock the server
		// refused or cut off may have left it held, and the name is one Postgres took before.
		l.drop()
	}
}

// drop closes the connection. The caller holds mu.
func (l *locks) drop() {
	if l.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), lockWait)
		_ = l.conn.Close(ctx)
		cancel()
	}
	l.conn, l.held = nil, nil
}

// close closes the connection for good, giving back every lock on it.
func (l *locks) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop()
	l.closed = true
}
