// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cacheAlertsAnswer is the body of GET /admin/v1/cache/alerts.
type cacheAlertsAnswer struct {
	Alerts []core.CacheAlert `json:"alerts"`
}

// cacheAlertsGet sends GET /admin/v1/cache/alerts with query and decodes a 200 answer.
func cacheAlertsGet(t *testing.T, srv *servertest.Server, query string) cacheAlertsAnswer {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/cache/alerts"+query, "")
	var ans cacheAlertsAnswer
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/cache/alerts%s: %d %s", query, resp.StatusCode, body)
	}
	return ans
}

// cacheAlertsRecorder is a notifier that records the channel of every send and answers nil.
type cacheAlertsRecorder struct {
	mu       sync.Mutex
	channels []string
}

func (r *cacheAlertsRecorder) Notify(_ context.Context, _, channel string, _ core.Notification) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.channels = append(r.channels, channel)
	return nil
}

func (r *cacheAlertsRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.channels...)
}

func TestCacheAlertsRoute(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	claims := []core.CacheAlert{
		{Type: core.AlertTierChanged, Operation: "support.long", CreatedAt: now.Add(-3 * time.Hour)},
		{Type: core.AlertBelowPrediction, Operation: "support.reply", Variant: "b", CreatedAt: now.Add(-2 * time.Hour)},
		{Type: core.AlertTierChanged, Operation: "support.reply", CreatedAt: now.Add(-time.Hour)},
	}
	ids := make([]int64, len(claims))
	for i, ev := range claims {
		ev.Project, ev.Day, ev.Body = srv.Project, ev.CreatedAt, json.RawMessage(`{"calls":600}`)
		id, claimed, err := srv.Store.ClaimCacheAlert(ctx, ev)
		if err != nil || !claimed {
			t.Fatalf("claim %d: %v %v", i, claimed, err)
		}
		ids[i] = id
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/cache/alerts", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET: %d %s", resp.StatusCode, body)
	}
	var raw struct {
		Alerts []map[string]json.RawMessage `json:"alerts"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || len(raw.Alerts) != 3 {
		t.Fatalf("GET: %s, want three alerts", body)
	}
	for i, a := range raw.Alerts {
		for _, k := range []string{"type", "operation", "variant", "day", "body", "created_at", "delivered"} {
			if _, ok := a[k]; !ok {
				t.Errorf("alert %d has no %s: %s", i, k, body)
			}
		}
	}
	all := cacheAlertsGet(t, srv, "")
	for i, a := range all.Alerts {
		if want := ids[len(ids)-1-i]; a.ID != want {
			t.Errorf("alert %d is %d, want %d: newest first", i, a.ID, want)
		}
	}
	if got := all.Alerts[1]; got.Type != core.AlertBelowPrediction || got.Operation != "support.reply" || got.Variant != "b" ||
		got.Delivered == nil || !strings.Contains(string(got.Body), `"calls"`) {
		t.Errorf("alert %+v", got)
	}

	if got := cacheAlertsGet(t, srv, "?operation=support.reply"); len(got.Alerts) != 2 ||
		got.Alerts[0].ID != ids[2] || got.Alerts[1].ID != ids[1] {
		t.Errorf("operation support.reply: %+v, want its two alerts", got.Alerts)
	}
	since := url.QueryEscape(now.Add(-90 * time.Minute).Format(time.RFC3339))
	if got := cacheAlertsGet(t, srv, "?since="+since); len(got.Alerts) != 1 || got.Alerts[0].ID != ids[2] {
		t.Errorf("since an hour and a half ago: %+v, want the newest", got.Alerts)
	}
	if got := cacheAlertsGet(t, srv, "?operation=nothing.here"); got.Alerts == nil || len(got.Alerts) != 0 {
		t.Errorf("no alerts: %+v, want an empty list", got)
	}
	if _, body := srv.Do(t, "GET", "/admin/v1/cache/alerts?operation=nothing.here", ""); !strings.Contains(string(body), `"alerts":[]`) {
		t.Errorf("no alerts: %s, want \"alerts\":[]", body)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/cache/alerts?since=yesterday", "")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
		t.Errorf("since=yesterday: %d %s, want 400 invalid", resp.StatusCode, body)
	}
	// An operation that is not an operation name is refused before the store sees it, as cache/stats does.
	for _, op := range []string{"%FF", "%00", "Bad%20Name"} {
		resp, body = srv.Do(t, "GET", "/admin/v1/cache/alerts?operation="+op, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid",
			"operation must be an operation name: 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
	}
}

func TestCacheAlertsWired(t *testing.T) {
	rec := &cacheAlertsRecorder{}
	srv := servertest.Start(t, func(p *api.Parts) { p.Notifier = rec })
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"cache_notify":["ops"]}`, "--reason", "t")

	alerter, ok := srv.Parts.CacheAlerts.(promptcache.Alerter)
	if !ok {
		t.Fatalf("CacheAlerts is %T, want the cache's alerter", srv.Parts.CacheAlerts)
	}
	ev := core.CacheAlert{Project: srv.Project, Type: core.AlertTierChanged, Operation: "support.reply",
		Day: time.Now().UTC(), Body: json.RawMessage(`{"old_tier":"warm","new_tier":"cold"}`)}
	if _, err := alerter.Raise(context.Background(), srv.Parts.Notifier, ev); err != nil {
		t.Fatal(err)
	}
	if got := rec.got(); len(got) != 1 || got[0] != "ops" {
		t.Fatalf("sends %v, want one to ops", got)
	}

	stdout, stderr, code := srv.CLI(t, "cache", "alerts", "--op", "support.reply", "--since", "1h", "--json")
	if code != 0 {
		t.Fatalf("bobr cache alerts --json: exit %d: %s", code, stderr)
	}
	var ans cacheAlertsAnswer
	if err := json.Unmarshal([]byte(stdout), &ans); err != nil || len(ans.Alerts) != 1 {
		t.Fatalf("bobr cache alerts --json: %v: %s", err, stdout)
	}
	if a := ans.Alerts[0]; a.Type != core.AlertTierChanged || a.Delivered["ops"].State != "sent" {
		t.Errorf("alert %+v, want cache.tier_changed with delivered.ops sent", a)
	}

	table := srv.MustCLI(t, "cache", "alerts", "--op", "support.reply", "--since", "1h")
	lines := strings.Split(strings.TrimSpace(table), "\n")
	if len(lines) != 2 {
		t.Fatalf("table:\n%s\nwant a header and one line", table)
	}
	head, row := strings.Fields(lines[0]), strings.Fields(lines[1])
	if strings.Join(head, " ") != "CREATED TYPE OPERATION VARIANT VENDOR DAY DELIVERED" || len(row) != len(head) {
		t.Fatalf("table:\n%s", table)
	}
	if row[1] != "cache.tier_changed" || row[2] != "support.reply" || row[3] != "-" || row[4] != "-" || row[6] != "ops=sent" {
		t.Errorf("row %q, want TYPE cache.tier_changed, VARIANT -, VENDOR - and DELIVERED ops=sent", row)
	}
}

// TestCacheAlertsNoChannel is the acceptance check: cache_notify names ops, which the server's notifier does not
// have, so the event is kept with ops not_found; raising it again adds no row.
func TestCacheAlertsNoChannel(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"cache_notify":["ops"]}`, "--reason", "t")
	alerter := srv.Parts.CacheAlerts.(promptcache.Alerter)
	ev := core.CacheAlert{Project: srv.Project, Type: core.AlertBelowPrediction, Operation: "support.reply",
		Day: time.Now().UTC(), Body: json.RawMessage(`{"vendor":"fake-a","predicted_read":0.82,"achieved_read":0.41,"calls":600}`)}
	for range 2 {
		if _, err := alerter.Raise(context.Background(), srv.Parts.Notifier, ev); err != nil {
			t.Fatal(err)
		}
	}
	var ans cacheAlertsAnswer
	out := srv.MustCLI(t, "cache", "alerts", "--json")
	if err := json.Unmarshal([]byte(out), &ans); err != nil || len(ans.Alerts) != 1 {
		t.Fatalf("bobr cache alerts --json: %v: %s, want one alert", err, out)
	}
	if d := ans.Alerts[0].Delivered["ops"]; d.State != "not_found" || d.Error == "" {
		t.Errorf("delivered.ops = %+v, want not_found with the notifier's error", d)
	}
}
