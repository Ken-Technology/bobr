// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// queryFallbackSlice starts bobr with the slice on fake-a then fake-b and sends three calls on support.reply; the
// second falls back from fake-a (429) to fake-b.
func queryFallbackSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	queryCall(t, srv, "support.reply")
	fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
	queryCall(t, srv, "support.reply")
	queryCall(t, srv, "support.reply")
	return srv
}

// TestQueryMatchesCallList is acceptance step 14: the query's counts and cost per vendor are those of the call
// list, the fallback shows in tier 1, and fallback_rate at the calls grain is the calls that fell back over the
// calls.
func TestQueryMatchesCallList(t *testing.T) {
	srv := queryFallbackSlice(t)
	res := queryResult(t, srv.MustCLI(t, "query", "--measure", "calls,errors,cost_usd", "--by", "vendor", "--since", "1h", "--json"))
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--since", since, "--json")), &list); err != nil {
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
	if len(list.Calls) != 4 || len(byVendor) != 2 || len(res.Rows) != 2 {
		t.Fatalf("call list %d rows on %d vendors, query rows %+v; want 4 rows on fake-a and fake-b, and a row for each", len(list.Calls),
			len(byVendor), res.Rows)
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

	res = queryResult(t, srv.MustCLI(t, "query", "--measure", "attempts", "--by", "tier", "--since", "1h", "--json"))
	tiers := map[string]float64{}
	for _, r := range res.Rows {
		tiers[r.Keys[0]] = *r.Values[0]
	}
	if !reflect.DeepEqual(tiers, map[string]float64{"0": 3, "1": 1}) {
		t.Fatalf("attempts by tier %v, want the fallback in tier 1", tiers)
	}

	res = queryResult(t, srv.MustCLI(t, "query", "--calls", "--measure", "fallback_rate", "--where", "operation:support.reply",
		"--since", "1h", "--json"))
	if v := *res.Totals.Values[0]; v < 1.0/3-1e-12 || v > 1.0/3+1e-12 {
		t.Fatalf("fallback_rate %v, want 1/3", v)
	}
	want := []core.Filter{{Key: "operation", Op: core.FilterEq, Values: []string{"support.reply"}}}
	if !reflect.DeepEqual(res.Filters, want) {
		t.Fatalf("filters %+v, want %+v", res.Filters, want)
	}
}

// busyStore answers every query as a project that already runs four.
type busyStore struct{ core.Store }

func (busyStore) Query(context.Context, string, core.QuerySpec, time.Time) (*core.QueryResult, error) {
	return nil, analytics.ErrBusy
}

// stoppedClock is a clock that reads one instant.
type stoppedClock struct{ at time.Time }

func (c stoppedClock) Now() time.Time { return c.at }

// TestQueryPlansOnTheAPIClock: the planner's current hour is the API clock's, not the wall clock's. With the clock
// at half past a past hour H, a window to H+1h reads [H, H+1h) raw, as an open hour (mixed), and a window to H
// reads every hour from the rollup.
func TestQueryPlansOnTheAPIClock(t *testing.T) {
	h := time.Now().UTC().Truncate(time.Hour).Add(-48 * time.Hour)
	srv := servertest.Start(t, func(p *api.Parts) { p.Clock = stoppedClock{h.Add(30 * time.Minute)} })
	for _, c := range []struct {
		until time.Time
		want  string
	}{{h.Add(time.Hour), "mixed"}, {h, "rollup"}} {
		resp, body := srv.Do(t, "POST", "/admin/v1/query", fmt.Sprintf(`{"measures":["calls"],"since":%q,"until":%q}`,
			h.Add(-3*time.Hour).Format(time.RFC3339), c.until.Format(time.RFC3339)))
		var res core.QueryResult
		if err := json.Unmarshal(body, &res); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("until %s: %d %s", c.until, resp.StatusCode, body)
		}
		if res.Source != c.want {
			t.Errorf("until %s, the clock at %s: source %q, want %q", c.until, h.Add(30*time.Minute), res.Source, c.want)
		}
	}
}

// TestQueryRouteRefusals: each limit and a bad filter is 400 invalid with its message; a busy project is 429.
func TestQueryRouteRefusals(t *testing.T) {
	srv := servertest.Start(t)
	until := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	span := func(days int) string {
		return fmt.Sprintf(`"since":%q,"until":%q`, until.AddDate(0, 0, -days).Format(time.RFC3339), until.Format(time.RFC3339))
	}
	for _, c := range []struct{ body, msg string }{
		{`{"measures":["calls"],` + span(401) + `}`, "a query covers at most 400 days (31 with interval hour); this one covers 401 days"},
		{`{"measures":["calls"],"interval":"hour",` + span(32) + `}`, "a query covers at most 400 days (31 with interval hour); this one covers 32 days"},
		{`{"measures":["calls"],"by":["operation","vendor","model"]}`, "by takes at most two dimensions"},
		{`{"measures":["calls"],"limit":51}`, "limit must be from 1 to 50, got 51"},
		{`{"measures":["error_rate"],"grain":"attempts"}`, "error_rate reads calls: use grain calls (bobr query --calls)"},
		{`{"measures":["calls"],"order":"delta:calls"}`, "order delta:calls needs compare: a delta is the change against the earlier window"},
		{`{"measures":["calls"],"where":"model_version:abc"}`, "model_version takes a whole number"},
		{`{"measures":["calls"],"where":"model_version:1*"}`, "model_version takes no prefix"},
		{`{"measures":["calls"],"where":"tenant:a\u0000b"}`, "a filter holds a NUL byte or text that is not UTF-8"},
	} {
		resp, body := srv.Do(t, "POST", "/admin/v1/query", c.body)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/query", `{"measures":["calls"],"where":"nope:1"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, "unknown key nope; the keys are ") ||
		!strings.Contains(msg, "operation") || !strings.Contains(msg, "vendor") {
		t.Fatalf("unknown key: %q", msg)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/query", `{"measures":["calls"],"compare":"previous","order":"delta:calls","by":["vendor"]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("compare: %d %s", resp.StatusCode, body)
	}

	busy := servertest.Start(t, func(p *api.Parts) { p.Store = busyStore{p.Store} })
	resp, body = busy.Do(t, "POST", "/admin/v1/query", `{"measures":["calls"]}`)
	wantError(t, resp, body, http.StatusTooManyRequests, "limited", "this project already runs 4 queries; retry in a second")
	if resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("Retry-After %q, want 1", resp.Header.Get("Retry-After"))
	}
}

// explainBody is the query body bobr explain would send, read from its --curl line.
func explainBody(t *testing.T, srv *servertest.Server, what string) core.QuerySpec {
	t.Helper()
	var out struct{ Curl string }
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "explain", what, "--since", "2h", "--by", "model", "--curl", "--json")), &out); err != nil {
		t.Fatal(err)
	}
	_, data, ok := strings.Cut(out.Curl, "--data-binary '")
	if !ok || !strings.Contains(out.Curl, "-X POST") || !strings.Contains(out.Curl, "/admin/v1/query") {
		t.Fatalf("explain %s --curl: %s", what, out.Curl)
	}
	var q core.QuerySpec
	if err := json.Unmarshal([]byte(strings.TrimSuffix(data, "'")), &q); err != nil {
		t.Fatalf("explain %s body: %v: %s", what, err, data)
	}
	if since := time.Since(q.Since); since < 2*time.Hour-time.Minute || since > 2*time.Hour+time.Minute {
		t.Errorf("explain %s --since 2h sends since %v", what, q.Since)
	}
	q.Since = time.Time{}
	return q
}

// TestExplainMatchesQuery is acceptance step 17: bobr explain cost gives the rows of the compare query it stands
// for, and explain cache and explain errors send theirs.
func TestExplainMatchesQuery(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	queryCall(t, srv, "support.reply")
	queryCall(t, srv, "support.reply")
	queryCall(t, srv, "billing.summary")

	explain := queryResult(t, srv.MustCLI(t, "explain", "cost", "--since", "10m", "--json"))
	query := queryResult(t, srv.MustCLI(t, "query", "--measure", "cost_usd", "--by", "operation", "--since", "10m", "--compare", "previous",
		"--order", "delta:cost_usd", "--json"))
	if len(explain.Rows) != 2 || !reflect.DeepEqual(explain.Rows, query.Rows) || !reflect.DeepEqual(explain.Columns, query.Columns) {
		t.Fatalf("explain cost %+v\nquery %+v", explain.Rows, query.Rows)
	}
	if explain.Rows[0].Keys[0] != "support.reply" || explain.Rows[0].Previous == nil || *explain.Rows[0].Delta[0] <= *explain.Rows[1].Delta[0] {
		t.Fatalf("explain cost rows %+v, want support.reply first, ranked by its larger delta", explain.Rows)
	}
	if out := srv.MustCLI(t, "explain", "cost", "--since", "10m"); !strings.Contains(out, "OPERATION") || !strings.Contains(out, "support.reply") {
		t.Fatalf("explain cost table:\n%s", out)
	}

	for what, want := range map[string]core.QuerySpec{
		"cost": {Grain: "attempts", Measures: []string{"cost_usd"}, By: []string{"model"}, Compare: "previous", Order: "delta:cost_usd", Limit: 10},
		"cache": {Grain: "attempts", Measures: []string{"cache_share", "cache_read_tokens"}, By: []string{"model"}, Compare: "previous",
			Order: "-delta:cache_share", Limit: 10},
		"errors": {Grain: "calls", Measures: []string{"failed_calls", "error_rate"}, By: []string{"model"}, Compare: "previous",
			Order: "delta:failed_calls", Limit: 10},
	} {
		if got := explainBody(t, srv, what); !reflect.DeepEqual(got, want) {
			t.Errorf("explain %s sends %+v, want %+v", what, got, want)
		}
		res := queryResult(t, srv.MustCLI(t, "explain", what, "--since", "10m", "--json"))
		if len(res.Rows) != 2 || res.Rows[0].Previous == nil || res.Rows[0].Delta == nil {
			t.Errorf("explain %s: rows %+v, want one per operation with previous and delta", what, res.Rows)
		}
	}
}
