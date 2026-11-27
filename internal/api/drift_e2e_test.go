// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// driftVerdicts is one call's verdicts on question b2b of lead.fit by fake-w1 with model judge-1, one per value,
// created at at. InsertVerdicts counts each on the UTC date of its CreatedAt.
func driftVerdicts(project string, at time.Time, values ...float64) []core.VerdictRow {
	callID := core.NewID()
	rows := make([]core.VerdictRow, 0, len(values))
	for i, v := range values {
		rows = append(rows, core.VerdictRow{CallID: callID, Project: project, Operation: "lead.fit", Vendor: "fake-w1",
			VendorModel: "judge-1", ItemID: fmt.Sprintf("c%d", i+1), QuestionID: "b2b", Kind: core.EvalBoolean, ValueNum: &v,
			Source: core.ProbabilityVendor, CreatedAt: at, ExpiresAt: at.AddDate(0, 0, 30)})
	}
	return rows
}

// driftReport runs `bobr verdicts drift --json` with args and returns its rows.
func driftReport(t *testing.T, srv *servertest.Server, args ...string) []verdict.DriftRow {
	t.Helper()
	out := srv.MustCLI(t, append(append([]string{"verdicts", "drift"}, args...), "--json")...)
	var ans struct {
		Rows []verdict.DriftRow `json:"rows"`
	}
	if err := json.Unmarshal([]byte(out), &ans); err != nil || ans.Rows == nil {
		t.Fatalf("bobr verdicts drift %v --json: %v\n%s", args, err, out)
	}
	return ans.Rows
}

// driftTodayRow finds the row of fake-w1 on day.
func driftTodayRow(t *testing.T, rows []verdict.DriftRow, day string) verdict.DriftRow {
	t.Helper()
	i := slices.IndexFunc(rows, func(r verdict.DriftRow) bool { return r.Vendor == "fake-w1" && r.Day == day })
	if i < 0 {
		t.Fatalf("no row for fake-w1 on %s: %+v", day, rows)
	}
	return rows[i]
}

// Acceptance step 11, without the calls: 14 days at 90% true, then 6 false answers today.
func TestDriftEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var rows []core.VerdictRow
	for back := 1; back <= 14; back++ {
		values := make([]float64, 100)
		for i := range 90 {
			values[i] = 1
		}
		rows = append(rows, driftVerdicts(srv.Project, today.AddDate(0, 0, -back).Add(12*time.Hour), values...)...)
	}
	// Today: three calls of two false answers each, as the acceptance step's three calls write them.
	for range 3 {
		rows = append(rows, driftVerdicts(srv.Project, now, 0, 0)...)
	}
	if err := srv.Store.InsertVerdicts(context.Background(), rows); err != nil {
		t.Fatal(err)
	}

	report := driftReport(t, srv, "--op", "lead.fit", "--question", "b2b", "--min", "5")
	byDefault := driftReport(t, srv, "--op", "lead.fit", "--question", "b2b")
	table := srv.MustCLI(t, "verdicts", "drift", "--op", "lead.fit", "--min", "5")
	day := today.Format(time.DateOnly)
	if time.Now().UTC().Format(time.DateOnly) != day {
		t.Skip("the test ran across UTC midnight, so today moved under it")
	}

	r := driftTodayRow(t, report, day)
	if r.Baseline == nil || *r.Baseline != 0.9 || r.Value == nil || *r.Value >= 0.5 || !slices.Contains(r.Flags, "shift") {
		t.Fatalf("today's row with --min 5: %+v", r)
	}
	if r.N != 6 || r.BaselineN != 1400 || r.Operation != "lead.fit" || r.Question != "b2b" || r.Kind != core.EvalBoolean {
		t.Fatalf("today's row with --min 5: %+v", r)
	}
	// 14 days shown, each with its answers; the 14th day back is a baseline day only.
	if len(report) != 14 {
		t.Fatalf("%d rows, want 14: %+v", len(report), report)
	}
	for _, x := range report {
		if x.Day != day && len(x.Flags) != 0 {
			t.Fatalf("a past day at 0.9 is flagged: %+v", x)
		}
	}

	// 6 answers today is under the default min of 50: no flag.
	if r := driftTodayRow(t, byDefault, day); len(r.Flags) != 0 || r.Flags == nil || r.Value == nil || *r.Value != 0 {
		t.Fatalf("today's row with the default min: %+v", r)
	}

	// The table: today's line names the vendor and the flag.
	var line string
	for _, l := range strings.Split(table, "\n") {
		if strings.HasPrefix(l, day) {
			line = l
		}
	}
	if f := strings.Fields(line); len(f) != 7 || f[2] != "fake-w1" || f[3] != "6" || f[4] != "0.000" || f[5] != "0.900" || f[6] != "shift" {
		t.Fatalf("today's line %q in:\n%s", line, table)
	}
}

// driftKey creates a key with the role through `bobr key create` and returns it.
func driftKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", string(role), "--json")), &out); err != nil || out.Key == "" {
		t.Fatalf("create %s key %s: %v", role, name, err)
	}
	return out.Key
}

func TestDriftRouteRules(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	if err := srv.Store.InsertVerdicts(context.Background(), driftVerdicts(srv.Project, time.Now().UTC(), 1, 0)); err != nil {
		t.Fatal(err)
	}
	const path = "/admin/v1/verdicts/drift"

	resp, body := srv.Do(t, "GET", path, "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "operation is required")
	resp, body = srv.Do(t, "GET", path+"?question=b2b", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "operation is required")
	for _, tc := range []struct{ query, param string }{
		{"days=0", "days"}, {"days=91", "days"}, {"days=1.5", "days"},
		{"min=0", "min"}, {"min=1000001", "min"}, {"min=many", "min"},
		{"threshold=0", "threshold"}, {"threshold=1.5", "threshold"}, {"threshold=-0.1", "threshold"}, {"threshold=NaN", "threshold"},
		{"question=b2b%00", "question"}, {"question=b2b%FF", "question"}, {"question=" + strings.Repeat("q", 129), "question"},
	} {
		resp, body := srv.Do(t, "GET", path+"?operation=lead.fit&"+tc.query, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
		if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, tc.param+" ") {
			t.Errorf("%s: message %q does not name %s", tc.query, msg, tc.param)
		}
	}

	// The bounds are allowed, and the project's own rows come back.
	resp, body = srv.Do(t, "GET", path+"?operation=lead.fit&days=90&min=1000000&threshold=1", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"vendor":"fake-w1"`) {
		t.Fatalf("the bounds: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", path+"?operation=lead.fit&days=1&min=1&threshold=0.000001", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"n":2`) {
		t.Fatalf("the low bounds: %d %s", resp.StatusCode, body)
	}

	// Another project's key reads none of demo's rows.
	resp, body = srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherKey, _ := decode(t, body)["key"].(string)
	resp, body = srv.Do(t, "GET", path+"?operation=lead.fit", "", "Authorization", "Bearer "+otherKey)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"rows":[]}` {
		t.Fatalf("another project: %d %s", resp.StatusCode, body)
	}
	// An operation with no rows is the same empty answer.
	resp, body = srv.Do(t, "GET", path+"?operation=lead.other", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"rows":[]}` {
		t.Fatalf("an operation with no rows: %d %s", resp.StatusCode, body)
	}

	// The role read reads it; the role call does not.
	resp, body = srv.Do(t, "GET", path+"?operation=lead.fit", "", "Authorization", "Bearer "+driftKey(t, srv, "drift-read", core.RoleRead))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("role read: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", path+"?operation=lead.fit", "", "Authorization", "Bearer "+driftKey(t, srv, "drift-call", core.RoleCall))
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// The question filter takes any id an evaluation could store, and a report over MaxDriftSeries series answers 400.
func TestDriftQuestionFilter(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	now := time.Now().UTC()
	question := func(id string, rows []core.VerdictRow) []core.VerdictRow {
		for i := range rows {
			rows[i].QuestionID = id
		}
		return rows
	}
	// A tab (stored before ids refused control characters) and 100 three-byte characters: 300 bytes.
	wide := strings.Repeat("問", 100)
	for _, id := range []string{"tab\tq", wide, strings.Repeat("é", core.MaxEvalIDLen)} {
		if err := srv.Store.InsertVerdicts(ctx, question(id, driftVerdicts(srv.Project, now, 1))); err != nil {
			t.Fatal(err)
		}
		resp, body := srv.Do(t, "GET", "/admin/v1/verdicts/drift?operation=lead.fit&question="+url.QueryEscape(id), "")
		var ans struct{ Rows []verdict.DriftRow }
		if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Rows) != 1 ||
			ans.Rows[0].Question != id {
			t.Fatalf("question %q: %d %s", id, resp.StatusCode, body)
		}
	}

	// One more series than the cap: the report asks for a question, which it then answers.
	var many []core.VerdictRow
	for i := range verdict.MaxDriftSeries + 1 {
		rows := question(fmt.Sprintf("q%d", i), driftVerdicts(srv.Project, now, 1))
		rows[0].Operation = "lead.many"
		many = append(many, rows...)
	}
	if err := srv.Store.InsertVerdicts(ctx, many); err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/verdicts/drift?operation=lead.many", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", verdict.ErrTooManySeries.Error())
	resp, body = srv.Do(t, "GET", "/admin/v1/verdicts/drift?operation=lead.many&question=q7", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"question":"q7"`) {
		t.Fatalf("one question of many: %d %s", resp.StatusCode, body)
	}
}
