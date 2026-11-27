// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The traces of examples/traces: agent-run.json ($T) and agent-secret.json ($S).
const (
	trRun    = "0af7651916cd43dd8448eb211c80319c"
	trSecret = "3c4d5e6f708192a3b4c5d6e7f8091a2b"
	trRoot   = "b7ad6b7169203331" // $T's root
)

// trServer is bobr with the slice, bobr.test as a gateway host and spans kept 3650 days, with the fixtures of
// examples/traces posted.
func trServer(t *testing.T, files ...string) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	for _, f := range files {
		b, err := os.ReadFile("../../examples/traces/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
			t.Fatalf("post %s: %d %s", f, resp.StatusCode, body)
		}
	}
	return srv
}

// trSettle flushes the captures and builds every summary marked dirty.
func trSettle(t *testing.T, srv *servertest.Server) {
	t.Helper()
	flushCaptures(t, srv)
	for {
		n, err := srv.Store.RefreshTraces(t.Context(), 1000)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

func reader(srv *servertest.Server) core.CaptureReader {
	return srv.Parts.Capturer.(core.CaptureReader)
}

// failReader fails the test when any text is read.
type failReader struct{ t *testing.T }

func (r failReader) Read(context.Context, string, string) ([]byte, []byte, bool, error) {
	r.t.Error("a capture was read")
	return nil, nil, false, core.Errorf(core.ErrNotFound, "none")
}

func stepByID(tr *core.TraceTranscript, id string) core.TranscriptStep {
	for _, s := range tr.Steps {
		if s.SpanID == id {
			return s
		}
	}
	return core.TranscriptStep{}
}

// Acceptance step 32's case shape: $T with its gateway call under S6.
func TestTranscriptAgentRun(t *testing.T) {
	ctx := context.Background()
	srv := trServer(t, "agent-run.json")
	rows := gatewayRows(trRun, "00f067aa0ba90205", time.Unix(0, 1767225601500000000).UTC(), false)
	if _, err := srv.Store.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Say hi"}}}}})
	resp, _ := json.Marshal(core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}, FinishReason: "stop"})
	srv.Parts.Capturer.Capture(ctx, rows[1], req, resp)
	trSettle(t, srv)

	tr, err := traces.Transcript(ctx, srv.Store, reader(srv), srv.Project, trRun)
	if err != nil {
		t.Fatal(err)
	}
	if tr.TraceID != trRun || tr.Input != "Where is order 1234?" || tr.Output != "Order 1234 ships today." || tr.Turns != nil || tr.Truncated {
		t.Fatalf("transcript %+v", tr)
	}
	var ids []string
	for _, s := range tr.Steps {
		ids = append(ids, s.SpanID)
		if s.Depth != 1 || s.ParentSpanID != trRoot {
			t.Errorf("step %s: depth %d under %s", s.SpanID, s.Depth, s.ParentSpanID)
		}
	}
	if want := "00f067aa0ba90201 00f067aa0ba90202 00f067aa0ba90203 00f067aa0ba90204 00f067aa0ba90205"; strings.Join(ids, " ") != want {
		t.Fatalf("steps %v, want %s", ids, want)
	}
	if s := stepByID(tr, "00f067aa0ba90201"); !strings.Contains(s.Input, "user: Where is order 1234?") || s.Output != "Let me look up order 1234." {
		t.Errorf("S2 %+v", s)
	}
	if s := stepByID(tr, "00f067aa0ba90202"); s.Type != core.SpanTypeTool || s.Tool != "lookup_order" ||
		!strings.Contains(s.Input, `"order_id":"1234"`) || !strings.Contains(s.Output, `"status":"shipped"`) {
		t.Errorf("S3 %+v", s)
	}
	if s := stepByID(tr, "00f067aa0ba90204"); s.Status != core.SpanStatusError || s.ErrorType != "PermissionDenied" ||
		!strings.Contains(s.Output, "error: refund not allowed for order 1234") || s.Tool != "refund" {
		t.Errorf("S5 %+v", s)
	}
	nanos := func(usd float64) int64 { return int64(math.Round(usd * 1e9)) }
	if s := stepByID(tr, "00f067aa0ba90205"); s.Type != core.SpanTypeGeneration || s.Name != "support.reply" || s.Status != core.SpanStatusUnset ||
		s.Input != "user: Say hi" || s.Output != "hi" || nanos(s.CostUSD) != 2*nanos(0.00002) {
		t.Errorf("S6 merged with its call %+v", s)
	}
	all, _, err := srv.Store.ListCalls(ctx, srv.Project, core.CallFilter{TraceID: trRun, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := srv.Store.GetTrace(ctx, srv.Project, trRun)
	if err != nil || nanos(tr.CostUSD) != traces.CostNanos(all) || math.Abs(tr.CostUSD-sum.CostUSD) > 1e-9 || len(all) != 3 {
		t.Errorf("cost %v, rows %d nanos, summary %+v %v", tr.CostUSD, traces.CostNanos(all), sum, err)
	}
}

func TestTranscriptRefusals(t *testing.T) {
	ctx := context.Background()
	srv := trServer(t)
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	b, err := os.ReadFile("../../examples/traces/agent-secret.json")
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	// A plain trace with no text, and one whose only call asks for zero retention.
	const quiet, zdr = "6af7651916cd43dd8448eb211c80319c", "7af7651916cd43dd8448eb211c80319c"
	at := time.Now().UTC().Add(-time.Minute)
	post(t, srv, srv.AdminKey,
		otlpSpan(quiet, "c000000000000001", "", "invoke_agent quiet-bot", 1, at, `{}`, []string{kv("gen_ai.operation.name", "invoke_agent"),
			kv("bobr.session", "sess-quiet")}),
		otlpSpan(quiet, "c000000000000002", "c000000000000001", "execute_tool lookup_order", 1, at, `{}`,
			[]string{kv("gen_ai.operation.name", "execute_tool"), kv("gen_ai.tool.name", "lookup_order")}))
	rows := gatewayRows(zdr, "", at, false)
	rows[0].Privacy, rows[1].Privacy = "zdr", "zdr"
	if _, err := srv.Store.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	trSettle(t, srv)

	spans, err := srv.Store.TraceSpans(ctx, srv.Project, trSecret)
	if err != nil || len(spans) != 4 || !spans[0].Sensitive {
		t.Fatalf("$S is not stored sensitive: %d spans %v", len(spans), err)
	}
	for id, want := range map[string]string{trSecret: core.SkipTraceSensitive, zdr: core.SkipTraceSensitive,
		strings.Repeat("d", 32): core.SkipNotFound} {
		_, err := traces.Transcript(ctx, srv.Store, failReader{t}, srv.Project, id)
		if got, ok := traces.RefusalReason(err); !ok || got != want {
			t.Errorf("trace %s: %v (%q), want %s", id, err, got, want)
		}
	}
	quietSpans, _ := srv.Store.TraceSpans(ctx, srv.Project, quiet)
	_, err = traces.Transcript(ctx, srv.Store, reader(srv), srv.Project, quiet)
	if got, ok := traces.RefusalReason(err); !ok || got != core.SkipNoText || len(quietSpans) != 2 || quietSpans[0].HasText {
		t.Errorf("a trace with no text: %v (%q), spans %+v", err, got, quietSpans)
	}
	for id, want := range map[string]string{"sess-secret": core.SkipTraceSensitive, "sess-quiet": core.SkipNoText, "sess-none": core.SkipNotFound} {
		_, err := traces.SessionTranscript(ctx, srv.Store, failReaderFor(t, id), srv.Project, id)
		if got, ok := traces.RefusalReason(err); !ok || got != want {
			t.Errorf("session %s: %v (%q), want %s", id, err, got, want)
		}
	}
	if _, ok := traces.RefusalReason(fmt.Errorf("disk on fire")); ok {
		t.Error("another error is a refusal")
	}
}

// failReaderFor is failReader for a sensitive session, else a reader that answers nothing.
func failReaderFor(t *testing.T, session string) core.CaptureReader {
	if session == "sess-secret" {
		return failReader{t}
	}
	return nil
}

// With no root text, the input is the first model call's last user message and the output the last call's text.
func TestTranscriptFallbackIO(t *testing.T) {
	ctx := context.Background()
	srv := trServer(t)
	const trace = "8af7651916cd43dd8448eb211c80319c"
	at := time.Now().UTC().Add(-time.Minute)
	chat := func(span string, start time.Time, in, out string) string {
		return otlpSpan(trace, span, "e000000000000001", "chat", 3, start, `{}`, []string{kv("gen_ai.operation.name", "chat"),
			kv("gen_ai.provider.name", "openai"), kv("gen_ai.request.model", "small-1"), kv("gen_ai.usage.input_tokens", 10),
			kv("gen_ai.usage.output_tokens", 5), kv("gen_ai.input.messages", in),
			kv("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"text","content":"`+out+`"}]}]`)})
	}
	post(t, srv, srv.AdminKey,
		otlpSpan(trace, "e000000000000001", "", "invoke_agent shop-bot", 1, at, `{}`, []string{kv("gen_ai.operation.name", "invoke_agent")}),
		chat("e000000000000002", at.Add(time.Millisecond), `[{"role":"user","parts":[{"type":"text","content":"first question"}]}]`, "first answer"),
		chat("e000000000000003", at.Add(2*time.Millisecond), `[{"role":"user","parts":[{"type":"text","content":"first question"}]},`+
			`{"role":"assistant","parts":[{"type":"text","content":"first answer"}]},{"role":"user","parts":[{"type":"text","content":"second question"}]}]`,
			"final answer"))
	trSettle(t, srv)
	tr, err := traces.Transcript(ctx, srv.Store, reader(srv), srv.Project, trace)
	if err != nil || tr.Input != "first question" || tr.Output != "final answer" || len(tr.Steps) != 2 {
		t.Fatalf("transcript %+v %v", tr, err)
	}
	if s := tr.Steps[1]; s.Input != "user: second question" || s.Output != "final answer" || s.Type != core.SpanTypeGeneration {
		t.Errorf("the second call's step %+v", s)
	}
}

// postWide posts a trace whose root has text in and out, with n tool steps; failed is the index of the failed one
// (-1 for none), and attrs the extra attributes of each step.
func postWide(t *testing.T, srv *servertest.Server, trace, in string, n, failed int, attrs ...string) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Hour)
	root := fmt.Sprintf("%s000000000001", trace[:4])
	spans := []string{otlpSpan(trace, root, "", "invoke_agent wide-bot", 1, at, `{}`, []string{kv("gen_ai.operation.name", "invoke_agent"),
		kv("bobr.input", in), kv("bobr.output", "done")})}
	for i := range n {
		status := `{}`
		if i == failed {
			status = `{"code":2,"message":"failed"}`
		}
		spans = append(spans, otlpSpan(trace, fmt.Sprintf("%s%012x", trace[:4], 0x1000+i), root, "execute_tool step", 1,
			at.Add(time.Duration(i+1)*time.Millisecond), status, append([]string{kv("gen_ai.operation.name", "execute_tool"),
				kv("gen_ai.tool.name", fmt.Sprintf("tool_%d", i))}, attrs...)))
	}
	post(t, srv, srv.AdminKey, spans...)
}

// Crosses 200 steps (150 and 50 kept), 4 KiB a side, 64 KiB of step text and 32 KiB of input.
func TestTranscriptCaps(t *testing.T) {
	ctx := context.Background()
	srv := trServer(t)
	const many, two, edge, wide = "a1a1651916cd43dd8448eb211c80319c", "b2b2651916cd43dd8448eb211c80319c",
		"c3c3651916cd43dd8448eb211c80319c", "d4d4651916cd43dd8448eb211c80319c"
	postWide(t, srv, many, "in", 260, 169)
	postWide(t, srv, two, "in", 200, -1)
	side := strings.Repeat("a", 4095) + "é" + strings.Repeat("b", 903)
	postWide(t, srv, edge, "in", 1, -1, kv("gen_ai.tool.call.arguments", side))
	postWide(t, srv, wide, strings.Repeat("x", 40<<10), 40, -1, kv("gen_ai.tool.call.arguments", strings.Repeat("a", 4096)),
		kv("gen_ai.tool.call.result", strings.Repeat("b", 4096)))
	trSettle(t, srv)
	transcript := func(id string) *core.TraceTranscript {
		t.Helper()
		tr, err := traces.Transcript(ctx, srv.Store, reader(srv), srv.Project, id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return tr
	}

	tr := transcript(many)
	if len(tr.Steps) != 201 || tr.StepsDropped != 59 || tr.Steps[149].Name != "execute_tool step" ||
		tr.Steps[149].Tool != "tool_149" || tr.Steps[150].Tool != "tool_169" || tr.Steps[150].Status != core.SpanStatusError ||
		tr.Steps[151].Tool != "tool_210" || tr.Steps[200].Tool != "tool_259" {
		t.Fatalf("260 steps: %d kept, %d dropped", len(tr.Steps), tr.StepsDropped)
	}
	if tr = transcript(two); len(tr.Steps) != 200 || tr.StepsDropped != 0 {
		t.Fatalf("200 steps: %d kept, %d dropped", len(tr.Steps), tr.StepsDropped)
	}
	if tr = transcript(edge); len(tr.Steps) != 1 || len(tr.Steps[0].Input) != 4095 || !utf8.ValidString(tr.Steps[0].Input) || !tr.Truncated {
		t.Fatalf("a 5,000-byte side: %d bytes, truncated %v", len(tr.Steps[0].Input), tr.Truncated)
	}
	tr = transcript(wide)
	text := 0
	for _, s := range tr.Steps {
		text += len(s.Input) + len(s.Output)
	}
	if len(tr.Steps) != 40 || text > 64<<10 || text < 60<<10 || len(tr.Input) != 32<<10 || !tr.Truncated {
		t.Fatalf("40 steps of 8 KiB: %d steps, %d bytes of step text, input %d bytes, truncated %v", len(tr.Steps), text, len(tr.Input), tr.Truncated)
	}
}

// Crosses 50 turns and the steps of 5 traces.
func TestSessionTranscript(t *testing.T) {
	ctx := context.Background()
	srv := trServer(t, "agent-run.json")
	const quiet = "9af7651916cd43dd8448eb211c80319c"
	at := time.Now().UTC().Add(-2 * time.Hour)
	post(t, srv, srv.AdminKey,
		otlpSpan(quiet, "f000000000000001", "", "invoke_agent support-bot", 1, at, `{}`, []string{kv("gen_ai.operation.name", "invoke_agent"),
			kv("bobr.session", "sess-42")}))
	var spans, roots []string
	for i := range 52 {
		trace, root := fmt.Sprintf("%032x", 0x5000+i), fmt.Sprintf("%016x", 0x5000+i)
		roots = append(roots, root)
		start := at.Add(time.Duration(i) * time.Minute)
		spans = append(spans,
			otlpSpan(trace, root, "", "invoke_agent shop-bot", 1, start, `{}`, []string{kv("gen_ai.operation.name", "invoke_agent"),
				kv("bobr.session", "sess-52"), kv("bobr.input", fmt.Sprintf("q%d", i)), kv("bobr.output", fmt.Sprintf("a%d", i))}),
			otlpSpan(trace, fmt.Sprintf("%016x", 0x9000+i), root, "execute_tool lookup_order", 1, start.Add(time.Millisecond), `{}`,
				[]string{kv("gen_ai.operation.name", "execute_tool"), kv("gen_ai.tool.name", "lookup_order")}))
	}
	post(t, srv, srv.AdminKey, spans...)
	trSettle(t, srv)

	tr, err := traces.SessionTranscript(ctx, srv.Store, reader(srv), srv.Project, "sess-42")
	if err != nil || tr.SessionID != "sess-42" || tr.TraceID != "" || len(tr.Turns) != 2 || tr.Turns[0].TraceID != trRun ||
		tr.Turns[1].TraceID != quiet || tr.Turns[1].Input != "" || tr.Turns[1].Output != "" || tr.Turns[0].Input != "Where is order 1234?" ||
		tr.Input != "Where is order 1234?" || tr.Output != "Order 1234 ships today." || len(tr.Steps) != 5 || tr.Turns[0].Status != "error" {
		t.Fatalf("sess-42: %+v %v", tr, err)
	}

	tr, err = traces.SessionTranscript(ctx, srv.Store, reader(srv), srv.Project, "sess-52")
	if err != nil || len(tr.Turns) != 50 || tr.Turns[0].TraceID != fmt.Sprintf("%032x", 0x5002) || tr.Input != "q2" || tr.Output != "a51" ||
		len(tr.Steps) != 5 || tr.DurationMS != (51*time.Minute+1001*time.Millisecond).Milliseconds() {
		t.Fatalf("sess-52: %d turns, input %q, output %q, %d steps, %d ms, %v", len(tr.Turns), tr.Input, tr.Output, len(tr.Steps), tr.DurationMS, err)
	}
	for i, s := range tr.Steps {
		if s.ParentSpanID != roots[47+i] {
			t.Errorf("step %d under %s, want %s", i, s.ParentSpanID, roots[47+i])
		}
	}
}

// A root's text as message lists: the input is the last user message and the output the last assistant message,
// from gen_ai.*.messages or from langfuse.trace.input and langfuse.trace.output.
func TestTranscriptRootMessages(t *testing.T) {
	ctx := context.Background()
	srv := trServer(t)
	const genAI, lf = "1bf7651916cd43dd8448eb211c80319c", "2bf7651916cd43dd8448eb211c80319c"
	at := time.Now().UTC().Add(-time.Minute)
	root := func(trace, span string, attrs ...string) string {
		return otlpSpan(trace, span, "", "invoke_agent shop-bot", 1, at, `{}`, append([]string{kv("gen_ai.operation.name", "invoke_agent")}, attrs...))
	}
	post(t, srv, srv.AdminKey,
		root(genAI, "1b00000000000001",
			kv("gen_ai.input.messages", `[{"role":"system","parts":[{"type":"text","content":"be brief"}]},`+
				`{"role":"user","parts":[{"type":"text","content":"first question"}]},`+
				`{"role":"assistant","parts":[{"type":"text","content":"first answer"}]},`+
				`{"role":"user","parts":[{"type":"text","content":"second question"}]}]`),
			kv("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"text","content":"root answer"}]}]`)),
		root(lf, "2b00000000000001",
			kv("langfuse.trace.input", `[{"role":"system","content":"be brief"},{"role":"user","content":"lf question"}]`),
			kv("langfuse.trace.output", `[{"role":"assistant","content":[{"type":"text","text":"lf answer"}]}]`)))
	trSettle(t, srv)
	for trace, want := range map[string][2]string{genAI: {"second question", "root answer"}, lf: {"lf question", "lf answer"}} {
		tr, err := traces.Transcript(ctx, srv.Store, reader(srv), srv.Project, trace)
		if err != nil || tr.Input != want[0] || tr.Output != want[1] {
			t.Errorf("%s: input %q, output %q (%v), want %q and %q", trace, trOrEmpty(tr).Input, trOrEmpty(tr).Output, err, want[0], want[1])
		}
	}
}

func trOrEmpty(tr *core.TraceTranscript) *core.TraceTranscript {
	if tr == nil {
		return &core.TraceTranscript{}
	}
	return tr
}

// A session whose later trace has a zero-retention call is refused before the earlier trace's text is read.
func TestSessionTranscriptChecksFirst(t *testing.T) {
	ctx := context.Background()
	srv := trServer(t)
	const plain, zdr = "3bf7651916cd43dd8448eb211c80319c", "4cf7651916cd43dd8448eb211c80319c"
	at := time.Now().UTC().Add(-time.Hour)
	post(t, srv, srv.AdminKey,
		otlpSpan(plain, "3b00000000000001", "", "invoke_agent shop-bot", 1, at, `{}`, []string{kv("gen_ai.operation.name", "invoke_agent"),
			kv("bobr.session", "sess-zdr"), kv("bobr.input", "a question"), kv("bobr.output", "an answer")}),
		otlpSpan(zdr, "4c00000000000001", "", "invoke_agent shop-bot", 1, at.Add(time.Minute), `{}`,
			[]string{kv("gen_ai.operation.name", "invoke_agent"), kv("bobr.session", "sess-zdr")}))
	rows := gatewayRows(zdr, "4c00000000000001", at.Add(time.Minute), false)
	rows[0].Privacy, rows[1].Privacy = "zdr", "zdr"
	if _, err := srv.Store.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	trSettle(t, srv)
	if sum, err := srv.Store.GetTrace(ctx, srv.Project, zdr); err != nil || sum.Sensitive || sum.SessionID != "sess-zdr" {
		t.Fatalf("the zero-retention trace's summary: %+v %v", sum, err)
	}
	_, err := traces.SessionTranscript(ctx, srv.Store, failReader{t}, srv.Project, "sess-zdr")
	if got, ok := traces.RefusalReason(err); !ok || got != core.SkipTraceSensitive {
		t.Fatalf("sess-zdr: %v (%q), want %s", err, got, core.SkipTraceSensitive)
	}
}
