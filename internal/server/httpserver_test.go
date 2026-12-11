// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"
)

func TestHTTPServerTimeouts(t *testing.T) {
	hs := httpServer(http.NotFoundHandler(), slog.New(slog.DiscardHandler), func() {})
	if hs.IdleTimeout != 2*time.Minute || hs.ReadHeaderTimeout != 10*time.Second {
		t.Fatalf("idle %v, read header %v; want 2m and 10s", hs.IdleTimeout, hs.ReadHeaderTimeout)
	}
	if hs.ReadTimeout != 0 || hs.WriteTimeout != 0 {
		t.Fatalf("read %v, write %v; want none, so streams and long calls are not cut", hs.ReadTimeout, hs.WriteTimeout)
	}
}

// Shutdown runs onShutdown as it starts: Serve closes the realtime sockets there, which Shutdown never waits for.
func TestHTTPServerOnShutdown(t *testing.T) {
	ran := make(chan struct{})
	hs := httpServer(http.NotFoundHandler(), slog.New(slog.DiscardHandler), func() { close(ran) })
	if err := hs.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown did not run onShutdown")
	}
}
