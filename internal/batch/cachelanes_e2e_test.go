// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// recordingPredictor keeps every input and answers no lane.
type recordingPredictor struct {
	mu    sync.Mutex
	calls []core.CachePredictInput
}

func (p *recordingPredictor) Predict(_ context.Context, in core.CachePredictInput) ([]core.LanePrediction, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, in)
	return nil, nil
}

func (p *recordingPredictor) asked() []core.CachePredictInput {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

// A scheduler round asks the server's cache predictor once for the job's group: the job's project, operation and
// resolved variant, the lanes of its targets, and the request text of its first 100 rows, opened from the store.
// With no lane predicted the plan is what it was: every row on fake-a's batch entry.
func TestRoundAsksCachePredictor(t *testing.T) {
	pred := &recordingPredictor{}
	h := newSched(t, `{}`, func(p *api.Parts) { p.CachePredictor = pred })
	var rows []string
	for i := range 250 {
		rows = append(rows, rowText(fmt.Sprintf("c-%03d", i), "tenant-1", "entity-1", fmt.Sprintf("sample text %03d", i)))
	}
	job := h.start(t, replySpec, rows...)
	h.round(t)

	asked := pred.asked()
	if len(asked) != 1 {
		t.Fatalf("the predictor was asked %d times, want 1", len(asked))
	}
	in := asked[0]
	if in.Project != h.srv.Project || in.Operation != "support.reply" || in.Variant == "" ||
		!slices.Equal(in.Lanes, []string{core.LaneBatch, core.LaneSync}) || len(in.Requests) != 100 {
		t.Fatalf("the predictor was asked project %q, operation %q, variant %q, lanes %v, %d requests", in.Project, in.Operation,
			in.Variant, in.Lanes, len(in.Requests))
	}
	for i, r := range in.Requests {
		if got := r.Messages[0].Content[0].Text; got != fmt.Sprintf("sample text %03d", i) {
			t.Fatalf("request %d is %q", i, got)
		}
	}
	if n := h.rowsIn(t, job.ID, core.RowRunning); n != 250 {
		t.Fatalf("%d rows running, want 250", n)
	}
	for _, c := range h.chunks(t, job.ID) {
		if c.Lane != core.LaneBatch || c.Vendor != "fake-a" {
			t.Errorf("chunk on %s@%s, want fake-a@batch", c.Vendor, c.Lane)
		}
	}
}
