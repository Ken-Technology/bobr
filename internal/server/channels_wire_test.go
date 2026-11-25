// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/notify"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestChannelsWired: the notifier is the channels notifier, it is a metrics source, and the health job runs in
// every process once a minute.
func TestChannelsWired(t *testing.T) {
	srv, err := Build(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	p := srv.API.Parts()
	channels, ok := p.Notifier.(*notify.Notifier)
	if !ok {
		t.Fatalf("Parts.Notifier is %T, want *notify.Notifier", p.Notifier)
	}
	if !slices.ContainsFunc(p.Metrics, func(m core.MetricsSource) bool { return m == core.MetricsSource(channels) }) {
		t.Error("Parts.Metrics does not hold the notifier")
	}
	var health []api.Job
	for _, j := range p.Jobs {
		if j.Name == "observability.health" {
			health = append(health, j)
		}
	}
	if len(health) != 1 || health[0].Every != time.Minute || !health[0].PerProcess || health[0].Run == nil {
		t.Fatalf("observability.health jobs: %+v, want one, every minute, per process", health)
	}
	if err := health[0].Run(context.Background(), srv.API); err != nil {
		t.Fatalf("a health round: %v", err)
	}
}
