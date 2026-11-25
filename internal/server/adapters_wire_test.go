// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// The media settings reach the API's parts, and the media client refuses loopback even when vendor URLs may
// reach it (BOBR_OUTBOUND_PRIVATE=allow): a media URL comes from any caller with a call key.
func TestAdaptersWireSettings(t *testing.T) {
	cfg := config.Config{MasterKey: make([]byte, 32), Listen: "127.0.0.1:0", LogLevel: "info", OutboundPrivate: "allow",
		BodyBudget: 512 << 20, MediaMaxBytes: 64 << 20, SpeechMaxBytes: 8 << 20, MediaFetchOff: true}
	srv, err := Build(cfg, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	p := srv.API.Parts()
	if p.MediaMaxBytes != 64<<20 || p.SpeechMaxBytes != 8<<20 || !p.MediaFetchOff {
		t.Errorf("parts: media %d, speech %d, fetch off %v", p.MediaMaxBytes, p.SpeechMaxBytes, p.MediaFetchOff)
	}
	if p.Verdicts != (simple.Verdicts{}) {
		t.Errorf("Verdicts = %T, want simple.Verdicts", p.Verdicts)
	}
	if p.MediaClient == nil {
		t.Fatal("MediaClient is nil")
	}

	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("media")) }))
	defer local.Close()
	resp, err := p.MediaClient.Get(local.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("the media client fetched %s: %d", local.URL, resp.StatusCode)
	}
	if !strings.Contains(err.Error(), "is not an address bobr may call") {
		t.Fatalf("the media client's error is %v, want the outbound client's refusal", err)
	}
}
