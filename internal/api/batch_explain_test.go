// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bxKinds are the events every explain test appends, in order: acceptance step 7's escalated job.
var bxKinds = []string{"planned", "submitted", "cancel_ahead", "escalated", "completed"}

// bxPlan is the planned event's detail.
const bxPlan = `{"assignments":[{"target":"fake-a@batch","rows":2,"est_usd":0.01}],"targets":[{"target":"fake-a@batch","feasible":true}]}`

// bxJob stores a completed job of project with one row per custom id and the events of bxKinds, through the
// store, and answers its id and each row's id by custom id.
func bxJob(t *testing.T, srv *servertest.Server, project string, customIDs ...string) (string, map[string]string) {
	t.Helper()
	ctx := context.Background()
	job := core.BatchJob{ID: core.NewID(), Project: project, Operation: "support.reply", State: core.JobDraft, Source: core.JobSourceNative,
		Spec: core.BatchJobSpec{Operation: "support.reply"}, Open: true, CreatedBy: "maker", CreatedByKind: "key"}
	ids := map[string]string{}
	rows := make([]core.BatchRow, len(customIDs))
	for i, c := range customIDs {
		rows[i] = core.BatchRow{ID: core.NewID(), CustomID: c, Bytes: 8, Request: []byte("sealed")}
		ids[c] = rows[i].ID
	}
	if _, _, err := srv.Store.CreateBatchJob(ctx, job, "", rows, core.BatchCaps{}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.Pool().Exec(ctx, `UPDATE batch_jobs SET state = 'completed', open = false, ended_at = now() WHERE id = $1`, job.ID); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	for i, kind := range bxKinds {
		e := core.BatchEvent{JobID: job.ID, At: at.Add(time.Duration(i) * time.Second), Kind: kind, Rows: 2}
		if kind == "planned" {
			e.Detail = json.RawMessage(bxPlan)
		}
		if err := srv.Store.AddBatchEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	return job.ID, ids
}

// bxKey creates a key of role and answers it.
func bxKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", string(role), "--json")), &out); err != nil || out.Key == "" {
		t.Fatalf("create %s key %s: %v", role, name, err)
	}
	return out.Key
}

// bxGet sends GET path with key ("" for the admin key) and answers the status and body.
func bxGet(t *testing.T, srv *servertest.Server, key, path string) (int, []byte) {
	t.Helper()
	var header []string
	if key != "" {
		header = []string{"Authorization", "Bearer " + key}
	}
	resp, b := srv.Do(t, http.MethodGet, path, "", header...)
	return resp.StatusCode, b
}

// bxError is the code and message of an admin error answer; it fails the test when the body is not one.
func bxError(t *testing.T, body []byte) (code, message string) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil || e.Error.Code == "" {
		t.Fatalf("not an admin error: %v: %s", err, body)
	}
	return e.Error.Code, e.Error.Message
}

func bxExplain(t *testing.T, status int, body []byte) core.BatchExplain {
	t.Helper()
	if status != http.StatusOK {
		t.Fatalf("explain: %d %s", status, body)
	}
	var out core.BatchExplain
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("explain: %v: %s", err, body)
	}
	return out
}

func bxEventKinds(es []core.BatchEvent) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Kind
	}
	return out
}

func bxPath(jobID string) string { return "/admin/v1/batch/jobs/" + jobID + "/explain" }

// TestBatchExplain runs the route's cases on one server: each case stores its own job, so they share it
// and the package starts fewer servers.
func TestBatchExplain(t *testing.T) {
	srv := servertest.Start(t)
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *servertest.Server)
	}{
		{"Route", bxExplainRoute},
		{"NeedsRead", bxExplainNeedsRead},
		{"NotFound", bxExplainNotFound},
		{"RowQuery", bxExplainRowQuery},
		{"CLIAndTool", bxExplainCLIAndTool},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, srv) })
	}
}

// A read key and an admin key each get the job's events in order, the plan and the escalations, as JSON whose
// lists are never null.
func bxExplainRoute(t *testing.T, srv *servertest.Server) {
	jobID, _ := bxJob(t, srv, srv.Project, "a")
	for _, key := range []string{bxKey(t, srv, "reader", core.RoleRead), ""} {
		status, body := bxGet(t, srv, key, bxPath(jobID))
		out := bxExplain(t, status, body)
		if out.Job.ID != jobID || !slices.Equal(bxEventKinds(out.Events), bxKinds) {
			t.Fatalf("job %s, events %v; want %v", out.Job.ID, bxEventKinds(out.Events), bxKinds)
		}
		if len(out.Plans) != 1 || !bxSameJSON(out.Plans[0].Detail, bxPlan) {
			t.Fatalf("plans %+v", out.Plans)
		}
		if !slices.Equal(bxEventKinds(out.Escalations), []string{"cancel_ahead", "escalated"}) {
			t.Fatalf("escalations %v", bxEventKinds(out.Escalations))
		}
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(body, &raw)
		for _, k := range []string{"job", "chunks", "events", "plans", "escalations"} {
			if v, ok := raw[k]; !ok || string(v) == "null" {
				t.Errorf("the answer's %s is %s", k, v)
			}
		}
		for _, k := range []string{"row", "calls", "call_id"} {
			if _, ok := raw[k]; ok {
				t.Errorf("an explain without custom_id answers %s", k)
			}
		}
	}
}

func bxSameJSON(got []byte, want string) bool {
	var a, b any
	return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
}

// A call key gets what every read route answers a role below read: the same status and code as GET
// /admin/v1/calls, 403 forbidden.
func bxExplainNeedsRead(t *testing.T, srv *servertest.Server) {
	jobID, _ := bxJob(t, srv, srv.Project)
	key := bxKey(t, srv, "caller", core.RoleCall)
	refStatus, refBody := bxGet(t, srv, key, "/admin/v1/calls")
	refCode, _ := bxError(t, refBody)
	status, body := bxGet(t, srv, key, bxPath(jobID))
	code, _ := bxError(t, body)
	if status != refStatus || code != refCode || status != http.StatusForbidden || code != "forbidden" {
		t.Fatalf("a call key: %d %s, want %d %s as GET /admin/v1/calls answers (403 forbidden)", status, body, refStatus, refCode)
	}
}

// An unknown job, an id that is not a UUID and another project's job are each 404 not_found.
func bxExplainNotFound(t *testing.T, srv *servertest.Server) {
	admin := core.APIKey{ID: core.NewID(), Project: "p2", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_p2"}
	if _, err := srv.Store.CreateProject(context.Background(), "p2", admin, "hash-p2", false); err != nil {
		t.Fatal(err)
	}
	other, _ := bxJob(t, srv, "p2", "a")
	unknown := core.NewID()
	for _, tc := range []struct{ id, message string }{
		{unknown, "batch job " + unknown + " does not exist"},
		{"not-a-uuid", "batch job not-a-uuid does not exist"},
		{other, "batch job " + other + " does not exist"},
	} {
		status, body := bxGet(t, srv, "", bxPath(tc.id))
		if code, msg := bxError(t, body); status != http.StatusNotFound || code != "not_found" || msg != tc.message {
			t.Errorf("job %s: %d %s %q, want 404 not_found %q", tc.id, status, code, msg, tc.message)
		}
	}
	// A row query on another project's job names the job, not the row.
	status, body := bxGet(t, srv, "", bxPath(other)+"?custom_id=a")
	if code, msg := bxError(t, body); status != http.StatusNotFound || code != "not_found" || strings.Contains(msg, "row") {
		t.Errorf("a row of another project's job: %d %s %q", status, code, msg)
	}
}

// ?custom_id= answers that row's id and its ledger rows in attempt order; an unknown one is 404 naming it; one
// over 256 bytes or with a control character is 400 invalid.
func bxExplainRowQuery(t *testing.T, srv *servertest.Server) {
	jobID, ids := bxJob(t, srv, srv.Project, "a/b c", "d")
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	ledger := func(attempt int, lane, status string, at time.Time) core.CallRow {
		return core.CallRow{ID: core.NewID(), CallID: ids["a/b c"], Attempt: attempt, Project: srv.Project, StartedAt: at,
			Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1",
			Status: status, CostSource: core.CostNone, CacheStatus: core.CacheOff, Trusted: true, Source: core.SourceGateway,
			Lane: lane, JobID: jobID, CostUSD: 0.001}
	}
	if _, err := srv.Store.InsertCalls(context.Background(), []core.CallRow{
		ledger(2, core.LaneSync, "ok", start.Add(time.Minute)), ledger(1, core.LaneBatch, "error", start)}); err != nil {
		t.Fatal(err)
	}

	status, body := bxGet(t, srv, "", bxPath(jobID)+"?"+url.Values{"custom_id": {"a/b c"}}.Encode())
	out := bxExplain(t, status, body)
	if out.CallID != ids["a/b c"] || out.Row == nil || out.Row.CustomID != "a/b c" || out.Row.State != core.RowQueued {
		t.Fatalf("call id %q, row %+v", out.CallID, out.Row)
	}
	if len(out.Calls) != 2 || out.Calls[0].Attempt != 1 || out.Calls[0].Lane != core.LaneBatch || out.Calls[1].Attempt != 2 ||
		out.Calls[1].Lane != core.LaneSync || len(out.Row.Attempts) != 2 {
		t.Fatalf("calls %+v, attempts %+v", out.Calls, out.Row.Attempts)
	}
	if !slices.Equal(bxEventKinds(out.Events), bxKinds) {
		t.Fatalf("events %v", bxEventKinds(out.Events))
	}

	status, body = bxGet(t, srv, "", bxPath(jobID)+"?custom_id=zzz")
	if code, msg := bxError(t, body); status != http.StatusNotFound || code != "not_found" || msg != "row zzz is not in job "+jobID {
		t.Errorf("an unknown row: %d %s %q", status, code, msg)
	}
	for _, bad := range []string{strings.Repeat("x", 257), "a\x01b", "a\nb"} {
		status, body := bxGet(t, srv, "", bxPath(jobID)+"?"+url.Values{"custom_id": {bad}}.Encode())
		if code, _ := bxError(t, body); status != http.StatusBadRequest || code != "invalid" {
			t.Errorf("custom_id %q: %d %s, want 400 invalid", bad, status, body)
		}
	}
	// 256 bytes is a custom_id like any other: not in the job.
	status, body = bxGet(t, srv, "", bxPath(jobID)+"?custom_id="+strings.Repeat("x", 256))
	if code, _ := bxError(t, body); status != http.StatusNotFound || code != "not_found" {
		t.Errorf("a custom_id of 256 bytes: %d %s, want 404", status, body)
	}
}

// With the explainer not built, the route answers 404 "is not built yet".
func TestBatchExplainNotBuilt(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Batch.Explainer = nil })
	status, body := bxGet(t, srv, "", bxPath(core.NewID()))
	if code, msg := bxError(t, body); status != http.StatusNotFound || code != "not_found" || !strings.Contains(msg, "is not built yet") {
		t.Fatalf("not built: %d %s %q", status, code, msg)
	}
}

// Acceptance step 21: bobr batch explain --json, the MCP tool batch_explain and the route answer the same events;
// the CLI's table lists them by kind, and --row adds the row's attempts.
func bxExplainCLIAndTool(t *testing.T, srv *servertest.Server) {
	jobID, _ := bxJob(t, srv, srv.Project, "r1")
	status, body := bxGet(t, srv, "", bxPath(jobID))
	route := bxExplain(t, status, body)

	cli := srv.MustCLI(t, "batch", "explain", jobID, "--json")
	res := mcpTool(t, srv, "batch_explain", map[string]any{"id": jobID})
	if res["isError"] == true {
		t.Fatalf("batch_explain: %s", mcpText(res))
	}
	// The CLI prints the body indented, so the events are compared as JSON values, not as bytes.
	want := bxEventsOf(t, "the route", string(body))
	if got := bxEventsOf(t, "bobr batch explain --json", cli); !reflect.DeepEqual(got, want) {
		t.Fatalf("the CLI's events differ from the route's:\n  cli %v\nroute %v", got, want)
	}
	if got := bxEventsOf(t, "batch_explain", mcpText(res)); !reflect.DeepEqual(got, want) {
		t.Fatalf("the MCP tool's events differ from the route's:\n  mcp %v\nroute %v", got, want)
	}
	if len(route.Events) != len(bxKinds) {
		t.Fatalf("the route answers %d events, want %d", len(route.Events), len(bxKinds))
	}

	table := srv.MustCLI(t, "batch", "explain", jobID)
	last := -1
	for _, kind := range bxKinds {
		i := strings.Index(table, kind)
		if i <= last {
			t.Fatalf("the table does not list %s after the kinds before it:\n%s", kind, table)
		}
		last = i
	}
	withRow := srv.MustCLI(t, "batch", "explain", jobID, "--row", "r1")
	if !strings.Contains(withRow, "ATTEMPT") {
		t.Fatalf("--row prints no attempts table:\n%s", withRow)
	}
	res = mcpTool(t, srv, "batch_explain", map[string]any{"id": jobID, "row": "nope"})
	if res["isError"] != true || !strings.Contains(mcpText(res), "row nope is not in job "+jobID) {
		t.Fatalf("batch_explain with an unknown row: %v", res)
	}
}

// bxEventsOf is the events of an explain body as decoded JSON values.
func bxEventsOf(t *testing.T, what, body string) []any {
	t.Helper()
	var out struct {
		Events []any `json:"events"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Events) == 0 {
		t.Fatalf("%s: no events: %v: %s", what, err, body)
	}
	return out.Events
}
