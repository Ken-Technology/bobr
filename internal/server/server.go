// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package server builds bobr from its parts and runs `bobr serve`.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Server is bobr's parts and the HTTP handler built on them.
type Server struct {
	Parts   api.Parts
	Handler http.Handler
}

// Build wires the parts on st, applies each tweak to them in order, and builds the handler.
func Build(cfg config.Config, st core.Store, log *slog.Logger, version string, tweaks ...func(*api.Parts)) (*Server, error) {
	p, err := Wire(cfg, st, log, version)
	if err != nil {
		return nil, err
	}
	for _, tweak := range tweaks {
		tweak(&p)
	}
	return &Server{Parts: p, Handler: api.New(p).Handler()}, nil
}

// Background starts the work beside the HTTP server (the registry poll) and returns stop,
// which ends that work, waits for it, then calls Parts.Ledger.Close (10-second timeout) when the Ledger is set.
func (s *Server) Background(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	if s.Parts.Registry != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Parts.Registry.Run(ctx)
		}()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			if s.Parts.Ledger != nil {
				lctx, lcancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer lcancel()
				if err := s.Parts.Ledger.Close(lctx); err != nil {
					s.Parts.Log.Warn("ledger: close", "err", err)
				}
			}
		})
	}
}

// Serve is `bobr serve`: it opens Postgres (retrying while it refuses
// connections), applies the migrations and serves HTTP on cfg.Listen until ctx
// is done. Then it stops accepting requests, lets the ones in flight finish for
// up to 10 seconds, stops the background work, closes the database and
// returns nil.
func Serve(ctx context.Context, cfg config.Config, log *slog.Logger, version string) error {
	st, err := openStore(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	srv, err := Build(cfg, st, log, version)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	hs := httpServer(srv.Handler, log)
	// The poll outlives ctx: it stops after the requests in flight have finished.
	stop := srv.Background(context.WithoutCancel(ctx))
	defer stop()

	served := make(chan error, 1)
	go func() { served <- hs.Serve(ln) }()
	log.Info("bobr is serving", "listen", ln.Addr().String(), "version", version)

	select {
	case err := <-served:
		return fmt.Errorf("http: %w", err)
	case <-ctx.Done():
	}
	log.Info("bobr is stopping")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil {
		log.Warn("requests still running after 10 seconds were cut off", "err", err)
		_ = hs.Close()
	}
	stop()
	log.Info("bobr stopped")
	return nil
}

// httpServer is the HTTP server of Serve. An idle keep-alive connection is
// closed after 2 minutes and a request's headers must arrive within 10
// seconds, so idle or slow clients cannot hold every connection. There is no
// write timeout and no whole-request read timeout: streamed answers and long
// AI calls run as long as they need.
func httpServer(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

// openStore opens the database, retrying once a second for up to 30 seconds
// while it refuses connections, so bobr can start beside a database that is
// still booting. Any other error, such as a wrong password, fails at once.
func openStore(ctx context.Context, databaseURL string, log *slog.Logger) (*store.PG, error) {
	if _, err := pgxpool.ParseConfig(databaseURL); err != nil {
		return nil, fmt.Errorf("BOBR_DATABASE_URL: %w", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		st, err := store.Open(ctx, databaseURL)
		if err == nil {
			return st, nil
		}
		if !notReady(err) || time.Now().After(deadline) || ctx.Err() != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		log.Warn("database is not ready; retrying in a second", "err", err)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("database: %w", err)
		case <-time.After(time.Second):
		}
	}
}

// notReady reports whether a connect error means the database is not up yet:
// the server could not be reached, or it answered that it is starting up.
func notReady(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "57P03" // cannot_connect_now: starting up
	}
	return true
}
