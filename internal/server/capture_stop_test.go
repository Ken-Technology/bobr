// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"crypto/rand"
	"log/slog"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// Background's stop closes the capture writer: it takes captures before the stop and none after.
func TestCaptureWriterClosedByStop(t *testing.T) {
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	s, err := server.Build(config.Config{MasterKey: master, Listen: "127.0.0.1:0"}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	stop := s.Background(context.Background())
	row := core.CallRow{CallID: core.NewID(), Project: "capture-stop", Status: "ok"}
	if !s.Parts.Capturer.Capture(context.Background(), row, []byte("ask"), []byte("answer")) {
		t.Fatal("the wired capturer refused a capture before the stop")
	}
	stop()
	row.CallID = core.NewID()
	if s.Parts.Capturer.Capture(context.Background(), row, []byte("ask"), []byte("answer")) {
		t.Fatal("the capturer took a capture after the stop")
	}
}
