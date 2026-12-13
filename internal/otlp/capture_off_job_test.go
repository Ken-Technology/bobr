// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
)

// jobStore is a store whose earlier spans take scans reads, with pending traces by project, and which records what
// ApplyCaptureOff gets: each project's traces, and what its filter keeps of a span with app.flag.
type jobStore struct {
	core.Store
	mu      sync.Mutex
	scans   int
	reads   int
	pending map[string][]string
	failFor string
	applied map[string][]string
	kept    map[string]map[string]string
}

func (s *jobStore) ScanCaptureOff(context.Context, int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	return s.reads >= s.scans, nil
}

func (s *jobStore) PendingCaptureOff(context.Context, int) (map[string][]string, error) {
	return s.pending, nil
}

func (s *jobStore) ApplyCaptureOff(_ context.Context, project string, ids []string, filter func(*core.SpanRecord)) (int, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := core.SpanRecord{Name: "tool", Type: core.SpanTypeTool, Attributes: map[string]string{"app.flag": "on", "app.note": "my invoice"}}
	filter(&r)
	s.applied[project], s.kept[project] = slices.Clone(ids), r.Attributes
	if project == s.failFor {
		return 0, 0, errors.New("the database went away")
	}
	return 1, 1, nil
}

// jobRegistry answers the snapshot of a project whose keep_attributes holds app.flag, and fails for any other.
type jobRegistry struct{ keeps string }

func (r jobRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if project != r.keeps {
		return nil, errors.New("no snapshot")
	}
	return &core.Snapshot{Project: project, Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{
		Traces: &core.TraceSettings{KeepAttributes: []string{"app.flag"}}}}}, nil
}

// A round of observability.capture_off reads the spans stored before the record of capture-off traces existed until
// none is left, then finishes each project's pending traces with that project's capture-off filter: its
// keep_attributes, or the defaults when its settings cannot be read. A project that fails does not stop the next.
func TestCaptureOffRound(t *testing.T) {
	st := &jobStore{scans: 3, pending: map[string][]string{"a": {"t1", "t2"}, "b": {"t3"}}, failFor: "a",
		applied: map[string][]string{}, kept: map[string]map[string]string{}}
	in := otlp.New(st, jobRegistry{keeps: "a"}, nil, &fixedClock{t: time.Now()}, slog.New(slog.DiscardHandler), otlp.Options{})
	if err := in.CaptureOffRound(context.Background()); err != nil {
		t.Fatalf("CaptureOffRound: %v", err)
	}
	if st.reads != 3 {
		t.Errorf("read the earlier spans %d times, want until done (3)", st.reads)
	}
	if !slices.Equal(st.applied["a"], []string{"t1", "t2"}) || !slices.Equal(st.applied["b"], []string{"t3"}) {
		t.Errorf("finished %v, want every pending trace", st.applied)
	}
	if st.kept["a"]["app.flag"] != "on" || st.kept["a"]["app.note"] != "" {
		t.Errorf("project a's filter kept %v, want app.flag only: its keep_attributes", st.kept["a"])
	}
	if len(st.kept["b"]) != 0 {
		t.Errorf("project b's filter kept %v, want nothing: the defaults", st.kept["b"])
	}
}
