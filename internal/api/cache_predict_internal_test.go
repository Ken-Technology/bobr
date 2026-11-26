// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cachePredictCounter counts its predictions and answers one sync row.
type cachePredictCounter struct{ n atomic.Int64 }

func (c *cachePredictCounter) Predict(context.Context, core.CachePredictInput) ([]core.LanePrediction, error) {
	c.n.Add(1)
	return []core.LanePrediction{{Lane: core.LaneSync, Calls: 1}}, nil
}

// TestCachePredictBodyBudget checks that a prediction's body is read through the call bodies' budget: it gets
// 503 limited when there is no room, without reaching the predictor or counting toward the 10 a minute, and
// holds its share until its request ends.
func TestCachePredictBodyBudget(t *testing.T) {
	pred := &cachePredictCounter{}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, CachePredictor: pred})
	old := bodyWait
	t.Cleanup(func() { bodyWait = old })
	bodyWait = 50 * time.Millisecond
	const body = `{"operation":"support.reply","requests":[{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}],"lanes":["sync"]}`
	predict := func() (*httptest.ResponseRecorder, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		rec := httptest.NewRecorder()
		a.cachePredict(rec, httptest.NewRequest("POST", "/admin/v1/cache/predict", strings.NewReader(body)).WithContext(ctx))
		return rec, cancel
	}

	if !a.bodies.TryAcquire(bodyBudget) { // the test holds the whole budget
		t.Fatal("the budget is not free")
	}
	rec, done := predict()
	done()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"limited"`) {
		t.Fatalf("no room: %d %s, want 503 limited", rec.Code, rec.Body)
	}
	if pred.n.Load() != 0 {
		t.Fatal("a body with no room reached the predictor")
	}
	a.bodies.Release(bodyBudget)

	rec, done = predict()
	if rec.Code != http.StatusOK || pred.n.Load() != 1 {
		t.Fatalf("with room: %d %s, %d predictions, want 200 and 1", rec.Code, rec.Body, pred.n.Load())
	}
	if a.bodies.TryAcquire(bodyBudget) {
		t.Fatal("the whole budget was free while the prediction's request was open")
	}
	done()
	deadline := time.Now().Add(2 * time.Second)
	for !a.bodies.TryAcquire(bodyBudget) {
		if time.Now().After(deadline) {
			t.Fatal("the body's share was not given back when its request ended")
		}
		time.Sleep(time.Millisecond)
	}
	a.bodies.Release(bodyBudget)

	// A body over 64 MiB is refused before it is read.
	r := httptest.NewRequest("POST", "/admin/v1/cache/predict", strings.NewReader("{}"))
	r.ContentLength = cachePredictBodyLimit + 1
	rec = httptest.NewRecorder()
	a.cachePredict(rec, r)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "larger than 64 MiB") {
		t.Fatalf("a body over 64 MiB: %d %s", rec.Code, rec.Body)
	}
	// Only the one prediction that ran counts: 9 more are let in, then the 11th is refused.
	for i := range 10 {
		rec, done := predict()
		done()
		if want := http.StatusOK; i == 9 {
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("prediction 11: %d %s, want 429", rec.Code, rec.Body)
			}
		} else if rec.Code != want {
			t.Fatalf("prediction %d: %d %s, want 200", i+2, rec.Code, rec.Body)
		}
	}
}
