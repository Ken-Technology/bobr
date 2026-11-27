// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// planPath is the plan of support.draft for cost_per_call at an mde of 0.05, plus query.
const planPath = "/admin/v1/operations/support.draft/plan?metric=cost_per_call&mde=0.05"

// planSlice is abSlice (support.draft with default and concise) with acceptance step 2's 200 ledger rows: one
// call of default per unit u9001 to u9200, an hour ago, each costing (400 × 3 + (150 + h mod 100) × 15) / 1e6
// USD, h the first 4 bytes of SHA-256("Draft for uNNNN") as a big-endian integer.
func planSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := abSlice(t)
	at := time.Now().UTC().Add(-time.Hour)
	var rows []core.CallRow
	for n := 9001; n <= 9200; n++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("Draft for u%04d", n)))
		h := binary.BigEndian.Uint32(sum[:4])
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at,
			Operation: "support.draft", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
			Vendor: "fake-a", VendorModel: "a-small", Status: "ok", CostUSD: (400*3 + float64(150+h%100)*15) / 1e6,
			CostSource: core.CostPriceTable, LatencyMS: 300, CacheStatus: core.CacheOff, UnitKey: fmt.Sprintf("u%04d", n),
			Trusted: true, Source: "gateway"})
	}
	if n, err := srv.Store.InsertCalls(context.Background(), rows); err != nil || n != 200 {
		t.Fatalf("insert the 200 rows: %d, %v", n, err)
	}
	return srv
}

// getPlan reads a plan and decodes a 200.
func getPlan(t *testing.T, srv *servertest.Server, path string) core.Plan {
	t.Helper()
	resp, body := srv.Do(t, "GET", path, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	var p core.Plan
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// samePlan compares two plans but for since, the baseline and the variance to a relative 1e-12: two queries
// may sum the same rows in another order.
func samePlan(a, b core.Plan) bool {
	near := func(x, y float64) bool { return math.Abs(x-y) <= 1e-12*math.Abs(y) }
	if !near(a.Baseline, b.Baseline) || !near(a.UnitVariance, b.UnitVariance) {
		return false
	}
	a.Since, b.Since, a.Baseline, b.Baseline, a.UnitVariance, b.UnitVariance = time.Time{}, time.Time{}, 0, 0, 0, 0
	return a == b
}

func TestPlanAcceptance(t *testing.T) {
	srv := planSlice(t)
	resp, body := srv.Do(t, "GET", planPath, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("plan: %d %s", resp.StatusCode, body)
	}
	t.Logf("plan: %s", body)
	var keys []string
	for k := range decode(t, body) {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"alpha", "baseline", "days", "days_fixed", "mde", "metric", "operation", "power", "share", "since",
		"unit_variance", "units", "units_per_arm", "units_per_day"}; !slices.Equal(keys, want) {
		t.Errorf("fields %v, want the Plan schema's %v", keys, want)
	}

	var p core.Plan
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Operation != "support.draft" || p.Metric != "cost_per_call" || p.MDE != 0.05 || p.Alpha != 0.05 || p.Power != 0.8 || p.Share != 1 {
		t.Errorf("plan inputs = %+v", p)
	}
	if math.Abs(p.Baseline-0.0041976) > 5e-8 || math.Abs(p.UnitVariance-1.9066e-7) > 5e-12 || p.Units != 200 || p.UnitsPerDay != 200 {
		t.Errorf("baseline %.10f, variance %.6g, units %d, units per day %v; want 0.0041976, 1.9066e-07, 200, 200",
			p.Baseline, p.UnitVariance, p.Units, p.UnitsPerDay)
	}
	if p.UnitsPerArm != (core.PlanCounts{Fixed: 68, Sequential: 207}) || p.Days != 3 || p.DaysFixed != 1 {
		t.Errorf("units per arm %+v, days %d, days fixed %d; want fixed 68, sequential 207, 3 days, 1 day", p.UnitsPerArm, p.Days, p.DaysFixed)
	}
	if since := time.Since(p.Since); since < 14*24*time.Hour-time.Minute || since > 14*24*time.Hour+time.Minute {
		t.Errorf("since %v, want 14 days ago", p.Since)
	}

	// The variant default reads the same rows; concise has none.
	if v := getPlan(t, srv, planPath+"&variant=default"); !samePlan(v, p) {
		t.Errorf("variant=default: %+v, want %+v", v, p)
	}
	resp, body = srv.Do(t, "GET", planPath+"&variant=concise", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, "not enough data: 0 units since ") {
		t.Errorf("variant=concise: %q, want not enough data", msg)
	}
	// By call: each call is its own unit, and here each unit has one call.
	if v := getPlan(t, srv, planPath+"&unit=call"); !samePlan(v, p) {
		t.Errorf("unit=call: %+v, want %+v", v, p)
	}
}

func TestPlanShareAndSince(t *testing.T) {
	srv := planSlice(t)
	base := getPlan(t, srv, planPath)

	half := getPlan(t, srv, planPath+"&share=0.5")
	if half.Share != 0.5 || half.Days != 5 || half.DaysFixed != 2 || half.UnitsPerArm != base.UnitsPerArm {
		t.Errorf("share=0.5: %+v, want 5 days sequential, 2 fixed", half)
	}

	now := time.Now()
	for _, since := range []string{"1d", "24h", now.Add(-2 * time.Hour).UTC().Format(time.RFC3339)} {
		p := getPlan(t, srv, planPath+"&since="+url.QueryEscape(since))
		if !samePlan(p, base) {
			t.Errorf("since=%s: %+v, want %+v", since, p, base)
		}
		if p.Since.After(now.Add(-time.Hour)) || p.Since.Before(now.Add(-25*time.Hour)) {
			t.Errorf("since=%s answers since %v", since, p.Since)
		}
	}
	p := getPlan(t, srv, planPath+"&since=3d")
	if math.Abs(p.Baseline-base.Baseline) > 1e-12*base.Baseline || p.UnitsPerDay != base.UnitsPerDay {
		t.Errorf("since=3d: %+v, want the baseline and units per day of %+v", p, base)
	}
}

func TestPlanRefusals(t *testing.T) {
	srv := planSlice(t)
	const op = "/admin/v1/operations/support.draft/plan?"
	for _, c := range []struct{ query, names string }{
		{"mde=0.05", "metric"},
		{"metric=outcome:reply&mde=0.05", "the planner reads call metrics only"},
		{"metric=score:thumbs&mde=0.05", "the planner reads call metrics only"},
		{"metric=nope&mde=0.05", "metric"},
		{"metric=cost_per_call", "mde"},
		{"metric=cost_per_call&mde=0", "mde"},
		{"metric=cost_per_call&mde=1", "mde"},
		{"metric=cost_per_call&mde=x", "mde"},
		{"metric=cost_per_call&mde=NaN", "mde"},
		{"metric=cost_per_call&mde=0.05&alpha=0.3", "alpha"},
		{"metric=cost_per_call&mde=0.05&alpha=0", "alpha"},
		{"metric=cost_per_call&mde=0.05&power=1", "power"},
		{"metric=cost_per_call&mde=0.05&power=0.4", "power"},
		{"metric=cost_per_call&mde=0.05&share=0", "share"},
		{"metric=cost_per_call&mde=0.05&share=2", "share"},
		{"metric=cost_per_call&mde=0.05&since=yesterday", "since"},
		{"metric=cost_per_call&mde=0.05&since=0d", "since"},
		{"metric=cost_per_call&mde=0.05&since=-3h", "since"},
		{"metric=cost_per_call&mde=0.05&variant=nope", "variant"},
		{"metric=cost_per_call&mde=0.05&unit=team", "unit"},
	} {
		resp, body := srv.Do(t, "GET", op+c.query, "")
		msg, _ := at(decode(t, body), "error", "message").(string)
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" || !strings.Contains(msg, c.names) {
			t.Errorf("%s: %d %s, want 400 invalid naming %s", c.query, resp.StatusCode, body, c.names)
		}
	}

	// No rows since the start of the window.
	resp, body := srv.Do(t, "GET", "/admin/v1/operations/support.reply/plan?metric=cost_per_call&mde=0.05&since=2026-01-02T03:04:05Z", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"not enough data: 0 units since 2026-01-02T03:04:05Z; the planner needs at least 2")
}

// An operation on a model with no price writes rows that cost 0, so cost_per_call has a baseline of 0, and no
// relative change of it can be found.
func TestPlanZeroBaseline(t *testing.T) {
	srv := planSlice(t)
	put(t, srv, "operation", "support.free", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	at := time.Now().UTC().Add(-time.Hour)
	var rows []core.CallRow
	for n := 1; n <= 3; n++ {
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at,
			Operation: "support.free", Group: "support", Variant: core.DefaultVariant, Type: core.TypeChat, Model: "small-1",
			Vendor: "fake-a", VendorModel: "a-small", Status: "ok", CostSource: core.CostPriceTable, LatencyMS: 300,
			CacheStatus: core.CacheOff, UnitKey: fmt.Sprintf("u%d", n), Trusted: true, Source: "gateway"})
	}
	if n, err := srv.Store.InsertCalls(context.Background(), rows); err != nil || n != 3 {
		t.Fatalf("insert the 3 rows: %d, %v", n, err)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/operations/support.free/plan?metric=cost_per_call&mde=0.05", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "the baseline is 0: there is no relative change to find")
}

func TestPlanUnknownOperation(t *testing.T) {
	srv := planSlice(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/operations/nope/plan?metric=cost_per_call&mde=0.05", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "operation nope does not exist")
}

func TestPlanRoles(t *testing.T) {
	srv := planSlice(t)
	keys := rolesKeys(t, srv)
	resp, body := srv.Do(t, "GET", planPath, "", "Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with a read key: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", planPath, "", "Authorization", "Bearer "+keys[core.RoleCall])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// planTimeoutStore answers every plan query with the report timeout.
type planTimeoutStore struct{ core.Store }

func (planTimeoutStore) PlanBaseline(context.Context, string, core.ABPlanInput, core.MetricPair) (core.MetricSums, int, error) {
	return core.MetricSums{}, 0, fmt.Errorf("%w: plan of operation support.draft", core.ErrReportTimeout)
}

func TestPlanTimeout(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = planTimeoutStore{p.Store} })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "operation", "support.draft", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	resp, body := srv.Do(t, "GET", planPath, "")
	wantError(t, resp, body, http.StatusServiceUnavailable, "unavailable", "the plan query ran past its 60-second limit; try again later")
}

// TestAbPlanCLI: bobr ab plan answers the route's plan as JSON, and three lines without --json.
func TestAbPlanCLI(t *testing.T) {
	srv := planSlice(t)
	var p core.Plan
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "ab", "plan", "--op", "support.draft", "--metric", "cost_per_call", "--mde", "0.05", "--json")), &p); err != nil {
		t.Fatal(err)
	}
	if p.UnitsPerArm.Sequential != 207 || p.UnitsPerArm.Fixed != 68 || p.Days != 3 || math.Abs(p.Baseline-0.0041976) > 5e-8 {
		t.Errorf("bobr ab plan --json = %+v, want 207 and 68 units per arm, 3 days", p)
	}
	out := srv.MustCLI(t, "ab", "plan", "--op", "support.draft", "--metric", "cost_per_call", "--mde", "0.05", "--since", "3d")
	t.Logf("bobr ab plan:\n%s", out)
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 3 || !strings.HasPrefix(lines[0], "support.draft, cost_per_call, since ") ||
		!strings.HasSuffix(lines[0], ": 200 units, 200 a day") || lines[1] != "baseline 0.0041976, per-unit variance 1.907e-07" ||
		lines[2] != "to find a 5% change: 207 units per arm sequential (3 days at 100% traffic), 68 fixed (1 day)" {
		t.Errorf("bobr ab plan printed:\n%s", out)
	}
	if _, stderr, code := srv.CLI(t, "ab", "plan", "--op", "support.draft", "--metric", "outcome:reply", "--mde", "0.05"); code == 0 ||
		!strings.Contains(stderr, "the planner reads call metrics only") {
		t.Errorf("bobr ab plan --metric outcome:reply: exit %d, stderr %q", code, stderr)
	}
}
