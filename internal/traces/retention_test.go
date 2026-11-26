// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var retNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

type deleteCall struct {
	project string
	before  time.Time
	batch   int
}

// retentionStore is a store of projects a (keep_days 7) and b (no settings object). DeleteTracesBefore answers
// from left per project (then 0), or forever with always when it is set; a project in fail fails.
type retentionStore struct {
	core.Store
	mu      sync.Mutex
	left    map[string][]int64
	always  int64
	fail    string
	deletes []deleteCall
	media   []time.Time
}

func (f *retentionStore) ListProjects(context.Context) ([]string, error) {
	return []string{"a", "b"}, nil
}

func (f *retentionStore) GetObject(_ context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	if project != "a" || kind != core.KindSettings || name != "project" {
		return nil, core.Errorf(core.ErrNotFound, "settings project does not exist")
	}
	return &core.Object{Spec: json.RawMessage(`{"observability":{"traces":{"keep_days":7}}}`)}, nil
}

func (f *retentionStore) DeleteExpiredMedia(_ context.Context, now time.Time) (int64, error) {
	f.media = append(f.media, now)
	return 0, nil
}

func (f *retentionStore) DeleteTracesBefore(_ context.Context, project string, before time.Time, batch int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, deleteCall{project, before, batch})
	if project == f.fail {
		return 0, errors.New("boom")
	}
	if f.always > 0 {
		return f.always, nil
	}
	if len(f.left[project]) == 0 {
		return 0, nil
	}
	n := f.left[project][0]
	f.left[project] = f.left[project][1:]
	return n, nil
}

func TestRetentionRound(t *testing.T) {
	st := &retentionStore{left: map[string][]int64{"a": {10000, 5}, "b": {3}}}
	if err := RetentionRound(context.Background(), st, retNow, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	a, b := retNow.Add(-7*24*time.Hour), retNow.Add(-90*24*time.Hour)
	want := []deleteCall{{"a", a, 10000}, {"a", a, 10000}, {"a", a, 10000}, {"b", b, 10000}, {"b", b, 10000}}
	if !slices.Equal(st.deletes, want) {
		t.Fatalf("deletes\n got %v\nwant %v", st.deletes, want)
	}
	if !slices.Equal(st.media, []time.Time{retNow}) {
		t.Fatalf("media %v, want once at now", st.media)
	}
}

func TestRetentionBudget(t *testing.T) {
	old := retentionBudget
	retentionBudget = 50 * time.Millisecond
	t.Cleanup(func() { retentionBudget = old })
	st := &retentionStore{always: 1}
	done := make(chan error, 1)
	go func() { done <- RetentionRound(context.Background(), st, retNow, slog.New(slog.DiscardHandler)) }()
	select {
	case err := <-done:
		if err != nil || len(st.deletes) < 2 {
			t.Fatalf("deletes %d, err %v", len(st.deletes), err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the round did not end at its budget")
	}
}

func TestRetentionProjectError(t *testing.T) {
	var logs bytes.Buffer
	st := &retentionStore{fail: "a", left: map[string][]int64{"b": {3}}}
	if err := RetentionRound(context.Background(), st, retNow, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("round: %v", err)
	}
	if len(st.deletes) != 3 || st.deletes[0].project != "a" || st.deletes[2].project != "b" {
		t.Fatalf("deletes %v", st.deletes)
	}
	if out := logs.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "project=a") || !strings.Contains(out, "boom") {
		t.Fatalf("log %q", out)
	}
}
