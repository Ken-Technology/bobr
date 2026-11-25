// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/promptcache"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestCachePlannerIsTheChain: the pipeline's cache plan hook is the cache planner chain built in the
// cache block, so the steps the cache tasks put on its lines run on every chat call.
func TestCachePlannerIsTheChain(t *testing.T) {
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Planner.(promptcache.Chain); !ok {
		t.Fatalf("Parts.Planner is %T, want promptcache.Chain", p.Planner)
	}
}
