// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The cleanup a request runs once its spans are stored takes at most a second, whatever time the request has left:
// the job observability.capture_off finishes the rest. Without that bound, each request with a span of a big trace
// still pending spent the rest of its insert timeout cleaning before it answered, as long as an SDK's export timeout,
// so the SDK sent again the spans already stored.
func TestCaptureOffCleanupTakesARequestASecond(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	const n = 1500
	early := make([]core.SpanRecord, n)
	for i := range early {
		early[i] = minimalSpan("demo", i)
		early[i].Name, early[i].HasText = "my invoice for march is wrong", true
	}
	if _, err := st.PutSpans(ctx, early, nil); err != nil {
		t.Fatal(err)
	}
	// Another transaction holds the trace's last spans, so the cleanup cannot finish while it lasts.
	hold, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM spans WHERE project = 'demo' AND trace_id = $1 ORDER BY span_id DESC
		LIMIT 10 FOR UPDATE`, traceT); err != nil {
		t.Fatal(err)
	}
	for i, what := range []string{"the request that turns the trace capture off", "a later request of the pending trace"} {
		r := minimalSpan("demo", n+i)
		r.Name, r.CaptureOff = "invoke_agent", true
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		start := time.Now()
		stored, err := st.PutSpans(reqCtx, []core.SpanRecord{r}, nil)
		took := time.Since(start)
		cancel()
		if err != nil || stored != 1 {
			t.Fatalf("%s: %d stored, %v; want 1 and no error", what, stored, err)
		}
		if took > 3*time.Second {
			t.Errorf("%s answered after %v, want about a second", what, took.Round(time.Millisecond))
		}
	}
	if pending, err := st.PendingCaptureOff(ctx, 10); err != nil || len(pending["demo"]) != 1 {
		t.Fatalf("PendingCaptureOff: %v %v, want the trace", pending, err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ApplyCaptureOff(ctx, "demo", []string{traceT}, nil); err != nil {
		t.Fatal(err)
	}
	if left := delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND (NOT capture_off OR has_text)`, traceT); left != 0 {
		t.Errorf("%d spans keep capture on or text after the job", left)
	}
}
