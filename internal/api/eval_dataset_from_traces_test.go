// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The traces the from-traces tests post besides $T and $L (loopTrace, examples/traces/agent-loop.json):
// agent-secret.json ($S), and a trace with no text.
const (
	secretTrace = "3c4d5e6f708192a3b4c5d6e7f8091a2b"
	quietTrace  = "6af7651916cd43dd8448eb211c80319c"
)

var fixtureTime = regexp.MustCompile(`([tT]imeUnixNano": ")(\d+)"`)

// ftPost posts the fixture of examples/traces, its times moved so its first starts at at (zero: as it is).
func ftPost(t *testing.T, srv *servertest.Server, file string, at time.Time) {
	t.Helper()
	b, err := os.ReadFile("../../examples/traces/" + file)
	if err != nil {
		t.Fatal(err)
	}
	if !at.IsZero() {
		first := int64(-1)
		for _, m := range fixtureTime.FindAllSubmatch(b, -1) {
			if n, _ := strconv.ParseInt(string(m[2]), 10, 64); first < 0 || n < first {
				first = n
			}
		}
		b = fixtureTime.ReplaceAllFunc(b, func(m []byte) []byte {
			sub := fixtureTime.FindSubmatch(m)
			n, _ := strconv.ParseInt(string(sub[2]), 10, 64)
			return []byte(fmt.Sprintf(`%s%d"`, sub[1], n-first+at.UnixNano()))
		})
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post %s: %d %s", file, resp.StatusCode, body)
	}
}

// ftSettle waits for the ledger and the captures, then builds every summary marked dirty.
func ftSettle(t *testing.T, srv *servertest.Server) {
	t.Helper()
	srv.Settle(t)
	for {
		n, err := srv.Store.RefreshTraces(context.Background(), 1000)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// fromTracesServer is acceptance step 32's setup: support.secret registered sensitive; agent-run.json with a gateway
// call made inside its S6 and agent-loop.json, both moved to ten minutes ago; agent-secret.json; and a trace with
// no text.
func fromTracesServer(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	at := time.Now().Add(-10 * time.Minute)
	ftPost(t, srv, "agent-run.json", at)
	ftPost(t, srv, "agent-loop.json", at.Add(time.Minute))
	ftPost(t, srv, "agent-secret.json", time.Time{})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderTraceParent, "00-"+agentTrace+"-00f067aa0ba90205-01")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the gateway call: %d %s", resp.StatusCode, body)
	}
	quiet := fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},
		"scopeSpans":[{"spans":[{"traceId":%q,"spanId":"c000000000000001","name":"invoke_agent quiet-bot","kind":1,
		"startTimeUnixNano":"%d","endTimeUnixNano":"%d","attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"invoke_agent"}}]}]}]}]}`,
		quietTrace, at.UnixNano(), at.Add(time.Second).UnixNano())
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", quiet); resp.StatusCode != http.StatusOK {
		t.Fatalf("post the quiet trace: %d %s", resp.StatusCode, body)
	}
	ftSettle(t, srv)
	return srv
}

// traceCounts decodes a from-traces answer, checking skipped is an object, never null.
func traceCounts(t *testing.T, out []byte) core.TraceCaseCounts {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(out, &raw); err != nil || !strings.HasPrefix(string(raw["skipped"]), "{") {
		t.Fatalf("not TraceCaseCounts: %v %s", err, out)
	}
	return dsDecode[core.TraceCaseCounts](t, out)
}

func wantCounts(t *testing.T, what string, got core.TraceCaseCounts, added, changed, unchanged int, skipped map[string]int) {
	t.Helper()
	want := core.TraceCaseCounts{Added: added, Changed: changed, Unchanged: unchanged, Skipped: skipped}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: %+v, want %+v", what, got, want)
	}
}

// datasetCases answers a dataset's cases by id, both sides, with the admin key.
func datasetCases(t *testing.T, srv *servertest.Server, name string) map[string]core.Case {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/eval/datasets/"+name+"/cases?include_holdout=true", "")
	dsWant(t, "list cases", resp, body, http.StatusOK)
	out := map[string]core.Case{}
	for _, c := range dsDecode[struct{ Cases []core.Case }](t, body).Cases {
		out[c.ID] = c
	}
	return out
}

// Acceptance step 32.
func TestFromTracesAgentGold(t *testing.T) {
	srv := fromTracesServer(t)
	srv.MustCLI(t, "dataset", "create", "agent-gold", "--subject", "trace")
	add := []string{"dataset", "add", "agent-gold", "--from-traces", "--where", "tag:vip,loop", "--since", "1h", "--json"}
	wantCounts(t, "the first add", traceCounts(t, []byte(srv.MustCLI(t, add...))), 2, 0, 0, map[string]int{})

	cases := datasetCases(t, srv, "agent-gold")
	c, ok := cases["t-"+agentTrace]
	if !ok || len(cases) != 2 {
		t.Fatalf("cases %v, want t-%s and t-%s", cases, agentTrace, loopTrace)
	}
	if len(c.Input.Messages) != 1 || c.Input.Messages[0].Content[0].Text != "Where is order 1234?" || c.Recorded == nil ||
		c.Recorded.Content[0].Text != "Order 1234 ships today." || c.Meta.TraceID != agentTrace || c.Trace == nil || len(c.Trace.Steps) != 5 {
		t.Fatalf("case t-$T: %+v", c)
	}
	steps := map[string]core.TranscriptStep{}
	for _, s := range c.Trace.Steps {
		steps[s.Name] = s
	}
	if s := steps["execute_tool refund"]; s.Status != core.SpanStatusError {
		t.Errorf("refund %+v", s)
	}
	if s := steps["execute_tool lookup_order"]; s.SpanID != "00f067aa0ba90202" || !strings.Contains(s.Input, `"order_id":"1234"`) ||
		!strings.Contains(s.Output, `"status":"shipped"`) {
		t.Errorf("S3 %+v", s)
	}
	if s := steps["support.reply"]; s.SpanID != "00f067aa0ba90205" || s.Type != core.SpanTypeGeneration || s.CostUSD <= 0 {
		t.Errorf("S6 and its gateway call %+v", s)
	}
	if l := cases["t-"+loopTrace]; l.Trace == nil || len(l.Trace.Steps) != 24 || l.Recorded.Content[0].Text != "I could not find order 5678." {
		t.Errorf("case t-$L: %+v", l)
	}

	wantCounts(t, "the same add", traceCounts(t, []byte(srv.MustCLI(t, add...))), 0, 0, 2, map[string]int{})
	wantCounts(t, "$S", traceCounts(t, []byte(srv.MustCLI(t, "dataset", "add", "agent-gold", "--from-traces", "--trace", secretTrace, "--json"))),
		0, 0, 0, map[string]int{core.SkipTraceSensitive: 1})
	wantCounts(t, "no text", traceCounts(t, []byte(srv.MustCLI(t, "dataset", "add", "agent-gold", "--from-traces", "--trace", quietTrace, "--json"))),
		0, 0, 0, map[string]int{core.SkipNoText: 1})
	out := srv.MustCLI(t, "dataset", "add", "agent-gold", "--from-traces", "--trace", secretTrace, "--trace", quietTrace, "--trace", agentTrace)
	if want := "added 0, changed 0, unchanged 1\nskipped: no_text 1, trace_sensitive 1\nnext: bobr dataset show <name>\n"; out != want {
		t.Errorf("printed:\n%s\nwant\n%s", out, want)
	}
	if _, errOut, code := srv.CLI(t, "dataset", "add", "agent-gold", "--file", "../../examples/evals/support-gold.jsonl"); code == 0 ||
		!strings.Contains(errOut, "has no trace") {
		t.Fatalf("a file of call cases: exit %d, stderr %q", code, errOut)
	}
}

func TestFromTracesChecks(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"observability":{"traces":{"keep_days":3650}}}}`,
		core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	ftPost(t, srv, "agent-run.json", time.Time{})
	ftSettle(t, srv)
	srv.MustCLI(t, "dataset", "create", "tr", "--subject", "trace")
	srv.MustCLI(t, "dataset", "create", "calls", "--op", "support.reply")
	if _, _, err := srv.Store.CreateDataset(context.Background(), srv.Project, core.Dataset{Name: "labels.helpful", Kind: core.DatasetLabels,
		Rubric: "helpful"}, core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}, false); err != nil {
		t.Fatal(err)
	}
	from := func(name, body string, header ...string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/eval/datasets/"+name+"/from-traces", body, append([]string{dsReason, "test"}, header...)...)
	}
	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	var ids, many []string
	for i := range 101 {
		many = append(many, fmt.Sprintf("%032x", i+1))
	}
	ids = many[:100]
	idList := func(list []string) string { b, _ := json.Marshal(list); return string(b) }
	for _, c := range []struct{ name, body, want string }{
		{"tr", `{"trace_ids":["` + agentTrace + `"],"where":"tag:vip","since":"` + since + `"}`, "set trace_ids or where, not both"},
		{"tr", `{}`, "set trace_ids or where"},
		{"tr", `{"trace_ids":` + idList(many) + `}`, "at most 100 trace_ids"},
		{"tr", `{"trace_ids":["` + agentTrace + `","ABC"]}`, "trace_ids[1] must be 32 lowercase hex characters, not all zeros"},
		{"tr", `{"where":"tag:vip"}`, "since is required with where"},
		{"tr", `{"where":"tag:vip","since":"` + since + `","until":"2020-01-01T00:00:00Z"}`, "since must be before until"},
		{"tr", `{"where":"nope:x","since":"` + since + `"}`, "unknown key nope"},
		{"tr", `{"trace_ids":["` + agentTrace + `"],"sample":501}`, "sample must be from 0 to 500"},
		{"tr", `{"trace_ids":["` + agentTrace + `"],"sample":-1}`, "sample must be from 0 to 500"},
		{"tr", `{"trace_ids":["` + agentTrace + `"],"expected":"maybe"}`, "expected must be empty or recorded"},
		{"tr", `{"trace_ids":["` + agentTrace + `"],"extra":1}`, "unknown field"},
		{"calls", `{"trace_ids":["` + agentTrace + `"]}`, "dataset calls holds call cases: use from-calls"},
		{"labels.helpful", `{"trace_ids":["` + agentTrace + `"]}`, "dataset labels.helpful is written only by the label queue and label import"},
	} {
		resp, body := from(c.name, c.body)
		dsWant(t, c.body, resp, body, http.StatusBadRequest, `"invalid"`, c.want)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/eval/datasets/tr/from-traces", `{"trace_ids":["`+agentTrace+`"]}`, core.HeaderReason, longNote)
	dsWant(t, "a long note", resp, body, http.StatusBadRequest, `"invalid"`, tooLongNote)
	resp, body = from("nope", `{"trace_ids":["`+agentTrace+`"]}`)
	dsWant(t, "no such dataset", resp, body, http.StatusNotFound)
	resp, body = from("tr", `{"trace_ids":["`+agentTrace+`"]}`, "Authorization", "Bearer "+rolesKeys(t, srv)[core.RoleRead])
	dsWant(t, "a read key", resp, body, http.StatusForbidden, `"forbidden"`)

	// 100 ids are taken: none is stored. A dry run answers the counts and writes no case.
	resp, body = from("tr", `{"trace_ids":`+idList(ids)+`}`)
	dsWant(t, "100 ids", resp, body, http.StatusOK)
	wantCounts(t, "100 ids", traceCounts(t, body), 0, 0, 0, map[string]int{core.SkipNotFound: 100})
	resp, body = srv.Do(t, "POST", "/admin/v1/eval/datasets/tr/from-traces?dry_run=true", `{"trace_ids":["`+agentTrace+`"],"expected":"recorded"}`, dsReason, "test")
	dsWant(t, "dry run", resp, body, http.StatusOK)
	wantCounts(t, "dry run", traceCounts(t, body), 1, 0, 0, map[string]int{})
	if cases := datasetCases(t, srv, "tr"); len(cases) != 0 {
		t.Fatalf("the dry run wrote %v", cases)
	}
	resp, body = from("tr", `{"trace_ids":["`+agentTrace+`"],"expected":"recorded"}`)
	dsWant(t, "write", resp, body, http.StatusOK)
	c := datasetCases(t, srv, "tr")["t-"+agentTrace]
	if want, _ := json.Marshal(c.Recorded); c.Trace == nil || string(c.Expected) != string(want) {
		t.Fatalf("expected recorded: %s, want %s", c.Expected, want)
	}
}

// A session dataset makes one case of the session of each trace it picks.
func TestFromTracesSession(t *testing.T) {
	srv := servertest.Start(t)
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"observability":{"traces":{"keep_days":3650}}}}`,
		core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	ftPost(t, srv, "agent-run.json", time.Time{})
	ftPost(t, srv, "agent-run-2.json", time.Time{})
	ftSettle(t, srv)
	srv.MustCLI(t, "dataset", "create", "sessions", "--subject", "session")
	wantCounts(t, "add", traceCounts(t, []byte(srv.MustCLI(t, "dataset", "add", "sessions", "--from-traces", "--trace", agentTrace, "--trace", agentTrace2, "--json"))),
		1, 0, 0, map[string]int{})
	cases := datasetCases(t, srv, "sessions")
	c, ok := cases["s-sess-42"]
	if !ok || len(cases) != 1 || c.Meta.SessionID != "sess-42" || c.Meta.TraceID != "" || c.Trace == nil || len(c.Trace.Turns) != 2 ||
		c.Trace.SessionID != "sess-42" || c.Input.Messages[0].Content[0].Text != "Where is order 1234?" ||
		c.Recorded.Content[0].Text != "Yes, it shipped today." {
		t.Fatalf("cases %+v", cases)
	}
}
