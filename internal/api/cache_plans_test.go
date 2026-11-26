// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cachePlansFake is a core.CachePlans that answers rows (or err) and records what each call passed.
type cachePlansFake struct {
	mu   sync.Mutex
	rows []core.CachePlanRecord
	err  error
	seen []string // "method project operation variant"
}

func (f *cachePlansFake) record(method, project, operation, variant string) ([]core.CachePlanRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, strings.Join([]string{method, project, operation, variant}, " "))
	return f.rows, f.err
}

func (f *cachePlansFake) Active(_ context.Context, project, operation string) ([]core.CachePlanRecord, error) {
	return f.record("active", project, operation, "")
}

func (f *cachePlansFake) History(_ context.Context, project, operation, variant string) ([]core.CachePlanRecord, error) {
	return f.record("history", project, operation, variant)
}

func (f *cachePlansFake) Compute(_ context.Context, project, operation, variant string) ([]core.CachePlanRecord, error) {
	return f.record("compute", project, operation, variant)
}

func (f *cachePlansFake) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.seen)
}

func (f *cachePlansFake) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seen) == 0 {
		return ""
	}
	return f.seen[len(f.seen)-1]
}

// cachePlansAnswer decodes {"plans": [...]} from a 200 answer.
func cachePlansAnswer(t *testing.T, resp *http.Response, body []byte) []core.CachePlanRecord {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Plans []core.CachePlanRecord `json:"plans"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Plans == nil {
		t.Fatalf("body %s: %v, want a plans list", body, err)
	}
	return out.Plans
}

func TestCachePlansRoutes(t *testing.T) {
	fake := &cachePlansFake{}
	srv := servertest.Start(t, func(p *api.Parts) { p.CachePlans = fake })

	resp, body := srv.Do(t, "GET", "/admin/v1/cache/plans", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"plans":[]}` || fake.last() != "active demo  " {
		t.Fatalf("no rows: %d %s, passed %q", resp.StatusCode, body, fake.last())
	}

	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	fake.rows = []core.CachePlanRecord{{ID: 7, Project: "demo", Operation: "support.reply", Variant: "a",
		Plan: core.CachePlan{Affinity: "signature", AffinitySplit: 1}, ExpectedReadShare: 0.7, SavingUSDDay: 1,
		Levers: []core.CacheLeverResult{}, Reason: "saves", Active: true, CreatedAt: at}}
	resp, body = srv.Do(t, "GET", "/admin/v1/cache/plans?operation=support.reply", "")
	if got := cachePlansAnswer(t, resp, body); len(got) != 1 || got[0].ID != 7 || got[0].Plan.Affinity != "signature" ||
		!got[0].CreatedAt.Equal(at) || fake.last() != "active demo support.reply " {
		t.Fatalf("active: %+v, passed %q", got, fake.last())
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/cache/plans/history", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "operation is required")
	resp, body = srv.Do(t, "GET", "/admin/v1/cache/plans/history?operation=support.reply&variant=a", "")
	if got := cachePlansAnswer(t, resp, body); len(got) != 1 || fake.last() != "history demo support.reply a" {
		t.Fatalf("history: %+v, passed %q", got, fake.last())
	}

	resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", `{"operation":"support.reply","variant":"a"}`)
	if got := cachePlansAnswer(t, resp, body); len(got) != 1 || fake.last() != "compute demo support.reply a" {
		t.Fatalf("compute: %+v, passed %q", got, fake.last())
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", `{"operation":"support.reply"}`)
	if cachePlansAnswer(t, resp, body); fake.last() != "compute demo support.reply " {
		t.Fatalf("compute every variant: passed %q", fake.last())
	}
	for _, bad := range []string{`not json`, `{"operation":"support.reply","plan":{}}`, `{}`} {
		resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", bad)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}

	fake.err = core.Errorf(core.ErrNotFound, "operation support.nope not found")
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", `{"operation":"support.nope"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "operation support.nope not found")
	fake.err = core.Errorf(core.ErrInvalid, "bad name")
	resp, body = srv.Do(t, "GET", "/admin/v1/cache/plans/history?operation=x", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "bad name")

	// A planner that runs past its time limit is 503, and the plan in force stays.
	fake.err = fmt.Errorf("simulate: %w", context.DeadlineExceeded)
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", `{"operation":"support.reply"}`)
	wantError(t, resp, body, http.StatusServiceUnavailable, "unavailable", "the planner ran past its time limit; the plan in force stays")

	// A name no operation or variant can have is 400 and never reaches the planner (Postgres refuses such text).
	n := fake.calls()
	for _, c := range []struct{ path, message string }{
		{"/admin/v1/cache/plans?operation=%FF", "operation must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"},
		{"/admin/v1/cache/plans/history?operation=Support%20Reply", "operation must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"},
		{"/admin/v1/cache/plans/history?operation=support.reply&variant=%00", "variant must be valid UTF-8 with no NUL byte"},
		{"/admin/v1/cache/plans/history?operation=support.reply&variant=%FF", "variant must be valid UTF-8 with no NUL byte"},
	} {
		resp, body = srv.Do(t, "GET", c.path, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.message)
	}
	if got := fake.calls(); got != n {
		t.Errorf("the planner got %d calls with names it cannot have", got-n)
	}

	// compute takes a change key; the lists take a read key.
	fake.err = nil
	keys := rolesKeys(t, srv)
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", `{"operation":"support.reply"}`,
		"Authorization", "Bearer "+keys[core.RoleRead])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", `{"operation":"support.reply"}`,
		"Authorization", "Bearer "+keys[core.RoleChange])
	cachePlansAnswer(t, resp, body)
	resp, body = srv.Do(t, "GET", "/admin/v1/cache/plans", "", "Authorization", "Bearer "+keys[core.RoleRead])
	cachePlansAnswer(t, resp, body)
}

func TestCachePlansNotBuiltWhenNil(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.CachePlans = nil })
	for _, c := range []struct{ method, path, body, pattern string }{
		{"GET", "/admin/v1/cache/plans", "", "GET /admin/v1/cache/plans"},
		{"GET", "/admin/v1/cache/plans/history?operation=support.reply", "", "GET /admin/v1/cache/plans/history"},
		{"POST", "/admin/v1/cache/plans/compute", `{"operation":"support.reply"}`, "POST /admin/v1/cache/plans/compute"},
	} {
		resp, body := srv.Do(t, c.method, c.path, c.body)
		wantError(t, resp, body, http.StatusNotFound, "not_found", c.pattern+" is not built yet")
	}
}

func TestCachePlansWired(t *testing.T) {
	srv := servertest.Start(t)
	if _, ok := srv.Parts.CachePlans.(*promptcache.Planner); !ok {
		t.Fatalf("CachePlans is %T, want *promptcache.Planner", srv.Parts.CachePlans)
	}
	n := 0
	for _, j := range srv.Parts.Jobs {
		if j.Name == "cache.plans" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d jobs named cache.plans, want 1", n)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/cache/plans", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"plans":[]}` {
		t.Fatalf("the wired planner: %d %s, want 200 {\"plans\":[]}", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/cache/plans/compute", `{"operation":"support.nope"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "operation support.nope not found")
}
