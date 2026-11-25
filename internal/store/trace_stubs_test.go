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
	a := core.Audit{Reason: "test", Actor: "ana", ActorKind: "key"}
	const trace = "0af7651916cd43dd8448eb211c80319c"
	calls := map[string]func() error{
		"PutSpans":   func() error { _, err := st.PutSpans(ctx, []core.SpanRecord{{TraceID: trace}}); return err },
		"TraceSpans": func() error { _, err := st.TraceSpans(ctx, "demo", trace); return err },
		"SpanCounts": func() error { _, err := st.SpanCounts(ctx, "demo", []string{trace}); return err },
		"SensitiveSpans": func() error {
			_, err := st.SensitiveSpans(ctx, "demo", [][2]string{{trace, "b7ad6b7169203331"}})
			return err
		},
		"PutMedia":           func() error { _, _, err := st.PutMedia(ctx, core.TraceMedia{}, nil); return err },
		"GetMedia":           func() error { _, _, err := st.GetMedia(ctx, "demo", "m1"); return err },
		"MarkMediaUploaded":  func() error { return st.MarkMediaUploaded(ctx, "demo", "m1", nil, now) },
		"RefreshTraces":      func() error { _, err := st.RefreshTraces(ctx, 10); return err },
		"GetTrace":           func() error { _, err := st.GetTrace(ctx, "demo", trace); return err },
		"DeleteTracesBefore": func() error { _, err := st.DeleteTracesBefore(ctx, "demo", now, 100); return err },
		"DeleteCaptures":     func() error { _, err := st.DeleteCaptures(ctx, "demo", []string{"c1"}); return err },
		"DeleteExpiredMedia": func() error { _, err := st.DeleteExpiredMedia(ctx, now); return err },
		"ListTraces":         func() error { _, _, err := st.ListTraces(ctx, "demo", core.TraceFilter{}); return err },
		"ListSessions":       func() error { _, _, err := st.ListSessions(ctx, "demo", core.ListFilter{}); return err },
		"GetSession":         func() error { _, _, err := st.GetSession(ctx, "demo", "sess-42"); return err },
		"ListUsers":          func() error { _, _, err := st.ListUsers(ctx, "demo", core.ListFilter{}); return err },
		"GetUser":            func() error { _, err := st.GetUser(ctx, "demo", "user-7"); return err },
		"PutComment":         func() error { return st.PutComment(ctx, core.TraceComment{}, nil) },
		"ListComments":       func() error { _, err := st.ListComments(ctx, "demo", trace, "", ""); return err },
		"DeleteComment":      func() error { return st.DeleteComment(ctx, "demo", "c1", "ana", false) },
		"DeleteTrace":        func() error { _, err := st.DeleteTrace(ctx, "demo", trace, true, a); return err },
		"DeleteTraces":       func() error { _, err := st.DeleteTraces(ctx, "demo", core.TraceFilter{}, true, a); return err },
	}
	if len(calls) != 22 {
		t.Fatalf("%d methods checked, want the 22 of core.TraceStore", len(calls))
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, store.ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotBuilt", name, err)
		}
	}
}
