// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Every trace store method answers ErrNotBuilt until its task lands.
func TestTraceStubs(t *testing.T) {
	ctx := context.Background()
	var st *store.PG // the stubs touch nothing
	a := core.Audit{Reason: "test", Actor: "ana", ActorKind: "key"}
	const trace = "0af7651916cd43dd8448eb211c80319c"
	calls := map[string]func() error{
		"DeleteTrace":  func() error { _, err := st.DeleteTrace(ctx, "demo", trace, true, a); return err },
		"DeleteTraces": func() error { _, err := st.DeleteTraces(ctx, "demo", core.TraceFilter{}, true, a); return err },
	}
	if len(calls) != 2 { // PutSpans and TraceSpans: task 41; SpanCounts and SensitiveSpans: task 43; the media: task 44; the summaries and retention: task 45; ListTraces: task 46; sessions and users: task 48; the comments: task 51
		t.Fatalf("%d methods checked, want the 2 of core.TraceStore not built yet", len(calls))
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, store.ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotBuilt", name, err)
		}
	}
}
