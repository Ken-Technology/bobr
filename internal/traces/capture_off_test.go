// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// userText is the user's own words, as an app writes them into attributes bobr does not know: with capture off,
// no column, attribute, trace metadata or event may keep it.
const userText = "my invoice for march is wrong please refund"

// capOffSpan is a span as bobr traces show --span --json answers it, read with a struct of its own so the test
// also runs where the span record has no dropped_attributes.
type capOffSpan struct {
	Span struct {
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
		if !maps.Equal(root.TraceMetadata, map[string]string{"plan": "pro"}) {
			t.Errorf("the agent span's trace metadata %v, want only bobr.metadata.plan", root.TraceMetadata)
		}
		// session.title, app.note, langfuse.trace.metadata.topic and the resource's app.build.note. gen_ai.prompt is
		// span text, which never goes to attributes: with capture off it is not stored at all.
		if root.DroppedAttributes != 4 {
			t.Errorf("the agent span dropped %d attributes, want 4", root.DroppedAttributes)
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
		if got := traceIDs(traceList(t, srv, srv.AdminKey, "--where", "tool:lookup_order meta.plan:pro", "--since", "1h")); !slices.Contains(got, offTrace) {
			t.Errorf("tool:lookup_order meta.plan:pro found %v, want %s", got, offTrace)
		}
		var traceRow int
		if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM traces t WHERE t.project = $1 AND t.trace_id = $2
			AND to_jsonb(t)::text LIKE '%' || $3 || '%'`, srv.Project, offTrace, userText).Scan(&traceRow); err != nil || traceRow != 0 {
			t.Errorf("%d trace summaries hold the user's text (%v)", traceRow, err)
		}
	})

	t.Run("keep_attributes adds names with capture off", func(t *testing.T) {
		srv.MustCLI(t, "traces", "settings", "--keep-attribute", "app.note", "--keep-attribute", "langfuse.trace.metadata.",
			"--reason", "test")
		postCapOff(t, srv, keepTrace, start)
		root := showCapOff(t, srv, keepTrace, "c0ff000000000001").Span
		if root.Attributes["app.note"] != userText || root.TraceMetadata["topic"] != userText || root.DroppedAttributes != 2 {
			t.Errorf("the agent span: attributes %v, trace metadata %v, dropped %d; want app.note and topic kept, 2 dropped",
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
