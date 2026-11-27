// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// histPath is the prompt route of support/reply-system with a tail, like "/versions?limit=2".
const histPath = "/admin/v1/prompts/support%2Freply-system"

// histPut writes one object with a reason and wants 200.
func histPut(t *testing.T, srv *servertest.Server, method, path, body, reason string) {
	t.Helper()
	if resp, got := srv.Do(t, method, path, body, core.HeaderReason, reason); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, got)
	}
}

// histText writes a text prompt of support/reply-system with a reason.
func histText(t *testing.T, srv *servertest.Server, text, reason string) {
	t.Helper()
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", `{"spec":{"type":"text","text":`+jsonText(text)+`}}`, reason)
}

// histGet is a GET that wants 200 and decodes the answer.
func histGet(t *testing.T, srv *servertest.Server, path string) map[string]any {
	t.Helper()
	resp, body := srv.Do(t, "GET", path, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	return decode(t, body)
}

// histVersions is the version numbers of a versions answer, in order, joined by spaces: "5 4".
func histVersions(t *testing.T, v map[string]any) string {
	t.Helper()
	list, ok := v["versions"].([]any)
	if !ok {
		t.Fatalf("versions is not a list: %v", v)
	}
	var out []string
	for _, e := range list {
		out = append(out, fmt.Sprint(at(e, "version")))
	}
	return strings.Join(out, " ")
}

func TestPromptVersions(t *testing.T) {
	srv := servertest.Start(t)
	histText(t, srv, replySystemV1, "first")
	histText(t, srv, replySystemV1, "the same again") // no_change: no version
	histText(t, srv, strings.Replace(replySystemV1, "answer", "reply", 1), "edit")
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":1,"staging":2}}}`, "labels")

	v := histGet(t, srv, histPath+"/versions")
	if at(v, "name") != "support/reply-system" || histVersions(t, v) != "2 1" {
		t.Fatalf("versions: %v", v)
	}
	list := v["versions"].([]any)
	v2, v1 := list[0], list[1]
	if at(v1, "reason") != "first" || !sameJSON(t, at(v1, "labels"), `["production"]`) || at(v1, "actor") != "admin" ||
		at(v1, "type") != "text" || at(v1, "deleted") != false || at(v1, "change_id") == nil || at(v1, "created_at") == nil ||
		at(v1, "actor_kind") == nil {
		t.Errorf("v1: %v", v1)
	}
	if at(v2, "reason") != "edit" || !sameJSON(t, at(v2, "labels"), `["staging"]`) || at(v2, "type") != "text" {
		t.Errorf("v2: %v", v2)
	}

	// Two labels on one version come sorted; a version with none has [].
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"staging":1,"production":1}}}`, "labels")
	list = histGet(t, srv, histPath+"/versions")["versions"].([]any)
	if !sameJSON(t, at(list[0], "labels"), `[]`) || !sameJSON(t, at(list[1], "labels"), `["production", "staging"]`) {
		t.Errorf("labels after the move: %v", list)
	}
}

func TestPromptVersionsPaging(t *testing.T) {
	srv := servertest.Start(t)
	for i := 1; i <= 5; i++ {
		histText(t, srv, fmt.Sprintf("Version %d for {{product}}.", i), fmt.Sprintf("v%d", i))
	}
	for _, c := range []struct{ query, want string }{
		{"?limit=2", "5 4"},
		{"?limit=2&before=4", "3 2"},
		{"?limit=2&before=2", "1"},
		{"?before=1", ""},
		{"", "5 4 3 2 1"},
	} {
		if got := histVersions(t, histGet(t, srv, histPath+"/versions"+c.query)); got != c.want {
			t.Errorf("versions%s: %v, want %s", c.query, got, c.want)
		}
	}
}

func TestPromptVersionsDeleted(t *testing.T) {
	srv := servertest.Start(t)
	histText(t, srv, replySystemV1, "first")
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":1}}}`, "label")
	histPut(t, srv, "DELETE", histPath+"/labels/production", "", "unlabel")
	histPut(t, srv, "DELETE", "/admin/v1/objects/prompt/support%2Freply-system", "", "gone")
	histText(t, srv, "Back again for {{product}}.\n", "back")

	v := histGet(t, srv, histPath+"/versions")
	if histVersions(t, v) != "3 2 1" {
		t.Fatalf("versions: %v", v)
	}
	list := v["versions"].([]any)
	if d := list[1]; at(d, "deleted") != true || at(d, "type") != nil || at(d, "reason") != "gone" || !sameJSON(t, at(d, "labels"), `[]`) {
		t.Errorf("the delete: %v", d)
	}
	if at(list[0], "deleted") != false || at(list[0], "type") != "text" || at(list[2], "type") != "text" {
		t.Errorf("versions: %v", list)
	}
}

func TestPromptVersionsErrors(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/prompts/support%2Fnever/versions", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "prompt support/never does not exist")

	histText(t, srv, replySystemV1, "first")
	for _, c := range []struct{ query, message string }{
		{"limit=0", "limit must be a number from 1 to 500"},
		{"limit=501", "limit must be a number from 1 to 500"},
		{"before=0", "before must be a version, a whole number above 0"},
		{"before=x", "before must be a version, a whole number above 0"},
	} {
		resp, body := srv.Do(t, "GET", histPath+"/versions?"+c.query, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.message)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/prompts/Support%2FA/versions", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
}

// histLines is the lines of a diff that start with prefix, without it, joined by newlines; headers ("---", "+++")
// left out.
func histLines(diff, prefix string) string {
	var out []string
	for line := range strings.SplitSeq(diff, "\n") {
		if strings.HasPrefix(line, prefix) && !strings.HasPrefix(line, "---") && !strings.HasPrefix(line, "+++") {
			out = append(out, strings.TrimPrefix(line, prefix))
		}
	}
	return strings.Join(out, "\n")
}

func TestPromptDiffText(t *testing.T) {
	srv := servertest.Start(t)
	histText(t, srv, replySystemV1, "first")
	histText(t, srv, strings.Replace(replySystemV1, "answer", "reply", 1), "edit")
	histText(t, srv, "You reply for {{plan}}. The customer is {{customer_name}}.\n", "plan")
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":"You reply for {{plan}}. The customer is {{customer_name}}.\n",`+
			`"variables":[{"name":"customer_name"},{"name":"plan"},{"name":"tone","required":false}]}}`, "declare")

	v := histGet(t, srv, histPath+"/diff?from=1&to=2")
	diff, _ := v["diff"].(string)
	if at(v, "name") != "support/reply-system" || at(v, "from") != 1.0 || at(v, "to") != 2.0 ||
		!strings.HasPrefix(diff, "--- v1\n+++ v2\n") ||
		histLines(diff, "-") != "You answer for {{product}}. The customer is {{customer_name}}." ||
		histLines(diff, "+") != "You reply for {{product}}. The customer is {{customer_name}}." ||
		!sameJSON(t, at(v, "variables_added"), `[]`) || !sameJSON(t, at(v, "variables_removed"), `[]`) {
		t.Errorf("diff 1 to 2: %v", v)
	}

	v = histGet(t, srv, histPath+"/diff?from=2&to=3")
	if !sameJSON(t, at(v, "variables_added"), `["plan"]`) || !sameJSON(t, at(v, "variables_removed"), `["product"]`) {
		t.Errorf("diff 2 to 3: %v", v)
	}
	// Backwards works too, the lists swapped.
	v = histGet(t, srv, histPath+"/diff?from=3&to=2")
	if !sameJSON(t, at(v, "variables_added"), `["product"]`) || !sameJSON(t, at(v, "variables_removed"), `["plan"]`) ||
		!strings.HasPrefix(at(v, "diff").(string), "--- v3\n+++ v2\n") {
		t.Errorf("diff 3 to 2: %v", v)
	}
	// Declared variables count, used or not: v4 only declares tone more.
	v = histGet(t, srv, histPath+"/diff?from=3&to=4")
	if at(v, "diff") != "" || !sameJSON(t, at(v, "variables_added"), `["tone"]`) || !sameJSON(t, at(v, "variables_removed"), `[]`) {
		t.Errorf("diff 3 to 4: %v", v)
	}
	v = histGet(t, srv, histPath+"/diff?from=2&to=2")
	if at(v, "diff") != "" || !sameJSON(t, at(v, "variables_added"), `[]`) || !sameJSON(t, at(v, "variables_removed"), `[]`) {
		t.Errorf("diff 2 to 2: %v", v)
	}
}

func TestPromptDiffChat(t *testing.T) {
	srv := servertest.Start(t)
	chat := func(system, placeholder string) string {
		return `{"spec":{"type":"chat","messages":[{"role":"system","content":` + jsonText(system) + `},` +
			`{"placeholder":"` + placeholder + `"},{"role":"user","content":"Hi {{customer_name}}"}]}}`
	}
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", chat("You answer for {{product}}.", "history"), "first")
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", chat("You reply for {{product}}.", "history"), "edit")
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", chat("You reply for {{product}}.", "past"), "rename")

	v := histGet(t, srv, histPath+"/diff?from=1&to=2")
	diff, _ := v["diff"].(string)
	if histLines(diff, "-") != `    "content": "You answer for {{product}}.",` ||
		histLines(diff, "+") != `    "content": "You reply for {{product}}.",` {
		t.Fatalf("diff:\n%s", diff)
	}
	// Keys come sorted, content before role, never in the order the struct declares them.
	if !strings.Contains(diff, "+    \"content\": \"You reply for {{product}}.\",\n     \"role\": \"system\"\n") {
		t.Errorf("diff:\n%s", diff)
	}
	if !sameJSON(t, at(v, "variables_added"), `[]`) || !sameJSON(t, at(v, "variables_removed"), `[]`) {
		t.Errorf("variables: %v", v)
	}

	// A placeholder message holds only its placeholder: no empty role or content.
	v = histGet(t, srv, histPath+"/diff?from=2&to=3")
	diff, _ = v["diff"].(string)
	if histLines(diff, "-") != `    "placeholder": "history"` || histLines(diff, "+") != `    "placeholder": "past"` ||
		!strings.Contains(diff, "   {\n-    \"placeholder\"") || strings.Contains(diff, `""`) {
		t.Errorf("diff:\n%s", diff)
	}
}

func TestPromptDiffErrors(t *testing.T) {
	srv := servertest.Start(t)
	histText(t, srv, replySystemV1, "first")
	histPut(t, srv, "DELETE", "/admin/v1/objects/prompt/support%2Freply-system", "", "gone")
	histText(t, srv, replySystemV1, "back")

	for _, q := range []string{"to=1", "from=1", "from=1&to=x", "from=0&to=1", "from=-1&to=1"} {
		resp, body := srv.Do(t, "GET", histPath+"/diff?"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "from and to must be versions, whole numbers above 0")
	}
	resp, body := srv.Do(t, "GET", histPath+"/diff?from=1&to=9", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "prompt support/reply-system has no version 9")
	resp, body = srv.Do(t, "GET", histPath+"/diff?from=2&to=3", "") // 2 is the delete
	wantError(t, resp, body, http.StatusNotFound, "not_found", "prompt support/reply-system has no version 2")
	resp, body = srv.Do(t, "GET", "/admin/v1/prompts/support%2Fnever/diff?from=1&to=2", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "prompt support/never has no version 1")
	if v := histGet(t, srv, histPath+"/diff?from=1&to=3"); at(v, "diff") != "" {
		t.Errorf("v1 and v3 hold the same text: %v", v)
	}
}

// histStats is the version rows of a stats answer.
func histStats(t *testing.T, srv *servertest.Server, query string) []any {
	t.Helper()
	v := histGet(t, srv, histPath+"/stats"+query)
	rows, ok := v["versions"].([]any)
	if !ok || at(v, "name") != "support/reply-system" {
		t.Fatalf("stats%s: %v", query, v)
	}
	return rows
}

// TestPromptStatsRoute is acceptance step 18 on the route: a row per version that calls used, a refused call
// counted on its version.
func TestPromptStatsRoute(t *testing.T) {
	srv := promptsSlice(t)
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":`+jsonText(replySystemV1)+`,"variables":`+replySystemVars+`}}`, "first")
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":1}}}`, "ship v1")
	srv.MustCLI(t, "prompt", "bind", "support.reply", "support/reply-system@production", "--reason", "x")

	for range 2 {
		if resp, body := fillNative(t, srv, `{"customer_name":"Ana","product":"Widget"}`); resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
	}
	if resp, body := fillNative(t, srv, `{"customer_name":"Ana"}`); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("call without product: %d %s", resp.StatusCode, body)
	}

	rows := histStats(t, srv, "")
	if len(rows) != 1 {
		t.Fatalf("stats: %v", rows)
	}
	r := rows[0].(map[string]any)
	if cost, _ := r["cost_usd"].(float64); r["version"] != 1.0 || r["calls"] != 3.0 || r["refused"] != 1.0 || r["errors"] != 0.0 || cost <= 0 {
		t.Errorf("v1: %v", r)
	}
	for _, k := range []string{"p50_ms", "p95_ms", "mean_input_tokens", "mean_output_tokens"} {
		if _, ok := r[k]; !ok {
			t.Errorf("v1 has no %s: %v", k, r)
		}
	}

	// Move production to v2 and call until a call runs v2.
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":`+jsonText(strings.Replace(replySystemV1, "answer", "reply", 1))+`,"variables":`+replySystemVars+`}}`, "edit")
	histPut(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":2}}}`, "ship v2")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		resp, body := fillNative(t, srv, `{"customer_name":"Ana","product":"Widget"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
		if oneRow(t, srv, resp).PromptVersion == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no call ran v2 after 10 seconds")
		}
	}
	rows = histStats(t, srv, "?since=1h")
	if len(rows) != 2 || at(rows[0], "version") != 2.0 || at(rows[0], "calls") != 1.0 || at(rows[1], "version") != 1.0 {
		t.Errorf("stats after the move: %v", rows)
	}

	// Acceptance step 18: bobr prompt stats --json answers the same rows, and the table prints both.
	v, code := admJSON(t, srv, "prompt", "stats", "support/reply-system")
	list, _ := v["versions"].([]any)
	if code != 0 || len(list) != 2 || at(list[1], "version") != 1.0 || at(list[1], "refused") != 1.0 {
		t.Fatalf("bobr prompt stats --json: exit %d, %v", code, v)
	}
	for _, r := range list {
		if cost, _ := at(r, "cost_usd").(float64); cost <= 0 || at(r, "p50_ms") == nil {
			t.Errorf("row %v", r)
		}
	}
	out := srv.MustCLI(t, "prompt", "stats", "support/reply-system")
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 3 || !strings.HasPrefix(lines[0], "VERSION") ||
		!strings.HasPrefix(lines[1], "v2 ") || !strings.HasPrefix(lines[2], "v1 ") {
		t.Errorf("bobr prompt stats printed:\n%s", out)
	}
}

func TestPromptStatsSince(t *testing.T) {
	srv := servertest.Start(t)
	histText(t, srv, replySystemV1, "first")

	future := url.QueryEscape(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	if rows := histStats(t, srv, "?since="+future); len(rows) != 0 {
		t.Errorf("since an hour from now: %v", rows)
	}
	for _, c := range []struct {
		query string
		back  time.Duration
	}{{"", 7 * 24 * time.Hour}, {"?since=24h", 24 * time.Hour}, {"?since=7d", 7 * 24 * time.Hour}, {"?since=2d", 48 * time.Hour}} {
		v := histGet(t, srv, histPath+"/stats"+c.query)
		s, _ := v["since"].(string)
		since, err := time.Parse(time.RFC3339, s)
		if err != nil || !strings.HasSuffix(s, "Z") || since.Sub(time.Now().Add(-c.back)).Abs() > time.Minute ||
			!sameJSON(t, at(v, "versions"), `[]`) {
			t.Errorf("stats%s: %v", c.query, v)
		}
	}
	// An RFC 3339 time in another zone answers in UTC.
	if v := histGet(t, srv, histPath+"/stats?since="+url.QueryEscape("2026-10-01T15:04:05+02:00")); at(v, "since") != "2026-10-01T13:04:05Z" {
		t.Errorf("since with an offset: %v", v)
	}
	// A fraction of a second is cut, from the filter as from the echo: a call 50 ms into the second counts for a since
	// 123 ms into it, which answers that whole second.
	call := core.NewID()
	if _, err := srv.Store.InsertCalls(context.Background(), []core.CallRow{{ID: call, CallID: call, Attempt: 1, Project: srv.Project,
		StartedAt: time.Date(2026, 10, 1, 3, 0, 0, 50e6, time.UTC), Operation: "support.reply", Group: "support", Variant: "default",
		Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Status: "ok", CostSource: core.CostNone,
		CacheStatus: "off", Trusted: true, Source: "gateway", PromptName: "support/reply-system", PromptVersion: 1}}); err != nil {
		t.Fatal(err)
	}
	v := histGet(t, srv, histPath+"/stats?since="+url.QueryEscape("2026-10-01T03:00:00.123Z"))
	if at(v, "since") != "2026-10-01T03:00:00Z" || !sameJSON(t, at(v, "versions"), `[{"version":1,"calls":1,"refused":0,"errors":0,`+
		`"cost_usd":0,"p50_ms":0,"p95_ms":0,"mean_input_tokens":0,"mean_output_tokens":0}]`) {
		t.Errorf("since with a fraction of a second: %v", v)
	}

	for _, q := range []string{"yesterday", "7", "d", "-1d", "1w", "7 d"} {
		resp, body := srv.Do(t, "GET", histPath+"/stats?since="+url.QueryEscape(q), "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid",
			"since must be an RFC 3339 time like 2026-10-01T15:04:05Z, or hours or days back like 24h or 7d")
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/prompts/support%2Fnever/stats", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "prompt support/never does not exist")
	resp, body = srv.Do(t, "GET", "/admin/v1/prompts/Support%2FA/stats", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
}

// TestPromptHistoryCommand is the history part of acceptance step 2, and the diff and stats commands on a live
// server.
func TestPromptHistoryCommand(t *testing.T) {
	srv := promptsSlice(t)
	admReplySystemV2(t, srv) // v1 with reason first, v2 with reason second
	srv.MustCLI(t, "prompt", "label", "set", "support/reply-system", "production", "--version", "1", "--reason", "ship v1")

	out := srv.MustCLI(t, "prompt", "history", "support/reply-system")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[0]), " ") != "VERSION WHEN BY LABELS REASON" {
		t.Fatalf("prompt history printed:\n%s", out)
	}
	v2, v1 := strings.Fields(lines[1]), strings.Fields(lines[2])
	// VERSION, the date and the time of WHEN, BY, LABELS, REASON.
	if len(v2) != 6 || v2[0] != "v2" || v2[3] != "admin" || v2[4] != "-" || v2[5] != "second" {
		t.Errorf("the v2 line: %q", lines[1])
	}
	if len(v1) != 6 || v1[0] != "v1" || v1[4] != "production" || v1[5] != "first" {
		t.Errorf("the v1 line: %q", lines[2])
	}

	out = srv.MustCLI(t, "prompt", "diff", "support/reply-system", "--from", "1", "--to", "2")
	if !strings.Contains(out, "\n-You answer for {{product}}. The customer is {{customer_name}}.\n") ||
		!strings.Contains(out, "\n+You reply for {{product}}. The customer is {{customer_name}}.\n") ||
		strings.Contains(out, "variables") {
		t.Errorf("prompt diff printed:\n%s", out)
	}
	out = srv.MustCLI(t, "prompt", "diff", "support/reply-system", "--from", "2", "--to", "2")
	admLine(t, "prompt diff of one version", out, "no difference")

	v, code := admJSON(t, srv, "prompt", "stats", "support/reply-system")
	if code != 0 || at(v, "name") != "support/reply-system" || !sameJSON(t, at(v, "versions"), `[]`) {
		t.Errorf("prompt stats --json: exit %d, %v", code, v)
	}
	out = srv.MustCLI(t, "prompt", "stats", "support/reply-system", "--since", "24h")
	if !strings.HasPrefix(out, "no calls since ") {
		t.Errorf("prompt stats printed %q", out)
	}
	if _, _, code := srv.CLI(t, "prompt", "stats", "support/reply-system", "--since", "soon"); code != 2 {
		t.Errorf("prompt stats --since soon: exit %d, want 2", code)
	}
	if v, code := admJSON(t, srv, "prompt", "history", "support/never"); code != 5 || at(v, "error", "code") != "not_found" {
		t.Errorf("prompt history of a missing prompt: exit %d, %v", code, v)
	}
	var hist struct {
		Versions []struct {
			Version int64    `json:"version"`
			Labels  []string `json:"labels"`
		} `json:"versions"`
	}
	out = srv.MustCLI(t, "prompt", "history", "support/reply-system", "--limit", "1", "--json")
	if json.Unmarshal([]byte(out), &hist) != nil || len(hist.Versions) != 1 || hist.Versions[0].Version != 2 {
		t.Errorf("prompt history --limit 1 --json: %s", out)
	}
	out = srv.MustCLI(t, "prompt", "history", "support/reply-system", "--limit", "1")
	if !strings.HasSuffix(out, "\nmore: --before 2\n") {
		t.Errorf("prompt history --limit 1 printed:\n%s", out)
	}
}
