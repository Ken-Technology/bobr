// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// ObservationTrace finds a stored span by its id at any age, and a gateway call node by otel.CallSpanID's hex among
// the rows since callsSince; the SQL hash equals otel's.
func TestObservationTrace(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := time.Now().UTC()
	old := sumSpan("demo", 0x77001, "77f067aa0ba90201", "", "invoke_agent support-bot", 0, 1000)
	old.StartedAt, old.EndedAt, old.ReceivedAt = now.Add(-30*24*time.Hour), now.Add(-30*24*time.Hour+time.Second), now
	other := sumSpan("other", 0x77002, "77f067aa0ba90202", "", "step", 0, 1000)
	other.TraceID = "7a000000000000000000000000000002"
	if _, err := st.PutSpans(ctx, []core.SpanRecord{old, other}, nil); err != nil {
		t.Fatal(err)
	}
	recent := sessRow(0x7701, 1, "", "7a000000000000000000000000000001", "77f067aa0ba90201", "error", 0, 0.001)
	retry := sessRow(0x7701, 2, "", "7a000000000000000000000000000001", "77f067aa0ba90201", "ok", 0, 0.002)
	stale := sessRow(0x7702, 1, "", "7a000000000000000000000000000003", "", "ok", 0, 0.001)
	outside := sessRow(0x7703, 1, "", "7a000000000000000000000000000004", "", "ok", 0, 0.001)
	outside.Project = "other"
	noTrace := sessRow(0x7704, 1, "", "", "", "ok", 0, 0.001)
	recent.StartedAt, retry.StartedAt, outside.StartedAt, noTrace.StartedAt = now.Add(-time.Hour), now.Add(-time.Hour), now, now
	stale.StartedAt = now.Add(-10 * 24 * time.Hour)
	if _, err := st.InsertCalls(ctx, []core.CallRow{recent, retry, stale, outside, noTrace}); err != nil {
		t.Fatal(err)
	}
	since := now.Add(-core.LangfuseDefaultWindow)
	node := func(r core.CallRow) string { return hex.EncodeToString(otel.CallSpanID(r.CallID, 1)) }

	for _, c := range []struct {
		name, project, id, want string
	}{
		{"a span 30 days old", "demo", old.SpanID, traceT},
		{"a call node since callsSince", "demo", node(recent), recent.TraceID},
		{"a span of another project", "demo", other.SpanID, ""},
		{"a call node before callsSince", "demo", node(stale), ""},
		{"a call node of another project", "demo", node(outside), ""},
		{"a call with no trace", "demo", node(noTrace), ""},
		{"an unknown id", "demo", "ffffffffffffffff", ""},
		{"the other project's own span", "other", other.SpanID, other.TraceID},
	} {
		got, err := st.ObservationTrace(ctx, c.project, c.id, since)
		switch {
		case c.want != "" && (err != nil || got != c.want):
			t.Errorf("%s: %q %v, want %s", c.name, got, err, c.want)
		case c.want == "" && !errors.Is(err, core.ErrNotFound):
			t.Errorf("%s: %q %v, want ErrNotFound", c.name, got, err)
		}
	}
	if got, err := st.ObservationTrace(ctx, "demo", node(stale), now.Add(-11*24*time.Hour)); err != nil || got != stale.TraceID {
		t.Errorf("an older callsSince: %q %v, want %s", got, err, stale.TraceID)
	}
}

// The call node lookup hashes the window's rows, so it is bounded as an analytics read: with the project's query gate
// full it answers analytics.ErrBusy (a span id, an indexed point read, is still found), and a statement past the
// timeout (15 seconds; shortened here) answers an ErrInvalid that says so.
func TestObservationTraceBounded(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	span := sumSpan("demo", 0x77011, "77f067aa0ba90211", "", "invoke_agent support-bot", 0, 1000)
	if _, err := st.PutSpans(ctx, []core.SpanRecord{span}, nil); err != nil {
		t.Fatal(err)
	}
	since := time.Now().UTC().Add(-core.LangfuseDefaultWindow)
	var leaves []func()
	for range analytics.MaxConcurrent {
		leave, ok := st.QueryGate().Enter("demo")
		if !ok {
			t.Fatal("a slot was refused")
		}
		leaves = append(leaves, leave)
	}
	if _, err := st.ObservationTrace(ctx, "demo", "ffffffffffffffff", since); !errors.Is(err, analytics.ErrBusy) {
		t.Errorf("a node lookup with the gate full: %v, want ErrBusy", err)
	}
	if got, err := st.ObservationTrace(ctx, "demo", span.SpanID, since); err != nil || got != span.TraceID {
		t.Errorf("a span with the gate full: %q %v, want %s", got, err, span.TraceID)
	}
	for _, leave := range leaves {
		leave()
	}

	store.SetQueryTimeout(t, 100*time.Millisecond)
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK TABLE calls IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second) // without the timeout the lookup waits on the lock
	defer cancel()
	if _, err := st.ObservationTrace(wait, "demo", "ffffffffffffffff", since); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "the observation lookup ran past 15 seconds" {
		t.Fatalf("a node lookup held up by a lock: %v", err)
	}
}
