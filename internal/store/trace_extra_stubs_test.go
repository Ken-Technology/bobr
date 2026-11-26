// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Every method of core.TraceExtraStore answers ErrNotBuilt until its task lands.
func TestTraceExtraStubs(t *testing.T) {
	ctx := context.Background()
	var st *store.PG // the stubs touch nothing
	now := time.Now()
	const trace = "0af7651916cd43dd8448eb211c80319c"
	calls := map[string]func() error{
		"SyncTextSearch":   func() error { return st.SyncTextSearch(ctx, map[string]bool{"demo": true}) },
		"MarkTextBackfill": func() error { _, err := st.MarkTextBackfill(ctx, "demo", 10); return err },
		"ClaimTextDirty":   func() error { _, err := st.ClaimTextDirty(ctx, 10); return err },
		"RequeueTextDirty": func() error { return st.RequeueTextDirty(ctx, []core.TextOwner{{CaptureID: core.NewID()}}) },
		"PutTraceText":     func() error { _, err := st.PutTraceText(ctx, []core.TraceTextRow{{Project: "demo"}}); return err },
		"DeleteTraceText":  func() error { _, err := st.DeleteTraceText(ctx, "demo", nil, nil, 10); return err },
		"TraceTextMatches": func() error {
			_, err := st.TraceTextMatches(ctx, "demo", []string{trace}, []core.TextTerm{{Side: core.TextKeyText, Words: []string{"refund"}}})
			return err
		},
		"SettledTraces": func() error {
			_, err := st.SettledTraces(ctx, "demo", now.Add(-time.Hour), now, core.TraceFilter{}, 10)
			return err
		},
		"SettledSessions": func() error {
			_, err := st.SettledSessions(ctx, "demo", now.Add(-time.Hour), now, core.TraceFilter{}, 10)
			return err
		},
		"ObservationTrace": func() error { _, err := st.ObservationTrace(ctx, "demo", "00f067aa0ba902b7", now); return err },
	}
	if len(calls) != 10 {
		t.Fatalf("%d methods checked, want the 10 of core.TraceExtraStore", len(calls))
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, store.ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotBuilt", name, err)
		}
	}
}
