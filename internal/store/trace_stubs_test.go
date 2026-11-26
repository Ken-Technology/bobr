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

// Every trace store method answers ErrNotBuilt until its task lands.
func TestTraceStubs(t *testing.T) {
	ctx := context.Background()
	var st *store.PG // the stubs touch nothing
	now := time.Now()
	calls := map[string]func() error{
		"PutMedia":          func() error { _, _, err := st.PutMedia(ctx, core.TraceMedia{}, nil); return err },
		"GetMedia":          func() error { _, _, err := st.GetMedia(ctx, "demo", "m1"); return err },
		"MarkMediaUploaded": func() error { return st.MarkMediaUploaded(ctx, "demo", "m1", nil, now) },
	}
	if len(calls) != 3 { // PutSpans and TraceSpans: task 41; SpanCounts and SensitiveSpans: task 43; the summaries and retention: task 45; ListTraces: task 46; sessions and users: task 48; the comments: task 51; the deletes: task 52
		t.Fatalf("%d methods checked, want the 3 of core.TraceStore not built yet", len(calls))
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, store.ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotBuilt", name, err)
		}
	}
}
