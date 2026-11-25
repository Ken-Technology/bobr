// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// queryCall sends one chat call on op through the gateway and fails unless it answers 200.
func queryCall(t *testing.T, srv *servertest.Server, op string) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, op)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call on %s: %d %s", op, resp.StatusCode, body)
	}
}

// queryResult decodes bobr query --json.
func queryResult(t *testing.T, out string) core.QueryResult {
	t.Helper()
	var res core.QueryResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("query --json: %v: %s", err, out)
	}
	return res
}

// TestQueryRouteAcceptance is acceptance steps 14 and 16. Step 16's --where is observability task 11's, so here
// the project holds only the 12 load calls and the query has no --where.
func TestQueryRouteAcceptance(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	queryCall(t, srv, "support.reply")
	fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests}) // the second call falls back to fake-b
	queryCall(t, srv, "support.reply")
	queryCall(t, srv, "support.reply")

	// Step 14: the query's counts and cost per vendor are those of the call list.
	res := queryResult(t, srv.MustCLI(t, "query", "--measure", "calls,errors,cost_usd", "--by", "vendor", "--since", "1h", "--json"))
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	type sums struct {
		calls  map[string]bool
		errors int
		cost   float64
	}
	byVendor := map[string]*sums{}
	for _, r := range list.Calls {
		s := byVendor[r.Vendor]
		if s == nil {
			s = &sums{calls: map[string]bool{}}
			byVendor[r.Vendor] = s
		}
		s.calls[r.CallID] = true
		if r.Status != "ok" {
			s.errors++
		}
		s.cost += r.CostUSD
	}
	if len(list.Calls) != 4 || len(byVendor) != 2 || byVendor["fake-a"].errors != 1 {
		t.Fatalf("the call list: %d rows, %d vendors; want 4 rows on fake-a and fake-b, one 429 on fake-a", len(list.Calls), len(byVendor))
	}
	if len(res.Rows) != len(byVendor) {
		t.Fatalf("query rows %+v, want one per vendor of %v", res.Rows, byVendor)
	}
	for _, r := range res.Rows {
		s := byVendor[r.Keys[0]]
		if s == nil {
			t.Fatalf("query row %v names no vendor of the call list", r.Keys)
		}
		got := fmt.Sprintf("%v %v %.9f", *r.Values[0], *r.Values[1], *r.Values[2])
		if want := fmt.Sprintf("%d %d %.9f", len(s.calls), s.errors, s.cost); got != want {
			t.Errorf("vendor %s: query %s, call list %s", r.Keys[0], got, want)
		}
	}
	if *res.Totals.Values[0] != 3 || *res.Totals.Values[1] != 1 {
		t.Errorf("totals %v calls %v errors, want 3 and 1", *res.Totals.Values[0], *res.Totals.Values[1])
	}

	// Step 16: one call each on 12 operations nobody registered; they land in the group unsorted.
	srv2 := servertest.Start(t)
	srv2.RegisterSlice(t, fakevendor.Start(t), nil)
	for i := 1; i <= 12; i++ {
		queryCall(t, srv2, fmt.Sprintf("load.op%02d", i))
	}
	res = queryResult(t, srv2.MustCLI(t, "query", "--measure", "calls", "--by", "operation", "--limit", "5", "--since", "1h", "--json"))
	sum := 0.0
	for _, r := range res.Rows {
		sum += *r.Values[0]
	}
	if last := res.Rows[len(res.Rows)-1]; len(res.Rows) != 6 || !reflect.DeepEqual(last.Keys, []string{"_other"}) || *last.Values[0] != 7 || sum != 12 {
		t.Fatalf("step 16: rows %+v (sum %v), want 6 rows, the last _other with 7, summing to 12", res.Rows, sum)
	}
	res = queryResult(t, srv2.MustCLI(t, "query", "--measure", "calls", "--by", "group", "--since", "1h", "--json"))
	if len(res.Rows) != 1 || res.Rows[0].Keys[0] != core.UnsortedGroup || *res.Rows[0].Values[0] != 12 {
		t.Fatalf("step 16 by group: rows %+v, want 12 calls in %s", res.Rows, core.UnsortedGroup)
	}
}

func TestQueryRouteErrors(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	resp, body := srv.Do(t, "POST", "/admin/v1/query", `{"measures":["calls"]}`, "Authorization", "Bearer "+keys[core.RoleCall])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// A read key may query; an empty project answers zeros.
	resp, body = srv.Do(t, "POST", "/admin/v1/query", `{"measures":["calls"]}`, "Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body)["rows"], `[{"keys":[],"values":[0]}]`) {
		t.Fatalf("read key: %d %s", resp.StatusCode, body)
	}

	for _, c := range []struct{ body, msg string }{
		{`{"measures":["calls"],"nope":1}`, `the body is not the JSON this route takes: json: unknown field "nope"`},
		{`{"measures":["calls"],"limit":51}`, "limit must be from 1 to 50, got 51"},
		{`{"measures":["latency_p95_ms"],"grain":"calls"}`, "latency_p95_ms reads attempts: use grain attempts (bobr query without --calls)"},
		{`{"measures":["calls"],"where":"vendor:"}`, "vendor needs a value"},
		{`{"measures":["calls"],"compare":"month"}`, `compare must be previous or week, got "month"`},
		{`{"measures":["calls"],"order":"delta:calls"}`, "order delta:calls needs compare: a delta is the change against the earlier window"},
		{`{"measures":["cache_savings_usd"],"order":"cache_savings_usd"}`, "order cannot rank by cache_savings_usd: it is computed after the SQL"},
		{`{"measures":["calls"],"by":["trace_id"]}`, "trace_id is only a filter, not a breakdown"},
	} {
		resp, body := srv.Do(t, "POST", "/admin/v1/query", c.body)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
	}

	resp, body = srv.Do(t, "POST", "/admin/v1/query", `{"saved":"x","measures":["calls"]}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")

	// bobr query needs --measure or --view: a usage error, and nothing is sent.
	out, _, code := srv.CLI(t, "query", "--by", "vendor", "--json")
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &e); err != nil || code != cli.ExitUsage || e.Error.Code != cli.CodeUsage ||
		!strings.HasSuffix(e.Error.Message, "give --measure, or --view to run a saved view") {
		t.Fatalf("bobr query without --measure: exit %d, %s", code, out)
	}
}
