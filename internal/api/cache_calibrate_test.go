// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cacheCalibrateRecorder is the server's calibrator, recording the input of each fit it is asked for.
type cacheCalibrateRecorder struct {
	core.CacheCalibrator
	mu  sync.Mutex
	ins []core.CacheCalibrateInput
}

func (r *cacheCalibrateRecorder) Calibrate(ctx context.Context, in core.CacheCalibrateInput) ([]core.CacheCalibration, error) {
	r.mu.Lock()
	r.ins = append(r.ins, in)
	r.mu.Unlock()
	return r.CacheCalibrator.Calibrate(ctx, in)
}

// last is the input of the newest fit.
func (r *cacheCalibrateRecorder) last(t *testing.T) core.CacheCalibrateInput {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.ins) == 0 {
		t.Fatal("the calibrator was never asked for a fit")
	}
	return r.ins[len(r.ins)-1]
}

// cacheCalibrateList is GET /admin/v1/cache/calibrations, checked to answer 200 with a list that is not null.
func cacheCalibrateList(t *testing.T, srv *servertest.Server) []core.CacheCalibration {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/cache/calibrations", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Calibrations []core.CacheCalibration `json:"calibrations"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Calibrations == nil {
		t.Fatalf("list: %v %s, want a list", err, body)
	}
	return out.Calibrations
}

func TestCacheCalibrationsRoute(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/cache/calibrations", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"calibrations":[]}` {
		t.Fatalf("no fits: %d %s, want 200 {\"calibrations\":[]}", resp.StatusCode, body)
	}

	ctx := context.Background()
	when := time.Date(2026, 11, 8, 3, 0, 0, 0, time.UTC)
	put := func(project, vendor string, replicas int, computed time.Time) int64 {
		t.Helper()
		id, err := srv.Store.PutCacheCalibration(ctx, core.CacheCalibration{Project: project, Vendor: vendor, VendorModel: "m1",
			Replicas: replicas, Stickiness: 0.5, Error: 0.01, Calls: 600, WindowStart: when.Add(-7 * 24 * time.Hour), WindowEnd: when,
			ComputedAt: computed})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	put("demo", "fake-a", 1, when)
	newest := put("demo", "fake-a", 4, when.Add(time.Hour))
	b := put("demo", "fake-b", 8, when)
	put("other", "fake-a", 16, when.Add(2*time.Hour))

	got := cacheCalibrateList(t, srv)
	if len(got) != 2 || got[0].ID != newest || got[0].Replicas != 4 || got[0].Vendor != "fake-a" ||
		got[1].ID != b || got[1].Vendor != "fake-b" || got[1].Project != "demo" || !got[0].ComputedAt.Equal(when.Add(time.Hour)) {
		t.Fatalf("fits %+v, want fake-a's newest (%d) then fake-b's (%d)", got, newest, b)
	}
}

func TestCacheCalibrateRoute(t *testing.T) {
	rec := &cacheCalibrateRecorder{}
	srv := servertest.Start(t, func(p *api.Parts) { rec.CacheCalibrator = p.CacheCalibrator; p.CacheCalibrator = rec })
	keys := rolesKeys(t, srv)
	const path = "/admin/v1/cache/calibrate"

	resp, body := srv.Do(t, "POST", path, "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	resp, body = srv.Do(t, "POST", path, "", "Authorization", "Bearer "+keys[core.RoleRead], core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// The project has no operation yet, so no calls are read and nothing is fitted.
	resp, body = srv.Do(t, "POST", path, "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"calibrations":[]}` {
		t.Fatalf("empty body: %d %s, want 200 {\"calibrations\":[]}", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", path, `{"since":"2026-11-01T00:00:00Z","until":"2026-11-08T00:00:00Z"}`,
		"Authorization", "Bearer "+keys[core.RoleChange], core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a window with a change key: %d %s", resp.StatusCode, body)
	}
	if in := rec.last(t); in.DryRun || in.Project != srv.Project || !in.Since.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) ||
		!in.Until.Equal(time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("a window with a change key: the calibrator got %+v, want demo's fit over the window, stored", in)
	}

	for _, tc := range []struct{ body, message string }{
		{`{"since":"yesterday"}`, "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z"},
		{`{"until":"2026-11-01"}`, "until must be an RFC 3339 time, like 2026-01-02T15:04:05Z"},
		{`{"since":"2026-11-02T00:00:00Z","until":"2026-11-01T00:00:00Z"}`, "until must be after since"},
		{`{"since":"2026-09-01T00:00:00Z","until":"2026-11-01T00:00:00Z"}`, "the window is at most 31 days"},
		{`{"vendor":"nope"}`, "no vendor nope in this project"},
		{`{"operation":"support.reply"}`, ""},
		{`{"vendor":"fake-a"} {}`, "the body has data after the JSON object"},
	} {
		resp, body := srv.Do(t, "POST", path, tc.body, core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", tc.message)
	}

	resp, body = srv.Do(t, "POST", path+"?dry_run=true", "{}", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"calibrations":[]}` {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	// The project has no calls to fit, so the body is the same either way: the input shows the dry run got through.
	if in := rec.last(t); !in.DryRun || in.Project != srv.Project {
		t.Fatalf("dry run: the calibrator got %+v, want demo's fit as a dry run", in)
	}
	if got := cacheCalibrateList(t, srv); len(got) != 0 {
		t.Fatalf("after a dry run: %+v, want no fits", got)
	}
}
