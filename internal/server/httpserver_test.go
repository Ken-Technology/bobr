// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"net/http"
	"testing"
	"time"
)

func TestHTTPServerTimeouts(t *testing.T) {
	hs := httpServer(http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	if hs.IdleTimeout != 2*time.Minute || hs.ReadHeaderTimeout != 10*time.Second {
		t.Fatalf("idle %v, read header %v; want 2m and 10s", hs.IdleTimeout, hs.ReadHeaderTimeout)
	}
	if hs.ReadTimeout != 0 || hs.WriteTimeout != 0 {
		t.Fatalf("read %v, write %v; want none, so streams and long calls are not cut", hs.ReadTimeout, hs.WriteTimeout)
	}
}
