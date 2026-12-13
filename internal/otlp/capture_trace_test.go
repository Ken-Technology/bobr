// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Capture off reaches every span of a trace and every column a span keeps. Each test here sends what an SDK sends
// and looks for the user's own words anywhere bobr keeps them: a span's columns, attributes, trace metadata, event
// names, its text (a capture), and a score's reason.

// sentence is what the user typed: with capture off, nothing of it may be kept.
const sentence = "my card ending 4242 was charged twice, please refund"

// spanStore is a store with no database that keeps the rows and spans it takes. offTraces are the traces it answers
// as stored with capture off.
type spanStore struct {
	keepStore
	spans     []core.SpanRecord
	offTraces map[string]bool
}

func (s *spanStore) PutSpans(_ context.Context, spans []core.SpanRecord, _ func(*core.SpanRecord)) (int, error) {
	s.spans = append(s.spans, spans...)
	return len(spans), nil
}

func (s *spanStore) CaptureOffTraces(_ context.Context, _ string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range ids {
		if s.offTraces[id] {
			out[id] = true
		}
	}
	return out, nil
}

func (s *spanStore) span(t *testing.T, id string) core.SpanRecord {
	t.Helper()
	for _, r := range s.spans {
		if r.SpanID == id {
			return r
		}
	}
	t.Fatalf("span %s is not stored; stored %d spans", id, len(s.spans))
	return core.SpanRecord{}
}

// leaks lists where a stored span keeps the sentence, or a part of it of at least 12 bytes.
func leaks(r core.SpanRecord) []string {
	var out []string
	part := sentence[:12]
	check := func(where, v string) {
		if strings.Contains(v, part) {
			out = append(out, where+"="+v)
		}
	}
	check("name", r.Name)
	check("trace_name", r.TraceName)
	check("tool", r.Tool)
	check("agent", r.Agent)
	for _, tag := range r.Tags {
		check("tag", tag)
	}
	for k, v := range r.TraceMetadata {
		check("trace_metadata."+k, v)
	}
	for k, v := range r.Attributes {
		check("attributes."+k, v)
	}
	for _, e := range r.Events {
		check("event", e.Name)
		for k, v := range e.Attributes {
			check("event."+k, v)
		}
	}
	return out
}

// spanCaptures lists the captures the capturer took for spans (text under a span's id), not for ledger rows.
func spanCaptures(c *recordCapturer, rows []core.CallRow) []string {
	call := map[string]bool{}
	for _, r := range rows {
		call[r.CallID] = true
	}
	var out []string
	for _, g := range c.got {
		if !call[g.row.CallID] {
			out = append(out, g.row.ID)
		}
	}
	return out
}

// captureIngest posts spans, as one export of service shop-api, to an ingester with no database on snap.
func captureIngest(t *testing.T, st core.Store, c *recordCapturer, snap *core.Snapshot, spans ...*tracepb.Span) {
	t.Helper()
	in := otlp.New(st, (*snapshotOf)(snap), c, &fixedClock{t: spanStart.Add(10 * time.Minute)}, slog.New(slog.DiscardHandler), otlp.Options{})
	if out := memIngest(in, export(t, spans...)); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
}

// agentSpan is an agent span as an SDK sends it: no bobr.operation and no bobr.tenant, the user's sentence in a
// session title and as its input.
func agentSpan(i int) *tracepb.Span {
	sp := toolSpan(i, -1, "gen_ai.operation.name", "invoke_agent", "gen_ai.agent.name", "support-bot",
		"session.title", sentence, "bobr.input", sentence)
	sp.Name = "invoke_agent support-bot"
	return sp
}

func offSnapshot() *core.Snapshot {
	off := false
	return &core.Snapshot{Project: "demo",
		Groups:     map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{"shop-api.chat": {Group: "support", Settings: core.Settings{Capture: &off}}}}
}

// Capture off on an operation reaches the agent span of its model call's trace, which carries no bobr.operation:
// it keeps no attribute off the allowlist and no text.
func TestCaptureOffReachesSiblingSpans(t *testing.T) {
	st, c := &spanStore{}, &recordCapturer{}
	// The model call's row takes the operation service.name.chat: shop-api.chat, with capture off.
	captureIngest(t, st, c, offSnapshot(), chatSpan(0), agentSpan(1))
	if len(st.rows) != 1 || st.rows[0].Operation != "shop-api.chat" {
		t.Fatalf("rows %+v", st.rows)
	}
	agent := st.span(t, "0000000000000002")
	if l := leaks(agent); len(l) != 0 || agent.DroppedAttributes == 0 {
		t.Errorf("the agent span keeps %v, dropped %d", l, agent.DroppedAttributes)
	}
	if got := spanCaptures(c, st.rows); len(got) != 0 {
		t.Errorf("span text stored for %v, want none", got)
	}
}

// Capture off for a tenant reaches the agent span of a model call that names the tenant.
func TestCaptureOffTenantReachesSiblingSpans(t *testing.T) {
	off := false
	snap := &core.Snapshot{Project: "demo", Overrides: []core.OverrideSpec{{Tenant: "acme", Settings: core.Settings{Capture: &off}}}}
	st, c := &spanStore{}, &recordCapturer{}
	captureIngest(t, st, c, snap, chatSpan(0, attr("bobr.tenant", "acme")), agentSpan(1))
	if l := leaks(st.span(t, "0000000000000002")); len(l) != 0 {
		t.Errorf("the agent span keeps %v", l)
	}
	if got := spanCaptures(c, st.rows); len(got) != 0 {
		t.Errorf("span text stored for %v, want none", got)
	}
}

// When only the agent span names the tenant with capture off, its model call's row keeps no text either: a model
// call's text is its row's capture.
func TestCaptureOffTenantOnTheAgentSpanReachesTheModelCall(t *testing.T) {
	off := false
	snap := &core.Snapshot{Project: "demo", Overrides: []core.OverrideSpec{{Tenant: "acme", Settings: core.Settings{Capture: &off}}}}
	st, c := &spanStore{}, &recordCapturer{}
	agent := agentSpan(1)
	agent.Attributes = append(agent.Attributes, attr("bobr.tenant", "acme"))
	call := chatSpan(0, attr("gen_ai.input.messages", `[{"role":"user","content":"`+sentence+`"}]`))
	captureIngest(t, st, c, snap, call, agent)
	if len(c.got) != 0 || len(st.rows) != 1 || st.rows[0].HasCapture {
		t.Errorf("%d captures, rows %+v; want none and a row with no capture", len(c.got), st.rows)
	}
}

// A span's own operation is read as a row reads it: through nameOf, so ai.telemetry.functionId "Support.Reply" is
// the operation support.reply, and from the project's operation_attributes when it sets them.
func TestCaptureOffResolvesASpansOwnOperation(t *testing.T) {
	off := false
	opOff := map[string]core.OperationSpec{"support.reply": {Group: "support", Settings: core.Settings{Capture: &off}}}
	outer := func(attrs ...string) *tracepb.Span {
		sp := toolSpan(0, -1, append([]string{"ai.operationId", "ai.generateText", "app.note", sentence, "ai.prompt", sentence}, attrs...)...)
		sp.Name = "ai.generateText"
		return sp
	}
	for _, c := range []struct {
		name string
		snap *core.Snapshot
		span *tracepb.Span
	}{
		{"functionId", &core.Snapshot{Project: "demo", Groups: map[string]core.GroupSpec{"support": {}}, Operations: opOff},
			outer("ai.telemetry.functionId", "Support.Reply")},
		{"operation_attributes", &core.Snapshot{Project: "demo", Groups: map[string]core.GroupSpec{"support": {}}, Operations: opOff,
			Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{
				Ingest: core.IngestSettings{OperationAttributes: []string{"app.flow"}}}}},
			outer("app.flow", "Support.Reply")},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, rc := &spanStore{}, &recordCapturer{}
			captureIngest(t, st, rc, c.snap, c.span)
			if l := leaks(st.span(t, "0000000000000001")); len(l) != 0 {
				t.Errorf("the outer span keeps %v", l)
			}
			if len(rc.got) != 0 {
				t.Errorf("%d captures, want none", len(rc.got))
			}
		})
	}
}

// A span that comes in a later request than its trace's capture-off sibling has capture off: the store answers the
// trace as stored with capture off.
func TestCaptureOffReachesALaterRequest(t *testing.T) {
	st, c := &spanStore{offTraces: map[string]bool{testTrace: true}}, &recordCapturer{}
	captureIngest(t, st, c, &core.Snapshot{Project: "demo"}, agentSpan(1))
	if l := leaks(st.span(t, "0000000000000002")); len(l) != 0 {
		t.Errorf("the agent span keeps %v", l)
	}
	if len(c.got) != 0 {
		t.Errorf("%d captures, want none", len(c.got))
	}
}

// With capture on everywhere, the same spans keep everything as before: the attributes, the names and the text.
func TestCaptureOnKeepsTheWholeTrace(t *testing.T) {
	st, c := &spanStore{}, &recordCapturer{}
	tool := toolSpan(2, -1, "gen_ai.operation.name", "execute_tool")
	tool.Name = sentence
	captureIngest(t, st, c, &core.Snapshot{Project: "demo"}, chatSpan(0), agentSpan(1), tool)
	if agent := st.span(t, "0000000000000002"); agent.Attributes["session.title"] != sentence || agent.DroppedAttributes != 0 {
		t.Errorf("the agent span: attributes %v, dropped %d", agent.Attributes, agent.DroppedAttributes)
	}
	if r := st.span(t, "0000000000000003"); r.Name != sentence || r.Tool != sentence {
		t.Errorf("the tool span: name %q, tool %q", r.Name, r.Tool)
	}
	if got := spanCaptures(c, st.rows); len(got) != 1 {
		t.Errorf("span text stored for %v, want the agent span's", got)
	}
}

// With capture off, a span name, trace name, tag, event name, or the tool or agent a span's name stands for, keeps
// the user's text only when it is name-shaped: else the name becomes the span's type, the others are left out, and
// each is counted. With capture on they are kept as sent.
func TestCaptureOffColumnsKeepNoUserText(t *testing.T) {
	own := otlp.Attrs{"gen_ai.operation.name": "execute_tool", "bobr.trace.name": sentence,
		"bobr.tags": `["support","` + sentence + `"]`}
	raw := rawSpan(sentence, event(sentence, spanStart), event("gen_ai.choice", spanStart))
	off := otlp.MapSpanCaptureOffForTest(raw, otlp.Attrs{}, own, nil)
	if l := leaks(off); len(l) != 0 {
		t.Errorf("the tool span keeps %v", l)
	}
	if off.Name != "tool" || off.Tool != "" || off.TraceName != "" || len(off.Tags) != 1 || off.Tags[0] != "support" ||
		len(off.Events) != 2 || off.Events[1].Name != "gen_ai.choice" || off.DroppedAttributes != 4 {
		t.Errorf("the tool span: name %q, tool %q, trace name %q, tags %v, events %+v, dropped %d",
			off.Name, off.Tool, off.TraceName, off.Tags, off.Events, off.DroppedAttributes)
	}
	agent := otlp.MapSpanCaptureOffForTest(rawSpan(sentence), otlp.Attrs{}, otlp.Attrs{"gen_ai.operation.name": "invoke_agent"}, nil)
	if l := leaks(agent); len(l) != 0 || agent.Name != "agent" || agent.Agent != "" {
		t.Errorf("the agent span keeps %v: name %q, agent %q", l, agent.Name, agent.Agent)
	}
	on := otlp.MapSpanForTest(raw, otlp.Attrs{}, own)
	if on.Name != sentence || on.Tool != sentence || on.TraceName != sentence || len(on.Tags) != 2 || on.Events[0].Name != sentence ||
		on.DroppedAttributes != 0 {
		t.Errorf("with capture on: %+v", on)
	}
	// Names that are names, and the GenAI conventions' "<operation> <model, tool or agent>", stay.
	for _, c := range []struct {
		name string
		own  otlp.Attrs
	}{
		{"execute_tool lookup_order", otlp.Attrs{"gen_ai.operation.name": "execute_tool"}},
		{"chat gpt-4o", otlp.Attrs{"gen_ai.operation.name": "chat"}},
		{"chat meta-llama/Llama-3-8B", otlp.Attrs{"gen_ai.operation.name": "chat", "gen_ai.request.model": "meta-llama/Llama-3-8B"}},
		{"invoke_agent Support Bot", otlp.Attrs{"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "Support Bot"}},
		{"ai.generateText.doGenerate", otlp.Attrs{}},
		{"ChatOpenAI", otlp.Attrs{}},
	} {
		if r := otlp.MapSpanCaptureOffForTest(rawSpan(c.name), otlp.Attrs{}, c.own, nil); r.Name != c.name || r.DroppedAttributes != 0 {
			t.Errorf("%q: name %q, dropped %d", c.name, r.Name, r.DroppedAttributes)
		}
	}
	// "<word> <text>" keeps nothing when the word is not the span's own operation, or the rest is not a name.
	for _, c := range []struct {
		name string
		own  otlp.Attrs
	}{
		{"chat " + sentence, otlp.Attrs{"gen_ai.operation.name": "chat"}},
		{"chat gpt-4o", otlp.Attrs{"gen_ai.operation.name": "execute_tool"}},
		{"refund please", otlp.Attrs{}},
	} {
		if r := otlp.MapSpanCaptureOffForTest(rawSpan(c.name), otlp.Attrs{}, c.own, nil); r.Name == c.name || r.DroppedAttributes != 1 {
			t.Errorf("%q: name %q, dropped %d", c.name, r.Name, r.DroppedAttributes)
		}
	}
}

// With capture off, bobr.* is kept by exact name only: bobr.metadata.<key>, which holds what an app passes to
// trace(metadata=...), and an unknown bobr.* name are dropped and counted, as langfuse.trace.metadata.<key> is.
// keep_attributes bobr.metadata. keeps the metadata.
func TestCaptureOffKeepsNoBobrMetadata(t *testing.T) {
	own := otlp.Attrs{"bobr.metadata.first_message": sentence, "bobr.note": sentence,
		"langfuse.trace.metadata.first_message": sentence, "bobr.user": "user-7", "bobr.attempts": "2"}
	rec := otlp.MapSpanCaptureOffForTest(rawSpan("w"), otlp.Attrs{}, own, nil)
	if l := leaks(rec); len(l) != 0 || rec.DroppedAttributes != 3 || rec.UserID != "user-7" || rec.Attributes["bobr.attempts"] != "2" {
		t.Errorf("keeps %v: trace metadata %v, attributes %v, dropped %d, user %q", l, rec.TraceMetadata, rec.Attributes,
			rec.DroppedAttributes, rec.UserID)
	}
	kept := otlp.MapSpanCaptureOffForTest(rawSpan("w"), otlp.Attrs{}, own, []string{"bobr.metadata."})
	if kept.TraceMetadata["first_message"] != sentence || kept.DroppedAttributes != 2 {
		t.Errorf("keep_attributes bobr.metadata.: trace metadata %v, dropped %d", kept.TraceMetadata, kept.DroppedAttributes)
	}
}

// With capture off, an attribute a trace name or tags are read from is never kept as an attribute, even when the
// field did not take it: a second trace name beside the one the field took, and a tags array too long to parse.
func TestCaptureOffKeepsNoTraceNameOrTagsAttribute(t *testing.T) {
	long := `["` + sentence + `","` + strings.Repeat("x", 9<<10) + `"]`
	for _, c := range []struct {
		name          string
		resource, own otlp.Attrs
	}{
		{"a second trace name", otlp.Attrs{}, otlp.Attrs{"bobr.trace.name": "checkout", "langfuse.trace.name": sentence}},
		{"a second trace name on the resource", otlp.Attrs{"langfuse.trace.name": sentence}, otlp.Attrs{"bobr.trace.name": "checkout"}},
		{"tags too long to parse", otlp.Attrs{}, otlp.Attrs{"langfuse.trace.tags": long}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := otlp.MapSpanCaptureOffForTest(rawSpan("w"), c.resource, c.own, nil)
			if l := leaks(rec); len(l) != 0 || rec.DroppedAttributes != 1 {
				t.Errorf("keeps %v, dropped %d; want nothing kept and 1 dropped", l, rec.DroppedAttributes)
			}
			// keep_attributes does not bring them back: their fields read them, with their own check.
			names := []string{"langfuse.trace.name", "langfuse.trace.tags"}
			if l := leaks(otlp.MapSpanCaptureOffForTest(rawSpan("w"), c.resource, c.own, names)); len(l) != 0 {
				t.Errorf("with keep_attributes: keeps %v", l)
			}
		})
	}
}

// lateStore is a spanStore that answers CaptureOffTraces from the spans it stored, and decides capture off when it
// stores spans, as the Postgres store's PutSpans does: a trace of the spans is capture off when a span of it is stored
// with capture off or comes with it, and then each span of the trace without capture off, stored or coming, goes
// through the filter, and the texts of those spans and of the trace's calls are deleted.
type lateStore struct {
	spanStore
	off     [][]string      // the capture-off traces of each PutSpans
	deleted map[string]bool // the capture ids deleted
	asked   [][]string      // the traces of each ApplyCaptureOff
}

// ApplyCaptureOff records the traces it is asked for: ingest calls it only when the project keeps no spans.
func (s *lateStore) ApplyCaptureOff(_ context.Context, _ string, ids []string, _ func(*core.SpanRecord)) (int, int64, error) {
	s.asked = append(s.asked, ids)
	return 0, 0, nil
}

func (s *lateStore) CaptureOffTraces(_ context.Context, _ string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, r := range s.spans {
		if r.CaptureOff && slices.Contains(ids, r.TraceID) {
			out[r.TraceID] = true
		}
	}
	return out, nil
}

func (s *lateStore) PutSpans(_ context.Context, spans []core.SpanRecord, filter func(*core.SpanRecord)) (int, error) {
	if s.deleted == nil {
		s.deleted = map[string]bool{}
	}
	var ids []string
	for _, r := range spans {
		if !slices.Contains(ids, r.TraceID) && slices.ContainsFunc(append(slices.Clone(s.spans), spans...),
			func(x core.SpanRecord) bool { return x.TraceID == r.TraceID && x.CaptureOff }) {
			ids = append(ids, r.TraceID)
		}
	}
	s.off = append(s.off, ids)
	s.spans = append(s.spans, spans...)
	for i := range s.spans {
		if r := &s.spans[i]; !r.CaptureOff && slices.Contains(ids, r.TraceID) {
			filter(r)
			r.CaptureOff, r.HasText, s.deleted[r.ID] = true, false, true
		}
	}
	for _, row := range s.rows {
		if slices.Contains(ids, row.TraceID) {
			s.deleted[row.CallID] = true
		}
	}
	return len(spans), nil
}

// An SDK sends a span when it ends, so the agent span around a model call and a tool call comes in a later request
// than they do. When only the agent span names the tenant with capture off, what the first request stored goes
// through capture off when the agent span comes: the tool span keeps no user text in its name, tool or attributes,
// and neither its text nor the model call's is kept.
func TestCaptureOffDecidedByALaterSpan(t *testing.T) {
	off := false
	snap := &core.Snapshot{Project: "demo", Overrides: []core.OverrideSpec{{Tenant: "acme", Settings: core.Settings{Capture: &off}}}}
	st, c := &lateStore{}, &recordCapturer{}
	call := chatSpan(0, attr("gen_ai.input.messages", `[{"role":"user","content":"`+sentence+`"}]`))
	tool := toolSpan(2, 1, "gen_ai.operation.name", "execute_tool", "session.title", sentence, "bobr.input", sentence)
	tool.Name = sentence
	captureIngest(t, st, c, snap, call, tool)
	if r := st.span(t, "0000000000000003"); len(leaks(r)) == 0 || !r.HasText || len(c.got) != 2 {
		t.Fatalf("the first request: tool span %+v, %d captures; want the text kept while capture is on", r, len(c.got))
	}

	agent := agentSpan(1)
	agent.Attributes = append(agent.Attributes, attr("bobr.tenant", "acme"))
	captureIngest(t, st, c, snap, agent)
	for _, r := range st.spans {
		if l := leaks(r); len(l) != 0 || !r.CaptureOff || r.HasText {
			t.Errorf("span %s of a capture-off trace keeps %v, capture_off %v, has_text %v", r.SpanID, l, r.CaptureOff, r.HasText)
		}
	}
	if r := st.span(t, "0000000000000003"); r.Name != "tool" || r.Tool != "" || r.DroppedAttributes != 3 {
		t.Errorf("the tool span: name %q, tool %q, dropped %d; want tool, none and 3 (name, tool, session.title)",
			r.Name, r.Tool, r.DroppedAttributes)
	}
	var kept int
	for _, g := range c.got {
		if !st.deleted[g.row.CallID] {
			kept++
		}
	}
	if kept != 0 {
		t.Errorf("%d captures stored for a capture-off trace", kept)
	}

	// A request whose trace has capture on takes nothing through capture off.
	st.off = nil
	other := chatSpan(5)
	other.TraceId = bytes.Repeat([]byte{0x6c}, 16)
	captureIngest(t, st, c, snap, other)
	if len(st.off) != 1 || len(st.off[0]) != 0 {
		t.Errorf("capture-off traces of the request %v, want none", st.off)
	}
}

// When the project keeps no spans, what is stored of a trace (a gateway call's text) still goes through capture off
// before the request that turns the trace capture off writes anything; when it keeps spans, PutSpans does it.
func TestCaptureOffWithTracesDisabled(t *testing.T) {
	off := false
	for _, disabled := range []bool{true, false} {
		snap := &core.Snapshot{Project: "demo", Overrides: []core.OverrideSpec{{Tenant: "acme", Settings: core.Settings{Capture: &off}}},
			Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{Traces: &core.TraceSettings{Disabled: disabled}}}}
		st, c := &lateStore{}, &recordCapturer{}
		agent := agentSpan(1)
		agent.Attributes = append(agent.Attributes, attr("bobr.tenant", "acme"))
		captureIngest(t, st, c, snap, agent)
		want := [][]string{{strings.Repeat("5b", 16)}}
		if !disabled {
			want = nil
		}
		if !slices.EqualFunc(st.asked, want, slices.Equal) {
			t.Errorf("traces disabled %v: ApplyCaptureOff asked for %v, want %v", disabled, st.asked, want)
		}
	}
}

// failingStore fails CaptureOffTraces.
type failingStore struct{ spanStore }

func (s *failingStore) CaptureOffTraces(context.Context, string, []string) (map[string]bool, error) {
	return nil, errors.New("the database is down")
}

// When the stored spans' capture cannot be read, capture off may hold for the trace: ingest answers 503, so the app
// sends the batch again, and writes no row, text or span.
func TestCaptureOffReadErrorWritesNothing(t *testing.T) {
	st, c := &failingStore{}, &recordCapturer{}
	in := otlp.New(st, (*snapshotOf)(&core.Snapshot{Project: "demo"}), c, &fixedClock{t: spanStart.Add(10 * time.Minute)},
		slog.New(slog.DiscardHandler), otlp.Options{})
	call := chatSpan(0, attr("gen_ai.input.messages", `[{"role":"user","content":"`+sentence+`"}]`))
	if out := memIngest(in, export(t, call, agentSpan(1))); out.Status != http.StatusServiceUnavailable {
		t.Fatalf("post: %+v, want 503", out)
	}
	if len(st.rows) != 0 || len(st.spans) != 0 || len(c.got) != 0 {
		t.Errorf("%d rows, %d spans, %d captures; want none", len(st.rows), len(st.spans), len(c.got))
	}
}
