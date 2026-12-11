// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// refundSpan is the failed refund tool span of agent-run.json.
const refundSpan = "00f067aa0ba90204"

// noTraceJob takes the summary job out of the server, so a trace's dirty mark stays until the test refreshes it.
// The job takes the mark before it writes the summary, and a session check in between sees neither.
func noTraceJob(p *api.Parts) {
	p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "observability.traces" })
}

// postCommentAs posts a comment body with key and answers the response.
func postCommentAs(t *testing.T, srv *servertest.Server, key, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/admin/v1/comments", body, "Authorization", "Bearer "+key)
}

// commentOK posts a comment with key, wants 201 and answers it.
func commentOK(t *testing.T, srv *servertest.Server, key, body string) core.TraceComment {
	t.Helper()
	resp, out := postCommentAs(t, srv, key, body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post %s: %d %s", body, resp.StatusCode, out)
	}
	var c core.TraceComment
	if err := json.Unmarshal(out, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// commentList lists comments by query with key.
func commentList(t *testing.T, srv *servertest.Server, key, query string) []core.TraceComment {
	t.Helper()
	resp, out := srv.Do(t, "GET", "/admin/v1/comments?"+query, "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(out, []byte(`"comments":[`)) {
		t.Fatalf("list %s: %d %s", query, resp.StatusCode, out)
	}
	var v struct {
		Comments []core.TraceComment `json:"comments"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	return v.Comments
}

// Security rule: the text is sealed at rest, and comes back opened.
func TestCommentRoundTrip(t *testing.T) {
	srv := postAgentRun(t, noTraceJob)
	keys := rolesKeys(t, srv)
	const text = "refund tool lacks permission"
	c := commentOK(t, srv, keys[core.RoleChange], `{"trace_id":"`+agentTrace+`","span_id":"`+refundSpan+`","text":"  `+text+`\n"}`)
	if !core.ValidID(c.ID) || c.Author != "k-change" || c.Text != text || c.TraceID != agentTrace || c.SpanID != refundSpan ||
		c.SessionID != "" || time.Since(c.CreatedAt) > time.Minute {
		t.Fatalf("answer %+v", c)
	}
	onSession := commentOK(t, srv, keys[core.RoleChange], `{"session_id":"sess-42","text":"user asked twice"}`)

	got := commentList(t, srv, keys[core.RoleRead], "trace="+agentTrace)
	if len(got) != 1 || got[0].ID != c.ID || got[0].Text != text || got[0].Author != "k-change" || !got[0].CreatedAt.Equal(c.CreatedAt) {
		t.Fatalf("trace list %+v, want %+v", got, c)
	}
	if got = commentList(t, srv, keys[core.RoleRead], "trace="+agentTrace+"&span="+refundSpan); len(got) != 1 || got[0].ID != c.ID {
		t.Fatalf("span list %+v", got)
	}
	if got = commentList(t, srv, keys[core.RoleRead], "trace="+agentTrace+"&span=00f067aa0ba90201"); len(got) != 0 {
		t.Fatalf("another span's list %+v", got)
	}
	if got = commentList(t, srv, keys[core.RoleRead], "session=sess-42"); len(got) != 1 || got[0].ID != onSession.ID ||
		got[0].Text != "user asked twice" {
		t.Fatalf("session list %+v", got)
	}

	var body []byte
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT body FROM trace_comments WHERE id = $1`, c.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if len(body) == 0 || bytes.Contains(body, []byte(text)) || bytes.Contains(body, []byte("refund")) {
		t.Fatalf("the stored body holds the text: %q", body)
	}
}

// The sealed body is bound to its row: copied onto another comment, it does not open there.
func TestCommentBodyBoundToRow(t *testing.T) {
	srv := postAgentRun(t)
	a := commentOK(t, srv, srv.AdminKey, `{"trace_id":"`+agentTrace+`","text":"first secret note"}`)
	b := commentOK(t, srv, srv.AdminKey, `{"trace_id":"`+agentTrace+`","text":"second note"}`)
	if _, err := srv.Store.Pool().Exec(context.Background(),
		`UPDATE trace_comments SET body = (SELECT body FROM trace_comments WHERE id = $1) WHERE id = $2`, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	resp, out := srv.Do(t, "GET", "/admin/v1/comments?trace="+agentTrace, "")
	wantError(t, resp, out, http.StatusInternalServerError, "internal", "")
	if bytes.Contains(out, []byte("secret")) {
		t.Fatalf("the error holds the text: %s", out)
	}
}

func TestCommentRoles(t *testing.T) {
	srv := postAgentRun(t)
	keys := rolesKeys(t, srv)
	body := `{"trace_id":"` + agentTrace + `","text":"looks slow"}`
	resp, out := postCommentAs(t, srv, keys[core.RoleRead], body)
	wantError(t, resp, out, http.StatusForbidden, "forbidden", "")

	mine := commentOK(t, srv, keys[core.RoleChange], body)
	admins := commentOK(t, srv, keys[core.RoleAdmin], body)
	if admins.Author != "admin" {
		t.Fatalf("the admin key's comment is by %q", admins.Author)
	}
	del := func(key, id string) (*http.Response, []byte) {
		return srv.Do(t, "DELETE", "/admin/v1/comments/"+id, "", "Authorization", "Bearer "+key)
	}
	resp, out = del(keys[core.RoleChange], admins.ID)
	wantError(t, resp, out, http.StatusForbidden, "forbidden",
		"comment "+admins.ID+" was posted by another key; only that key or an admin key can delete it")
	resp, out = del(keys[core.RoleRead], mine.ID)
	wantError(t, resp, out, http.StatusForbidden, "forbidden", "")
	if got := commentList(t, srv, keys[core.RoleRead], "trace="+agentTrace); len(got) != 2 {
		t.Fatalf("after the refused deletes: %+v", got)
	}

	resp, out = del(keys[core.RoleAdmin], mine.ID)
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, out), `{"id":"`+mine.ID+`","deleted":true}`) {
		t.Fatalf("admin deletes another's: %d %s", resp.StatusCode, out)
	}
	if resp, out = del(keys[core.RoleAdmin], admins.ID); resp.StatusCode != http.StatusOK {
		t.Fatalf("admin deletes its own: %d %s", resp.StatusCode, out)
	}
	resp, out = del(keys[core.RoleAdmin], admins.ID)
	wantError(t, resp, out, http.StatusNotFound, "not_found", "comment "+admins.ID+" does not exist")
	if got := commentList(t, srv, keys[core.RoleRead], "trace="+agentTrace); len(got) != 0 {
		t.Fatalf("after the deletes: %+v", got)
	}
}

// A comment belongs to the key that posted it, not to the name it carries: a comment an admin key imported with the
// author k-change is not the k-change key's to delete.
func TestCommentImportedAuthorIsNotTheOwner(t *testing.T) {
	srv := postAgentRun(t)
	keys := rolesKeys(t, srv)
	imported := commentOK(t, srv, keys[core.RoleAdmin],
		`{"trace_id":"`+agentTrace+`","text":"from the old tool","author":"k-change","at":"2025-03-01T10:00:00Z"}`)
	mine := commentOK(t, srv, keys[core.RoleChange], `{"trace_id":"`+agentTrace+`","text":"looks slow"}`)
	if imported.Author != "k-change" || mine.Author != "k-change" {
		t.Fatalf("authors %q and %q, want k-change", imported.Author, mine.Author)
	}
	// can_delete says what DELETE would answer this key, so the web shows no button the server refuses.
	for role, want := range map[core.Role4Key]map[string]bool{
		core.RoleRead:   {imported.ID: false, mine.ID: false},
		core.RoleChange: {imported.ID: false, mine.ID: true},
		core.RoleAdmin:  {imported.ID: true, mine.ID: true},
	} {
		resp, out := srv.Do(t, "GET", "/admin/v1/comments?trace="+agentTrace, "", "Authorization", "Bearer "+keys[role])
		var v struct {
			Comments []struct {
				ID        string `json:"id"`
				CanDelete *bool  `json:"can_delete"`
			} `json:"comments"`
		}
		if err := json.Unmarshal(out, &v); err != nil || resp.StatusCode != http.StatusOK || len(v.Comments) != 2 {
			t.Fatalf("%s lists: %d %s", role, resp.StatusCode, out)
		}
		for _, c := range v.Comments {
			if c.CanDelete == nil || *c.CanDelete != want[c.ID] {
				t.Errorf("%s: comment %s can_delete %v, want %v", role, c.ID, c.CanDelete, want[c.ID])
			}
		}
	}
	if _, out := postCommentAs(t, srv, keys[core.RoleChange], `{"trace_id":"`+agentTrace+`","text":"one more"}`); !bytes.Contains(out, []byte(`"can_delete":true`)) {
		t.Errorf("the poster's answer %s, want can_delete true", out)
	}
	del := func(key, id string) (*http.Response, []byte) {
		return srv.Do(t, "DELETE", "/admin/v1/comments/"+id, "", "Authorization", "Bearer "+key)
	}
	resp, out := del(keys[core.RoleChange], imported.ID)
	wantError(t, resp, out, http.StatusForbidden, "forbidden",
		"comment "+imported.ID+" was posted by another key; only that key or an admin key can delete it")
	if resp, out = del(keys[core.RoleChange], mine.ID); resp.StatusCode != http.StatusOK {
		t.Fatalf("the change key deletes the comment it posted: %d %s", resp.StatusCode, out)
	}
	if resp, out = del(keys[core.RoleAdmin], imported.ID); resp.StatusCode != http.StatusOK {
		t.Fatalf("the admin key deletes the imported comment: %d %s", resp.StatusCode, out)
	}
}

func TestCommentChecks(t *testing.T) {
	srv := postAgentRun(t)
	trace := `"trace_id":"` + agentTrace + `",`
	for _, tc := range []struct {
		body   string
		status int
		want   string
	}{
		{`{"text":"x"}`, 400, "set trace_id or session_id"},
		{`{` + trace + `"session_id":"sess-42","text":"x"}`, 400, "set trace_id or session_id, not both"},
		{`{"span_id":"` + refundSpan + `","text":"x"}`, 400, "span_id needs trace_id"},
		{`{"trace_id":"` + strings.ToUpper(agentTrace) + `","text":"x"}`, 400, "trace_id must be 32 lowercase hex characters, not all zeros"},
		{`{"trace_id":"00000000000000000000000000000000","text":"x"}`, 400, "trace_id must be 32 lowercase hex characters, not all zeros"},
		{`{` + trace + `"span_id":"B7AD6B7169203331","text":"x"}`, 400, "span_id must be 16 lowercase hex characters, not all zeros"},
		{`{"session_id":"a\u0007b","text":"x"}`, 400, "session_id must be at most 256 bytes of valid UTF-8, with no control characters"},
		{`{"session_id":"` + strings.Repeat("s", 257) + `","text":"x"}`, 400, "session_id must be at most 256 bytes of valid UTF-8, with no control characters"},
		{`{` + trace + `"text":" \n\t "}`, 400, "text must be 1 to 4000 characters, with no control characters but newline and tab"},
		{`{` + trace + `"text":"` + strings.Repeat("é", 4001) + `"}`, 400, "text must be 1 to 4000 characters, with no control characters but newline and tab"},
		{`{` + trace + `"text":"a\u0000b"}`, 400, "text must be 1 to 4000 characters, with no control characters but newline and tab"},
		{`{` + trace + `"text":"a\u009b31mred"}`, 400, "text must be 1 to 4000 characters, with no control characters but newline and tab"},
		{`{` + trace + `"text":"x","created_at":"2025-03-01T10:00:00Z"}`, 400, ""}, // the time a comment carries is at, from an admin key
		{`{` + trace + `"text":"x","author":" \t "}`, 400, "author must be 1 to 128 characters, with no control characters"},
		{`{"trace_id":"1af7651916cd43dd8448eb211c80319c","text":"x"}`, 404, "trace 1af7651916cd43dd8448eb211c80319c does not exist"},
		{`{` + trace + `"span_id":"00f067aa0ba902ff","text":"x"}`, 404, "span 00f067aa0ba902ff is not in trace " + agentTrace},
		{`{"session_id":"sess-none","text":"x"}`, 404, "session sess-none does not exist"},
	} {
		resp, out := srv.Do(t, "POST", "/admin/v1/comments", tc.body)
		code := "invalid"
		if tc.status == 404 {
			code = "not_found"
		}
		if resp.StatusCode != tc.status {
			t.Errorf("%.80s: %d %s, want %d", tc.body, resp.StatusCode, out, tc.status)
			continue
		}
		wantError(t, resp, out, tc.status, code, tc.want)
	}
	// 4000 characters, two bytes each, with newlines and tabs, are kept.
	long := strings.Repeat("é", 3997) + "\n\t" + "é"
	if c := commentOK(t, srv, srv.AdminKey, `{`+trace+`"text":"`+strings.ReplaceAll(strings.ReplaceAll(long, "\n", `\n`), "\t", `\t`)+`"}`); c.Text != strings.TrimSpace(long) {
		t.Fatalf("4000 characters: %d runes back", len([]rune(c.Text)))
	}
	// 4000 characters exactly.
	if c := commentOK(t, srv, srv.AdminKey, `{`+trace+`"text":"`+strings.Repeat("é", 4000)+`"}`); len([]rune(c.Text)) != 4000 {
		t.Fatalf("4000 characters: %d back", len([]rune(c.Text)))
	}

	for query, want := range map[string]string{
		"": "set trace or session",
		"trace=" + agentTrace + "&session=sess-42": "set trace or session, not both",
		"span=" + refundSpan:                       "span needs trace",
		"trace=ABC":                                "trace must be 32 lowercase hex characters, not all zeros",
		"trace=" + agentTrace + "&span=x":          "span must be 16 lowercase hex characters, not all zeros",
	} {
		resp, out := srv.Do(t, "GET", "/admin/v1/comments?"+query, "")
		wantError(t, resp, out, http.StatusBadRequest, "invalid", want)
	}
	resp, out := srv.Do(t, "DELETE", "/admin/v1/comments/not-an-id", "")
	wantError(t, resp, out, http.StatusBadRequest, "invalid", "id must be a UUID")
}

// sensitiveRun is one span of trace sensitiveTrace in session sess-secret, marked bobr.sensitive.
const sensitiveTrace = "3af7651916cd43dd8448eb211c80319c"

func postSensitiveRun(t *testing.T, srv *servertest.Server) {
	t.Helper()
	start := time.Now().Add(-time.Minute).UnixNano()
	run := fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},
		"scopeSpans":[{"spans":[{"traceId":%q,"spanId":"00f067aa0ba90301","name":"execute_tool refund","kind":1,
		"startTimeUnixNano":"%d","endTimeUnixNano":"%d","attributes":[{"key":"bobr.sensitive","value":{"boolValue":true}},
		{"key":"bobr.session","value":{"stringValue":"sess-secret"}}]}]}]}]}`, sensitiveTrace, start, start+int64(time.Millisecond))
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", run); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	spans, err := srv.Store.TraceSpans(context.Background(), "demo", sensitiveTrace)
	if err != nil || len(spans) != 1 || !spans[0].Sensitive {
		t.Fatalf("the sensitive span is not stored as sensitive: %+v %v", spans, err)
	}
}

// Security rule: no comment is kept on a sensitive trace or session.
func TestCommentRefusedOnSensitiveTrace(t *testing.T) {
	srv := postAgentRun(t, noTraceJob)
	postSensitiveRun(t, srv)
	resp, out := srv.Do(t, "POST", "/admin/v1/comments", `{"trace_id":"`+sensitiveTrace+`","text":"x"}`)
	wantError(t, resp, out, http.StatusBadRequest, "invalid", "comments are not kept on a sensitive trace")
	resp, out = srv.Do(t, "POST", "/admin/v1/comments", `{"trace_id":"`+sensitiveTrace+`","span_id":"00f067aa0ba90301","text":"x"}`)
	wantError(t, resp, out, http.StatusBadRequest, "invalid", "comments are not kept on a sensitive trace")
	resp, out = srv.Do(t, "POST", "/admin/v1/comments", `{"session_id":"sess-secret","text":"x"}`)
	wantError(t, resp, out, http.StatusBadRequest, "invalid", "comments are not kept on a sensitive session")
	if got := commentList(t, srv, srv.AdminKey, "trace="+sensitiveTrace); len(got) != 0 {
		t.Fatalf("comments kept: %+v", got)
	}
}

// postSessionRun posts trace traceID: a root span carrying session sessionID, and a child span with no session,
// marked bobr.sensitive when sensitive.
func postSessionRun(t *testing.T, srv *servertest.Server, traceID, sessionID string, sensitive bool) {
	t.Helper()
	start := time.Now().Add(-time.Minute).UnixNano()
	run := fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},
		"scopeSpans":[{"spans":[
		{"traceId":%[1]q,"spanId":"00f067aa0ba90401","name":"invoke_agent support-bot","kind":1,
		 "startTimeUnixNano":"%[3]d","endTimeUnixNano":"%[4]d","attributes":[{"key":"bobr.session","value":{"stringValue":%[2]q}}]},
		{"traceId":%[1]q,"spanId":"00f067aa0ba90402","parentSpanId":"00f067aa0ba90401","name":"execute_tool refund","kind":1,
		 "startTimeUnixNano":"%[3]d","endTimeUnixNano":"%[4]d","attributes":[{"key":"bobr.sensitive","value":{"boolValue":%[5]t}}]}
		]}]}]}`, traceID, sessionID, start, start+int64(time.Millisecond), sensitive)
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", run); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
}

// Security rule: an app often sets the session on the root span only; a sensitive child span with no session id
// still makes the session sensitive, before and after the trace is summarized.
func TestCommentRefusedOnSessionWithSensitiveChild(t *testing.T) {
	srv := servertest.Start(t, noTraceJob)
	postSessionRun(t, srv, sensitiveTrace, "sess-gap", true)
	for _, when := range []string{"not summarized yet", "summarized"} {
		resp, out := srv.Do(t, "POST", "/admin/v1/comments", `{"session_id":"sess-gap","text":"x"}`)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %d %s, want 400", when, resp.StatusCode, out)
		}
		wantError(t, resp, out, http.StatusBadRequest, "invalid", "comments are not kept on a sensitive session")
		if _, err := srv.Store.RefreshTraces(context.Background(), 1000); err != nil {
			t.Fatal(err)
		}
	}
	if got := commentList(t, srv, srv.AdminKey, "session=sess-gap"); len(got) != 0 {
		t.Fatalf("comments kept: %+v", got)
	}
}

// A comment's time is the server's clock.
func TestCommentTimeIsTheClock(t *testing.T) {
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	srv := servertest.Start(t, noTraceJob, func(p *api.Parts) { p.Clock = bpClock{at: at} })
	postSessionRun(t, srv, sensitiveTrace, "sess-plain", false)
	c := commentOK(t, srv, srv.AdminKey, `{"session_id":"sess-plain","text":"x"}`)
	if !c.CreatedAt.Equal(at) {
		t.Fatalf("created_at %v, want the clock's %v", c.CreatedAt, at)
	}
	if got := commentList(t, srv, srv.AdminKey, "session=sess-plain"); len(got) != 1 || !got[0].CreatedAt.Equal(at) {
		t.Fatalf("list %+v, want created_at %v", got, at)
	}
}

func TestCommentsNotBuiltWithoutBox(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.TraceComments = nil })
	for _, pattern := range []string{"GET /admin/v1/comments", "POST /admin/v1/comments", "DELETE /admin/v1/comments/{id}"} {
		resp, body := doPattern(t, srv, pattern)
		wantError(t, resp, body, http.StatusNotFound, "not_found", pattern+" is not built yet")
	}
}
