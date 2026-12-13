// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// agentTrace is the trace of examples/traces/agent-run.json.
const agentTrace = "0af7651916cd43dd8448eb211c80319c"

func agentRun(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../examples/traces/agent-run.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// patchSettings merges a patch into the project's settings and refreshes the snapshot.
func patchSettings(t *testing.T, srv *servertest.Server, patch string) {
	t.Helper()
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":`+patch+`}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	refresh(t, srv)
}

// gatewaySlice is slice with bobr.test as a gateway host.
func gatewaySlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := slice(t)
	patchSettings(t, srv, `{"observability":{"ingest":{"gateway_hosts":["bobr.test"]}}}`)
	return srv
}

func traceSpans(t *testing.T, srv *servertest.Server, trace string) []core.SpanRecord {
	t.Helper()
	spans, err := srv.Store.TraceSpans(context.Background(), srv.Project, trace)
	if err != nil {
		t.Fatal(err)
	}
	return spans
}

// wantRowID is rowID as its comment describes it: a UUIDv7 of the start's milliseconds and SHA-256(project, ids).
func wantRowID(project, trace, span string, start time.Time) string {
	h := sha256.Sum256([]byte(project + "\x00" + trace + "\x00" + span))
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(start.UnixMilli())<<16)
	b[6], b[7], b[8] = 0x70|h[0]&0x0f, h[1], 0x80|h[2]&0x3f
	copy(b[9:], h[3:10])
	x := hex.EncodeToString(b[:])
	return x[0:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:]
}

// Acceptance step 1: the six spans of agent-run.json are kept as a tree, S2's with its ledger row's id.
func TestKeepAgentRun(t *testing.T) {
	srv := gatewaySlice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	if out := ingest(in, srv, agentRun(t), true); out.Status != http.StatusOK || out.RejectedSpans != 0 || out.Message != "" {
		t.Fatalf("post: %+v", out)
	}
	srv.Settle(t) // the capturer stores S2's text after the row is written; has_capture reads true once it is stored
	spans := traceSpans(t, srv, agentTrace)
	if len(spans) != 6 {
		t.Fatalf("%d spans, want 6", len(spans))
	}
	rows := otelRows(t, srv)
	if len(rows) != 1 || rows[0].Source != core.SourceOTel {
		t.Fatalf("rows: %+v", rows)
	}
	want := []struct{ id, name, typ string }{
		{"b7ad6b7169203331", "invoke_agent support-bot", "agent"},
		{"00f067aa0ba90201", "chat", "generation"},
		{"00f067aa0ba90202", "execute_tool lookup_order", "tool"},
		{"00f067aa0ba90203", "retrieval", "retriever"},
		{"00f067aa0ba90204", "execute_tool refund", "tool"},
		{"00f067aa0ba90205", "chat", "generation"},
	}
	received := clk.Now().UTC().Truncate(time.Microsecond)
	for i, s := range spans {
		w := want[i]
		parent := "b7ad6b7169203331"
		if i == 0 {
			parent = ""
		}
		if s.SpanID != w.id || s.Name != w.name || s.Type != w.typ || s.ParentSpanID != parent || s.TraceID != agentTrace {
			t.Errorf("span %d: %s %q %s parent %q, want %s %q %s parent %q", i, s.SpanID, s.Name, s.Type, s.ParentSpanID,
				w.id, w.name, w.typ, parent)
		}
		if s.Service != "shop-agent" || s.Caller != "app-1" || !s.ReceivedAt.Equal(received) || s.Sensitive ||
			s.HasText != (i != 5) || s.ID != wantRowID(srv.Project, agentTrace, s.SpanID, s.StartedAt) {
			t.Errorf("span %d: %+v", i, s)
		}
		if i != 4 && (s.Status != core.SpanStatusUnset || s.Level != core.SpanLevelDefault) {
			t.Errorf("span %d: status %s, level %s", i, s.Status, s.Level)
		}
	}
	s1, s2, s5, s6 := spans[0], spans[1], spans[4], spans[5]
	if s2.CallID != rows[0].ID || s2.ID != rows[0].ID || s2.Kind != "client" || s2.Operation != rows[0].Operation ||
		s2.Model != "small-1" || s2.ViaGateway || s2.LatencyMS != 800 || !s2.StartedAt.Equal(rows[0].StartedAt) {
		t.Errorf("S2: %+v, row %s %s", s2, rows[0].ID, rows[0].Operation)
	}
	// S2's text is its row's capture (task 10 captures its gen_ai messages); S1, S3, S4 and S5 keep theirs as captures
	// under their own ids (task 44, span_text_test.go); S6 has none.
	if !rows[0].HasCapture || s2.HasText != rows[0].HasCapture {
		t.Errorf("S2 has_text %v, row has_capture %v, want both true", s2.HasText, rows[0].HasCapture)
	}
	if s1.Kind != "internal" || s1.CallID != "" || s1.LatencyMS != 2000 || !s1.StartedAt.Equal(spanStart) {
		t.Errorf("S1: %+v", s1)
	}
	if s5.Status != core.SpanStatusError || s5.Level != core.SpanLevelError || s5.CallID != "" {
		t.Errorf("S5: %+v", s5)
	}
	if !s6.ViaGateway || s6.CallID != "" || s6.Kind != "client" {
		t.Errorf("S6: %+v", s6)
	}
	got := stats(t, srv, clk.Now())
	// score_imported: the root span's gen_ai.evaluation.result event (task 50).
	if want := map[string]int64{"accepted": 1, "skipped_gateway": 1, "skipped_not_model": 4, "span_stored": 6, "score_imported": 1}; !maps.Equal(got, want) {
		t.Errorf("counts %v, want %v", got, want)
	}
}

// The same body twice adds nothing: still six spans and one row, the second post's six counted duplicates.
func TestKeepRepeatPost(t *testing.T) {
	srv := gatewaySlice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	for range 2 {
		if out := ingest(in, srv, agentRun(t), true); out.Status != http.StatusOK {
			t.Fatalf("post: %+v", out)
		}
	}
	if n, rows := len(traceSpans(t, srv, agentTrace)), len(otelRows(t, srv)); n != 6 || rows != 1 {
		t.Fatalf("%d spans and %d rows, want 6 and 1", n, rows)
	}
	if got := stats(t, srv, clk.Now()); got["span_stored"] != 6 || got["span_duplicate"] != 6 || got["duplicate"] != 1 {
		t.Fatalf("counts %v", got)
	}
}

// toolSpan is a span of the test trace with a parent and its own attributes.
func toolSpan(i, parent int, attrs ...string) *tracepb.Span {
	sp := chatSpan(i)
	sp.Name, sp.Kind, sp.Attributes = "execute_tool lookup", tracepb.Span_SPAN_KIND_INTERNAL, nil
	if parent >= 0 {
		sp.ParentSpanId = chatSpan(parent).SpanId
	}
	for j := 0; j+1 < len(attrs); j += 2 {
		sp.Attributes = append(sp.Attributes, attr(attrs[j], attrs[j+1]))
	}
	return sp
}

var testTrace = fmt.Sprintf("%x", bytes.Repeat([]byte{0x5b}, 16))

// bobr's own exported span sent back is not stored, and is counted skipped_gateway; its child is stored.
func TestKeepSkipsOwnSpans(t *testing.T) {
	srv := slice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	own := chatSpan(0, attr("bobr.call_id", "0195f3a0-0000-7000-8000-000000000001"))
	child := toolSpan(1, 0, "gen_ai.operation.name", "execute_tool")
	if out := ingest(in, srv, export(t, own, child), false); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	spans := traceSpans(t, srv, testTrace)
	if len(spans) != 1 || spans[0].SpanID != "0000000000000002" || spans[0].ParentSpanID != "0000000000000001" {
		t.Fatalf("spans: %+v", spans)
	}
	if got := stats(t, srv, clk.Now()); got["skipped_gateway"] != 1 || got["span_stored"] != 1 {
		t.Fatalf("counts %v", got)
	}
}

// With observability.traces.disabled, S2's row is written and nothing of the trace store is kept or counted.
func TestKeepDisabled(t *testing.T) {
	srv := gatewaySlice(t)
	patchSettings(t, srv, `{"observability":{"traces":{"disabled":true}}}`)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	if out := ingest(in, srv, agentRun(t), true); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	if n, rows := len(traceSpans(t, srv, agentTrace)), len(otelRows(t, srv)); n != 0 || rows != 1 {
		t.Fatalf("%d spans and %d rows, want 0 and 1", n, rows)
	}
	for o := range stats(t, srv, clk.Now()) {
		if strings.HasPrefix(o, "span_") || o == core.OutcomeScoreImported {
			t.Errorf("counted %s", o)
		}
	}
}

// Security rule: a span of an operation registered sensitive, and a chat span marked bobr.sensitive, keep no
// attributes, and the chat span's row keeps no text and no error message; "secret 7731" is in no column.
func TestKeepSensitive(t *testing.T) {
	srv := slice(t)
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	refresh(t, srv)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	const secret = "secret 7731"
	tool := toolSpan(0, -1, "bobr.operation", "support.secret", "app.note", "order "+secret)
	chat := chatSpan(1, attr("bobr.sensitive", "true"),
		attr("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"`+secret+`"}]}]`))
	chat.ParentSpanId = tool.SpanId
	chat.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: secret}
	if out := ingest(in, srv, export(t, tool, chat), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	spans := traceSpans(t, srv, testTrace)
	if len(spans) != 2 {
		t.Fatalf("%d spans", len(spans))
	}
	for _, s := range spans {
		if !s.Sensitive || len(s.Attributes) > 0 || s.HasText {
			t.Errorf("span %s: %+v", s.SpanID, s)
		}
	}
	rows := otelRows(t, srv)
	if len(rows) != 1 || !rows[0].Sensitive || rows[0].HasCapture || rows[0].ErrorMessage != "" || spans[1].CallID != rows[0].ID {
		t.Fatalf("rows: %+v", rows)
	}
	for _, table := range []string{"spans", "calls"} {
		var text string
		if err := srv.Store.Pool().QueryRow(context.Background(),
			`SELECT coalesce(string_agg(to_jsonb(t)::text, ' '), '') FROM `+table+` t WHERE project = $1`, srv.Project).Scan(&text); err != nil {
			t.Fatal(err)
		}
		// The whole text, not its digits: the rows hold UUIDs and times, and one of them can hold 7731.
		if strings.Contains(text, secret) {
			t.Errorf("%q is in %s: %s", secret, table, text)
		}
	}
}

// A model-call span whose row the ledger refuses is rejected by itself, and still kept, with no call id.
func TestKeepNormalizeRefusal(t *testing.T) {
	srv := slice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	bad := chatSpan(1, intAttr("gen_ai.usage.cache_read.input_tokens", -5))
	out := ingest(in, srv, export(t, toolSpan(0, -1), bad), false)
	if out.Status != http.StatusOK || out.RejectedSpans != 1 || out.Message != "span 1: usage.cache_read_tokens must be >= 0" {
		t.Fatalf("post: %+v", out)
	}
	spans := traceSpans(t, srv, testTrace)
	if len(spans) != 2 || spans[1].SpanID != "0000000000000002" || spans[1].CallID != "" || spans[1].Type != "generation" {
		t.Fatalf("spans: %+v", spans)
	}
	if got := stats(t, srv, clk.Now()); got["rejected_invalid"] != 1 || got["span_stored"] != 2 || got["accepted"] != 0 {
		t.Fatalf("counts %v", got)
	}
	if n := len(otelRows(t, srv)); n != 0 {
		t.Fatalf("%d rows", n)
	}
}

// putSpansDown is a store whose PutSpans fails.
type putSpansDown struct{ core.Store }

func (putSpansDown) PutSpans(context.Context, []core.SpanRecord, func(*core.SpanRecord)) (int, error) {
	return 0, errors.New("the database is down")
}

// A trace store that does not take the spans answers 503; the row is written and its counts stand.
func TestKeepStoreDown(t *testing.T) {
	srv := gatewaySlice(t)
	in, clk := newIngester(srv, putSpansDown{srv.Store}, otlp.Options{})
	out := ingest(in, srv, agentRun(t), true)
	if out.Status != http.StatusServiceUnavailable || out.Message != "the database did not take the spans in time; retry" {
		t.Fatalf("post: %+v", out)
	}
	if n := len(otelRows(t, srv)); n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
	got := stats(t, srv, clk.Now())
	if want := map[string]int64{"accepted": 1, "skipped_gateway": 1, "skipped_not_model": 4}; !maps.Equal(got, want) {
		t.Fatalf("counts %v, want %v", got, want)
	}
}

// A span's name is kept to 256 bytes, cut at a character boundary, without control characters.
func TestKeepSpanName(t *testing.T) {
	srv := slice(t)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	long := toolSpan(0, -1)
	long.Name = "a\x00" + strings.Repeat("é", 150) // 302 bytes; the NUL goes, then byte 256 is inside an é
	if out := ingest(in, srv, export(t, long), false); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	spans := traceSpans(t, srv, testTrace)
	if len(spans) != 1 {
		t.Fatalf("%d spans", len(spans))
	}
	if name := spans[0].Name; len(name) != 255 || !utf8.ValidString(name) || name != "a"+strings.Repeat("é", 127) {
		t.Fatalf("name of %d bytes: %q", len(name), name)
	}
}
