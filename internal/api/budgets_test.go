// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/store"
)

// bsCounted marks the current definition of the budget with this spec counted, as the recount does when it ends.
func bsCounted(t *testing.T, srv *servertest.Server, name, spec string) {
	t.Helper()
	var s core.BudgetSpec
	if err := json.Unmarshal([]byte(spec), &s); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.Pool().Exec(context.Background(), `
		INSERT INTO budget_defs (project, budget, def_hash, counted_at) VALUES ('demo', $1, $2, now())
		ON CONFLICT (project, budget, def_hash) DO UPDATE SET counted_at = COALESCE(budget_defs.counted_at, now())`,
		name, s.CountHash()); err != nil {
		t.Fatal(err)
	}
}

// bsCall makes one call of support.reply, for the tenant when it is not "", and returns what its attempts cost.
func bsCall(t *testing.T, srv *servertest.Server, tenant string) float64 {
	t.Helper()
	header := []string{core.HeaderOperation, "support.reply"}
	if tenant != "" {
		header = append(header, core.HeaderTenant, tenant)
	}
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`, header...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	cost := 0.0
	for _, r := range callRows(t, srv, resp) {
		cost += r.CostUSD
	}
	if !(cost > 0) {
		t.Fatalf("the call cost %g; the test needs a priced call", cost)
	}
	return cost
}

// bsStatus runs bobr with args and --json, wants exit 0, and decodes the budget it prints.
func bsStatus(t *testing.T, srv *servertest.Server, args ...string) core.BudgetStatus {
	t.Helper()
	var st core.BudgetStatus
	if out := srv.MustCLI(t, append(args, "--json")...); json.Unmarshal([]byte(out), &st) != nil {
		t.Fatalf("bobr %s: %s", strings.Join(args, " "), out)
	}
	return st
}

// bsNear reports whether two amounts of money agree to the nanodollar budget_spend keeps.
func bsNear(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestBudgetShow(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	const spec = `{"match":{"vendor":["fake-a"]},"limit":5}`
	srv.MustCLI(t, "set", "budget", "b1", "--spec", spec, "--reason", "test")
	bsCounted(t, srv, "b1", spec)
	cost := bsCall(t, srv, "") + bsCall(t, srv, "")
	srv.Settle(t)

	var want core.BudgetSpec
	_ = json.Unmarshal([]byte(spec), &want)
	st := bsStatus(t, srv, "budget", "show", "b1")
	if !bsNear(st.Spent, cost) || st.Limit != 5 || st.State != core.BudgetLevelOK || st.DefHash != want.CountHash() ||
		!reflect.DeepEqual(st.BucketCounts, map[core.BudgetLevel]int{core.BudgetLevelOK: 1}) {
		t.Fatalf("budget show b1: %+v, want spent %g of 5, ok, def_hash %s, one ok bucket", st, cost, want.CountHash())
	}
	if len(st.Buckets) != 1 || st.Buckets[0].Bucket != "" || !bsNear(st.Buckets[0].Spent, cost) || st.NextCursor != "" {
		t.Fatalf("budget show b1 buckets: %+v, cursor %q", st.Buckets, st.NextCursor)
	}
	if !st.WindowStart.Equal(time.Date(time.Now().UTC().Year(), time.Now().UTC().Month(), 1, 0, 0, 0, 0, time.UTC)) || st.ResetsAt == nil {
		t.Errorf("budget show b1: window %s, resets %v; want this month", st.WindowStart, st.ResetsAt)
	}

	var list struct {
		Budgets []core.BudgetStatus `json:"budgets"`
	}
	if out := srv.MustCLI(t, "budget", "list", "--json"); json.Unmarshal([]byte(out), &list) != nil || len(list.Budgets) != 1 {
		t.Fatalf("budget list: %s", out)
	}
	if b := list.Budgets[0]; b.Name != "b1" || b.State != st.State || !bsNear(b.Spent, cost) || b.Buckets != nil {
		t.Fatalf("budget list: %+v, want b1 as show reads it, with no buckets", b)
	}

	// The human forms.
	if out := srv.MustCLI(t, "budget", "list"); !strings.Contains(out, "NAME") || !strings.Contains(out, "b1") || !strings.Contains(out, "enforce") {
		t.Errorf("budget list prints %q", out)
	}
	if out := srv.MustCLI(t, "budget", "show", "b1"); !strings.Contains(out, "budget b1: ok") || !strings.Contains(out, "(all)") {
		t.Errorf("budget show b1 prints %q", out)
	}

	out, _, code := srv.CLI(t, "budget", "show", "nope", "--json")
	if code != 5 || bsErrorCode(out) != "not_found" || !strings.Contains(out, "budget nope does not exist") {
		t.Fatalf("budget show nope: exit %d, %s; want 5 and not_found", code, out)
	}
	for _, q := range []string{"limit=0", "limit=1001", "limit=x", "bucket=tenant", "bucket=nope%3Dx", "cursor=abc",
		"bucket=tenant%3Dx", "bucket=vendor%3Dfake-a"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/budgets/b1?"+q, "")
		if resp.StatusCode != http.StatusBadRequest || bsErrorCode(string(body)) != "invalid" {
			t.Errorf("GET /admin/v1/budgets/b1?%s: %d %s, want 400 invalid", q, resp.StatusCode, body)
		}
	}
}

// bsAt walks a decoded JSON value by object keys (strings) and array indexes (ints): bsAt(v, "buckets", 0, "bucket").
func bsAt(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			a, _ := v.([]any)
			if k < 0 || k >= len(a) {
				return nil
			}
			v = a[k]
		}
	}
	return v
}

// bsErrorCode is error.code of a JSON answer, or "".
func bsErrorCode(body string) string {
	var v struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &v)
	return v.Error.Code
}

func TestBudgetShowBucket(t *testing.T) {
	// No recount jobs, so the budget reads counting until bsCounted marks its definition counted.
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "budget.recount" || j.Name == "budget.drift" })
	})
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	// At most 2 calls per tenant: t1 makes one and reads ok, t2 makes two and reads exhausted.
	const spec = `{"split_by":["tenant"],"metric":"calls","limit":2}`
	srv.MustCLI(t, "set", "budget", "b2", "--spec", spec, "--reason", "test")
	bsCall(t, srv, "t1")
	bsCall(t, srv, "t2")
	bsCall(t, srv, "t2")
	srv.Settle(t)

	// While the definition is not counted, the bucket asked for reads counting too.
	if st := bsStatus(t, srv, "budget", "show", "b2", "--bucket", "tenant=t1"); st.State != core.BudgetLevelCounting {
		t.Fatalf("budget show b2 --bucket tenant=t1 before the count: state %s, want counting", st.State)
	}
	bsCounted(t, srv, "b2", spec)

	// With --bucket, the top is t1's: its spend, limit, share and state, ok while the budget reads exhausted.
	st := bsStatus(t, srv, "budget", "show", "b2", "--bucket", "tenant=t1")
	if st.Spent != 1 || st.Limit != 2 || st.Used != 0.5 || st.State != core.BudgetLevelOK ||
		len(st.Buckets) != 1 || st.Buckets[0].Bucket != "tenant=t1" || st.Buckets[0].Spent != 1 {
		t.Fatalf("budget show b2 --bucket tenant=t1: %+v, want t1's one call only, ok", st)
	}
	// The counts stay the budget's.
	if !reflect.DeepEqual(st.BucketCounts, map[core.BudgetLevel]int{core.BudgetLevelOK: 1, core.BudgetLevelExhausted: 1}) {
		t.Errorf("bucket_counts %v, want one ok and one exhausted", st.BucketCounts)
	}

	// Without --bucket: the sum at the top, the highest share of any bucket as used, the worst bucket's state,
	// and both buckets, t2 first.
	st = bsStatus(t, srv, "budget", "show", "b2")
	if st.Spent != 3 || st.Used != 1 || st.State != core.BudgetLevelExhausted || len(st.Buckets) != 2 ||
		st.Buckets[0].Bucket != "tenant=t2" || st.Buckets[1].Bucket != "tenant=t1" {
		t.Fatalf("budget show b2: %+v, want 3 calls, exhausted, tenant=t2 then tenant=t1", st)
	}
	// A page of one, then the next.
	st = bsStatus(t, srv, "budget", "show", "b2", "--limit", "1")
	if len(st.Buckets) != 1 || st.Buckets[0].Bucket != "tenant=t2" || st.NextCursor == "" {
		t.Fatalf("budget show b2 --limit 1: %+v", st)
	}
	st = bsStatus(t, srv, "budget", "show", "b2", "--limit", "1", "--cursor", st.NextCursor)
	if len(st.Buckets) != 1 || st.Buckets[0].Bucket != "tenant=t1" || st.NextCursor != "" {
		t.Fatalf("budget show b2, page 2: %+v", st)
	}
	// A bucket with no spend reads 0.
	st = bsStatus(t, srv, "budget", "show", "b2", "--bucket", "tenant=t3")
	if st.Spent != 0 || st.State != core.BudgetLevelOK || len(st.Buckets) != 1 || st.Buckets[0].Remaining != 2 {
		t.Fatalf("budget show b2 --bucket tenant=t3: %+v", st)
	}
}

// bsFake answers the forecast, the bounds and the untrusted spend in place of the store, and counts the bounds
// it is asked for. Every field is read and written under mu: the handler reads it on the server's goroutine.
type bsFake struct {
	mu          sync.Mutex
	err         error // when set, every method answers it
	boundsErr   error // when set, BudgetBounds answers it
	forecasts   map[string][]core.BudgetForecast
	boundsCalls int
}

type bsStore struct {
	core.Store
	f *bsFake
}

func (s bsStore) BudgetForecast(ctx context.Context, project string, budgets map[string]core.BudgetSpec, now time.Time) (map[string][]core.BudgetForecast, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	if s.f.err != nil {
		return nil, s.f.err
	}
	out := map[string][]core.BudgetForecast{}
	for name := range budgets {
		out[name] = s.f.forecasts[name]
	}
	return out, nil
}

func (s bsStore) BudgetBounds(ctx context.Context, project, name string, spec core.BudgetSpec, now time.Time) (core.BudgetBounds, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.boundsCalls++
	switch {
	case s.f.err != nil:
		return core.BudgetBounds{}, s.f.err
	case s.f.boundsErr != nil:
		return core.BudgetBounds{}, s.f.boundsErr
	}
	return core.BudgetBounds{InFlight: 2, OvershootEstimate: 0.01, EarlyRefusalMax: 0.02}, nil
}

func (s bsStore) UntrustedSpend(ctx context.Context, project string, spec core.BudgetSpec, now time.Time) (float64, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	if s.f.err != nil {
		return 0, s.f.err
	}
	return 0.5, nil
}

// set changes the fake under its lock.
func (f *bsFake) set(edit func(f *bsFake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit(f)
}

// bsGet reads GET path as admin, wants 200, and decodes the answer as a JSON object.
func bsGet(t *testing.T, srv *servertest.Server, path string) map[string]any {
	t.Helper()
	resp, body := srv.Do(t, "GET", path, "")
	var v map[string]any
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &v) != nil {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	return v
}

func TestGetBudgetLeavesOutWhatIsNotBuilt(t *testing.T) {
	fake := &bsFake{err: store.ErrNotBuilt}
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = bsStore{Store: p.Store, f: fake} })
	for name, spec := range map[string]string{
		"hard": `{"limit":5,"hard":true}`, "soft": `{"limit":5}`, "split": `{"split_by":["tenant"],"limit":5}`,
	} {
		srv.MustCLI(t, "set", "budget", name, "--spec", spec, "--reason", "test")
		bsCounted(t, srv, name, spec)
	}
	// Two buckets of split, written as the counter would.
	var split core.BudgetSpec
	_ = json.Unmarshal([]byte(`{"split_by":["tenant"],"limit":5}`), &split)
	start, _ := split.WindowAt(time.Now())
	if _, err := srv.Store.Pool().Exec(context.Background(), `INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent)
		VALUES ('demo', 'split', $1, $2, 'tenant=t1', 1), ('demo', 'split', $1, $2, 'tenant=t2', 2)`, split.CountHash(), start); err != nil {
		t.Fatal(err)
	}

	// Not built: none of the three is in the answer.
	for _, name := range []string{"hard", "soft", "split"} {
		v := bsGet(t, srv, "/admin/v1/budgets/"+name)
		for _, field := range []string{"forecast", "bounds", "untrusted_spent"} {
			if _, ok := v[field]; ok {
				t.Errorf("%s answers %s while its method is not built: %v", name, field, v)
			}
		}
		buckets, _ := v["buckets"].([]any)
		for _, b := range buckets {
			if _, ok := b.(map[string]any)["forecast"]; ok {
				t.Errorf("%s answers a bucket forecast while it is not built: %v", name, v)
			}
		}
	}

	// Built: all three, and each bucket its own forecast.
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	runsOut := func(day int) *time.Time { at := time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC); return &at }
	fake.set(func(f *bsFake) {
		f.err = nil
		f.forecasts = map[string][]core.BudgetForecast{
			"hard": {{Bucket: "", Spent: 0, Remaining: 5, RatePerDay: 1, Since: since, RunsOutAt: runsOut(20), RunsOutInWindow: true}},
			"soft": {{Bucket: "", Spent: 0, Remaining: 5, RatePerDay: 0, Since: since}},
			"split": {
				{Bucket: "tenant=t1", Spent: 1, Remaining: 4, RatePerDay: 1, Since: since, RunsOutAt: runsOut(25), RunsOutInWindow: true},
				{Bucket: "tenant=t2", Spent: 2, Remaining: 3, RatePerDay: 1, Since: since, RunsOutAt: runsOut(22), RunsOutInWindow: true},
			},
		}
	})
	v := bsGet(t, srv, "/admin/v1/budgets/hard")
	if bsAt(v, "forecast", "runs_out_at") != "2026-11-20T00:00:00Z" || bsAt(v, "bounds", "in_flight") != 2.0 ||
		bsAt(v, "bounds", "early_refusal_max") != 0.02 || v["untrusted_spent"] != 0.5 || bsAt(v, "buckets", 0, "forecast", "rate_per_day") != 1.0 {
		t.Fatalf("hard with every method built: %v", v)
	}
	fake.set(func(f *bsFake) { f.boundsCalls = 0 })
	v = bsGet(t, srv, "/admin/v1/budgets/soft")
	if _, ok := v["bounds"]; ok || bsAt(v, "forecast", "rate_per_day") != 0.0 || bsAt(v, "forecast", "runs_out_at") != nil || v["untrusted_spent"] != 0.5 {
		t.Fatalf("soft: %v, want a forecast and the untrusted spend, and no bounds", v)
	}
	var calls int
	fake.set(func(f *bsFake) { calls = f.boundsCalls })
	if calls != 0 {
		t.Fatalf("a soft budget asked for its bounds %d times", calls)
	}
	// The top forecast is the bucket that runs out first, or the one asked for; each bucket has its own.
	v = bsGet(t, srv, "/admin/v1/budgets/split")
	if bsAt(v, "forecast", "bucket") != "tenant=t2" || bsAt(v, "buckets", 0, "forecast", "bucket") != "tenant=t2" ||
		bsAt(v, "buckets", 1, "forecast", "bucket") != "tenant=t1" {
		t.Fatalf("split: %v, want the forecast of tenant=t2 at the top and one per bucket", v)
	}
	v = bsGet(t, srv, "/admin/v1/budgets/split?bucket=tenant%3Dt1")
	if bsAt(v, "forecast", "bucket") != "tenant=t1" || bsAt(v, "spent") != 1.0 || bsAt(v, "buckets", 0, "forecast", "bucket") != "tenant=t1" {
		t.Fatalf("split?bucket=tenant=t1: %v, want t1's forecast and spend", v)
	}

	// Any other error fails the request.
	fake.set(func(f *bsFake) { f.boundsErr = errors.New("boom") })
	resp, body := srv.Do(t, "GET", "/admin/v1/budgets/hard", "")
	if resp.StatusCode != http.StatusInternalServerError || bsErrorCode(string(body)) != "internal" {
		t.Fatalf("bounds failing: %d %s, want 500 internal", resp.StatusCode, body)
	}
}

// bsChangeKey creates a key with the change role and no grant, and returns it.
func bsChangeKey(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	return tbNewKey(t, srv, `{"name":"agent","role":"change"}`)
}

// bsAs runs bobr with args as key, and puts the admin key back.
func bsAs(t *testing.T, srv *servertest.Server, key string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	srv.Env["BOBR_KEY"] = key
	defer func() { srv.Env["BOBR_KEY"] = srv.AdminKey }()
	return srv.CLI(t, args...)
}

// bsBudgetSlice starts a server with the slice and budget b1 on fake-a at 5, written by the admin.
func bsBudgetSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "set", "budget", "b1", "--spec", `{"match":{"vendor":["fake-a"]},"limit":5}`, "--reason", "test")
	return srv
}

func TestChangeKeyReadsBudgets(t *testing.T) {
	srv := bsBudgetSlice(t)
	agent := bsChangeKey(t, srv)
	for _, args := range [][]string{{"budget", "list"}, {"budget", "show", "b1"}, {"get", "budget", "b1"}} {
		out, errOut, code := bsAs(t, srv, agent, append(args, "--json")...)
		if code != 0 || !strings.Contains(out, "b1") {
			t.Errorf("bobr %s as a change key: exit %d, %s %s", strings.Join(args, " "), code, out, errOut)
		}
	}
}

func TestChangeKeyCannotWriteBudgets(t *testing.T) {
	ctx := context.Background()
	srv := bsBudgetSlice(t)
	agent := bsChangeKey(t, srv)
	changes := func() []core.Change {
		t.Helper()
		chs, err := srv.Store.ListChanges(ctx, "demo", core.KindBudget, "b1", 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		return chs
	}
	before := len(changes())

	for _, args := range [][]string{
		{"set", "budget", "b1", "--patch", `{"limit":2000}`, "--reason", "r", "--on-behalf-of", "OPS-1"},
		{"set", "budget", "b9", "--spec", `{"match":{"vendor":["fake-a"]},"limit":1}`, "--reason", "r", "--on-behalf-of", "OPS-1"},
		{"delete", "budget", "b1", "--reason", "r", "--on-behalf-of", "OPS-1"},
		{"revert", "budget", "b1", "--reason", "r", "--on-behalf-of", "OPS-1"},
	} {
		out, _, code := bsAs(t, srv, agent, append(args, "--json")...)
		if code != 5 || bsErrorCode(out) != "forbidden" {
			t.Errorf("bobr %s as a change key: exit %d, %s; want 5 and forbidden", strings.Join(args, " "), code, out)
		}
	}
	var obj core.Object
	if out := srv.MustCLI(t, "get", "budget", "b1", "--json"); json.Unmarshal([]byte(out), &obj) != nil ||
		bsAt(decode(t, obj.Spec), "limit") != 5.0 {
		t.Fatalf("budget b1 after the refused writes: %s", out)
	}
	if _, _, code := srv.CLI(t, "get", "budget", "b9", "--json"); code != 5 {
		t.Fatalf("budget b9 exists after a refused write: exit %d", code)
	}
	if n := len(changes()); n != before {
		t.Fatalf("the refused writes left %d change rows of b1, want %d", n, before)
	}

	// Over MCP with the same key: the reads are tools next to set, and set on a budget is refused.
	auth := []string{"Authorization", "Bearer " + agent}
	status, out := mcpSend(t, srv, "tools/list", nil, auth...)
	tools, _ := bsAt(out, "result", "tools").([]any)
	var names []string
	for _, x := range tools {
		name, _ := bsAt(x, "name").(string)
		names = append(names, name)
	}
	for _, want := range []string{"budget_list", "budget_show", "set"} {
		if !slices.Contains(names, want) {
			t.Errorf("tools/list as a change key: status %d, no %q among %q", status, want, names)
		}
	}
	status, out = mcpSend(t, srv, "tools/call", map[string]any{"name": "budget_list", "arguments": map[string]any{}}, auth...)
	if res, _ := out["result"].(map[string]any); status != http.StatusOK || res == nil || res["isError"] == true || !strings.Contains(mcpText(res), "b1") {
		t.Errorf("budget_list over MCP as a change key: %d %v", status, out)
	}
	status, out = mcpSend(t, srv, "tools/call", map[string]any{"name": "set",
		"arguments": map[string]any{"kind": "budget", "name": "b1", "patch": `{"limit":2000}`, "reason": "r", "on-behalf-of": "OPS-1"}}, auth...)
	if res, _ := out["result"].(map[string]any); status != http.StatusOK || res == nil || res["isError"] != true || !strings.Contains(mcpText(res), `"forbidden"`) {
		t.Errorf("set budget over MCP as a change key: %d %v, want a forbidden tool error", status, out)
	}
	if n := len(changes()); n != before {
		t.Fatalf("the refused MCP write left %d change rows of b1, want %d", n, before)
	}

	// The admin key makes the same change, with one audit row.
	srv.MustCLI(t, "set", "budget", "b1", "--patch", `{"limit":2000}`, "--reason", "r")
	after := changes()
	if len(after) != before+1 || after[0].Reason != "r" {
		t.Fatalf("after the admin's set: %d change rows of b1, newest %+v; want %d with reason r", len(after), after[0], before+1)
	}
}
