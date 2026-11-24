// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestServeMigratesServesAndStops(t *testing.T) {
	dbURL := testdb.NewEmpty(t)
	listen := freePort(t)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	cfg := config.Config{DatabaseURL: dbURL, Listen: listen, MasterKey: key, LogLevel: "info",
		OIDCIssuer: "https://id.example.com", OIDCClientID: "bobr", PublicURL: "https://bobr.example.com"}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, cfg, slog.New(slog.DiscardHandler), "test") }()

	var body string
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + listen + "/healthz")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				body = strings.TrimSpace(string(b))
				break
			}
		}
		select {
		case err := <-done:
			t.Fatalf("Serve returned early: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /healthz did not answer 200 within 5 seconds: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if body != `{"ok":true,"sign_in":"oidc"}` {
		t.Fatalf("healthz = %s", body)
	}

	conn, err := pgx.Connect(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	rows, _ := conn.Query(context.Background(), `SELECT version FROM schema_migrations ORDER BY version`)
	versions, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil || len(versions) != 1 || versions[0] != 1 {
		t.Fatalf("schema_migrations: %v %v", versions, err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v, want nil", err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("Serve did not return within 12 seconds of the cancel")
	}
}

func TestServeRefusesABadDatabaseURL(t *testing.T) {
	cfg := config.Config{DatabaseURL: "postgres://%zz", Listen: "127.0.0.1:0", MasterKey: make([]byte, 32)}
	start := time.Now()
	if err := server.Serve(context.Background(), cfg, slog.New(slog.DiscardHandler), "test"); err == nil {
		t.Fatal("Serve with a bad database URL returned nil")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("Serve retried a database URL that does not parse")
	}
}

func TestServeStopsRetryingOnCancel(t *testing.T) {
	// Nothing listens on this port, so the database refuses connections.
	cfg := config.Config{DatabaseURL: "postgres://postgres:x@" + freePort(t) + "/postgres?sslmode=disable",
		Listen: "127.0.0.1:0", MasterKey: make([]byte, 32)}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := server.Serve(ctx, cfg, slog.New(slog.DiscardHandler), "test"); err == nil {
		t.Fatal("Serve with no database returned nil")
	}
	if d := time.Since(start); d < time.Second || d > 5*time.Second {
		t.Fatalf("Serve returned after %v; want it to retry, then stop soon after the cancel", d)
	}
}
