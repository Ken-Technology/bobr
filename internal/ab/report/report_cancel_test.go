// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cancelStore answers LatencySample with two units per arm and ends the report's context as it does, as when
// the client goes away during the read.
type cancelStore struct {
	core.Store
	cancel context.CancelFunc
}

func (s cancelStore) LatencySample(context.Context, string, core.SumsQuery, int) (map[string][]core.UnitSample, error) {
	s.cancel()
	units := []core.UnitSample{{Unit: "u1", LatencyMS: []float64{100}}, {Unit: "u2", LatencyMS: []float64{200}}}
	return map[string][]core.UnitSample{"default": units, "concise": units}, nil
}

// TestPercentilesStopWhenCancelled: once the report's context is done, no arm's bootstrap runs and the
// percentiles answer the context's error.
func TestPercentilesStopWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &computation{ctx: ctx, env: Env{Store: cancelStore{cancel: cancel}}, sp: core.ExperimentSpec{Control: "default"},
		treatments: []string{"concise"}, arms: []string{"default", "concise"}}
	if out, err := c.percentiles("draft-concise", 1); !errors.Is(err, context.Canceled) || out != nil {
		t.Fatalf("percentiles after the context ended = %+v, %v; want none and context.Canceled", out, err)
	}
}
