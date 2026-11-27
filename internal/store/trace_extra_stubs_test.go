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

// Every method of core.TraceExtraStore answers ErrNotBuilt until its task lands; task 73 built the search ones, task 77 ObservationTrace.
func TestTraceExtraStubs(t *testing.T) {
	ctx := context.Background()
	var st *store.PG // the stubs touch nothing
	now := time.Now()
	calls := map[string]func() error{
		"SettledTraces": func() error {
			_, err := st.SettledTraces(ctx, "demo", now.Add(-time.Hour), now, core.TraceFilter{}, 10)
			return err
		},
		"SettledSessions": func() error {
			_, err := st.SettledSessions(ctx, "demo", now.Add(-time.Hour), now, core.TraceFilter{}, 10)
			return err
		},
	}
	if len(calls) != 2 { // task 73 built the seven search methods, task 77 ObservationTrace
		t.Fatalf("%d methods checked, want the 2 of core.TraceExtraStore still stubbed", len(calls))
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, store.ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotBuilt", name, err)
		}
	}
}
