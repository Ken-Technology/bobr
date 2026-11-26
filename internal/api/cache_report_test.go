// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cacheReportError reads the code and message of an admin error body.
func cacheReportError(t *testing.T, body []byte) (code, msg string) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("error body %s: %v", body, err)
	}
	return e.Error.Code, e.Error.Message
}

func TestCacheReportRoute(t *testing.T) {
	srv := servertest.Start(t)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
	share := func(v float64) *float64 { return &v }
	row := func(d time.Time, calls int64, achieved float64) core.CachePrediction {
		return core.CachePrediction{Project: srv.Project, Operation: "support.reply", Variant: "default", Vendor: "fake-a",
			VendorModel: "small-1", Day: d, Calls: calls, PredictedRead: share(0.8), PredictedWrite: share(0.1), ModeledRead: share(0.75),
			AchievedRead: share(achieved), AchievedWrite: share(0.1), Tier: core.TierHot, PlanID: 0, CalibrationID: 0,
			ComputedAt: d.Add(25 * time.Hour)}
	}
	if err := srv.Store.PutCachePredictions(context.Background(), []core.CachePrediction{row(day, 100, 0.6), row(day.AddDate(0, 0, 1), 300, 0.8)}); err != nil {
		t.Fatal(err)
	}

	since := day.Format(time.RFC3339)
	resp, body := srv.Do(t, "GET", "/admin/v1/cache/report?operation=support.reply&since="+url.QueryEscape(since), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("report: %d %s", resp.StatusCode, body)
	}
	var rep core.CacheReport
	if err := json.Unmarshal(body, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 1 {
		t.Fatalf("rows %s, want one", body)
	}
	r := rep.Rows[0]
	if r.Operation != "support.reply" || r.Vendor != "fake-a" || r.Calls != 400 || r.AchievedRead == nil ||
		*r.AchievedRead < 0.749 || *r.AchievedRead > 0.751 || r.Tier != core.TierHot || r.ComputedAt == nil {
		t.Fatalf("row %s, want 400 calls, achieved 0.75", body)
	}
	for _, key := range []string{`"error_30d":`, `"predicted_write":`, `"calibration_id":`} {
		if !strings.Contains(string(body), key) {
			t.Errorf("body %s has no %s", body, key)
		}
	}

	// A bad time, and a window that ends before it starts.
	resp, body = srv.Do(t, "GET", "/admin/v1/cache/report?since=yesterday", "")
	if code, msg := cacheReportError(t, body); resp.StatusCode != http.StatusBadRequest || code != "invalid" ||
		msg != "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z" {
		t.Fatalf("since=yesterday: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/cache/report?since=2026-11-02T00:00:00Z&until=2026-11-01T00:00:00Z", "")
	if code, msg := cacheReportError(t, body); resp.StatusCode != http.StatusBadRequest || code != "invalid" || msg != "until must be after since" {
		t.Fatalf("until before since: %d %s", resp.StatusCode, body)
	}

	// No rows in the window: an empty list, never null.
	resp, body = srv.Do(t, "GET", "/admin/v1/cache/report?since=2020-01-01T00:00:00Z&until=2020-01-02T00:00:00Z", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"rows":[]}` {
		t.Fatalf("empty window: %d %s", resp.StatusCode, body)
	}
}

func TestCacheRefreshRoute(t *testing.T) {
	srv := servertest.Start(t)
	// The project has no operation yet, so no store is read and nothing is written.
	for _, body := range []string{"", "{}"} {
		resp, got := srv.Do(t, "POST", "/admin/v1/cache/refresh", body)
		if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"rows":0,"alerts":0}` {
			t.Fatalf("body %q: %d %s", body, resp.StatusCode, got)
		}
	}

	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	if resp, got := srv.Do(t, "POST", "/admin/v1/cache/refresh", "{}", rolesAs(reader)...); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read key: %d %s, want 403", resp.StatusCode, got)
	}

	for body, want := range map[string]string{
		`{"reason":"x"}`:           "unknown field",
		`{"since":"soon"}`:         "since must be an RFC 3339 time",
		`{"operation":"Bad Name"}`: "operation must be an operation name",
		`{"since":"2026-11-02T00:00:00Z","until":"2026-11-01T00:00:00Z"}`: "until must be after since",
		`{"since":"2026-09-01T00:00:00Z","until":"2026-11-01T00:00:00Z"}`: "the window is at most 31 days",
	} {
		resp, got := srv.Do(t, "POST", "/admin/v1/cache/refresh", body)
		if code, msg := cacheReportError(t, got); resp.StatusCode != http.StatusBadRequest || code != "invalid" || !strings.Contains(msg, want) {
			t.Errorf("body %s: %d %s, want 400 invalid %q", body, resp.StatusCode, got, want)
		}
	}
}
