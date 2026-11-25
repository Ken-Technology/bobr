// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// rebuildAnswer is the body of a 200 from POST /admin/v1/analytics/rebuild.
type rebuildAnswer struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	Hours int       `json:"hours"`
}

// rebuildHours is the hours from since's hour up to until.
func rebuildHours(since, until time.Time) int {
	n := 0
	for h := since.Truncate(time.Hour); h.Before(until); h = h.Add(time.Hour) {
		n++
	}
	return n
}

func TestAnalyticsRebuild(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	post := func(body string, key string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/analytics/rebuild", body, "Authorization", "Bearer "+key)
	}

	before := time.Now().UTC()
	since := before.Add(-3 * time.Hour)
	resp, body := post(`{"since":"`+since.Format(time.RFC3339Nano)+`"}`, keys[core.RoleAdmin])
	after := time.Now().UTC()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rebuild: %d %s", resp.StatusCode, body)
	}
	var got rebuildAnswer
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	// 4 hours, or 3 when now is on the hour; until is the server's now.
	if !got.Since.Equal(since.Truncate(time.Hour)) || got.Until.Before(before) || got.Until.After(after) ||
		got.Hours != rebuildHours(since, got.Until) || got.Hours < 3 || got.Hours > 4 {
		t.Fatalf("rebuild answered %+v for since %v", got, since)
	}
	var dirty int
	if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM calls_hourly_dirty WHERE project = $1 AND hour >= $2`,
		srv.Project, got.Since).Scan(&dirty); err != nil || dirty != got.Hours {
		t.Fatalf("%d hours dirty (%v), want %d", dirty, err, got.Hours)
	}

	// A window with an until: from 10:20 to 13:00 is 10:00, 11:00 and 12:00.
	resp, body = post(`{"since":"2026-11-20T10:20:00Z","until":"2026-11-20T13:00:00Z"}`, keys[core.RoleAdmin])
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"since":"2026-11-20T10:00:00Z"`) ||
		!strings.Contains(string(body), `"until":"2026-11-20T13:00:00Z"`) || !strings.Contains(string(body), `"hours":3`) {
		t.Fatalf("rebuild with until: %d %s", resp.StatusCode, body)
	}

	for _, role := range []core.Role4Key{core.RoleRead, core.RoleChange} {
		if resp, body := post(`{"since":"2026-11-20T10:00:00Z"}`, keys[role]); resp.StatusCode != http.StatusForbidden {
			t.Errorf("a %s key: %d %s, want 403", role, resp.StatusCode, body)
		}
	}
	for _, c := range []struct{ body, msg string }{
		{`{}`, "since is required"},
		{`{"until":"2026-11-20T10:00:00Z"}`, "since is required"},
		{`{"since":"2025-10-15T00:00:00Z","until":"2026-11-20T00:00:00Z"}`, "a rebuild covers at most 400 days"},
		{`{"since":"2026-11-20T10:00:00Z","until":"2026-11-20T09:00:00Z"}`, "since must be before until"},
		{`{"since":"2026-11-20T10:00:00Z","hours":3}`, ""},
		{`{"since":"yesterday"}`, ""},
		{`{"since":"2026-11-20T10:00:00Z","pad":"` + strings.Repeat("x", 5000) + `"}`, ""},
	} {
		resp, body := post(c.body, keys[core.RoleAdmin])
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
	}
}

func TestAnalyticsRebuildCLI(t *testing.T) {
	srv := servertest.Start(t)
	out := srv.MustCLI(t, "analytics", "rebuild", "--since", "3h", "--json")
	var got rebuildAnswer
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Hours < 3 || got.Hours > 4 {
		t.Fatalf("--json: %v %s", err, out)
	}
	out = srv.MustCLI(t, "analytics", "rebuild", "--since", "2026-11-20T10:20:00Z", "--until", "2026-11-20T13:00:00Z")
	if want := "marked 3 hours from 2026-11-20T10:00:00Z to 2026-11-20T13:00:00Z; the rollup job recomputes them within a few minutes\n"; out != want {
		t.Fatalf("text: %q, want %q", out, want)
	}
	if _, errOut, code := srv.CLI(t, "analytics", "rebuild", "--since", "soon"); code != 2 ||
		!strings.Contains(errOut, "--since takes an RFC 3339 time or a duration like 1h or 7d") {
		t.Fatalf("--since soon: exit %d, stderr %q", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "analytics", "rebuild"); code != 2 || !strings.Contains(errOut, "since") {
		t.Fatalf("no --since: exit %d, stderr %q", code, errOut)
	}
}
