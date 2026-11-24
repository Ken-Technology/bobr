// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

type fakeSpans struct{ simple.Spans }

// The observability parts read as their no-ops while Parts leaves them nil, and as what Parts sets otherwise.
func TestObservabilityHelpers(t *testing.T) {
	a := New(Parts{})
	if got, ok := a.spans().(simple.Spans); !ok || got != (simple.Spans{}) {
		t.Fatalf("spans() = %#v, want simple.Spans{}", a.spans())
	}
	if _, err := a.spans().Test(context.Background(), "demo", "local"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("spans().Test: %v, want not found", err)
	}
	if _, err := a.spans().Replay(context.Background(), "demo", core.ReplayInput{}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("spans().Replay: %v, want not found", err)
	}
	if out := a.ingester().Ingest(context.Background(), core.IngestInput{Project: "demo"}); out.Status != http.StatusNotFound {
		t.Fatalf("ingester().Ingest: %+v, want status 404", out)
	}

	fake := &fakeSpans{}
	if got := New(Parts{Spans: fake}).spans(); got != fake {
		t.Fatalf("spans() with Parts.Spans set = %#v, want the fake", got)
	}
	if _, err := a.savedQuery(context.Background(), core.Principal{}, core.QuerySpec{Saved: "v1"}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("savedQuery: %v, want not found", err)
	}
}

// /metrics and the /otlp tree are API paths.
func TestIsAPIPathObservability(t *testing.T) {
	for path, want := range map[string]bool{
		"/metrics": true, "/otlp": true, "/otlp/v1/traces": true,
		"/metrics/x": false, "/otlpx": false,
	} {
		if got := isAPIPath(path); got != want {
			t.Errorf("isAPIPath(%q) = %v, want %v", path, got, want)
		}
	}
}
