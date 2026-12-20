// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// userText is the user's own words, as an app writes them into attributes bobr does not know: with capture off,
// no column, attribute, trace metadata or event may keep it.
const userText = "my invoice for march is wrong please refund"

// capOffSpan is a span as bobr traces show --span --json answers it, read with a struct of its own so the test
// also runs where the span record has no dropped_attributes.
type capOffSpan struct {
	Span struct {
		Name          string            `json:"name"`
		Agent         string            `json:"agent"`
		Tool          string            `json:"tool"`
		SessionID     string            `json:"session_id"`
		TraceMetadata map[string]string `json:"trace_metadata"`
		Attributes    map[string]string `json:"attributes"`
		Events        []struct {
			Name       string            `json:"name"`
			Attributes map[string]string `json:"attributes"`
		} `json:"events"`
		DroppedAttributes int  `json:"dropped_attributes"`
		HasText           bool `json:"has_text"`
	} `json:"span"`
}

// postCapOff posts one agent trace through POST /otlp/v1/traces: the agent span (span 1) carries a session title, a
// gen_ai.prompt, an unknown key, langfuse trace metadata and an allowlisted key beside the agent's name, and an event
// whose body is the user's text; its resource adds an unknown key and an allowlisted one; the tool span (span 2) has
// the tool's argument under a key bobr does not know.
func postCapOff(t *testing.T, srv *servertest.Server, trace string, start time.Time) {
	t.Helper()
	event := fmt.Sprintf(`{"name":"gen_ai.user.message","timeUnixNano":"%d","attributes":[%s,%s]}`, start.UnixNano(),
		kv("body", userText), kv("gen_ai.event.content", userText))
	root := otlpSpan(trace, "c0ff000000000001", "", "invoke_agent support-bot", 1, start, `{}`, []string{
		kv("gen_ai.operation.name", "invoke_agent"), kv("gen_ai.agent.name", "support-bot"), kv("gen_ai.conversation.id", "sess-9"),
		kv("session.title", userText), kv("gen_ai.prompt", userText), kv("app.note", userText),
		kv("langfuse.trace.metadata.topic", userText), kv("bobr.metadata.plan", "pro"), kv("gen_ai.response.id", "resp-1")}, event)
	tool := otlpSpan(trace, "c0ff000000000002", "c0ff000000000001", "execute_tool lookup_order", 1, start.Add(100*time.Millisecond), `{}`,
		[]string{kv("gen_ai.operation.name", "execute_tool"), kv("gen_ai.tool.name", "lookup_order"),
			kv("gen_ai.tool.call.arguments", `{"note":"`+userText+`"}`), kv("tool.argument.note", userText)})
	body := `{"resourceSpans":[{"resource":{"attributes":[` + kv("service.name", "shop-agent") + `,` + kv("host.name", "node-1") + `,` +
		kv("app.build.note", userText) + `]},"scopeSpans":[{"scope":{"name":"test"},"spans":[` + root + `,` + tool + `]}]}]}`
	if resp, got := srv.Do(t, "POST", "/otlp/v1/traces", body, "Authorization", "Bearer "+srv.AdminKey); resp.StatusCode != http.StatusOK {
		t.Fatalf("post spans: %d %s", resp.StatusCode, got)
	}
}

func showCapOff(t *testing.T, srv *servertest.Server, trace, span string) capOffSpan {
	t.Helper()
	var d capOffSpan
	waitFor(t, 10*time.Second, "span "+span+" is not stored", func() bool {
		out, _, code := srv.CLI(t, "traces", "show", trace, "--span", span, "--json")
		if code != 0 {
			return false
		}
		decodeJSON(t, "traces show --span", out, &d)
		return true
	})
	return d
}

// With capture off, a span keeps only the attributes, trace metadata and event attributes the capture-off allowlist
// names, counts the rest, and no row of spans or traces holds the user's text; the agent filter still finds the
// trace. With capture on, every attribute is kept as before. keep_attributes adds names to the allowlist.
func TestCaptureOffKeepsOnlyAllowlistedAttributes(t *testing.T) {
	srv := servertest.Start(t, fastJobs)
	start := time.Now().UTC().Add(-time.Minute)
	const (
		offTrace  = "c0ff00000000000000000000000000a1"
		onTrace   = "c0ff00000000000000000000000000a2"
		keepTrace = "c0ff00000000000000000000000000a3"
	)

	t.Run("capture off", func(t *testing.T) {
		srv.MustCLI(t, "set", "settings", "project", "--patch", `{"defaults":{"capture":false}}`, "--reason", "test")
		postCapOff(t, srv, offTrace, start)
		root := showCapOff(t, srv, offTrace, "c0ff000000000001").Span
		want := map[string]string{"gen_ai.operation.name": "invoke_agent", "gen_ai.response.id": "resp-1", "resource.host.name": "node-1"}
		if !maps.Equal(root.Attributes, want) {
			t.Errorf("the agent span's attributes %v, want only %v", root.Attributes, want)
		}
		if root.TraceMetadata != nil {
			t.Errorf("the agent span's trace metadata %v, want none: bobr.metadata.plan needs keep_attributes", root.TraceMetadata)
		}
		// session.title, app.note, langfuse.trace.metadata.topic, bobr.metadata.plan and the resource's app.build.note.
		// gen_ai.prompt is span text, which never goes to attributes: with capture off it is not stored at all.
		if root.DroppedAttributes != 5 {
			t.Errorf("the agent span dropped %d attributes, want 5", root.DroppedAttributes)
		}
		if root.Agent != "support-bot" || root.SessionID != "sess-9" || root.HasText {
			t.Errorf("the agent span: agent %q, session %q, has_text %v", root.Agent, root.SessionID, root.HasText)
		}
		if len(root.Events) != 1 || root.Events[0].Name != "gen_ai.user.message" || len(root.Events[0].Attributes) != 0 {
			t.Errorf("the agent span's events %+v, want the event with no attributes", root.Events)
		}
		tool := showCapOff(t, srv, offTrace, "c0ff000000000002").Span
		if !maps.Equal(tool.Attributes, map[string]string{"gen_ai.operation.name": "execute_tool", "resource.host.name": "node-1"}) ||
			tool.Tool != "lookup_order" ||
			tool.DroppedAttributes != 2 || tool.HasText {
			t.Errorf("the tool span: attributes %v, tool %q, dropped %d, has_text %v", tool.Attributes, tool.Tool, tool.DroppedAttributes, tool.HasText)
		}

		// No row keeps the user's text, in any column.
		var n int
		if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM spans s WHERE s.project = $1 AND s.trace_id = $2
			AND to_jsonb(s)::text LIKE '%' || $3 || '%'`, srv.Project, offTrace, userText).Scan(&n); err != nil || n != 0 {
			t.Errorf("%d spans hold the user's text (%v)", n, err)
		}

		// The trace filters read the span's fields, which capture off keeps.
		waitFor(t, 15*time.Second, "traces list --where agent:support-bot does not find the trace", func() bool {
			return slices.Contains(traceIDs(traceList(t, srv, srv.AdminKey, "--where", "agent:support-bot", "--since", "1h")), offTrace)
		})
		if got := traceIDs(traceList(t, srv, srv.AdminKey, "--where", "tool:lookup_order", "--since", "1h")); !slices.Contains(got, offTrace) {
			t.Errorf("tool:lookup_order found %v, want %s", got, offTrace)
		}
		var traceRow int
		if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM traces t WHERE t.project = $1 AND t.trace_id = $2
			AND to_jsonb(t)::text LIKE '%' || $3 || '%'`, srv.Project, offTrace, userText).Scan(&traceRow); err != nil || traceRow != 0 {
			t.Errorf("%d trace summaries hold the user's text (%v)", traceRow, err)
		}
	})

	t.Run("keep_attributes adds names with capture off", func(t *testing.T) {
		srv.MustCLI(t, "traces", "settings", "--keep-attribute", "app.note", "--keep-attribute", "langfuse.trace.metadata.",
			"--keep-attribute", "bobr.metadata.", "--reason", "test")
		postCapOff(t, srv, keepTrace, start)
		root := showCapOff(t, srv, keepTrace, "c0ff000000000001").Span
		if root.Attributes["app.note"] != userText || root.TraceMetadata["topic"] != userText || root.TraceMetadata["plan"] != "pro" ||
			root.DroppedAttributes != 2 {
			t.Errorf("the agent span: attributes %v, trace metadata %v, dropped %d; want app.note, topic and plan kept, 2 dropped",
				root.Attributes, root.TraceMetadata, root.DroppedAttributes)
		}
		for _, k := range []string{"session.title", "gen_ai.prompt", "resource.app.build.note"} {
			if _, ok := root.Attributes[k]; ok {
				t.Errorf("the agent span kept %s", k)
			}
		}
	})

	t.Run("capture on", func(t *testing.T) {
		srv.MustCLI(t, "set", "settings", "project", "--patch", `{"defaults":{"capture":null}}`, "--reason", "test")
		postCapOff(t, srv, onTrace, start)
		root := showCapOff(t, srv, onTrace, "c0ff000000000001").Span
		want := map[string]string{"gen_ai.operation.name": "invoke_agent", "gen_ai.response.id": "resp-1", "resource.host.name": "node-1",
			"session.title": userText, "app.note": userText, "resource.app.build.note": userText}
		if !maps.Equal(root.Attributes, want) || root.DroppedAttributes != 0 {
			t.Errorf("the agent span: attributes %v, dropped %d; want %v and none dropped", root.Attributes, root.DroppedAttributes, want)
		}
		if !maps.Equal(root.TraceMetadata, map[string]string{"plan": "pro", "topic": userText}) {
			t.Errorf("the agent span's trace metadata %v", root.TraceMetadata)
		}
		showCapOff(t, srv, onTrace, "c0ff000000000002")
		srv.Settle(t) // has_text reads true once the tool span's text is stored
		tool := showCapOff(t, srv, onTrace, "c0ff000000000002").Span
		if tool.Attributes["tool.argument.note"] != userText || tool.DroppedAttributes != 0 || !tool.HasText {
			t.Errorf("the tool span: attributes %v, dropped %d, has_text %v", tool.Attributes, tool.DroppedAttributes, tool.HasText)
		}
	})
}

// sdkTrace posts an agent run as an SDK sends it, in two requests, as spans end: first the model call, a tool call
// and a step the framework named after the user's message (span 2, 3 and 4), then the agent span around them (span
// 1). No span carries bobr.operation or bobr.tenant: the model call's row takes the operation service.name.chat,
// shop-agent.chat. The user's text is in the agent span's name, trace name, tags, an event's name, a session title,
// trace metadata (bobr's and traceloop's) and its input; in the tool's argument; in the step's name, which a tool
// span falls back to; and in the model call's messages and an evaluation's explanation.
func sdkTrace(t *testing.T, srv *servertest.Server, trace string, start time.Time) {
	t.Helper()
	inner, agent := sdkSpans(trace, start)
	post(t, srv, srv.AdminKey, inner...)
	post(t, srv, srv.AdminKey, agent)
}

// sdkSpans are sdkTrace's spans: the model call, the tool call and the step, then the agent span with agentAttrs
// added.
func sdkSpans(trace string, start time.Time, agentAttrs ...string) (inner []string, agent string) {
	at := func(ms int) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }
	eval := fmt.Sprintf(`{"name":"gen_ai.evaluation.result","timeUnixNano":"%d","attributes":[%s,%s,%s]}`, at(900).UnixNano(),
		kv("gen_ai.evaluation.name", "helpfulness"), kv("gen_ai.evaluation.score.label", "poor"),
		kv("gen_ai.evaluation.explanation", "The user wrote: "+userText))
	call := otlpSpan(trace, "5d50000000000002", "5d50000000000001", "chat small-1", 3, at(100), `{}`, []string{
		kv("gen_ai.operation.name", "chat"), kv("gen_ai.request.model", "small-1"), kv("gen_ai.usage.input_tokens", 12),
		kv("gen_ai.usage.output_tokens", 4), kv("gen_ai.input.messages", `[{"role":"user","content":"`+userText+`"}]`)}, eval)
	tool := otlpSpan(trace, "5d50000000000003", "5d50000000000001", "execute_tool lookup_order", 1, at(200), `{}`, []string{
		kv("gen_ai.operation.name", "execute_tool"), kv("gen_ai.tool.name", "lookup_order"),
		kv("gen_ai.tool.call.arguments", `{"note":"`+userText+`"}`), kv("tool.argument.note", userText)})
	step := otlpSpan(trace, "5d50000000000004", "5d50000000000001", userText, 1, at(300), `{}`, []string{
		kv("gen_ai.operation.name", "execute_tool")})
	event := fmt.Sprintf(`{"name":%q,"timeUnixNano":"%d","attributes":[]}`, userText, at(50).UnixNano())
	agent = otlpSpan(trace, "5d50000000000001", "", userText, 1, start, `{}`, append([]string{
		kv("gen_ai.operation.name", "invoke_agent"), kv("gen_ai.agent.name", "support-bot"), kv("gen_ai.conversation.id", "sess-9"),
		kv("langfuse.trace.name", userText), kv("tag.tags", []string{"support", userText}), kv("session.title", userText),
		kv("bobr.metadata.first_message", userText), kv("traceloop.association.properties.note", userText),
		kv("bobr.input", userText)}, agentAttrs...), event)
	return []string{call, tool, step}, agent
}

// holding counts the rows of spans, traces, the ledger (calls) and scores (eval_scores) of the trace that hold the
// user's text in any column, the scores that keep a reason, and the captures (text) of its spans and calls.
func holding(t *testing.T, srv *servertest.Server, trace string) map[string]int {
	t.Helper()
	got := map[string]int{}
	for name, q := range map[string]string{
		"spans":   `SELECT count(*) FROM spans x WHERE x.project = $1 AND x.trace_id = $2 AND to_jsonb(x)::text LIKE '%' || $3 || '%'`,
		"traces":  `SELECT count(*) FROM traces x WHERE x.project = $1 AND x.trace_id = $2 AND to_jsonb(x)::text LIKE '%' || $3 || '%'`,
		"calls":   `SELECT count(*) FROM calls x WHERE x.project = $1 AND x.trace_id = $2 AND to_jsonb(x)::text LIKE '%' || $3 || '%'`,
		"scores":  `SELECT count(*) FROM eval_scores x WHERE x.project = $1 AND x.trace_id = $2 AND to_jsonb(x)::text LIKE '%' || $3 || '%'`,
		"reasons": `SELECT count(*) FROM eval_scores x WHERE x.project = $1 AND x.trace_id = $2 AND x.reason IS NOT NULL AND $3 <> ''`,
		"captures": `SELECT count(*) FROM captures c WHERE c.project = $1 AND $3 <> '' AND (
			c.call_id IN (SELECT id FROM spans WHERE project = $1 AND trace_id = $2) OR
			c.call_id IN (SELECT call_id FROM calls WHERE project = $1 AND trace_id = $2))`,
	} {
		var n int
		if err := srv.Store.Pool().QueryRow(t.Context(), q, srv.Project, trace, userText).Scan(&n); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got[name] = n
	}
	return got
}

// Capture off on an operation reaches the whole trace through the OTLP route and Postgres: an SDK's agent run whose
// only span with the operation is its model call, and whose agent span comes in a later request, keeps the user's
// text in no column of spans, traces, the ledger or scores, and stores no text. With capture on everywhere, the same
// run keeps it as before.
func TestCaptureOffReachesTheWholeTrace(t *testing.T) {
	srv := servertest.Start(t, fastJobs)
	start := time.Now().UTC().Add(-time.Minute)
	const offTrace, onTrace = "5d5000000000000000000000000000a1", "5d5000000000000000000000000000a2"
	srv.MustCLI(t, "group", "add", "support", "--reason", "test")
	srv.MustCLI(t, "op", "add", "shop-agent.chat", "--group", "support", "--reason", "test")
	summarized := func(trace string) {
		t.Helper()
		waitFor(t, 15*time.Second, "trace "+trace+" has no summary of its 4 spans", func() bool {
			var spans int
			err := srv.Store.Pool().QueryRow(t.Context(), `SELECT spans FROM traces WHERE project = $1 AND trace_id = $2`,
				srv.Project, trace).Scan(&spans)
			return err == nil && spans == 4
		})
		srv.Settle(t)
	}

	t.Run("capture off on the operation", func(t *testing.T) {
		srv.MustCLI(t, "set", "operation", "shop-agent.chat", "--patch", `{"settings":{"capture":false}}`, "--reason", "test")
		sdkTrace(t, srv, offTrace, start)
		summarized(offTrace)
		if got := holding(t, srv, offTrace); !maps.Equal(got, map[string]int{"spans": 0, "traces": 0, "calls": 0, "scores": 0,
			"reasons": 0, "captures": 0}) {
			t.Errorf("rows holding the user's text or kept text: %v, want none", got)
		}
		var off, all, scores int
		if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE capture_off), count(*),
			(SELECT count(*) FROM eval_scores WHERE project = $1 AND trace_id = $2) FROM spans WHERE project = $1 AND trace_id = $2`,
			srv.Project, offTrace).Scan(&off, &all, &scores); err != nil || off != 4 || all != 4 || scores != 1 {
			t.Errorf("%d of %d spans stored with capture off, %d scores (%v); want 4 of 4 and the score without its reason",
				off, all, scores, err)
		}
		root := showCapOff(t, srv, offTrace, "5d50000000000001").Span
		if root.Agent != "support-bot" || root.SessionID != "sess-9" || root.TraceMetadata != nil || root.HasText ||
			len(root.Events) != 1 || root.Events[0].Name != "" {
			t.Errorf("the agent span: agent %q, session %q, metadata %v, has_text %v, events %+v", root.Agent, root.SessionID,
				root.TraceMetadata, root.HasText, root.Events)
		}
		if got := traceIDs(traceList(t, srv, srv.AdminKey, "--where", "agent:support-bot tool:lookup_order", "--since", "1h")); !slices.Contains(got, offTrace) {
			t.Errorf("agent:support-bot tool:lookup_order found %v, want %s", got, offTrace)
		}
	})

	t.Run("capture on everywhere", func(t *testing.T) {
		srv.MustCLI(t, "set", "operation", "shop-agent.chat", "--patch", `{"settings":{"capture":null}}`, "--reason", "test")
		sdkTrace(t, srv, onTrace, start)
		summarized(onTrace)
		waitFor(t, 15*time.Second, "the run's text is not stored", func() bool { return holding(t, srv, onTrace)["captures"] == 3 })
		got := holding(t, srv, onTrace)
		// The spans and the summary hold it in names and attributes; the ledger holds no text in any case.
		if got["spans"] != 3 || got["traces"] != 1 || got["calls"] != 0 || got["reasons"] != 1 || got["captures"] != 3 {
			t.Errorf("with capture on: %v; want 3 spans (the model call keeps its text only as its capture), the summary, no ledger row, one reason and 3 captures", got)
		}
		var off int
		if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM spans WHERE project = $1 AND trace_id = $2 AND capture_off`,
			srv.Project, onTrace).Scan(&off); err != nil || off != 0 {
			t.Errorf("%d spans stored with capture off (%v), want none", off, err)
		}
		root := showCapOff(t, srv, onTrace, "5d50000000000001").Span
		if root.TraceMetadata["first_message"] != userText || root.Attributes["session.title"] != userText || !root.HasText {
			t.Errorf("the agent span with capture on: metadata %v, attributes %v, has_text %v", root.TraceMetadata, root.Attributes, root.HasText)
		}
	})
}

// An SDK sends a span when it ends, so the agent span around a model call and a tool call comes in a later request
// than they do. When only that agent span names the tenant, and capture is off for the tenant, capture off still
// reaches the whole trace through the OTLP route and Postgres: what the first request and a gateway call of the trace
// stored while capture looked on goes when the agent span comes. No column of spans, traces, the ledger or scores
// keeps the user's text, no text or search entry of the trace is kept, a text search finds nothing and the trace view
// shows none of it.
func TestCaptureOffDecidedByALaterSpan(t *testing.T) {
	srv := servertest.Start(t, fastJobs)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	start := time.Now().UTC().Add(-time.Minute)
	const trace = "1a7e00000000000000000000000000a1"
	srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
	srv.MustCLI(t, "set", "override", "acme-quiet", "--spec", `{"tenant":"acme","settings":{"capture":false}}`, "--reason", "test")
	indexed := func() int {
		return rowCount(t, srv, `SELECT count(*) FROM trace_text_index WHERE project = $1 AND trace_id = $2`, srv.Project, trace)
	}

	// The first request and a gateway call inside the tool span: no span names the tenant yet, so capture is on.
	inner, agent := sdkSpans(trace, start, kv("bobr.tenant", "acme"))
	post(t, srv, srv.AdminKey, inner...)
	resp, body := chat(t, srv, srv.AdminKey, "support.reply", `{"model":"small-1","messages":[{"role":"user","content":"`+userText+`"}]}`,
		core.HeaderTraceParent, "00-"+trace+"-5d50000000000003-01")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat in the trace: %d %s", resp.StatusCode, body)
	}
	waitFor(t, 30*time.Second, "the model call's, the tool span's and the gateway call's text are not stored and indexed", func() bool {
		return holding(t, srv, trace)["captures"] == 3 && indexed() > 0
	})
	if got := holding(t, srv, trace); got["spans"] == 0 || got["reasons"] != 1 {
		t.Fatalf("before the agent span: %v; want spans holding the user's text and a score with its reason", got)
	}

	// The agent span names the tenant: capture is off for the whole trace.
	post(t, srv, srv.AdminKey, agent)
	waitFor(t, 15*time.Second, "trace "+trace+" has no summary of its 4 spans", func() bool {
		return rowCount(t, srv, `SELECT count(*) FROM traces WHERE project = $1 AND trace_id = $2 AND spans = 4`, srv.Project, trace) == 1
	})
	srv.Settle(t)
	if got := holding(t, srv, trace); !maps.Equal(got, map[string]int{"spans": 0, "traces": 0, "calls": 0, "scores": 0,
		"reasons": 0, "captures": 0}) {
		t.Errorf("rows holding the user's text or kept text: %v, want none", got)
	}
	if n := rowCount(t, srv, `SELECT count(*) FROM spans WHERE project = $1 AND trace_id = $2 AND (NOT capture_off OR has_text)`,
		srv.Project, trace); n != 0 {
		t.Errorf("%d spans not capture off or with text", n)
	}
	if n := indexed(); n != 0 {
		t.Errorf("%d search index rows of the trace, want none", n)
	}
	if got, _ := textList(t, srv, srv.AdminKey, "text:invoice"); len(got) != 0 {
		t.Errorf("text:invoice found %v, want nothing", got)
	}
	out, _, code := srv.CLI(t, "traces", "show", trace, "--json")
	if code != 0 || strings.Contains(out, userText[:12]) {
		t.Errorf("traces show %s (exit %d) holds the user's text", trace, code)
	}
	step := showCapOff(t, srv, trace, "5d50000000000004").Span
	tool := showCapOff(t, srv, trace, "5d50000000000003").Span
	if step.Name != "tool" || step.Tool != "" || step.HasText || tool.Tool != "lookup_order" || tool.HasText ||
		tool.Attributes["tool.argument.note"] != "" {
		t.Errorf("the step: name %q, tool %q, has_text %v; the tool span: tool %q, attributes %v, has_text %v",
			step.Name, step.Tool, step.HasText, tool.Tool, tool.Attributes, tool.HasText)
	}
	if got := traceIDs(traceList(t, srv, srv.AdminKey, "--where", "agent:support-bot tool:lookup_order", "--since", "1h")); !slices.Contains(got, trace) {
		t.Errorf("agent:support-bot tool:lookup_order found %v, want %s", got, trace)
	}
}

// Capture off holds at every write of a trace's text that comes after it, through the HTTP routes and Postgres. A
// Langfuse SDK uploads a run's media before it sends the run's spans: the bytes of a media item started then and sent
// after the spans turned the trace capture off are not kept, and a media item started after the spans is refused. A
// gateway call made in the trace after its last span keeps no text, though no span of the trace comes after it. The
// same run with capture on keeps its media and the gateway call's text.
func TestCaptureOffRefusesLaterMediaAndText(t *testing.T) {
	srv := servertest.Start(t, fastJobs)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	start := time.Now().UTC().Add(-time.Minute)
	srv.MustCLI(t, "set", "override", "acme-quiet", "--spec", `{"tenant":"acme","settings":{"capture":false}}`, "--reason", "test")
	const offTrace, onTrace = "f17e00000000000000000000000000a1", "f17e00000000000000000000000000a2"
	media := func(trace, body string) (int, *string) {
		t.Helper()
		sum := sha256.Sum256([]byte(body))
		start := fmt.Sprintf(`{"traceId":%q,"contentType":"image/png","contentLength":%d,"sha256Hash":%q,"field":"input"}`,
			trace, len(body), base64.StdEncoding.EncodeToString(sum[:]))
		resp, got := srv.Do(t, "POST", "/api/public/media", start, "Authorization", basic(srv.AdminKey))
		var out struct {
			UploadURL *string `json:"uploadUrl"`
		}
		_ = json.Unmarshal(got, &out)
		return resp.StatusCode, out.UploadURL
	}
	type outcome struct{ upload, later int }
	got := map[string]outcome{}
	for _, trace := range []string{offTrace, onTrace} {
		code, link := media(trace, "first image of "+trace)
		if code != http.StatusOK || link == nil {
			t.Fatalf("POST /api/public/media before the spans of %s: %d, upload URL %v", trace, code, link)
		}
		var tenant []string
		if trace == offTrace {
			tenant = []string{kv("bobr.tenant", "acme")}
		}
		inner, agent := sdkSpans(trace, start, tenant...)
		post(t, srv, srv.AdminKey, append(inner, agent)...)
		resp, _ := srv.Do(t, "PUT", strings.TrimPrefix(*link, srv.URL), "first image of "+trace, "Authorization", "", "Content-Type", "image/png")
		later, _ := media(trace, "second image of "+trace)
		got[trace] = outcome{resp.StatusCode, later}
		if resp, body := chat(t, srv, srv.AdminKey, "support.reply", `{"model":"small-1","messages":[{"role":"user","content":"`+userText+`"}]}`,
			core.HeaderTraceParent, "00-"+trace+"-5d50000000000003-01"); resp.StatusCode != http.StatusOK {
			t.Fatalf("chat in trace %s after its spans: %d %s", trace, resp.StatusCode, body)
		}
	}
	srv.Settle(t)
	gatewayText := func(trace string) int {
		return rowCount(t, srv, `SELECT count(*) FROM captures k JOIN calls c ON c.call_id = k.call_id
			WHERE c.project = $1 AND c.trace_id = $2 AND c.source = 'gateway'`, srv.Project, trace)
	}
	kept := func(trace string) int {
		return rowCount(t, srv, `SELECT count(*) FROM trace_media WHERE project = $1 AND trace_id = $2`, srv.Project, trace)
	}

	if o := got[offTrace]; o.upload == http.StatusOK || o.later != http.StatusBadRequest {
		t.Errorf("capture off: the upload answered %d and a later start %d; want the upload refused and 400", o.upload, o.later)
	}
	if n := kept(offTrace); n != 0 {
		t.Errorf("capture off: %d media items kept, want none", n)
	}
	if n := gatewayText(offTrace); n != 0 {
		t.Errorf("capture off: the gateway call made after the trace's spans kept its text (%d captures)", n)
	}
	if n := holding(t, srv, offTrace)["captures"]; n != 0 {
		t.Errorf("capture off: %d captures of the trace's spans and calls, want none", n)
	}

	if o := got[onTrace]; o.upload != http.StatusOK || o.later != http.StatusOK {
		t.Errorf("capture on: the upload answered %d and a later start %d; want 200 and 200", o.upload, o.later)
	}
	if n := kept(onTrace); n != 2 {
		t.Errorf("capture on: %d media items kept, want 2", n)
	}
	if n := gatewayText(onTrace); n != 1 {
		t.Errorf("capture on: %d captures of the gateway call, want 1", n)
	}
}
