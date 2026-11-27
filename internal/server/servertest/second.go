// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"context"
	"log/slog"
	"maps"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Second starts a second bobr process on s's database with s's master key, as two replicas behind one load
// balancer run: it opens its own store on the same database, builds a server with the tweaks, runs Background
// and serves it behind its own httptest server, and stops it all when the test ends. The Server it returns
// shares s's project, admin key and HOME; its URL, Env["BOBR_URL"], Store and Parts are the second process's.
func (s *Server) Second(t testing.TB, tweaks ...func(*api.Parts)) *Server {
	t.Helper()
	if s.masterKey == nil {
		t.Fatal("servertest: Second needs a Server that Start or StartEmpty made")
	}
	st, err := store.Open(context.Background(), s.Store.Pool().Config().ConnString())
	if err != nil {
		t.Fatalf("servertest: second process: open the store: %v", err)
	}
	t.Cleanup(st.Close)
	log := slog.New(slog.DiscardHandler)
	if os.Getenv("BOBR_TEST_LOG") != "" {
		log = slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})).With("process", "second")
	}
	cfg := config.Config{MasterKey: s.masterKey, Listen: "127.0.0.1:0", LogLevel: "info"}
	rounds := &stateRounds{}
	srv, err := server.Build(cfg, st, withCaptured(log), "test", append(slices.Clone(tweaks), rounds.watch)...)
	if err != nil {
		t.Fatalf("servertest: second process: build: %v", err)
	}
	stop := srv.Background(context.Background())
	hs := httptest.NewServer(srv.Handler)
	t.Cleanup(func() {
		hs.Close()
		stop()
	})
	env := maps.Clone(s.Env)
	env["BOBR_URL"] = hs.URL
	return &Server{
		URL:       hs.URL,
		Project:   s.Project,
		AdminKey:  s.AdminKey,
		Home:      s.Home,
		Env:       env,
		Store:     st,
		Parts:     srv.Parts,
		masterKey: s.masterKey,
		rounds:    rounds,
	}
}
