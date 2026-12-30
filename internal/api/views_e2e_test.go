// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// viewsKey creates a key of the demo project with that name and role, and returns it.
func viewsKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"`+name+`","role":"`+string(role)+`"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key %s: %d %s", name, resp.StatusCode, body)
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Key == "" {
		t.Fatalf("create key %s: %v %s", name, err, body)
	}
	return out.Key
}

// viewsAs sends one request with key.
func viewsAs(t *testing.T, srv *servertest.Server, key, method, path, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, method, path, body, "Authorization", "Bearer "+key)
}

// viewDo sends one request with key and decodes its answer, which must be 200 and one view.
func viewDo(t *testing.T, srv *servertest.Server, key, method, path, body string) core.View {
	t.Helper()
	resp, b := viewsAs(t, srv, key, method, path, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: status %d, want 200: %s", method, path, resp.StatusCode, b)
	}
	var v core.View
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s %s: not a view: %v: %s", method, path, err, b)
	}
	return v
}

// viewsList is GET /admin/v1/views with key, as owner/name.
func viewsList(t *testing.T, srv *servertest.Server, key string) []string {
	t.Helper()
	resp, body := viewsAs(t, srv, key, "GET", "/admin/v1/views", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list views: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Views []core.View `json:"views"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("list views: %v: %s", err, body)
	}
	names := []string{}
	for _, v := range out.Views {
		names = append(names, v.Owner+"/"+v.Name)
	}
	return names
}

// presetNames are the presets as viewsList lists them.
func presetNames() []string {
	var out []string
	for _, v := range analytics.Presets {
		out = append(out, "/"+v.Name)
	}
	return out
}

// A read key saves its own view, which it lists after the presets and nobody else sees.
func TestViewsPersonal(t *testing.T) {
	srv := servertest.Start(t)
	ana, bob := viewsKey(t, srv, "ana", core.RoleRead), viewsKey(t, srv, "bob", core.RoleRead)

	before := time.Now().UTC().Add(-time.Second)
	v := viewDo(t, srv, ana, "PUT", "/admin/v1/views/errs",
		`{"page":"analytics","query":{"measures":["errors","calls"],"by":["vendor"],"window":"24h"}}`)
	want := core.QuerySpec{Measures: []string{"errors", "calls"}, By: []string{"vendor"}, Window: "24h"}
	if v.Project != "demo" || v.Name != "errs" || v.Owner != "ana" || v.Page != "analytics" || v.UpdatedBy != "ana" ||
		v.UpdatedAt.Before(before) || !reflect.DeepEqual(v.Query, want) {
		t.Fatalf("PUT errs answered %+v", v)
	}
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/errs", ""); !reflect.DeepEqual(got, v) {
		t.Fatalf("GET errs: %+v, want %+v", got, v)
	}

	if got, want := viewsList(t, srv, ana), append(presetNames(), "ana/errs"); !reflect.DeepEqual(got, want) {
		t.Fatalf("ana's list %q, want %q", got, want)
	}
	if got, want := viewsList(t, srv, bob), presetNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bob's list %q, want %q", got, want)
	}
	resp, body := viewsAs(t, srv, bob, "GET", "/admin/v1/views/errs", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view errs not found")
	resp, body = viewsAs(t, srv, bob, "DELETE", "/admin/v1/views/errs", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view errs not found")

	// The delete answers the name and the view as it was stored.
	resp, body = viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/errs", "")
	stored, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"name":"errs","deleted":true,"view":`+string(stored)+`}`) {
		t.Fatalf("DELETE errs: %d %s", resp.StatusCode, body)
	}
	if got, want := viewsList(t, srv, ana), presetNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ana's list after the delete %q, want %q", got, want)
	}
}

// A shared view needs the change role to write; everyone reads it.
func TestViewsSharedNeedsChange(t *testing.T) {
	srv := servertest.Start(t)
	reader, changer := viewsKey(t, srv, "reader", core.RoleRead), viewsKey(t, srv, "changer", core.RoleChange)
	const team = `{"page":"calls","query":{"measures":["calls"],"by":["operation"]}}`

	resp, body := viewsAs(t, srv, reader, "PUT", "/admin/v1/views/team?shared=true", team)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "a shared view needs the change role; the caller has read")
	if got, want := viewsList(t, srv, reader), presetNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("a refused PUT stored something: %q", got)
	}

	v := viewDo(t, srv, changer, "PUT", "/admin/v1/views/team?shared=true", team)
	if v.Owner != "" || v.UpdatedBy != "changer" || v.Page != "calls" {
		t.Fatalf("PUT team?shared=true answered %+v", v)
	}
	if got, want := viewsList(t, srv, reader), append(presetNames(), "/team"); !reflect.DeepEqual(got, want) {
		t.Fatalf("the reader's list %q, want %q", got, want)
	}
	if got := viewDo(t, srv, reader, "GET", "/admin/v1/views/team", ""); !reflect.DeepEqual(got, v) {
		t.Fatalf("GET team as the reader: %+v, want %+v", got, v)
	}

	resp, body = viewsAs(t, srv, reader, "DELETE", "/admin/v1/views/team?shared=true", "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "a shared view needs the change role; the caller has read")
	resp, body = viewsAs(t, srv, reader, "DELETE", "/admin/v1/views/team", "")
	// Not the reader's own: the answer says whose it is, and nothing is deleted.
	wantError(t, resp, body, http.StatusConflict, "conflict", "view team is the project's shared view, not your own: send the delete with shared=true")
	resp, body = viewsAs(t, srv, changer, "DELETE", "/admin/v1/views/team?shared=true", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE team?shared=true as changer: %d %s", resp.StatusCode, body)
	}
	if got, want := viewsList(t, srv, reader), presetNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the list after the delete %q, want %q", got, want)
	}
}

// The presets cannot be changed or deleted, by any role.
func TestViewsPresetsStay(t *testing.T) {
	srv := servertest.Start(t)
	changer := viewsKey(t, srv, "changer", core.RoleChange)

	resp, body := viewsAs(t, srv, changer, "DELETE", "/admin/v1/views/cost-by-operation?shared=true", "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be deleted")
	resp, body = viewsAs(t, srv, changer, "DELETE", "/admin/v1/views/cost-by-operation", "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be deleted")
	resp, body = viewsAs(t, srv, changer, "PUT", "/admin/v1/views/cost-by-operation?shared=true",
		`{"page":"analytics","query":{"measures":["calls"]}}`)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be changed")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/views/errors-by-vendor", "") // the admin key
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be deleted")

	if got, want := viewsList(t, srv, changer), presetNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the list %q, want the presets %q", got, want)
	}
	v := viewDo(t, srv, changer, "GET", "/admin/v1/views/cost-by-operation", "")
	want := core.View{Project: "demo", Name: "cost-by-operation", Page: "analytics", UpdatedBy: "bobr",
		Query: core.QuerySpec{Measures: []string{"cost_usd"}, By: []string{"operation"}}}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("GET cost-by-operation: %+v, want %+v", v, want)
	}
	// A preset has no updated_at, alone or in the list: bobr ships it and nobody saved it.
	for _, path := range []string{"/admin/v1/views/cost-by-operation", "/admin/v1/views"} {
		resp, body = viewsAs(t, srv, changer, "GET", path, "")
		if resp.StatusCode != http.StatusOK || strings.Contains(string(body), "updated_at") {
			t.Errorf("GET %s: %d %s, want no updated_at on a preset", path, resp.StatusCode, body)
		}
	}
}

// Each bad request answers 400 invalid with its message, and the checks run in their order.
func TestViewsChecks(t *testing.T) {
	srv := servertest.Start(t)
	reader, changer := viewsKey(t, srv, "reader", core.RoleRead), viewsKey(t, srv, "changer", core.RoleChange)
	const nameRule = "a view name is 1 to 128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"
	query := func(q string) string { return `{"page":"analytics","query":` + q + `}` }
	for _, c := range []struct {
		key, method, path, body string
		status                  int
		code, msg               string
	}{
		{reader, "PUT", "/admin/v1/views/Errs", query(`{"measures":["calls"]}`), 400, "invalid", nameRule},
		{reader, "PUT", "/admin/v1/views/-errs", query(`{"measures":["calls"]}`), 400, "invalid", nameRule},
		{reader, "GET", "/admin/v1/views/" + strings.Repeat("a", 129), "", 400, "invalid", nameRule},
		{reader, "PUT", "/admin/v1/views/errs", `{"page":"charts","query":{"measures":["calls"]}}`, 400, "invalid", "page must be analytics, calls, traces or dashboard"},
		{reader, "PUT", "/admin/v1/views/errs", `{"query":{"measures":["calls"]}}`, 400, "invalid", "page must be analytics, calls, traces or dashboard"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{}`), 400, "invalid", "query.measures needs at least one measure"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls","nope"]}`), 400, "invalid", "unknown measure nope"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"by":["vendor","model","operation"]}`), 400, "invalid",
			"query.by takes at most two dimensions"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"by":["nope"]}`), 400, "invalid", "unknown dimension nope"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"by":["trace_id"]}`), 400, "invalid", "unknown dimension trace_id"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"saved":"other"}`), 400, "invalid",
			"a view cannot name another view (query.saved)"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"window":"1w"}`), 400, "invalid",
			"query.window takes a duration like 1h or 7d"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"window":"-1h"}`), 400, "invalid",
			"query.window takes a duration like 1h or 7d"},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"window":"24h","since":"2026-11-01T00:00:00Z"}`), 400, "invalid",
			"a view takes window or since, not both"},
		// A fixed until beside a window would fall behind the window's start as time passes.
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"window":"24h","until":"2026-11-01T00:00:00Z"}`), 400, "invalid",
			"a view takes window or until, not both"},
		// Postgres refuses a NUL in a jsonb string: that is the caller's body, not a server fault.
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"where":"operation:a\u0000b"}`), 400, "invalid",
			`the request holds a character that cannot be stored, like a NUL (\u0000)`},
		{reader, "PUT", "/admin/v1/views/errs", query(`{"measures":["calls"],"nope":1}`), 400, "invalid",
			`the body is not the JSON this route takes: json: unknown field "nope"`},
		{reader, "PUT", "/admin/v1/views/errs?shared=yes", query(`{"measures":["calls"]}`), 400, "invalid", "shared must be true or false"},
		{reader, "GET", "/admin/v1/views/errs?shared=", "", 400, "invalid", "shared must be true or false"},
		{reader, "DELETE", "/admin/v1/views/errs?shared=1", "", 400, "invalid", "shared must be true or false"},
		// The order: shared, then the name, then the role, then the preset, then the body.
		{reader, "PUT", "/admin/v1/views/Errs?shared=yes", "", 400, "invalid", "shared must be true or false"},
		{reader, "PUT", "/admin/v1/views/Errs?shared=true", "", 400, "invalid", nameRule},
		{reader, "PUT", "/admin/v1/views/cost-by-operation?shared=true", "", 403, "forbidden",
			"a shared view needs the change role; the caller has read"},
		{changer, "PUT", "/admin/v1/views/cost-by-operation?shared=true", `{"page":"charts"}`, 403, "forbidden", "presets cannot be changed"},
		{reader, "DELETE", "/admin/v1/views/cost-by-operation?shared=true", "", 403, "forbidden",
			"a shared view needs the change role; the caller has read"},
	} {
		resp, body := viewsAs(t, srv, c.key, c.method, c.path, c.body)
		if resp.StatusCode != c.status || at(decode(t, body), "error", "code") != c.code || at(decode(t, body), "error", "message") != c.msg {
			t.Errorf("%s %s %s: %d %s, want %d %s %q", c.method, c.path, c.body, resp.StatusCode, body, c.status, c.code, c.msg)
		}
	}

	// Two by dimensions are the most a view takes, and 64 KiB the most a body holds.
	viewDo(t, srv, reader, "PUT", "/admin/v1/views/two", query(`{"measures":["calls"],"by":["vendor","model"],"window":"7d"}`))
	// The Traces page saves views too, with the body its Save view sends.
	slow := `{"page":"traces","query":{"measures":["traces"],"where":"duration:>=5000","order":"-started_at"}}`
	if v := viewDo(t, srv, reader, "PUT", "/admin/v1/views/slow-traces", slow); v.Page != "traces" {
		t.Fatalf("the traces view: page %q, want traces", v.Page)
	}
	padded := func(size int) string {
		body := query(`{"measures":["calls"],"where":"operation:x"}`)
		return strings.Replace(body, "operation:x", "operation:"+strings.Repeat("x", size-len(body)+1), 1)
	}
	viewDo(t, srv, reader, "PUT", "/admin/v1/views/big", padded(64<<10))
	resp, body := viewsAs(t, srv, reader, "PUT", "/admin/v1/views/bigger", padded(64<<10+1))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "the body is larger than 65536 bytes")
	if got, want := viewsList(t, srv, reader), append(presetNames(), "reader/big", "reader/slow-traces", "reader/two"); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the checks the list is %q, want %q", got, want)
	}
}

// A dashboard is a view of page dashboard: it keeps its charts in the order sent, has no query of its own, and is
// not a query to run.
func TestViewsDashboard(t *testing.T) {
	srv := servertest.Start(t)
	ana, changer := viewsKey(t, srv, "ana", core.RoleRead), viewsKey(t, srv, "changer", core.RoleChange)
	const cost = `{"title":"Cost by model","type":"line","query":{"measures":["cost_usd"],"by":["model"],"window":"7d"},"span":2}`
	const errs = `{"title":"Error rate","type":"number","query":{"measures":["error_rate"]},"span":1}`
	board := func(charts ...string) string {
		return `{"page":"dashboard","charts":[` + strings.Join(charts, ",") + `]}`
	}

	v := viewDo(t, srv, ana, "PUT", "/admin/v1/views/board", board(cost, errs))
	want := []core.DashboardChart{
		{Title: "Cost by model", Type: "line", Query: core.QuerySpec{Measures: []string{"cost_usd"}, By: []string{"model"}, Window: "7d"}, Span: 2},
		{Title: "Error rate", Type: "number", Query: core.QuerySpec{Measures: []string{"error_rate"}}, Span: 1},
	}
	if v.Page != "dashboard" || v.Owner != "ana" || !reflect.DeepEqual(v.Charts, want) || !reflect.DeepEqual(v.Query, core.QuerySpec{}) {
		t.Fatalf("PUT board answered %+v", v)
	}
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/board", ""); !reflect.DeepEqual(got, v) {
		t.Fatalf("GET board: %+v, want %+v", got, v)
	}
	if got, want := viewsList(t, srv, ana), append(presetNames(), "ana/board"); !reflect.DeepEqual(got, want) {
		t.Fatalf("ana's list %q, want %q", got, want)
	}
	// A dashboard answers an empty query, never none.
	_, raw := viewsAs(t, srv, ana, "GET", "/admin/v1/views/board", "")
	if !sameJSON(t, decode(t, raw)["query"], `{}`) {
		t.Fatalf("a dashboard's query: %s", raw)
	}

	// A PUT replaces the list, so a reorder is one PUT. The most a dashboard holds is 24.
	if v = viewDo(t, srv, ana, "PUT", "/admin/v1/views/board", board(errs, cost)); len(v.Charts) != 2 || v.Charts[0].Title != "Error rate" {
		t.Fatalf("after the reorder: %+v", v.Charts)
	}
	many := make([]string, core.MaxDashboardCharts)
	for i := range many {
		many[i] = errs
	}
	if v = viewDo(t, srv, ana, "PUT", "/admin/v1/views/board", board(many...)); len(v.Charts) != core.MaxDashboardCharts {
		t.Fatalf("24 charts: kept %d", len(v.Charts))
	}

	// A dashboard may hold no chart, with charts absent or empty, and then answers no charts key. A shared one needs
	// change, as any shared view.
	for _, body := range []string{`{"page":"dashboard"}`, `{"page":"dashboard","query":{},"charts":[]}`} {
		_, raw = viewsAs(t, srv, ana, "PUT", "/admin/v1/views/empty", body)
		if got := decode(t, raw); got["page"] != "dashboard" || got["charts"] != nil {
			t.Fatalf("PUT %s answered %s", body, raw)
		}
	}
	resp, body := viewsAs(t, srv, ana, "PUT", "/admin/v1/views/team-board?shared=true", board(cost))
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "a shared view needs the change role; the caller has read")
	if v = viewDo(t, srv, changer, "PUT", "/admin/v1/views/team-board?shared=true", board(cost)); v.Owner != "" || len(v.Charts) != 1 {
		t.Fatalf("the shared dashboard: %+v", v)
	}

	// A view of one query answers no charts key, and takes no chart.
	_, raw = viewsAs(t, srv, ana, "PUT", "/admin/v1/views/plain", `{"page":"analytics","query":{"measures":["calls"]},"charts":[]}`)
	if got := decode(t, raw); got["page"] != "analytics" || got["charts"] != nil {
		t.Fatalf("a plain view: %s", raw)
	}

	chart := func(fields string) string { return board(errs, `{`+fields+`}`) }
	for _, c := range []struct{ body, msg string }{
		{`{"page":"dashboard","query":{"measures":["calls"]},"charts":[` + cost + `]}`, "a dashboard holds charts, not a query"},
		{`{"page":"analytics","query":{"measures":["calls"]},"charts":[` + cost + `]}`, "only a dashboard holds charts (page dashboard)"},
		{board(append(many, errs)...), "a dashboard holds at most 24 charts"},
		{chart(`"title":"","type":"line","query":{"measures":["calls"]},"span":1`), "charts[1].title is empty"},
		{chart(`"title":"  ","type":"line","query":{"measures":["calls"]},"span":1`), "charts[1].title is empty"},
		{chart(`"title":"T","type":"pie","query":{"measures":["calls"]},"span":1`), "charts[1].type must be line, bar, number or table"},
		{chart(`"title":"T","query":{"measures":["calls"]},"span":1`), "charts[1].type must be line, bar, number or table"},
		{chart(`"title":"T","type":"bar","query":{"measures":["calls"]},"span":3`), "charts[1].span must be 1 or 2"},
		{chart(`"title":"T","type":"bar","query":{"measures":["calls"]}`), "charts[1].span must be 1 or 2"},
		{chart(`"title":"T","type":"bar","span":1`), "charts[1]: query.measures needs at least one measure"},
		{chart(`"title":"T","type":"bar","query":{"measures":["nope"]},"span":1`), "charts[1]: unknown measure nope"},
		{chart(`"title":"T","type":"bar","query":{"measures":["calls"],"by":["nope"]},"span":1`), "charts[1]: unknown dimension nope"},
		{chart(`"title":"T","type":"bar","query":{"measures":["calls"],"saved":"errs"},"span":1`),
			"charts[1]: a view cannot name another view (query.saved)"},
		{chart(`"title":"T","type":"bar","query":{"measures":["calls"],"window":"1w"},"span":1`),
			"charts[1]: query.window takes a duration like 1h or 7d"},
		{chart(`"title":"T","type":"bar","query":{"measures":["calls"]},"span":1,"nope":1`),
			`the body is not the JSON this route takes: json: unknown field "nope"`},
	} {
		resp, body := viewsAs(t, srv, ana, "PUT", "/admin/v1/views/bad", c.body)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
	}
	resp, body = viewsAs(t, srv, ana, "GET", "/admin/v1/views/bad", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view bad not found")

	// A dashboard is not one query, so the query route refuses to run it.
	resp, body = viewsAs(t, srv, ana, "POST", "/admin/v1/query", `{"saved":"board"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "view board is a dashboard: it holds charts, not one query")
}

// A view may hold a trace measure, broken down by a dimension of its grain; its query runs on that grain.
func TestViewsTraceMeasure(t *testing.T) {
	srv := servertest.Start(t)
	reader := viewsKey(t, srv, "reader", core.RoleRead)
	query := func(q string) string { return `{"page":"analytics","query":` + q + `}` }
	v := viewDo(t, srv, reader, "PUT", "/admin/v1/views/tools", query(`{"measures":["tool_error_rate","tool_calls"],"by":["tool"],"window":"1h"}`))
	if !reflect.DeepEqual(v.Query.Measures, []string{"tool_error_rate", "tool_calls"}) || !reflect.DeepEqual(v.Query.By, []string{"tool"}) {
		t.Fatalf("view %+v", v)
	}
	viewDo(t, srv, reader, "PUT", "/admin/v1/views/cost", query(`{"measures":["cost_per_trace_usd"],"by":["trace_name","user"]}`))
	for _, c := range []struct{ body, msg string }{
		{query(`{"measures":["tool_error_rate"],"by":["trace_name"]}`), "unknown dimension trace_name"},
		{query(`{"measures":["tool_error_rate"],"by":["trace_id"]}`), "unknown dimension trace_id"},
		{query(`{"measures":["traces"],"by":["vendor"]}`), "unknown dimension vendor"},
		{query(`{"measures":["cost_usd"],"by":["tool"]}`), "unknown dimension tool"},
		{query(`{"measures":["tool_error_rate","nope"]}`), "unknown measure nope"},
	} {
		resp, body := viewsAs(t, srv, reader, "PUT", "/admin/v1/views/bad", c.body)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
	}
	// The saved view runs at the spans grain.
	resp, body := viewsAs(t, srv, reader, "POST", "/admin/v1/query", `{"saved":"tools"}`)
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body)["totals"], `{"keys":[],"values":[0,0]}`) {
		t.Fatalf("saved tools: %d %s", resp.StatusCode, body)
	}
}

// GET finds the caller's own view first, then the shared one, then the preset; shared=true skips the own one.
func TestViewsGetOrder(t *testing.T) {
	srv := servertest.Start(t)
	ana, changer := viewsKey(t, srv, "ana", core.RoleRead), viewsKey(t, srv, "changer", core.RoleChange)

	own := viewDo(t, srv, ana, "PUT", "/admin/v1/views/cost-by-operation", `{"page":"calls","query":{"measures":["calls"]}}`)
	if own.Owner != "ana" {
		t.Fatalf("ana's own cost-by-operation: %+v", own)
	}
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/cost-by-operation", ""); !reflect.DeepEqual(got, own) {
		t.Fatalf("GET cost-by-operation as ana: %+v, want her own", got)
	}
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/cost-by-operation?shared=true", ""); got.Owner != "" || got.UpdatedBy != "bobr" {
		t.Fatalf("GET cost-by-operation?shared=true as ana: %+v, want the preset", got)
	}
	if got := viewDo(t, srv, changer, "GET", "/admin/v1/views/cost-by-operation", ""); got.UpdatedBy != "bobr" {
		t.Fatalf("GET cost-by-operation as changer: %+v, want the preset", got)
	}

	shared := viewDo(t, srv, changer, "PUT", "/admin/v1/views/team?shared=true", `{"page":"analytics","query":{"measures":["errors"]}}`)
	mine := viewDo(t, srv, ana, "PUT", "/admin/v1/views/team", `{"page":"analytics","query":{"measures":["attempts"]}}`)
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/team", ""); !reflect.DeepEqual(got, mine) {
		t.Fatalf("GET team as ana: %+v, want her own", got)
	}
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/team?shared=true", ""); !reflect.DeepEqual(got, shared) {
		t.Fatalf("GET team?shared=true as ana: %+v, want the shared one", got)
	}
	if got, want := viewsList(t, srv, ana), append(presetNames(), "/team", "ana/cost-by-operation", "ana/team"); !reflect.DeepEqual(got, want) {
		t.Fatalf("ana's list %q, want %q", got, want)
	}

	// Without shared, a preset's name deletes the caller's own view of it; then only the preset is left.
	if resp, body := viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/cost-by-operation", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE ana's cost-by-operation: %d %s", resp.StatusCode, body)
	}
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/cost-by-operation", ""); got.UpdatedBy != "bobr" {
		t.Fatalf("GET cost-by-operation after the delete: %+v, want the preset", got)
	}
	resp, body := viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/cost-by-operation", "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be deleted")
}

// viewsQuery posts one query and returns its rows and totals.
func viewsQuery(t *testing.T, srv *servertest.Server, body string) (rows, totals any) {
	t.Helper()
	resp, b := srv.Do(t, "POST", "/admin/v1/query", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("query %s: %d %s", body, resp.StatusCode, b)
	}
	v := decode(t, b)
	return v["rows"], v["totals"]
}

// viewsTime is now plus d, in RFC 3339.
func viewsTime(d time.Duration) string {
	return time.Now().UTC().Add(d).Format(time.RFC3339)
}

// POST /admin/v1/query with saved runs the view's query, with the fields sent beside it laid over it, and a view's
// window covers that long back from now.
func TestQuerySaved(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	queryCall(t, srv, "support.reply")
	queryCall(t, srv, "support.reply")
	viewDo(t, srv, srv.AdminKey, "PUT", "/admin/v1/views/errs", `{"page":"analytics","query":{"measures":["calls"],"by":["vendor"]}}`)

	since, until := viewsTime(-time.Hour), viewsTime(time.Minute)
	rows, totals := viewsQuery(t, srv, `{"saved":"errs","since":"`+since+`","until":"`+until+`"}`)
	wantRows, wantTotals := viewsQuery(t, srv, `{"measures":["calls"],"by":["vendor"],"since":"`+since+`","until":"`+until+`"}`)
	if !reflect.DeepEqual(rows, wantRows) || !reflect.DeepEqual(totals, wantTotals) || !sameJSON(t, totals, `{"keys":[],"values":[2]}`) {
		t.Fatalf("saved errs: rows %v totals %v, want rows %v totals %v with 2 calls", rows, totals, wantRows, wantTotals)
	}
	rows, totals = viewsQuery(t, srv, `{"saved":"errs","by":["operation"]}`)
	wantRows, wantTotals = viewsQuery(t, srv, `{"measures":["calls"],"by":["operation"]}`)
	if !reflect.DeepEqual(rows, wantRows) || !reflect.DeepEqual(totals, wantTotals) || !sameJSON(t, rows, `[{"keys":["support.reply"],"values":[2]}]`) {
		t.Fatalf("saved errs by operation: rows %v totals %v, want rows %v totals %v", rows, totals, wantRows, wantTotals)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/query", `{"saved":"nope"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view nope not found")
	// A preset runs too: errors-by-vendor is the query written out.
	rows, totals = viewsQuery(t, srv, `{"saved":"errors-by-vendor"}`)
	wantRows, wantTotals = viewsQuery(t, srv, `{"measures":["errors"],"by":["vendor"]}`)
	if !reflect.DeepEqual(rows, wantRows) || !reflect.DeepEqual(totals, wantTotals) {
		t.Fatalf("saved errors-by-vendor: rows %v totals %v, want rows %v totals %v", rows, totals, wantRows, wantTotals)
	}

	// A row like the two calls that started 3 hours ago: inside the default 24 hours, outside a 1h window.
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--json")), &list); err != nil || len(list.Calls) != 2 {
		t.Fatalf("calls list: %v, %d calls", err, len(list.Calls))
	}
	old := list.Calls[0]
	old.ID, old.CallID, old.Attempt, old.Project = core.NewID(), core.NewID(), 1, "demo"
	old.StartedAt = time.Now().UTC().Add(-3 * time.Hour)
	if n, err := srv.Store.InsertCalls(context.Background(), []core.CallRow{old}); err != nil || n != 1 {
		t.Fatalf("insert the old row: %d %v", n, err)
	}
	if _, totals := viewsQuery(t, srv, `{"measures":["calls"],"by":["vendor"]}`); !sameJSON(t, totals, `{"keys":[],"values":[3]}`) {
		t.Fatalf("the default window counts %v, want 3 calls", totals)
	}

	recent := viewDo(t, srv, srv.AdminKey, "PUT", "/admin/v1/views/recent", `{"page":"analytics","query":{"measures":["calls"],"by":["vendor"],"window":"1h"}}`)
	if recent.Query.Window != "1h" || !recent.Query.Since.IsZero() {
		t.Fatalf("PUT recent answered %+v", recent)
	}
	rows, totals = viewsQuery(t, srv, `{"saved":"recent"}`)
	wantRows, wantTotals = viewsQuery(t, srv, `{"measures":["calls"],"by":["vendor"],"since":"`+viewsTime(-time.Hour)+`"}`)
	if !reflect.DeepEqual(rows, wantRows) || !reflect.DeepEqual(totals, wantTotals) || !sameJSON(t, totals, `{"keys":[],"values":[2]}`) {
		t.Fatalf("saved recent: rows %v totals %v, want rows %v totals %v with 2 calls", rows, totals, wantRows, wantTotals)
	}
	// The request's since wins over the view's window.
	if _, totals := viewsQuery(t, srv, `{"saved":"recent","since":"`+viewsTime(-4*time.Hour)+`"}`); !sameJSON(t, totals, `{"keys":[],"values":[3]}`) {
		t.Fatalf("saved recent with since 4 hours ago counts %v, want 3 calls", totals)
	}

	for _, b := range []string{`{"measures":["calls"],"window":"1h"}`, `{"saved":"recent","window":"1h"}`} {
		resp, body := srv.Do(t, "POST", "/admin/v1/query", b)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "window is only for a saved view")
	}
}

// bobr view save, list, show and delete, and bobr query --view: acceptance step 19.
func TestViewCLI(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	queryCall(t, srv, "support.reply")
	queryCall(t, srv, "support.reply")

	if out := srv.MustCLI(t, "view", "save", "errs", "--measure", "calls", "--by", "vendor", "--since", "24h"); out != "saved view errs (personal)\n" {
		t.Fatalf("view save errs printed %q", out)
	}
	var shown core.View
	out := srv.MustCLI(t, "view", "show", "errs", "--json")
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatalf("view show errs --json: %v: %s", err, out)
	}
	var raw struct {
		Query map[string]any `json:"query"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	if _, hasSince := raw.Query["since"]; hasSince || raw.Query["window"] != "24h" || shown.Owner != "admin" ||
		!reflect.DeepEqual(shown.Query, core.QuerySpec{Measures: []string{"calls"}, By: []string{"vendor"}, Window: "24h"}) {
		t.Fatalf("view show errs: %s, want the window 24h, no since, owner admin", out)
	}
	stored, err := srv.Store.ListViews(context.Background(), "demo", "admin")
	if err != nil || len(stored) != 1 || stored[0].Query.Window != "24h" || !stored[0].Query.Since.IsZero() {
		t.Fatalf("the stored views: %+v %v, want errs with the window 24h and no since", stored, err)
	}

	var listed struct {
		Views []core.View `json:"views"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "view", "list", "--json")), &listed); err != nil {
		t.Fatal(err)
	}
	if n := len(listed.Views); n != len(analytics.Presets)+1 || listed.Views[n-1].Name != "errs" || listed.Views[n-1].Owner != "admin" {
		t.Fatalf("view list --json: %+v, want the presets then errs owned by admin", listed.Views)
	}
	text := srv.MustCLI(t, "view", "list")
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != len(analytics.Presets)+2 || strings.Join(strings.Fields(lines[0]), " ") != "NAME PAGE OWNER QUERY" ||
		strings.Join(strings.Fields(lines[1]), " ") != "cost-by-operation analytics shared cost_usd by operation" ||
		strings.Join(strings.Fields(lines[len(lines)-1]), " ") != "errs analytics admin calls by vendor last 24h" {
		t.Fatalf("view list printed:\n%s", text)
	}

	byView := queryResult(t, srv.MustCLI(t, "query", "--view", "errs", "--json"))
	written := queryResult(t, srv.MustCLI(t, "query", "--measure", "calls", "--by", "vendor", "--since", "24h", "--json"))
	if !reflect.DeepEqual(byView.Rows, written.Rows) || len(byView.Rows) != 1 || *byView.Rows[0].Values[0] != 2 {
		t.Fatalf("query --view errs rows %+v, written out %+v", byView.Rows, written.Rows)
	}

	// An RFC 3339 --since is a fixed since; --until is saved as a time.
	srv.MustCLI(t, "view", "save", "fixed", "--measure", "calls,errors", "--since", "2026-11-01T00:00:00Z", "--until", "1h", "--page", "calls")
	var fixed core.View
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "view", "show", "fixed", "--json")), &fixed); err != nil {
		t.Fatal(err)
	}
	if !fixed.Query.Since.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) || fixed.Query.Window != "" || fixed.Query.Until.IsZero() ||
		fixed.Page != "calls" {
		t.Fatalf("view show fixed: %+v, want a fixed since and until on the calls page", fixed)
	}
	_, errOut, code := srv.CLI(t, "view", "save", "bad", "--measure", "calls", "--since", "1w")
	if code != cli.ExitUsage || !strings.Contains(errOut, "--since takes an RFC 3339 time or a duration like 1h or 7d") {
		t.Fatalf("view save --since 1w: exit %d, stderr %q", code, errOut)
	}
	// A duration --since keeps moving with now, so a fixed --until beside it is refused before anything is sent.
	_, errOut, code = srv.CLI(t, "view", "save", "inverted", "--measure", "calls", "--since", "24h", "--until", "1h")
	if code != cli.ExitUsage || !strings.Contains(errOut, "--until needs an RFC 3339 --since: a view with --since 24h keeps the last 24h up to now") {
		t.Fatalf("view save --since 24h --until 1h: exit %d, stderr %q", code, errOut)
	}

	// A read key may not save a shared view; the admin key may.
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "reader", "--role", "read", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = created.Key
	out, errOut, code = srv.CLI(t, "view", "save", "team", "--shared", "--measure", "calls")
	srv.Env["BOBR_KEY"] = admin
	if code != cli.ExitAPI || !strings.Contains(out+errOut, "a shared view needs the change role") {
		t.Fatalf("view save team --shared with a read key: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if out := srv.MustCLI(t, "view", "save", "team", "--shared", "--measure", "calls"); out != "saved view team (shared)\n" {
		t.Fatalf("view save team --shared printed %q", out)
	}
	// With a personal team beside the shared one, view show finds the personal one and --shared the shared one.
	srv.MustCLI(t, "view", "save", "team", "--measure", "errors")
	for _, c := range []struct {
		args    []string
		owner   string
		measure string
	}{
		{[]string{"view", "show", "team", "--json"}, "admin", "errors"},
		{[]string{"view", "show", "team", "--shared", "--json"}, "", "calls"},
	} {
		var v core.View
		out := srv.MustCLI(t, c.args...)
		if err := json.Unmarshal([]byte(out), &v); err != nil || v.Owner != c.owner || !reflect.DeepEqual(v.Query.Measures, []string{c.measure}) {
			t.Fatalf("%s: %v %s, want owner %q and the measure %s", strings.Join(c.args, " "), err, out, c.owner, c.measure)
		}
	}

	if out := srv.MustCLI(t, "view", "delete", "errs"); out != "deleted view errs\n" {
		t.Fatalf("view delete errs printed %q", out)
	}
	srv.MustCLI(t, "view", "delete", "team", "--shared")
	if _, _, code := srv.CLI(t, "view", "show", "errs"); code != cli.ExitAPI {
		t.Fatalf("view show errs after the delete: exit %d, want %d", code, cli.ExitAPI)
	}
}

// A PUT that names the updated_at it read replaces the view only while the stored one still has it, so two people
// who change a shared dashboard at once do not undo each other. A PUT that names none replaces whatever is stored.
func TestViewsExpectedUpdatedAt(t *testing.T) {
	srv := servertest.Start(t)
	a, b := viewsKey(t, srv, "a", core.RoleChange), viewsKey(t, srv, "b", core.RoleChange)
	const path = "/admin/v1/views/team-board?shared=true"
	chart := func(title string) string {
		return `{"title":"` + title + `","type":"line","query":{"measures":["calls"]},"span":1}`
	}
	board := func(readAt time.Time, charts ...string) string {
		expected := ""
		if !readAt.IsZero() {
			at, err := json.Marshal(readAt)
			if err != nil {
				t.Fatal(err)
			}
			expected = `,"expected_updated_at":` + string(at)
		}
		return `{"page":"dashboard","charts":[` + strings.Join(charts, ",") + `]` + expected + `}`
	}
	titles := func(v core.View) string {
		var out []string
		for _, c := range v.Charts {
			out = append(out, c.Title)
		}
		return strings.Join(out, ",")
	}

	// Both read the dashboard with one chart.
	read := viewDo(t, srv, a, "PUT", path, board(time.Time{}, chart("One")))
	// A adds X against what it read: stored.
	afterA := viewDo(t, srv, a, "PUT", path, board(read.UpdatedAt, chart("One"), chart("X")))
	if titles(afterA) != "One,X" || !afterA.UpdatedAt.After(read.UpdatedAt) {
		t.Fatalf("A's write answered %+v", afterA)
	}
	// B adds Y against the list it still holds: refused, and X stays.
	resp, body := viewsAs(t, srv, b, "PUT", path, board(read.UpdatedAt, chart("One"), chart("Y")))
	wantError(t, resp, body, http.StatusConflict, "conflict", "view team-board was changed by another write since it was read")
	if got := viewDo(t, srv, b, "GET", path, ""); titles(got) != "One,X" || !got.UpdatedAt.Equal(afterA.UpdatedAt) || got.UpdatedBy != "a" {
		t.Fatalf("after the refused write the dashboard is %+v, want A's", got)
	}
	// B reads again and sends its one change again: both charts are kept.
	afterB := viewDo(t, srv, b, "PUT", path, board(afterA.UpdatedAt, chart("One"), chart("X"), chart("Y")))
	if titles(afterB) != "One,X,Y" || afterB.UpdatedBy != "b" {
		t.Fatalf("B's second write answered %+v", afterB)
	}

	// With no expected_updated_at the write replaces whatever is stored, as the CLI's and the MCP tool's do.
	if v := viewDo(t, srv, a, "PUT", path, board(time.Time{}, chart("Z"))); titles(v) != "Z" {
		t.Fatalf("a write with no precondition answered %+v", v)
	}
	if v := viewDo(t, srv, a, "PUT", path, `{"page":"dashboard","charts":[],"expected_updated_at":null}`); len(v.Charts) != 0 {
		t.Fatalf("a write with a null precondition answered %+v", v)
	}

	// A view deleted since it was read is not made again, and one that never was is not created.
	gone := viewDo(t, srv, a, "GET", path, "")
	if resp, body := viewsAs(t, srv, a, "DELETE", path, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, body = viewsAs(t, srv, b, "PUT", path, board(gone.UpdatedAt, chart("Y")))
	wantError(t, resp, body, http.StatusConflict, "conflict", "view team-board was deleted since it was read")
	resp, body = viewsAs(t, srv, b, "GET", path, "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view team-board not found")

	// The precondition is checked against the view of the same owner: a's own is not the shared one.
	own := viewDo(t, srv, a, "PUT", "/admin/v1/views/mine", board(time.Time{}, chart("One")))
	resp, body = viewsAs(t, srv, b, "PUT", "/admin/v1/views/mine", board(own.UpdatedAt, chart("Y")))
	wantError(t, resp, body, http.StatusConflict, "conflict", "view mine was deleted since it was read")

	resp, body = viewsAs(t, srv, a, "PUT", "/admin/v1/views/mine", `{"page":"dashboard","expected_updated_at":"yesterday"}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"invalid"`) {
		t.Fatalf("a precondition that is no time: %d %s", resp.StatusCode, body)
	}
}

// A view of one query does not replace a dashboard of the same owner and name, nor the reverse: the charts of
// one, or the query of the other, would be gone with no change row to restore them from. The answer says which
// the stored one is, and the CLI and the MCP tool print it.
func TestViewsKindsDoNotReplaceEachOther(t *testing.T) {
	srv := servertest.Start(t)
	const board = `{"page":"dashboard","charts":[{"title":"Calls","type":"line","query":{"measures":["calls"]},"span":1}]}`
	const plain = `{"page":"analytics","query":{"measures":["calls"]}}`
	const isBoard = "view team-board is a dashboard: a view of one query does not replace it; pick another name, or delete the dashboard first"
	const isView = "view errs is a view of the analytics page, not a dashboard: a dashboard does not replace it; pick another name, or delete the view first"

	// The admin key's own, and the project's: each is checked against the view of its own owner.
	for _, shared := range []string{"", "?shared=true"} {
		if resp, body := srv.Do(t, "PUT", "/admin/v1/views/team-board"+shared, board); resp.StatusCode != http.StatusOK {
			t.Fatalf("save the dashboard%s: %d %s", shared, resp.StatusCode, body)
		}
		if resp, body := srv.Do(t, "PUT", "/admin/v1/views/errs"+shared, plain); resp.StatusCode != http.StatusOK {
			t.Fatalf("save the view%s: %d %s", shared, resp.StatusCode, body)
		}
		resp, body := srv.Do(t, "PUT", "/admin/v1/views/team-board"+shared, plain)
		wantError(t, resp, body, http.StatusConflict, "conflict", isBoard)
		resp, body = srv.Do(t, "PUT", "/admin/v1/views/errs"+shared, board)
		wantError(t, resp, body, http.StatusConflict, "conflict", isView)
		resp, body = srv.Do(t, "PUT", "/admin/v1/views/errs"+shared, `{"page":"dashboard"}`)
		wantError(t, resp, body, http.StatusConflict, "conflict", isView)
	}
	var kept core.View
	resp, body := srv.Do(t, "GET", "/admin/v1/views/team-board", "")
	if err := json.Unmarshal(body, &kept); err != nil || resp.StatusCode != http.StatusOK || kept.Page != "dashboard" || len(kept.Charts) != 1 {
		t.Fatalf("the dashboard after the refused saves: %d %s", resp.StatusCode, body)
	}

	// A view of one query still moves to another page, and a dashboard is still replaced by a dashboard.
	if resp, body := srv.Do(t, "PUT", "/admin/v1/views/errs", `{"page":"traces","query":{"measures":["calls"]}}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("move the view to the traces page: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "PUT", "/admin/v1/views/team-board", `{"page":"dashboard"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("empty the dashboard: %d %s", resp.StatusCode, body)
	}
	// Another owner's view of the name is not in the way: only the caller's own was a dashboard here.
	ana := viewsKey(t, srv, "ana", core.RoleRead)
	if v := viewDo(t, srv, ana, "PUT", "/admin/v1/views/own-board", plain); v.Owner != "ana" {
		t.Fatalf("ana's view: %+v", v)
	}
	if resp, body := srv.Do(t, "PUT", "/admin/v1/views/own-board", board); resp.StatusCode != http.StatusOK {
		t.Fatalf("the admin's dashboard beside ana's view of the name: %d %s", resp.StatusCode, body)
	}

	// bobr view save and its MCP tool print the server's sentence.
	out, errOut, code := srv.CLI(t, "view", "save", "team-board", "--measure", "calls")
	if code != cli.ExitAPI || !strings.Contains(out+errOut, isBoard) {
		t.Fatalf("view save over a dashboard: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	res := mcpTool(t, srv, "view_save", map[string]any{"name": "team-board", "measure": "calls", "shared": true})
	if res["isError"] != true || !strings.Contains(mcpText(res), isBoard) {
		t.Fatalf("the MCP tool view_save over a dashboard answered %v", res)
	}
}

// A PUT with expected_absent only creates. A page that read the list before someone else stored a dashboard under
// the name, and then makes a new one there, gets 409 and the other person's charts stay: a view has no change row
// to bring them back from. A PUT that names neither precondition still replaces whatever is stored.
func TestViewsExpectedAbsent(t *testing.T) {
	srv := servertest.Start(t)
	a, b := viewsKey(t, srv, "a", core.RoleChange), viewsKey(t, srv, "b", core.RoleChange)
	const path = "/admin/v1/views/team-board?shared=true"
	const chart = `{"title":"Calls","type":"line","query":{"measures":["calls"]},"span":1}`
	const exists = "view team-board exists already: a write with expected_absent only creates; read the view, or pick another name"

	// B stores the shared dashboard with two charts; A's page still holds the list from before.
	theirs := viewDo(t, srv, b, "PUT", path, `{"page":"dashboard","charts":[`+chart+`,`+chart+`],"expected_absent":true}`)
	if len(theirs.Charts) != 2 || theirs.UpdatedBy != "b" {
		t.Fatalf("B's new dashboard answered %+v", theirs)
	}
	resp, body := viewsAs(t, srv, a, "PUT", path, `{"page":"dashboard","charts":[],"expected_absent":true}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", exists)
	// A view of one query under the name is refused the same way.
	resp, body = viewsAs(t, srv, a, "PUT", path, `{"page":"analytics","query":{"measures":["calls"]},"expected_absent":true}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", exists)
	if got := viewDo(t, srv, a, "GET", path, ""); len(got.Charts) != 2 || !got.UpdatedAt.Equal(theirs.UpdatedAt) || got.UpdatedBy != "b" {
		t.Fatalf("after the refused creates the dashboard is %+v, want B's", got)
	}

	// Its own view of the name is another view: A creates it, once.
	own := viewDo(t, srv, a, "PUT", "/admin/v1/views/team-board", `{"page":"dashboard","expected_absent":true}`)
	if own.Owner != "a" {
		t.Fatalf("A's own dashboard answered %+v", own)
	}
	resp, body = viewsAs(t, srv, a, "PUT", "/admin/v1/views/team-board", `{"page":"dashboard","expected_absent":true}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", exists)

	// false and null are no precondition: the write replaces what is stored, as one that sends neither field does.
	for _, absent := range []string{`,"expected_absent":false`, `,"expected_absent":null`, ``} {
		if v := viewDo(t, srv, a, "PUT", path, `{"page":"dashboard","charts":[`+chart+`]`+absent+`}`); len(v.Charts) != 1 || v.UpdatedBy != "a" {
			t.Fatalf("a write with %q answered %+v", absent, v)
		}
	}

	// A write names the view it read or says there is none, not both; and the field is true or false.
	at, err := json.Marshal(theirs.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = viewsAs(t, srv, a, "PUT", path, `{"page":"dashboard","expected_absent":true,"expected_updated_at":`+string(at)+`}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "send expected_updated_at or expected_absent, not both")
	resp, body = viewsAs(t, srv, a, "PUT", path, `{"page":"dashboard","expected_absent":"yes"}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"invalid"`) {
		t.Fatalf("expected_absent that is no boolean: %d %s", resp.StatusCode, body)
	}

	// A deleted view is put back with it, unless someone made one under the name meanwhile.
	if resp, body := viewsAs(t, srv, a, "DELETE", path, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	if v := viewDo(t, srv, a, "PUT", path, `{"page":"dashboard","charts":[`+chart+`],"expected_absent":true}`); len(v.Charts) != 1 {
		t.Fatalf("the put-back answered %+v", v)
	}
}

// DELETE answers the view as it was stored, and with expected_updated_at deletes only the view that was read. So a
// page that deletes a dashboard and then puts it back restores what was stored, and never drops a chart a
// colleague added after the page read it.
func TestViewsDeleteExpectedUpdatedAt(t *testing.T) {
	srv := servertest.Start(t)
	a, b := viewsKey(t, srv, "a", core.RoleChange), viewsKey(t, srv, "b", core.RoleChange)
	const path = "/admin/v1/views/team-board?shared=true"
	chart := func(title string) string {
		return `{"title":"` + title + `","type":"line","query":{"measures":["calls"]},"span":1}`
	}
	expected := func(at time.Time) string {
		return "&expected_updated_at=" + url.QueryEscape(at.Format(time.RFC3339Nano))
	}
	type deleted struct {
		Name    string     `json:"name"`
		Deleted bool       `json:"deleted"`
		View    *core.View `json:"view"`
	}
	del := func(key, path string) deleted {
		t.Helper()
		resp, body := viewsAs(t, srv, key, "DELETE", path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("DELETE %s: %d %s", path, resp.StatusCode, body)
		}
		var out deleted
		if err := json.Unmarshal(body, &out); err != nil || out.View == nil {
			t.Fatalf("DELETE %s: %v: %s, want the deleted view", path, err, body)
		}
		return out
	}

	// A's page holds [One]; B adds X.
	read := viewDo(t, srv, a, "PUT", path, `{"page":"dashboard","charts":[`+chart("One")+`]}`)
	at, err := json.Marshal(read.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	afterB := viewDo(t, srv, b, "PUT", path, `{"page":"dashboard","charts":[`+chart("One")+`,`+chart("X")+`],"expected_updated_at":`+string(at)+`}`)

	// A's delete names what its page read: refused, and the dashboard stays with both charts.
	resp, body := viewsAs(t, srv, a, "DELETE", path+expected(read.UpdatedAt), "")
	wantError(t, resp, body, http.StatusConflict, "conflict", "view team-board was changed by another write since it was read")
	if got := viewDo(t, srv, a, "GET", path, ""); len(got.Charts) != 2 || !got.UpdatedAt.Equal(afterB.UpdatedAt) {
		t.Fatalf("after the refused delete the dashboard is %+v, want B's", got)
	}
	// A reads again and deletes: the answer is the view as stored, B's chart with it, so an Undo restores both.
	out := del(a, path+expected(afterB.UpdatedAt))
	if out.Name != "team-board" || !out.Deleted || !reflect.DeepEqual(*out.View, afterB) {
		t.Fatalf("the delete answered %+v, want the stored view %+v", out, afterB)
	}
	resp, body = viewsAs(t, srv, a, "GET", path, "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view team-board not found")
	// Gone, the view is not found, whatever updated_at the delete names.
	resp, body = viewsAs(t, srv, a, "DELETE", path+expected(afterB.UpdatedAt), "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view team-board not found")

	// Without expected_updated_at the delete removes whatever is stored, as before, and still answers it.
	own := viewDo(t, srv, a, "PUT", "/admin/v1/views/errs", `{"page":"analytics","query":{"measures":["errors"],"window":"24h"}}`)
	if out := del(a, "/admin/v1/views/errs"); !reflect.DeepEqual(*out.View, own) {
		t.Fatalf("a delete with no precondition answered %+v, want %+v", out.View, own)
	}
	// A precondition that is no time is refused before anything is deleted.
	viewDo(t, srv, a, "PUT", "/admin/v1/views/errs", `{"page":"analytics","query":{"measures":["errors"]}}`)
	resp, body = viewsAs(t, srv, a, "DELETE", "/admin/v1/views/errs?expected_updated_at=yesterday", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "expected_updated_at must be an RFC 3339 time, like 2026-11-24T10:20:00Z")
	if v := viewDo(t, srv, a, "GET", "/admin/v1/views/errs", ""); v.Owner != "a" {
		t.Fatalf("after the refused delete: %+v", v)
	}
	// An empty one is no time either: a client that lost the updated_at it read is not left to delete whatever is stored.
	for _, empty := range []string{"?expected_updated_at=", "?expected_updated_at", "?shared=false&expected_updated_at="} {
		resp, body = viewsAs(t, srv, a, "DELETE", "/admin/v1/views/errs"+empty, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "expected_updated_at must be an RFC 3339 time, like 2026-11-24T10:20:00Z")
	}
	if v := viewDo(t, srv, a, "GET", "/admin/v1/views/errs", ""); v.Owner != "a" {
		t.Fatalf("after the delete with an empty expected_updated_at: %+v", v)
	}
	// A preset still cannot be deleted, with or without it.
	resp, body = viewsAs(t, srv, a, "DELETE", "/admin/v1/views/cost-by-operation?shared=true"+expected(read.UpdatedAt), "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be deleted")

	// bobr view delete prints what it always printed.
	srv.MustCLI(t, "view", "save", "cli-view", "--measure", "calls")
	if out := srv.MustCLI(t, "view", "delete", "cli-view"); out != "deleted view cli-view\n" {
		t.Fatalf("view delete printed %q", out)
	}
}

// A DELETE at the address without shared, for a name the caller has no view of while the project has a shared one,
// answers 409 and says the view is the project's and needs shared=true: GET there answers that view, so 404 "not
// found" was untrue. It is the same with expected_updated_at. bobr view delete and the MCP tool view_delete print
// the sentence, nothing is deleted, and the delete with shared=true goes through.
func TestViewsSharedViewDeletedAtThePersonalAddress(t *testing.T) {
	srv := servertest.Start(t)
	const isShared = "view team-board is the project's shared view, not your own: send the delete with shared=true"
	if resp, body := srv.Do(t, "PUT", "/admin/v1/views/team-board?shared=true", `{"page":"analytics","query":{"measures":["calls"]}}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("save the shared view: %d %s", resp.StatusCode, body)
	}
	var read core.View
	resp, body := srv.Do(t, "GET", "/admin/v1/views/team-board", "")
	if err := json.Unmarshal(body, &read); err != nil || resp.StatusCode != http.StatusOK || read.Owner != "" {
		t.Fatalf("GET at the personal address: %d %s, want the shared view", resp.StatusCode, body)
	}
	unchanged := func(after string) {
		t.Helper()
		stored, err := srv.Store.ListViews(context.Background(), "demo", "admin")
		if err != nil || len(stored) != 1 || !reflect.DeepEqual(stored[0], read) {
			t.Fatalf("after %s: %+v %v, want only the shared view as read", after, stored, err)
		}
	}

	resp, body = srv.Do(t, "DELETE", "/admin/v1/views/team-board", "")
	wantError(t, resp, body, http.StatusConflict, "conflict", isShared)
	resp, body = srv.Do(t, "DELETE", "/admin/v1/views/team-board?shared=false", "")
	wantError(t, resp, body, http.StatusConflict, "conflict", isShared)
	// With the updated_at that GET answered, too: the view it read is the project's.
	resp, body = srv.Do(t, "DELETE", "/admin/v1/views/team-board?expected_updated_at="+url.QueryEscape(read.UpdatedAt.Format(time.RFC3339Nano)), "")
	wantError(t, resp, body, http.StatusConflict, "conflict", isShared)
	// A key with the read role gets the sentence as well, and nothing of its own to delete.
	reader := viewsKey(t, srv, "reader", core.RoleRead)
	resp, body = viewsAs(t, srv, reader, "DELETE", "/admin/v1/views/team-board", "")
	wantError(t, resp, body, http.StatusConflict, "conflict", isShared)
	unchanged("the refused deletes")

	// A name nobody has is still 404.
	resp, body = srv.Do(t, "DELETE", "/admin/v1/views/no-such-view", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view no-such-view not found")

	// The CLI and the MCP tool print the server's sentence.
	out, errOut, code := srv.CLI(t, "view", "delete", "team-board")
	if code != cli.ExitAPI || !strings.Contains(out+errOut, isShared) {
		t.Fatalf("view delete at the personal address: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	res := mcpTool(t, srv, "view_delete", map[string]any{"name": "team-board"})
	if res["isError"] != true || !strings.Contains(mcpText(res), isShared) {
		t.Fatalf("the MCP tool view_delete at the personal address answered %v", res)
	}
	unchanged("the refused CLI and MCP deletes")

	// A caller's own view of the name is the one a plain delete takes; the shared one stays.
	if resp, body := srv.Do(t, "PUT", "/admin/v1/views/team-board", `{"page":"analytics","query":{"measures":["errors"]}}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("save the admin's own view: %d %s", resp.StatusCode, body)
	}
	if out := srv.MustCLI(t, "view", "delete", "team-board"); out != "deleted view team-board\n" {
		t.Fatalf("view delete of the caller's own printed %q", out)
	}
	unchanged("the delete of the caller's own view")

	// With shared, as the sentence says, the delete is made.
	res = mcpTool(t, srv, "view_delete", map[string]any{"name": "team-board", "shared": true})
	if res["isError"] == true {
		t.Fatalf("the MCP tool view_delete with shared answered %v", res)
	}
	if stored, err := srv.Store.ListViews(context.Background(), "demo", "admin"); err != nil || len(stored) != 0 {
		t.Fatalf("after the shared delete: %+v %v, want no stored view", stored, err)
	}
}

// A caller's own view that shadowed the project's shared one of the name, deleted since a page read it: the page's
// second DELETE and its PUT with the updated_at it read answer 409 with a sentence that says the caller's own view
// was deleted or the project's changed, and to read again. The server cannot tell the two apart: both find no view
// of the caller's and a shared one with another updated_at. Neither says the view is the project's, which would
// send the page on to delete or replace the shared one under the same name. The shared view's own updated_at still
// gets that sentence.
func TestViewsOwnViewDeletedBesideTheSharedOne(t *testing.T) {
	srv := servertest.Start(t)
	ana, changer := viewsKey(t, srv, "ana", core.RoleRead), viewsKey(t, srv, "changer", core.RoleChange)
	const plain = `{"page":"analytics","query":{"measures":["calls"]}`
	expected := func(at time.Time) string {
		return "?expected_updated_at=" + url.QueryEscape(at.Format(time.RFC3339Nano))
	}
	shared := viewDo(t, srv, changer, "PUT", "/admin/v1/views/board?shared=true", plain+`}`)
	own := viewDo(t, srv, ana, "PUT", "/admin/v1/views/board", `{"page":"analytics","query":{"measures":["errors"]}}`)
	if own.Owner != "ana" || own.UpdatedAt.Equal(shared.UpdatedAt) {
		t.Fatalf("ana's own view: %+v beside the shared %+v", own, shared)
	}
	// One tab deletes it.
	if resp, body := viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/board"+expected(own.UpdatedAt), ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE ana's own: %d %s", resp.StatusCode, body)
	}
	// The other tab still shows it, and deletes or saves it with the updated_at it read.
	const either = "Your own view board was deleted, or the project's view board changed since it was read. Read it again."
	resp, body := viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/board"+expected(own.UpdatedAt), "")
	wantError(t, resp, body, http.StatusConflict, "conflict", either)
	at, err := json.Marshal(own.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = viewsAs(t, srv, ana, "PUT", "/admin/v1/views/board", plain+`,"expected_updated_at":`+string(at)+`}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", either)
	// The view GET answers at ana's address now is the project's, and its updated_at says so.
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/board", ""); !reflect.DeepEqual(got, shared) {
		t.Fatalf("GET at ana's address after the delete: %+v, want the shared view %+v", got, shared)
	}
	resp, body = viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/board"+expected(shared.UpdatedAt), "")
	wantError(t, resp, body, http.StatusConflict, "conflict", "view board is the project's shared view, not your own: send the delete with shared=true")
	if at, err = json.Marshal(shared.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	resp, body = viewsAs(t, srv, ana, "PUT", "/admin/v1/views/board", plain+`,"expected_updated_at":`+string(at)+`}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "view board is the project's shared view, not your own: send the write with shared=true")
	if stored, err := srv.Store.ListViews(context.Background(), "demo", "ana"); err != nil || len(stored) != 1 || !reflect.DeepEqual(stored[0], shared) {
		t.Fatalf("after the refused deletes and writes: %+v %v, want only the shared view as stored", stored, err)
	}
}

// The project's shared view, read at the address without shared and saved by a teammate since: the caller's PUT and
// DELETE there with the updated_at they read answer 409 and say to read it again. Before, the PUT said the view was
// deleted and the DELETE answered 404, while GET at that address still answered the view. bobr view save and the MCP
// tool view_save print the server's sentence, and nothing is written or deleted.
func TestViewsSharedViewChangedSinceItWasReadAtThePersonalAddress(t *testing.T) {
	srv := servertest.Start(t)
	ana, changer := viewsKey(t, srv, "ana", core.RoleRead), viewsKey(t, srv, "changer", core.RoleChange)
	const either = "Your own view board was deleted, or the project's view board changed since it was read. Read it again."
	const plain = `{"page":"analytics","query":{"measures":["calls"]}`
	viewDo(t, srv, changer, "PUT", "/admin/v1/views/board?shared=true", plain+`}`)
	// The CLI reads the view with view show, at the personal address: it answers the project's.
	var shown core.View
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "view", "show", "board", "--json")), &shown); err != nil || shown.Owner != "" {
		t.Fatalf("view show board: %v %+v, want the shared view", err, shown)
	}
	read := viewDo(t, srv, ana, "GET", "/admin/v1/views/board", "")
	if read.Owner != "" || !read.UpdatedAt.Equal(shown.UpdatedAt) {
		t.Fatalf("GET at ana's address: %+v, want the shared view the CLI read", read)
	}
	// A teammate saves the shared view.
	saved := viewDo(t, srv, changer, "PUT", "/admin/v1/views/board?shared=true", `{"page":"analytics","query":{"measures":["errors"]}}`)
	if saved.UpdatedAt.Equal(read.UpdatedAt) {
		t.Fatalf("the teammate's save kept the updated_at %v", saved.UpdatedAt)
	}

	at, err := json.Marshal(read.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	readAt := read.UpdatedAt.Format(time.RFC3339Nano)
	resp, body := viewsAs(t, srv, ana, "PUT", "/admin/v1/views/board", plain+`,"expected_updated_at":`+string(at)+`}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", either)
	resp, body = viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/board?expected_updated_at="+url.QueryEscape(readAt), "")
	wantError(t, resp, body, http.StatusConflict, "conflict", either)
	// GET there still answers the view, as the teammate saved it.
	if got := viewDo(t, srv, ana, "GET", "/admin/v1/views/board", ""); !reflect.DeepEqual(got, saved) {
		t.Fatalf("GET at ana's address after the refusals: %+v, want the shared view as saved %+v", got, saved)
	}
	// The CLI and the MCP tool print the server's sentence.
	out, errOut, code := srv.CLI(t, "view", "save", "board", "--measure", "calls", "--expected-updated-at", readAt)
	if code != cli.ExitAPI || !strings.Contains(out+errOut, either) {
		t.Fatalf("view save at the personal address: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	res := mcpTool(t, srv, "view_save", map[string]any{"name": "board", "measure": "calls", "expected-updated-at": readAt})
	if res["isError"] != true || !strings.Contains(mcpText(res), either) {
		t.Fatalf("the MCP tool view_save at the personal address answered %v", res)
	}
	for _, owner := range []string{"ana", "admin"} {
		if stored, err := srv.Store.ListViews(context.Background(), "demo", owner); err != nil || len(stored) != 1 || !reflect.DeepEqual(stored[0], saved) {
			t.Fatalf("after the refused writes and deletes, %s sees %+v %v, want only the shared view as saved", owner, stored, err)
		}
	}
	// Read again, as the sentence says, the write is told the view is the project's, and with shared it goes through.
	resp, body = viewsAs(t, srv, ana, "DELETE", "/admin/v1/views/board?expected_updated_at="+url.QueryEscape(saved.UpdatedAt.Format(time.RFC3339Nano)), "")
	wantError(t, resp, body, http.StatusConflict, "conflict", "view board is the project's shared view, not your own: send the delete with shared=true")
	if resp, body := viewsAs(t, srv, changer, "DELETE", "/admin/v1/views/board?shared=true&expected_updated_at="+url.QueryEscape(saved.UpdatedAt.Format(time.RFC3339Nano)), ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE with shared=true and the updated_at read again: %d %s", resp.StatusCode, body)
	}
}

// A caller's own view under a preset's name, deleted since a page read it: the page's second DELETE with the
// updated_at it read answers 404, as for any view of the caller's own that is gone, so a client treats it as
// deleted already. Before, it answered 403 "presets cannot be deleted", which is the answer to a delete that names
// no updated_at: that one read nothing, and the only view of the name is the preset.
func TestViewsOwnViewUnderAPresetNameDeletedSinceItWasRead(t *testing.T) {
	srv := servertest.Start(t)
	ana := viewsKey(t, srv, "ana", core.RoleRead)
	const path = "/admin/v1/views/cost-by-operation"
	own := viewDo(t, srv, ana, "PUT", path, `{"page":"analytics","query":{"measures":["errors"]}}`)
	if own.Owner != "ana" {
		t.Fatalf("ana's own view under the preset's name: %+v", own)
	}
	expected := "?expected_updated_at=" + url.QueryEscape(own.UpdatedAt.Format(time.RFC3339Nano))
	// One tab deletes it.
	if resp, body := viewsAs(t, srv, ana, "DELETE", path+expected, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE ana's own: %d %s", resp.StatusCode, body)
	}
	// The other tab still shows it, and deletes it with the updated_at it read.
	resp, body := viewsAs(t, srv, ana, "DELETE", path+expected, "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "view cost-by-operation not found")
	// A delete that names no updated_at is told what the name is now: the preset.
	resp, body = viewsAs(t, srv, ana, "DELETE", path, "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be deleted")
	// The preset's own address answers 403 with or without one, as before.
	changer := viewsKey(t, srv, "changer", core.RoleChange)
	resp, body = viewsAs(t, srv, changer, "DELETE", path+expected+"&shared=true", "")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "presets cannot be deleted")
	if got := viewDo(t, srv, ana, "GET", path, ""); got.Owner != "" || got.UpdatedBy != "bobr" {
		t.Fatalf("GET after the deletes: %+v, want the preset", got)
	}
}

// GET at the address without shared answers the project's shared view when the caller has none of the name. A PUT
// to that address with the updated_at it read finds no view of the caller's: the 409 says the view is the project's
// and needs shared=true, not that it was deleted, which it was not. bobr view save and the MCP tool view_save print
// that sentence, and the write with shared=true goes through.
func TestViewsSharedViewWrittenAtThePersonalAddress(t *testing.T) {
	srv := servertest.Start(t)
	const isShared = "view team-board is the project's shared view, not your own: send the write with shared=true"
	const plain = `{"page":"analytics","query":{"measures":["calls"]}`
	if resp, body := srv.Do(t, "PUT", "/admin/v1/views/team-board?shared=true", plain+`}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("save the shared view: %d %s", resp.StatusCode, body)
	}
	var read core.View
	resp, body := srv.Do(t, "GET", "/admin/v1/views/team-board", "")
	if err := json.Unmarshal(body, &read); err != nil || resp.StatusCode != http.StatusOK || read.Owner != "" {
		t.Fatalf("GET at the personal address: %d %s, want the shared view", resp.StatusCode, body)
	}
	at, err := json.Marshal(read.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/views/team-board", plain+`,"expected_updated_at":`+string(at)+`}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", isShared)

	// The CLI reads the view with view show and saves it with the updated_at it printed.
	var shown core.View
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "view", "show", "team-board", "--json")), &shown); err != nil || shown.Owner != "" {
		t.Fatalf("view show team-board: %v %+v, want the shared view", err, shown)
	}
	readAt := shown.UpdatedAt.Format(time.RFC3339Nano)
	out, errOut, code := srv.CLI(t, "view", "save", "team-board", "--measure", "errors", "--expected-updated-at", readAt)
	if code != cli.ExitAPI || !strings.Contains(out+errOut, isShared) {
		t.Fatalf("view save at the personal address: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	res := mcpTool(t, srv, "view_save", map[string]any{"name": "team-board", "measure": "errors", "expected-updated-at": readAt})
	if res["isError"] != true || !strings.Contains(mcpText(res), isShared) {
		t.Fatalf("the MCP tool view_save at the personal address answered %v", res)
	}
	// Nothing was written: no view of the caller's own, and the shared one as it was.
	stored, err := srv.Store.ListViews(context.Background(), "demo", "admin")
	if err != nil || len(stored) != 1 || !reflect.DeepEqual(stored[0], read) {
		t.Fatalf("after the refused writes: %+v %v, want only the shared view as read", stored, err)
	}

	// With --shared, as the sentence says, the same write is made on the view that was read.
	if out := srv.MustCLI(t, "view", "save", "team-board", "--measure", "errors", "--expected-updated-at", readAt, "--shared"); out != "saved view team-board (shared)\n" {
		t.Fatalf("view save --shared printed %q", out)
	}
	// The updated_at that was read is stale now: the CLI prints the server's refusal of the second write.
	out, errOut, code = srv.CLI(t, "view", "save", "team-board", "--measure", "calls", "--expected-updated-at", readAt, "--shared")
	if code != cli.ExitAPI || !strings.Contains(out+errOut, "view team-board was changed by another write since it was read") {
		t.Fatalf("view save with a stale --expected-updated-at: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	// A value that is no time is refused before anything is sent.
	_, errOut, code = srv.CLI(t, "view", "save", "team-board", "--measure", "calls", "--expected-updated-at", "yesterday")
	if code != cli.ExitUsage || !strings.Contains(errOut, "--expected-updated-at takes the updated_at of the view as bobr view show --json prints it") {
		t.Fatalf("view save --expected-updated-at yesterday: exit %d, stderr %q", code, errOut)
	}
}
