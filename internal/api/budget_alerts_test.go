// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// budgetAlertPage is the answer of GET /admin/v1/budget-alerts.
type budgetAlertPage struct {
	Alerts     []core.BudgetAlert `json:"alerts"`
	NextBefore *int64             `json:"next_before"`
}

func getBudgetAlerts(t *testing.T, srv *servertest.Server, query string, header ...string) (int, budgetAlertPage, []byte) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/budget-alerts"+query, "", header...)
	var page budgetAlertPage
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("%s: %v: %s", query, err, body)
		}
	}
	return resp.StatusCode, page, body
}

func alertIDs(alerts []core.BudgetAlert) []int64 {
	out := []int64{}
	for _, a := range alerts {
		out = append(out, a.ID)
	}
	return out
}

func TestBudgetAlertsRoute(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	window := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	claim := func(a core.BudgetAlert) int64 {
		t.Helper()
		a.Project, a.WindowStart, a.FiredAt = "demo", window, time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)
		id, claimed, err := srv.Store.ClaimAlert(ctx, a)
		if err != nil || !claimed {
			t.Fatalf("claim %+v: %v %v", a, claimed, err)
		}
		return id
	}
	a1 := claim(core.BudgetAlert{Budget: "b", DefHash: "h1", Bucket: "tenant=t1", Kind: core.BudgetAlertThreshold, Fraction: 0.8, Spent: 8, Limit: 10})
	a2 := claim(core.BudgetAlert{Budget: "b", DefHash: "h1", Bucket: "tenant=t1", Kind: core.BudgetAlertExhausted, Spent: 10, Limit: 10})
	a3 := claim(core.BudgetAlert{Budget: "c", DefHash: "h2", Kind: core.BudgetAlertThreshold, Fraction: 0.5, Spent: 5, Limit: 10})

	code, page, body := getBudgetAlerts(t, srv, "")
	if code != http.StatusOK || !slices.Equal(alertIDs(page.Alerts), []int64{a3, a2, a1}) || page.NextBefore == nil || *page.NextBefore != 0 {
		t.Fatalf("all: %d %s, want a3, a2, a1 and next_before 0", code, body)
	}
	if a := page.Alerts[2]; a.Budget != "b" || a.Bucket != "tenant=t1" || a.Kind != core.BudgetAlertThreshold || a.Fraction != 0.8 || a.DeliveredAt != nil {
		t.Errorf("a1 reads %+v", a)
	}
	for _, c := range []struct {
		query string
		want  []int64
	}{
		{"?kind=threshold", []int64{a3, a1}},
		{"?budget=b", []int64{a2, a1}},
		{"?budget=b&kind=exhausted", []int64{a2}},
		{"?budget=none", []int64{}},
		{"?before=" + strconv.FormatInt(a3, 10), []int64{a2, a1}},
	} {
		if code, page, body := getBudgetAlerts(t, srv, c.query); code != http.StatusOK || !slices.Equal(alertIDs(page.Alerts), c.want) {
			t.Errorf("%s: %d %s, want ids %v", c.query, code, body, c.want)
		}
	}
	if _, body := srv.Do(t, "GET", "/admin/v1/budget-alerts?budget=none", ""); !strings.Contains(string(body), `"alerts":[]`) {
		t.Errorf("no alerts answered %s, want an empty list", body)
	}

	// A full page names the next one.
	code, page, body = getBudgetAlerts(t, srv, "?limit=2")
	if code != http.StatusOK || !slices.Equal(alertIDs(page.Alerts), []int64{a3, a2}) || page.NextBefore == nil || *page.NextBefore != a2 {
		t.Fatalf("limit 2: %d %s, want a3, a2 and next_before a2", code, body)
	}
	code, page, body = getBudgetAlerts(t, srv, "?limit=2&before="+strconv.FormatInt(*page.NextBefore, 10))
	if code != http.StatusOK || !slices.Equal(alertIDs(page.Alerts), []int64{a1}) || page.NextBefore == nil || *page.NextBefore != 0 {
		t.Fatalf("page 2: %d %s, want a1 and next_before 0", code, body)
	}

	for _, q := range []string{"?kind=nope", "?limit=0", "?limit=1001", "?limit=x", "?before=0", "?before=x"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/budget-alerts"+q, "")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"invalid"`) {
			t.Errorf("%s: %d %s, want 400 invalid", q, resp.StatusCode, body)
		}
	}
	if _, body := srv.Do(t, "GET", "/admin/v1/budget-alerts?kind=nope", ""); !strings.Contains(string(body),
		"kind must be threshold, exhausted, over, blocked, switched, forecast, vendor_billing or unbucketed") {
		t.Errorf("kind=nope answered %s", body)
	}
	// A budget is a name: at most 128 characters, as the OpenAPI file says, of the name's characters.
	for _, b := range []string{strings.Repeat("b", 129), "Bad%20Name", "-b"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/budget-alerts?budget="+b, "")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "budget must be a budget name: 1-128 characters") {
			t.Errorf("budget=%.20s: %d %s, want 400 naming the name rule", b, resp.StatusCode, body)
		}
	}
	if code, page, body := getBudgetAlerts(t, srv, "?budget="+strings.Repeat("b", 128)); code != http.StatusOK || len(page.Alerts) != 0 {
		t.Errorf("a 128-character budget: %d %s, want 200 and no alerts", code, body)
	}

	// A read key and a change key read it; a call key does not.
	for _, role := range []core.Role4Key{core.RoleRead, core.RoleChange, core.RoleCall} {
		var created struct {
			Key string `json:"key"`
		}
		out := srv.MustCLI(t, "key", "create", "alerts-"+string(role), "--role", string(role), "--json")
		if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
			t.Fatalf("key create %s: %v: %s", role, err, out)
		}
		code, page, body := getBudgetAlerts(t, srv, "", "Authorization", "Bearer "+created.Key)
		switch {
		case role == core.RoleCall && code != http.StatusForbidden:
			t.Errorf("a call key: %d %s, want 403", code, body)
		case role != core.RoleCall && (code != http.StatusOK || len(page.Alerts) != 3):
			t.Errorf("a %s key: %d %s, want the three alerts", role, code, body)
		}
	}
}

func TestBudgetAlertsEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	putBudget(t, srv, "fake-a-tiny", `{"match":{"vendor":["fake-a"]},"limit":0.000001,"notify":["hook"]}`)
	if resp, body := budgetCall(t, srv, "support.reply", "small-1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}

	var last string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		out := srv.MustCLI(t, "budget", "alerts", "--budget", "fake-a-tiny", "--json")
		last = out
		var page budgetAlertPage
		if err := json.Unmarshal([]byte(out), &page); err != nil {
			t.Fatalf("budget alerts --json: %v: %s", err, out)
		}
		for _, a := range page.Alerts {
			if a.Kind != core.BudgetAlertExhausted {
				continue
			}
			if a.DeliveredAt == nil && a.DeliveryError == "" {
				continue // claimed, its delivery not recorded yet
			}
			if a.DeliveredAt != nil || !strings.HasPrefix(a.DeliveryError, "hook: ") || a.Budget != "fake-a-tiny" || a.Project != "demo" {
				t.Fatalf("exhausted alert %+v, want no delivered_at and a delivery_error naming hook", a)
			}
			table := srv.MustCLI(t, "budget", "alerts", "--budget", "fake-a-tiny")
			if !strings.Contains(table, "exhausted") || !strings.Contains(table, "hook: ") {
				t.Errorf("the table does not show the alert:\n%s", table)
			}
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("no exhausted alert within 15 seconds; last answer: %s", last)
}
