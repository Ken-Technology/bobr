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
	"strings"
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
	API     *api.API     // the API Build made on Parts; Handler serves its Handler. Jobs run with it.
	Handler http.Handler // counts the requests in flight, so stopping can wait for them

	inFlight sync.WaitGroup
}

// Build wires the parts on st, applies each tweak to them in order, checks the jobs, and builds the API
// and the handler. A job with no name, a name another job has, an Every under a second or no Run is
// an error that names it.
func Build(cfg config.Config, st core.Store, log *slog.Logger, version string, tweaks ...func(*api.Parts)) (*Server, error) {
	p, err := Wire(cfg, st, log, version)
	if err != nil {
		return nil, err
	}
	for _, tweak := range tweaks {
		tweak(&p)
	}
	if err := checkJobs(p.Jobs); err != nil {
		return nil, err
	}
	s := &Server{Parts: p, API: api.New(p)}
	h := s.API.Handler()
	s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.inFlight.Add(1)
		defer s.inFlight.Done()
		// Every write to the client may block at most writeIdle (deadline.go). The deadline is set
		// once before the handler, so one left from an earlier request on a kept-alive connection
		// cuts nothing off, and once after it, for the rest of a buffered answer net/http writes then.
		dw := newDeadlineWriter(w)
		dw.extend()
		h.ServeHTTP(dw, r)
		dw.extend()
	})
	return s, nil
}

// Background starts the work beside the HTTP server (the registry poll, the change webhook delivery
// and one goroutine per job; jobs run only on a Server made by Build) and returns stop. stop ends that
// work and waits for the poll and the delivery. Then, in one window of up to 10 seconds, it waits for
// the requests still in flight (a request that was cut off records its row as it ends) and for each
// job's goroutine, then its Drain. It closes the capture writer (10-second timeout), calls
// Parts.Ledger.Close (10-second timeout) when the Ledger is set, and runs the closers, last added first
// (one shared 10-second window). Call stop after the HTTP server has stopped; calls after the first do
// nothing.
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
	// The change webhook delivery (changehook.Store.Run). A delivery stop cuts off was never counted, so
	// the next start sends it again.
	if r, ok := s.Parts.Store.(interface{ Run(context.Context) }); ok {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Run(ctx)
		}()
	}
	jobs := s.startJobs(ctx)
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			// One window for the requests in flight and the jobs.
			wctx, wcancel := context.WithTimeout(context.Background(), stopWait)
			idle := make(chan struct{})
			go func() { s.inFlight.Wait(); close(idle) }()
			jobsDone := make(chan struct{})
			go func() { s.waitJobs(wctx, jobs); close(jobsDone) }()
			select {
			case <-idle:
			case <-wctx.Done():
				s.Parts.Log.Warn("requests were still running when the ledger closed; their rows may be lost")
			}
			<-jobsDone // returns when wctx ends at the latest
			wcancel()
			if c, ok := s.Parts.Capturer.(interface{ Close(context.Context) error }); ok {
				cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				if err := c.Close(cctx); err != nil {
					s.Parts.Log.Warn("capture writer did not finish", "error", err)
				}
				cancel()
			}
			if s.Parts.Ledger != nil {
				lctx, lcancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer lcancel()
				if err := s.Parts.Ledger.Close(lctx); err != nil {
					s.Parts.Log.Warn("ledger: close", "err", err)
				}
			}
			s.runClosers()
		})
	}
}

// Serve is `bobr serve`: it opens Postgres (retrying while it refuses
// connections), applies the migrations and serves HTTP on cfg.Listen until ctx
// is done. Then it stops accepting requests, lets the ones in flight and the
// open realtime sockets finish for up to cfg.ShutdownTimeout, cuts off the rest
// (each still records its row), stops the background work, closes the ledger
// and the database and returns nil.
func Serve(ctx context.Context, cfg config.Config, log *slog.Logger, version string) error {
	return serve(ctx, cfg, nil, log, version)
}

// ServeOn is Serve on lns, listeners the caller opened, in place of one on cfg.Listen: the caller holds
// the port from before Postgres answers, so no other process can take it meanwhile. bobr up passes one on
// 127.0.0.1 and one on ::1, since localhost may resolve to either. One shutdown stops them all. ServeOn
// closes lns when it returns.
func ServeOn(ctx context.Context, cfg config.Config, lns []net.Listener, log *slog.Logger, version string) error {
	for _, ln := range lns {
		defer ln.Close() // after a start that failed; Shutdown has closed them otherwise
	}
	if len(lns) == 0 {
		return errors.New("ServeOn: no listener")
	}
	return serve(ctx, cfg, lns, log, version)
}

// serve is Serve, on lns when there are any.
func serve(ctx context.Context, cfg config.Config, lns []net.Listener, log *slog.Logger, version string) error {
	st, err := openStore(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	// Listen first: a second process on a port that is taken stops here, before its ledger writer takes
	// the spill file of the process that holds the port.
	if len(lns) == 0 {
		ln, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			return err
		}
		lns = []net.Listener{ln}
	}
	srv, err := Build(cfg, st, log, version)
	if err != nil {
		for _, ln := range lns {
			_ = ln.Close()
		}
		return err
	}
	if cfg.OIDCIssuer != "" && api.NoMembers(ctx, srv.Parts) {
		log.Warn("OpenID Connect sign-in is on and no project has members, so nobody can sign in. " +
			"With an admin key, run: bobr member set <email or @domain> --role admin")
	}
	hs := httpServer(srv.Handler, log)
	// The poll outlives ctx: it stops after the requests in flight have finished.
	stop := srv.Background(context.WithoutCancel(ctx))
	defer stop()

	served := make(chan error, len(lns))
	addrs := make([]string, len(lns))
	for i, ln := range lns {
		go func() { served <- hs.Serve(ln) }()
		addrs[i] = ln.Addr().String()
	}
	log.Info("bobr is serving", "listen", strings.Join(addrs, " "), "version", version)

	select {
	case err := <-served:
		_ = hs.Close() // the other listeners too
		return fmt.Errorf("http: %w", err)
	case <-ctx.Done():
	}
	log.Info("bobr is stopping")
	timeout := cfg.ShutdownTimeout
	if timeout <= 0 {
		timeout = 120 * time.Second // a Config not built by config.Load
	}
	sctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// A realtime socket is a hijacked connection, which Shutdown does not wait for: the sockets drain in the same
	// window. The drain starts once Shutdown has closed the listeners, so a proxy sends a new upgrade to another
	// process rather than to a refusal. It ends when the last socket does, or at the timeout, when it closes the
	// rest; stop then waits for their handlers, which write their rows before the ledger closes. Closers would run
	// too late: after the ledger has closed.
	drained := make(chan struct{})
	hs.RegisterOnShutdown(func() {
		defer close(drained)
		srv.API.DrainRealtime(sctx)
	})
	if err := hs.Shutdown(sctx); err != nil {
		log.Warn("requests still running after BOBR_SHUTDOWN_TIMEOUT were cut off", "timeout", timeout.String(), "err", err)
		_ = hs.Close()
	}
	<-drained
	stop()
	log.Info("bobr stopped")
	return nil
}

// httpServer is the HTTP server of Serve. An idle keep-alive connection is
// closed after 2 minutes and a request's headers must arrive within 10
// seconds, so idle or slow clients cannot hold every connection. There is no
// server-wide write timeout and no whole-request read timeout: streamed answers
// and long AI calls run as long as they need. Each write to a client may block
// at most writeIdle (deadline.go), so a client that stops reading is cut off.
func httpServer(h http.Handler, log *slog.Logger) *http.Server {
	hs := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	return hs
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
