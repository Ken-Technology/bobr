// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// recordingPredictor keeps every input and answers its lanes, none unless set.
type recordingPredictor struct {
	mu     sync.Mutex
	calls  []core.CachePredictInput
	answer []core.LanePrediction
}

func (p *recordingPredictor) Predict(_ context.Context, in core.CachePredictInput) ([]core.LanePrediction, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, in)
	return slices.Clone(p.answer), nil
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

// cacheRoute is batchRoute with cache prices on fake-a's two entries: reads at a tenth of input, writes at three
// times input.
const cacheRoute = `{"route":[{"vendors":[` +
	`{"vendor":"fake-a","vendor_model":"small-1","price":{"input":1,"output":2,"cache_read":0.1,"cache_write":3}},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1,"cache_read":0.05,"cache_write":1.5}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`

// A plan preview asks the cache predictor with its own rows' requests and folds the shares into its estimate, as the
// start check does with the stored rows. So a job whose cap is the preview's estimate starts, though the predicted
// cache writes put that estimate above list price. A preview keeps nothing: the next one asks again.
func TestPreviewAsksCachePredictor(t *testing.T) {
	pred := &recordingPredictor{answer: []core.LanePrediction{{Lane: core.LaneBatch, WriteShare: 0.5}}}
	h := newSched(t, `{}`, func(p *api.Parts) { p.CachePredictor = pred })
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", cacheRoute, "--reason", "r")
	var rows []string
	for i := range 5 {
		rows = append(rows, rowText(fmt.Sprintf("p-%d", i), "tenant-1", "entity-1", fmt.Sprintf("preview text %d of a row", i)))
	}
	preview := func() core.BatchPlan {
		t.Helper()
		s, b := call(t, h.srv, "", "POST", "/v1/batch/plan", createBody(replySpec, rows...))
		var p core.BatchPlan
		if err := json.Unmarshal(b, &p); s != http.StatusOK || err != nil {
			t.Fatalf("plan: %d %v: %s", s, err, b)
		}
		return p
	}

	p := preview()
	asked := pred.asked()
	if len(asked) != 1 || asked[0].Project != h.srv.Project || asked[0].Operation != "support.reply" || asked[0].Variant == "" ||
		len(asked[0].Requests) != 5 {
		t.Fatalf("the preview asked %+v; want once with its 5 requests", asked)
	}
	for i, r := range asked[0].Requests {
		if got := r.Messages[0].Content[0].Text; got != fmt.Sprintf("preview text %d of a row", i) {
			t.Fatalf("request %d is %q", i, got)
		}
	}
	if len(p.Assignments) == 0 || p.Assignments[0].Target.Lane != core.LaneBatch || p.EstUSD <= 0 {
		t.Fatalf("the preview planned %+v; want the rows on batch", p)
	}
	if again := preview(); len(pred.asked()) != 2 || again.EstUSD != p.EstUSD {
		t.Fatalf("a second preview: %d asks in all and est_usd %v; want 2 and %v", len(pred.asked()), again.EstUSD, p.EstUSD)
	}

	spec := fmt.Sprintf(`{"operation":"support.reply","max_cost_usd":%v}`, p.EstUSD)
	job := create(t, h.srv, "", createBody(spec, rows...))
	s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", "")
	jobOf(t, s, b, http.StatusOK)
	if n := len(pred.asked()); n != 3 {
		t.Fatalf("the start check: %d asks in all, want 3", n)
	}
}

// A round's cache step leaves the registry's snapshot as it was: targets.go copies each route entry's price out of
// it, and the shares are folded into the copies only.
func TestCacheLanesLeaveTheSnapshot(t *testing.T) {
	pred := &recordingPredictor{answer: []core.LanePrediction{{Lane: core.LaneBatch, ReadShare: 0.45, WriteShare: 0.1},
		{Lane: core.LaneSync, ReadShare: 0.9, WriteShare: 0.05}}}
	h := newSched(t, `{}`, func(p *api.Parts) { p.CachePredictor = pred })
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", cacheRoute, "--reason", "r")
	var rows []string
	for i := range 5 {
		rows = append(rows, rowText(fmt.Sprintf("s-%d", i), "tenant-1", "entity-1", fmt.Sprintf("snapshot text %d", i)))
	}
	job := h.start(t, replySpec, rows...)
	snap, err := h.srv.Parts.Registry.Snapshot(h.srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(snap.Models["small-1"])
	if err != nil {
		t.Fatal(err)
	}
	h.round(t)
	if len(pred.asked()) != 1 || h.rowsIn(t, job.ID, core.RowRunning) != 5 {
		t.Fatalf("the round asked %d times with %d rows running; want once, and the rows planned", len(pred.asked()),
			h.rowsIn(t, job.ID, core.RowRunning))
	}
	after, err := json.Marshal(snap.Models["small-1"])
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("the snapshot's small-1 changed:\n%s\nwas\n%s", after, before)
	}
	if now, err := h.srv.Parts.Registry.Snapshot(h.srv.Project); err != nil || now != snap {
		t.Fatalf("the registry's snapshot was replaced during the round (%v): the check above read an old one", err)
	}
}
