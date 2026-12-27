// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ApplyCaptureOff gives a trace stored while capture looked on what capture off keeps, in one transaction: each span
// not stored with capture off goes through the filter and is stored back with capture_off and no text; the text of
// those spans and of the trace's calls goes, with its search index rows and marks; the trace's media and its scores'
// reasons go; its summary loses its names, tags and metadata and is marked for rebuild. A span already
// stored with capture off, another trace and another project are left as they are, and a second call changes nothing.
func TestApplyCaptureOff(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	spans, rows := agentRun("demo")
	done := sumSpan("demo", 5, "00f067aa0ba90205", sumRoot, "kept", 950, 990)
	done.HasText = false
	putTrace(t, st, append(spans, done), rows)
	// Stored as a request that turned capture off leaves its own span, before anything else of the trace went through
	// capture off: PutSpans would take the whole trace through it at once.
	exec(t, st, `UPDATE spans SET capture_off = true WHERE project = 'demo' AND span_id = $1`, done.SpanID)
	const otherTrace = "1111111111111111111111111111111a"
	other := sumSpan("demo", 6, "00f067aa0ba90206", "", "other", 0, 10)
	other.TraceID = otherTrace
	elsewhere := sumSpan("q", 7, "00f067aa0ba90202", sumRoot, "execute_tool lookup_order", 100, 300)
	putTrace(t, st, []core.SpanRecord{other, elsewhere}, nil)
	refresh(t, st, 3)
	gw := rows[1].CallID
	for _, id := range []string{spans[0].ID, spans[1].ID, spans[3].CallID, gw, other.ID} {
		putCapture(t, st, "demo", id)
	}
	if n, err := st.PutTraceText(ctx, []core.TraceTextRow{
		{CaptureID: spans[1].ID, Project: "demo", TraceID: traceT, SpanID: spans[1].SpanID, Input: "order 1234", Output: "shipped"},
		{CaptureID: gw, Project: "demo", TraceID: traceT, CallID: gw, Input: "say hi", Output: "hello"},
		{CaptureID: other.ID, Project: "demo", TraceID: otherTrace, SpanID: other.SpanID, Input: "other", Output: "other"},
	}); err != nil || n != 3 {
		t.Fatalf("PutTraceText: %d %v", n, err)
	}
	exec(t, st, `INSERT INTO trace_text_dirty (capture_id, project) VALUES ($1, 'demo'), ($2, 'demo')`, spans[0].ID, other.ID)
	putMedia(t, st, "demo", traceT, sumRoot, time.Now(), time.Now().Add(time.Hour))
	putMedia(t, st, "demo", otherTrace, other.SpanID, time.Now(), time.Now().Add(time.Hour))
	imported := core.Score{Project: "demo", TraceID: traceT, SpanID: spans[3].SpanID, Name: "helpfulness", Choice: "poor",
		Source: core.ScoreSourceImported, State: core.StateScored, Reason: "the user wrote their card number"}
	upsertScores(t, st, keys, imported)

	var filtered []string
	filter := func(r *core.SpanRecord) {
		filtered = append(filtered, r.SpanID)
		r.Name, r.Tool, r.Agent, r.TraceName = r.Type, "", "", ""
		r.Tags, r.TraceMetadata, r.Attributes = nil, nil, map[string]string{"gen_ai.operation.name": "chat"}
		r.DroppedAttributes++
	}
	n, captures, err := st.ApplyCaptureOff(ctx, "demo", []string{traceT, otherTrace + "0"}, filter)
	if err != nil || n != 4 || captures != 4 {
		t.Fatalf("ApplyCaptureOff: %d spans, %d captures, %v; want 4 and 4", n, captures, err)
	}
	slices.Sort(filtered)
	if want := []string{"00f067aa0ba90201", "00f067aa0ba90202", "00f067aa0ba90204", sumRoot}; !slices.Equal(filtered, want) {
		t.Errorf("filtered %v, want %v: not the span already stored with capture off", filtered, want)
	}
	got, err := st.TraceSpans(ctx, "demo", traceT)
	if err != nil || len(got) != 5 {
		t.Fatalf("TraceSpans: %d %v", len(got), err)
	}
	for _, r := range got {
		switch {
		case !r.CaptureOff || r.HasText:
			t.Errorf("span %s: capture_off %v, has_text %v", r.SpanID, r.CaptureOff, r.HasText)
		case r.SpanID == done.SpanID && r.Name != "kept":
			t.Errorf("the span stored with capture off changed: %+v", r)
		case r.SpanID != done.SpanID && (r.Name != r.Type || r.Tool != "" || r.Agent != "" || len(r.Tags) != 0 ||
			len(r.TraceMetadata) != 0 || !maps.Equal(r.Attributes, map[string]string{"gen_ai.operation.name": "chat"}) ||
			r.DroppedAttributes != 1):
			t.Errorf("span %s was not stored back as filtered: %+v", r.SpanID, r)
		}
	}
	ids := []string{spans[0].ID, spans[1].ID, spans[3].CallID, gw}
	for what, c := range map[string]struct {
		sql  string
		arg  any
		want int
	}{
		"captures of the trace":  {`captures WHERE call_id = ANY($1::uuid[])`, ids, 0},
		"the other trace's text": {`captures WHERE call_id = $1::uuid`, other.ID, 1},
		"index rows":             {`trace_text_index WHERE trace_id = $1`, traceT, 0},
		"the other index row":    {`trace_text_index WHERE capture_id = $1::uuid`, other.ID, 1},
		"index marks":            {`trace_text_dirty WHERE capture_id = $1::uuid`, spans[0].ID, 0},
		"the other index mark":   {`trace_text_dirty WHERE capture_id = $1::uuid`, other.ID, 1},
		"media":                  {`trace_media WHERE trace_id = $1`, traceT, 0},
		"the other media":        {`trace_media WHERE trace_id = $1`, otherTrace, 1},
		"reasons":                {`eval_scores WHERE trace_id = $1 AND reason IS NOT NULL`, traceT, 0},
		"scores":                 {`eval_scores WHERE trace_id = $1`, traceT, 1},
		"summary text": {`traces WHERE trace_id = $1 AND project = 'demo' AND (name <> '' OR names <> '{}' OR tools <> '{}'
			OR agents <> '{}' OR failed_steps <> '{}' OR first_failed_step <> '' OR tags <> '{}' OR metadata <> '{}')`, traceT, 0},
		"summaries":         {`traces WHERE trace_id = $1 AND project = 'demo'`, traceT, 1},
		"dirty marks":       {`traces_dirty WHERE trace_id = $1 AND project = 'demo'`, traceT, 1},
		"the other project": {`spans WHERE project = 'q' AND trace_id = $1 AND NOT capture_off`, traceT, 1},
	} {
		if n := delCount(t, st, c.sql, c.arg); n != c.want {
			t.Errorf("%s: %d, want %d", what, n, c.want)
		}
	}
	refresh(t, st, 1)
	if s := getTrace(t, st, "demo", traceT); s.Spans != 5 || !slices.Contains(s.Names, "kept") || slices.Contains(s.Names, "chat") {
		t.Errorf("the rebuilt summary: %d spans, names %v; want 5, the names of spans stored with capture off", s.Spans, s.Names)
	}

	filtered = nil
	if n, captures, err := st.ApplyCaptureOff(ctx, "demo", []string{traceT}, filter); err != nil || n != 0 || captures != 0 || filtered != nil {
		t.Errorf("again: %d spans, %d captures, %v, filtered %v; want nothing", n, captures, err, filtered)
	}

	// The text a gateway call of the trace stores later goes on the next call, and nothing else changes.
	putCapture(t, st, "demo", gw)
	if n, captures, err := st.ApplyCaptureOff(ctx, "demo", []string{traceT}, filter); err != nil || n != 0 || captures != 1 || filtered != nil {
		t.Errorf("a gateway call's text: %d spans, %d captures, %v, filtered %v; want 0 and 1", n, captures, err, filtered)
	}
	if n := delCount(t, st, `traces WHERE trace_id = $1 AND project = 'demo' AND name <> ''`, traceT); n != 1 {
		t.Errorf("the summary lost its name to a call's text")
	}
}

// A capture the writer queued for a span, or for the model call a span stands for, is not stored once that span is
// stored with capture off: a later request may turn capture off for the trace while the text waits in the queue. A
// span with capture on, and a call no span stands for, still store theirs.
func TestPutCaptureSkipsCaptureOffSpans(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	spans, rows := agentRun("demo")
	spans[3].ID = fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0xa9) // the model call's text is under its call id, not the span's
	putTrace(t, st, spans, rows)
	exec(t, st, `UPDATE spans SET capture_off = true WHERE project = 'demo' AND span_id <> $1`, spans[2].SpanID)
	for _, id := range []string{spans[0].ID, spans[3].CallID, spans[2].ID, rows[1].CallID} {
		putCapture(t, st, "demo", id)
	}
	for id, want := range map[string]int{spans[0].ID: 0, spans[3].CallID: 0, spans[2].ID: 1, rows[1].CallID: 1} {
		if n := delCount(t, st, `captures WHERE call_id = $1::uuid`, id); n != want {
			t.Errorf("capture %s: %d stored, want %d", id, n, want)
		}
	}
	if _, _, err := st.GetCapture(ctx, "demo", spans[2].ID); err != nil {
		t.Errorf("GetCapture of the span with capture on: %v", err)
	}
}
