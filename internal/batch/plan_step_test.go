// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/batch/plan"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// stepStore is a core.Store no step test calls.
type stepStore struct{ core.Store }

type stepClock struct{}

func (stepClock) Now() time.Time { return time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC) }

// The steps the package builds hold the planner, not plan v0, which stays the default.
func TestPlannerStepRegistered(t *testing.T) {
	b, err := New(Deps{Store: stepStore{}, Registry: new(registry.Memory), MasterKey: make([]byte, 32), Client: &http.Client{},
		Tick: 10 * time.Second, Workers: 32, Clock: stepClock{}, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := b.env.Steps.Planner.(plan.Planner); !ok || !p.StartNow {
		t.Fatalf("the Planner step is %#v, want plan.Planner with StartNow", b.env.Steps.Planner)
	}
	if _, ok := defaultSteps().Planner.(planV0); !ok {
		t.Fatalf("the default Planner step is %T, want planV0", defaultSteps().Planner)
	}
}
