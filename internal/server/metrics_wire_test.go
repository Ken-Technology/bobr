// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/metrics"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestMetricsWired: Parts.Metrics holds the call metrics observer, which is also in the observer chain, and
// the ledger writer's counters.
func TestMetricsWired(t *testing.T) {
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	var obs *metrics.Observer
	var led *metrics.Ledger
	for _, src := range p.Metrics {
		switch s := src.(type) {
		case *metrics.Observer:
			obs = s
		case metrics.Ledger:
			led = &s
		}
	}
	if obs == nil {
		t.Errorf("Parts.Metrics = %#v, want a *metrics.Observer", p.Metrics)
	}
	chain, ok := p.Observer.(simple.Observers)
	inChain := slices.ContainsFunc(chain, func(o core.CallObserver) bool { m, ok := o.(*metrics.Observer); return ok && m == obs })
	if !ok || obs == nil || !inChain {
		t.Errorf("Parts.Observer = %#v, want simple.Observers holding the metrics observer", p.Observer)
	}
	if led == nil {
		t.Fatalf("Parts.Metrics = %#v, want a metrics.Ledger", p.Metrics)
	}
	if ms := led.Metrics(); len(ms) != 5 || ms[0].Name != "bobr_ledger_recorded_total" {
		t.Errorf("the ledger's metrics = %+v, want its five counters", ms)
	}
}
