// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// raceStore is the Postgres store with a second request of the trace run inside the first one: right after the first
// one read the stored spans' capture off (onRead), or right before it writes its spans (onPut). That is how two
// requests of one trace that run at the same time interleave.
type raceStore struct {
	core.Store
	onRead, onPut func()
}

func (s *raceStore) CaptureOffTraces(ctx context.Context, project string, ids []string) (map[string]bool, error) {
	out, err := s.Store.CaptureOffTraces(ctx, project, ids)
	if f := s.onRead; f != nil {
		s.onRead = nil
		f()
	}
	return out, err
}

func (s *raceStore) PutSpans(ctx context.Context, spans []core.SpanRecord, filter func(*core.SpanRecord)) (int, error) {
	if f := s.onPut; f != nil {
		s.onPut = nil
		f()
	}
	return s.Store.PutSpans(ctx, spans, filter)
}

// Two requests of one trace at the same time, one with the model call and a tool span, the other with the agent span
// that names a tenant with capture off, keep no text and no user words of the trace in Postgres, whichever way they
// interleave: when the agent's request runs between the other's capture read and its writes, and when the other runs
// between the agent request's capture decision and its writes.
func TestCaptureOffTwoRequestsOfATraceAtOnce(t *testing.T) {
	srv := slice(t)
	srv.MustCLI(t, "set", "override", "acme-quiet", "--spec", `{"tenant":"acme","settings":{"capture":false}}`, "--reason", "test")
	refresh(t, srv)
	plain, _ := newIngester(srv, srv.Store, otlp.Options{})
	for i, c := range []struct {
		name  string
		order func(st *raceStore, in *otlp.Ingester, inner, agent []byte) core.IngestOutput
	}{
		{"the agent span's request runs after the other read capture", func(st *raceStore, in *otlp.Ingester, inner, agent []byte) core.IngestOutput {
			st.onRead = func() { mustIngest(t, plain, srv.Project, agent) }
			return ingest(in, srv, inner, false)
		}},
		{"the other request runs before the agent span's request writes", func(st *raceStore, in *otlp.Ingester, inner, agent []byte) core.IngestOutput {
			st.onPut = func() { mustIngest(t, plain, srv.Project, inner) }
			return ingest(in, srv, agent, false)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			traceID := bytes.Repeat([]byte{0x7a + byte(i)}, 16)
			inTrace := func(sp *tracepb.Span) *tracepb.Span { sp.TraceId = traceID; return sp }
			call := inTrace(chatSpan(0, attr("gen_ai.input.messages", `[{"role":"user","content":"`+sentence+`"}]`)))
			tool := inTrace(toolSpan(2, 1, "gen_ai.operation.name", "execute_tool", "session.title", sentence, "bobr.input", sentence))
			agent := inTrace(agentSpan(1))
			agent.Attributes = append(agent.Attributes, attr("bobr.tenant", "acme"))
			st := &raceStore{Store: srv.Store}
			in, _ := newIngester(srv, st, otlp.Options{})
			if out := c.order(st, in, export(t, call, tool), export(t, agent)); out.Status != http.StatusOK {
				t.Fatalf("post: %+v", out)
			}
			srv.Settle(t) // the queued text is written, or skipped
			trace := fmt.Sprintf("%x", traceID)
			for what, q := range map[string]string{
				"spans": `SELECT count(*) FROM spans s WHERE s.project = $1 AND s.trace_id = $2
					AND (NOT s.capture_off OR s.has_text OR to_jsonb(s)::text LIKE '%' || $3 || '%')`,
				"captures": `SELECT count(*) FROM captures c WHERE c.project = $1 AND $3 <> '' AND (
					c.call_id IN (SELECT id FROM spans WHERE project = $1 AND trace_id = $2) OR
					c.call_id IN (SELECT call_id FROM calls WHERE project = $1 AND trace_id = $2))`,
			} {
				var n int
				if err := srv.Store.Pool().QueryRow(t.Context(), q, srv.Project, trace, sentence).Scan(&n); err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				if n != 0 {
					t.Errorf("%d %s of the trace keep capture on, text or the user's words", n, what)
				}
			}
			var spans int
			if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM spans WHERE project = $1 AND trace_id = $2`,
				srv.Project, trace).Scan(&spans); err != nil || spans != 3 {
				t.Errorf("%d spans stored (%v), want 3", spans, err)
			}
		})
	}
}

// mustIngest posts body to in as project and fails the test on anything but 200.
func mustIngest(t *testing.T, in *otlp.Ingester, project string, body []byte) {
	t.Helper()
	if out := in.Ingest(context.Background(), core.IngestInput{Project: project, Caller: "app-1", Body: body}); out.Status != http.StatusOK {
		t.Fatalf("the other request: %+v", out)
	}
}
