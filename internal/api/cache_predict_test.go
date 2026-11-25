// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cachePredictFake answers rows or err, and records what it got. With wait set, it closes started on its
// first call and waits for wait to close.
type cachePredictFake struct {
	mu      sync.Mutex
	got     []core.CachePredictInput
	rows    []core.LanePrediction
	err     error
	wait    chan struct{}
	started chan struct{}
	once    sync.Once
}

func (f *cachePredictFake) Predict(ctx context.Context, in core.CachePredictInput) ([]core.LanePrediction, error) {
	f.mu.Lock()
	f.got = append(f.got, in)
	rows, err, wait := f.rows, f.err, f.wait
	f.mu.Unlock()
	if wait != nil {
		f.once.Do(func() { close(f.started) })
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return rows, err
}

// setErr makes the next calls answer err.
func (f *cachePredictFake) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// inputs is what the fake got so far.
func (f *cachePredictFake) inputs() []core.CachePredictInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

const cachePredictBody = `{"operation":"support.reply","requests":[{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}],"lanes":["sync","batch"]}`

func cachePredictStart(t *testing.T, f core.CachePredictor) *servertest.Server {
	t.Helper()
	return servertest.Start(t, func(p *api.Parts) { p.CachePredictor = f })
}

func TestCachePredictRoute(t *testing.T) {
	cost := 0.0123
	f := &cachePredictFake{rows: []core.LanePrediction{
		{Lane: core.LaneSync, Calls: 1, ReadShare: 0.625, WriteShare: 0.25, PromptTokens: 1024, ReadTokens: 640, WriteTokens: 256, InputCostUSD: &cost},
		{Lane: core.LaneBatch, Calls: 1, ReadShare: 0.3125, WriteShare: 0.25, PromptTokens: 1024, ReadTokens: 320, WriteTokens: 256, Estimate: true},
	}}
	srv := cachePredictStart(t, f)
	resp, body := srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s, want 200", resp.StatusCode, body)
	}
	var out struct {
		Lanes []core.LanePrediction `json:"lanes"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !reflect.DeepEqual(out.Lanes, f.rows) {
		t.Fatalf("answer %s (%v), want the fake's two rows", body, err)
	}
	var raw map[string][]map[string]any
	if err := json.Unmarshal(body, &raw); err != nil || len(raw) != 1 || raw["lanes"][1]["input_cost_usd"] != nil {
		t.Errorf("answer %s: want only lanes, and a null batch cost", body)
	}
	got := f.inputs()
	if len(got) != 1 {
		t.Fatalf("the predictor got %d calls, want 1", len(got))
	}
	in := got[0]
	if in.Project != "demo" || in.Operation != "support.reply" || in.Variant != "" || len(in.Requests) != 1 ||
		in.Requests[0].Messages[0].Content[0].Text != "hi" || !slices.Equal(in.Lanes, []string{"sync", "batch"}) {
		t.Errorf("the predictor got %+v", in)
	}

	resp, body = srv.Do(t, "POST", "/admin/v1/cache/predict", "not json")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")

	f.setErr(core.Errorf(core.ErrInvalid, "lanes: sync is listed twice"))
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "lanes: sync is listed twice")

	f.setErr(core.Errorf(core.ErrNotFound, "operation support.nope does not exist"))
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "operation support.nope does not exist")
}

func TestCachePredictLimits(t *testing.T) {
	f := &cachePredictFake{wait: make(chan struct{}), started: make(chan struct{})}
	srv := cachePredictStart(t, f)
	first := make(chan int, 1)
	go func() {
		resp, _ := srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody)
		first <- resp.StatusCode
	}()
	select {
	case <-f.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the first prediction never started")
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody)
	wantError(t, resp, body, http.StatusTooManyRequests, "limited", "one prediction at a time per project: try again in a second")
	if got := resp.Header.Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After %q, want 1", got)
	}
	close(f.wait)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("the first prediction answered %d, want 200", code)
	}
	for i := range 9 {
		if resp, body := srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody); resp.StatusCode != http.StatusOK {
			t.Fatalf("prediction %d after the first: %d %s, want 200", i+2, resp.StatusCode, body)
		}
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody)
	wantError(t, resp, body, http.StatusTooManyRequests, "limited", "10 predictions a minute per project: try again later")
	if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || n < 1 || n > 60 {
		t.Errorf("Retry-After %q, want 1 to 60", resp.Header.Get("Retry-After"))
	}
	if n := len(f.inputs()); n != 10 {
		t.Errorf("the predictor ran %d times, want 10: a refused request must not reach it", n)
	}
}

func TestCachePredictNotBuiltWhenNil(t *testing.T) {
	srv := cachePredictStart(t, nil)
	resp, body := srv.Do(t, "POST", "/admin/v1/cache/predict", cachePredictBody)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "POST /admin/v1/cache/predict is not built yet")
}

func TestCachePredictWired(t *testing.T) {
	srv := servertest.Start(t)
	if _, ok := srv.Parts.CachePredictor.(*promptcache.Lanes); !ok {
		t.Fatalf("CachePredictor is %T, want *promptcache.Lanes", srv.Parts.CachePredictor)
	}
	// With no fingerprinter on this server yet, or with one, an empty body is refused before any prediction.
	resp, body := srv.Do(t, "POST", "/admin/v1/cache/predict", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
}
