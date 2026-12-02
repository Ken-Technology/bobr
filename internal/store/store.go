// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PG is the Postgres implementation of core.Store.
type PG struct {
	pool  *pgxpool.Pool
	keys  *pgxpool.Pool // the key check's own connections, at most Options.KeyConns: FindKey reads only these
	locks locks         // TryLock's own connection (locks.go)

	budgets budgetCount // budgets: the count hook and its order, in budget_count.go
}

var _ core.Store = (*PG)(nil)

// ErrNotBuilt is what a store method answers while the task that builds it has not merged.
// It wraps core.ErrNotFound, so the API answers 404 and a reader may treat it as "none yet";
// errors.Is(err, ErrNotBuilt) tells it apart from a real miss.
var ErrNotBuilt = core.Errorf(core.ErrNotFound, "not built yet")

// Advisory lock keys. Migrate holds the first on one connection for the whole
// run; CreateProject holds the second until its transaction ends.
const (
	migrateLock   int64 = 0x626f62726d696772 // "bobrmigr"
	bootstrapLock int64 = 0x626f6272626f6f74 // "bobrboot"
)

// DefaultKeyConns is how many connections the key check holds at most beside the pool when Options.KeyConns is 0:
// the default of BOBR_KEY_CHECK_CONNS (config.DefaultKeyCheckConns).
const DefaultKeyConns = 2

// Options are OpenWith's settings beyond the URL. The zero value takes each default.
type Options struct {
	// KeyConns is how many connections the key check holds at most beside the pool; 0 means DefaultKeyConns. The
	// API looks up the key of each request that sends one this process holds (FindKey), so a revoke on any process
	// stops it everywhere at once. On its own connections that lookup never waits behind slow queries or ledger
	// writes on a small pool, and never holds a connection they need. A lookup is about one round trip, and the API
	// shares one among the concurrent requests that send the same key, so these connections answer about KeyConns
	// lookups of different keys per round trip; past that, lookups wait for one of them.
	KeyConns int
}

// Open is OpenWith with the default Options.
func Open(ctx context.Context, databaseURL string) (*PG, error) {
	return OpenWith(ctx, databaseURL, Options{})
}

// OpenWith connects to databaseURL and pings it once. It does not migrate. Beside the pool the URL configures, it
// opens up to o.KeyConns connections for FindKey, the first when the first key is read.
func OpenWith(ctx context.Context, databaseURL string, o Options) (*PG, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	cfg := pool.Config()
	cfg.MaxConns, cfg.MinConns, cfg.MinIdleConns = int32(cmp.Or(o.KeyConns, DefaultKeyConns)), 0, 0
	keys, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &PG{pool: pool, keys: keys}, nil
}

// Close closes every connection, TryLock's and the key check's included.
func (s *PG) Close() {
	s.locks.close()
	s.keys.Close()
	s.pool.Close()
}

// Pool returns the connection pool, for tests and for later store files.
func (s *PG) Pool() *pgxpool.Pool { return s.pool }

// migration is one embedded SQL file.
type migration struct {
	version int
	file    string
}

// migrations lists the embedded files by version: the number before the first "_" of the name.
func migrations() ([]migration, error) {
	entries, err := fs.ReadDir(Migrations, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	seen := map[int]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		num, _, _ := strings.Cut(name, "_")
		v, err := strconv.Atoi(num)
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("migration %s: the name must start with a version number and _", name)
		}
		if other, ok := seen[v]; ok {
			return nil, fmt.Errorf("migrations %s and %s have the same version %d", other, name, v)
		}
		seen[v] = name
		out = append(out, migration{version: v, file: path.Join("migrations", name)})
	}
	slices.SortFunc(out, func(a, b migration) int { return a.version - b.version })
	return out, nil
}

// Migrate applies every embedded migration that schema_migrations does not list
// yet, in version order, each in its own transaction with its schema_migrations
// row. The whole run holds an advisory lock, so two processes that start
// together apply each migration once.
func (s *PG) Migrate(ctx context.Context) error {
	files, err := migrations()
	if err != nil {
		return err
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLock); err != nil {
		return fmt.Errorf("migrate: lock: %w", err)
	}
	defer func() {
		uctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(uctx, "SELECT pg_advisory_unlock($1)", migrateLock); err != nil {
			// A session lock lives as long as its connection: never hand this one back to the pool.
			_ = conn.Conn().Close(uctx)
		}
	}()

	applied := map[int]bool{}
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT to_regclass('public.schema_migrations') IS NOT NULL").Scan(&exists); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if exists {
		rows, _ := conn.Query(ctx, "SELECT version FROM schema_migrations")
		versions, err := pgx.CollectRows(rows, pgx.RowTo[int32])
		if err != nil {
			return fmt.Errorf("migrate: read schema_migrations: %w", err)
		}
		for _, v := range versions {
			applied[int(v)] = true
		}
	}

	for _, m := range files {
		if applied[m.version] {
			continue
		}
		sql, err := Migrations.ReadFile(m.file)
		if err != nil {
			return err
		}
		err = pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			// No arguments: the simple protocol runs every statement of the file.
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", m.version)
			return err
		})
		if err != nil {
			return fmt.Errorf("migrate: %s: %w", path.Base(m.file), err)
		}
	}
	return nil
}

// CreateProject creates a project, its first admin key and that key's change row in one transaction.
func (s *PG) CreateProject(ctx context.Context, name string, admin core.APIKey, sha256Hex string, onlyIfFirst bool) (*core.Change, error) {
	switch {
	case !core.ValidName(name):
		return nil, invalidName("project", name)
	case admin.Name == "":
		return nil, core.Errorf(core.ErrInvalid, "the admin key needs a name")
	case admin.Role != core.RoleAdmin:
		return nil, core.Errorf(core.ErrInvalid, "a project's first key must have role admin, not %q", admin.Role)
	case admin.Project != name:
		return nil, core.Errorf(core.ErrInvalid, "the admin key belongs to project %q, not %q", admin.Project, name)
	}
	var ch *core.Change
	// writeTx takes the new project's change lock first and this bootstrap lock
	// second. No transaction takes them the other way round, so they cannot deadlock.
	err := s.writeTx(ctx, []string{name}, func(tx pgx.Tx) error {
		// Every bootstrap runs one at a time, across server processes too.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", bootstrapLock); err != nil {
			return err
		}
		if onlyIfFirst {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM projects)").Scan(&exists); err != nil {
				return err
			}
			if exists {
				return core.Errorf(core.ErrExists, "a project already exists")
			}
		}
		if _, err := tx.Exec(ctx, "INSERT INTO projects (name) VALUES ($1)", name); err != nil {
			return pgError(err, "", fmt.Sprintf("project %s already exists", name))
		}
		if err := insertKey(ctx, tx, admin, sha256Hex); err != nil {
			return err
		}
		var err error
		ch, err = insertChange(ctx, tx, core.Change{
			Project: name, Kind: core.KindKey, Name: admin.Name, Version: 1,
			After:  keyJSON(admin),
			Reason: "project created", Actor: "bootstrap", ActorKind: "bootstrap",
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// ListProjects returns every project name, sorted.
func (s *PG) ListProjects(ctx context.Context) ([]string, error) {
	rows, _ := s.pool.Query(ctx, `SELECT name FROM projects ORDER BY name COLLATE "C"`)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if names == nil {
		names = []string{}
	}
	return names, nil
}

// errDryRun is what a writeTx function returns to roll back with no error: a dry run writes nothing.
var errDryRun = errors.New("dry run")

// writeTx runs fn in a write transaction and commits when fn returns nil.
// Every write transaction on the pool goes through it, so none can miss either
// rule (Migrate runs on its own connection and sets the same level itself):
//   - The isolation level is READ COMMITTED, set and never taken from the
//     server's default. The bootstrap guard and the version checks rely on it.
//   - Its first statements take the change lock of each project in projects,
//     sorted and once each (lockProjectWrites).
func (s *PG) writeTx(ctx context.Context, projects []string, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	projects = slices.Clone(projects)
	slices.Sort(projects)
	for _, p := range slices.Compact(projects) {
		if err := lockProjectWrites(ctx, tx, p); err != nil {
			return err
		}
	}
	if err := fn(tx); err != nil {
		if errors.Is(err, errDryRun) {
			return nil
		}
		return err
	}
	return tx.Commit(ctx)
}

// lockProjectWrites makes one project's change ids commit in order, so LastChangeID is a true high-water mark.
// The lock is held until the transaction ends.
func lockProjectWrites(ctx context.Context, tx pgx.Tx, project string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('bobr.changes'), hashtext($1))", project)
	return err
}

// insertChange writes one change row in tx and returns c with its ID and CreatedAt.
// Every write that changes something goes through it, inside writeTx with c.Project locked.
func insertChange(ctx context.Context, tx pgx.Tx, c core.Change) (*core.Change, error) {
	err := tx.QueryRow(ctx, `
		INSERT INTO registry_changes (project, kind, name, version, before, after, reason, actor, actor_kind, on_behalf_of, revert_of)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, created_at`,
		c.Project, string(c.Kind), c.Name, c.Version, jsonArg(c.Before), jsonArg(c.After),
		c.Reason, c.Actor, c.ActorKind, c.OnBehalfOf, c.RevertOf,
	).Scan(&c.ID, &c.CreatedAt)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return &c, nil
}

// jsonArg is a jsonb query argument: SQL NULL for an empty value.
func jsonArg(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

func invalidName(what, name string) error {
	return core.Errorf(core.ErrInvalid, "%s name %q must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit", what, name)
}

// pgError maps a database error to a core error: no row is ErrNotFound with
// the message notFound, a foreign-key violation (the project does not exist)
// is ErrNotFound, and a unique violation is ErrExists with the message exists.
// Other errors pass through.
func pgError(err error, notFound, exists string) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if notFound == "" {
			notFound = "not found"
		}
		return core.Errorf(core.ErrNotFound, "%s", notFound)
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		return core.Errorf(core.ErrNotFound, "the project does not exist")
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		if exists == "" {
			exists = "already exists"
		}
		return core.Errorf(core.ErrExists, "%s", exists)
	}
	return err
}
