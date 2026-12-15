// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// spendEmptyAnswer is an OpenAI chat completion with no text that bills 12 prompt and 5 completion tokens.
const spendEmptyAnswer = `{"id":"chatcmpl-spend","object":"chat.completion","created":1767225600,"model":"small-1",
	"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],
	"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17}}`

// spendCall sends one chat call on op with the admin key and returns its status.
func spendCall(t *testing.T, srv *servertest.Server, op string) int {
	t.Helper()
	resp, _ := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, op)
	return resp.StatusCode
}

// spendGet reads GET /admin/v1/spend with query and wants 200. It returns the rows.
func spendGet(t *testing.T, srv *servertest.Server, query string) []core.SpendRow {
	t.Helper()
	rows, _ := spendAnswer(t, srv, query)
	return rows
}

// spendAnswer reads GET /admin/v1/spend with query and wants 200. It returns the rows and the total,
// and fails when the total is missing or has a key, a day or others.
func spendAnswer(t *testing.T, srv *servertest.Server, query string) ([]core.SpendRow, core.SpendRow) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/spend"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/spend%s: %d %s", query, resp.StatusCode, body)
	}
	var ans struct {
		Rows  []core.SpendRow `json:"rows"`
		Total core.SpendRow   `json:"total"`
	}
	if err := json.Unmarshal(body, &ans); err != nil || ans.Rows == nil {
		t.Fatalf("GET /admin/v1/spend%s: %v, %s", query, err, body)
	}
	var raw struct {
		Total map[string]any `json:"total"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.Total == nil {
		t.Fatalf("GET /admin/v1/spend%s: no total: %v, %s", query, err, body)
	}
	for _, k := range []string{"key", "day", "others"} {
		if _, ok := raw.Total[k]; ok {
			t.Fatalf("GET /admin/v1/spend%s: the total has %s: %s", query, k, body)
		}
	}
	return ans.Rows, ans.Total
}

func spendNear(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// TestSpendEndToEnd is the API half of acceptance step 15: spend for calls through the gateway, split by
// group, operation, model, vendor and status, with the failed-attempt cost and the unpriced count.
func TestSpendEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "group", "add", "billing")
	srv.MustCLI(t, "op", "add", "billing.invoice", "--group", "billing", "--model", "small-1")
	srv.MustCLI(t, "model", "add", "free-1", "--tier", "fake-a")
	srv.MustCLI(t, "op", "add", "billing.free", "--group", "billing", "--model", "free-1")

	// A run that crosses UTC midnight puts the calls on two days: the day checks then skip.
	startDay := time.Now().UTC().Format(time.DateOnly)
	for _, op := range []string{"support.reply", "support.reply", "billing.invoice", "billing.free"} {
		if code := spendCall(t, srv, op); code != http.StatusOK {
			t.Fatalf("call on %s: status %d", op, code)
		}
	}
	// A billed empty answer: the attempt costs 0.000022 and the call fails.
	fakeA.Script(fakevendor.Reply{Body: spendEmptyAnswer})
	if code := spendCall(t, srv, "support.reply"); code < 500 {
		t.Fatalf("call with an empty answer: status %d, want 500 or more", code)
	}
	now := time.Now().UTC()
	today := now.Format(time.DateOnly)

	// By group, the default.
	g := spendGet(t, srv, "")
	if len(g) != 2 || g[0].Key != "billing" || g[0].Calls != 2 || !spendNear(g[0].CostUSD, 0.000022) || g[0].WastedCostUSD != 0 ||
		g[0].UnpricedCalls != 1 || g[0].Errors != 0 || g[0].Day != "" || g[0].Others {
		t.Fatalf("by group, billing: %+v", g)
	}
	if s := g[1]; s.Key != "support" || s.Calls != 3 || !spendNear(s.CostUSD, 0.000066) || !spendNear(s.WastedCostUSD, 0.000022) ||
		s.UnpricedCalls != 0 || s.Errors < 1 || s.InputTokens < 36 || s.OutputTokens < 15 {
		t.Fatalf("by group, support: %+v", s)
	}

	// By operation, model, vendor and status.
	if o := spendGet(t, srv, "?by=operation"); len(o) != 3 || o[0].Key != "billing.free" || o[1].Key != "billing.invoice" || o[2].Key != "support.reply" {
		t.Fatalf("by operation: %+v", o)
	}
	m := spendGet(t, srv, "?by=model")
	if len(m) != 2 || m[0].Key != "free-1" || m[0].Calls != 1 || m[0].CostUSD != 0 || m[0].UnpricedCalls != 1 ||
		m[1].Key != "small-1" || m[1].Calls != 4 || !spendNear(m[1].CostUSD, 0.000088) || m[1].UnpricedCalls != 0 {
		t.Fatalf("by model: %+v", m)
	}
	v := spendGet(t, srv, "?by=vendor")
	if len(v) < 1 || len(v) > 2 || v[0].Key != "fake-a" || v[0].Calls != 5 || !spendNear(v[0].CostUSD, 0.000088) ||
		len(v) == 2 && v[1].Key != "fake-b" {
		t.Fatalf("by vendor: %+v", v)
	}
	// The total is the same whatever the grouping.
	for _, by := range []string{"group", "vendor", "status", "tier"} {
		if _, total := spendAnswer(t, srv, "?by="+by); total.Calls != 5 || !spendNear(total.CostUSD, 0.000088) ||
			!spendNear(total.WastedCostUSD, 0.000022) || total.UnpricedCalls != 1 || total.Errors < 1 {
			t.Fatalf("by %s, total: %+v", by, total)
		}
	}
	st := spendGet(t, srv, "?by=status")
	if len(st) != 2 || st[0].Key != "error" || st[0].Calls != 1 || !spendNear(st[0].WastedCostUSD, 0.000022) ||
		st[1].Key != "ok" || st[1].Calls != 4 || !spendNear(st[1].CostUSD, 0.000066) || st[1].WastedCostUSD != 0 {
		t.Fatalf("by status: %+v", st)
	}

	// By day, by group per day, and the CLI's --since today.
	t.Run("day", func(t *testing.T) {
		if startDay != today {
			t.Skipf("the calls started on %s and ended on %s (UTC): they fall on two days", startDay, today)
		}
		if d := spendGet(t, srv, "?by=day"); len(d) != 1 || d[0].Key != today || d[0].Calls != 5 || !spendNear(d[0].CostUSD, 0.000088) {
			t.Fatalf("by day: %+v (today %s)", d, today)
		}
		if gd := spendGet(t, srv, "?by=group&interval=day"); len(gd) != 2 || gd[0].Day != today || gd[1].Day != today ||
			gd[0].Key != "billing" || gd[1].Key != "support" {
			t.Fatalf("by group per day: %+v", gd)
		}
		var ans struct {
			Rows []core.SpendRow `json:"rows"`
		}
		out := srv.MustCLI(t, "spend", "--since", today, "--json")
		if err := json.Unmarshal([]byte(out), &ans); err != nil || len(ans.Rows) != 2 || ans.Rows[0].Key != "billing" || ans.Rows[1].Key != "support" {
			t.Fatalf("bobr spend --since %s --json: %v\n%s", today, err, out)
		}
	})

	// Limit: support.reply costs the most; the two billing operations fall into the others row.
	l := spendGet(t, srv, "?by=operation&limit=1")
	if len(l) != 2 || l[0].Key != "support.reply" || !spendNear(l[0].CostUSD, 0.000066) || l[0].Others ||
		!l[1].Others || l[1].Key != "" || l[1].Calls != 2 || !spendNear(l[1].CostUSD, 0.000022) || l[1].UnpricedCalls != 1 {
		t.Fatalf("limit 1: %+v", l)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/spend?by=operation&limit=1", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"others":true`) {
		t.Fatalf("limit 1 body: %d %s", resp.StatusCode, body)
	}

	// A range with no calls is an empty list and a total of zeros.
	tomorrow := now.AddDate(0, 0, 1)
	yesterday := now.AddDate(0, 0, -1)
	for _, q := range []string{"?since=" + url.QueryEscape(tomorrow.Format(time.RFC3339)), "?until=" + url.QueryEscape(yesterday.Format(time.RFC3339))} {
		if rows, total := spendAnswer(t, srv, q); len(rows) != 0 || total != (core.SpendRow{}) {
			t.Fatalf("GET /admin/v1/spend%s: %+v, total %+v", q, rows, total)
		}
	}

	// Bad parameters are 400 invalid, the message naming the parameter.
	midnight := now.Truncate(24 * time.Hour)
	for q, param := range map[string]string{
		"?by=key":              "by",
		"?interval=week":       "interval",
		"?by=day&interval=day": "interval",
		"?since=yesterday":     "since",
		"?until=2026-10-01":    "until",
		"?limit=0":             "limit",
		"?limit=ten":           "limit",
		"?limit=1001":          "limit",
		"?group=%ff":           "group",
		"?operation=%00":       "operation",
		"?trusted=x":           "trusted",
		"?trusted=1":           "trusted",
		"?since=" + url.QueryEscape(midnight.Format(time.RFC3339)) + "&until=" + url.QueryEscape(midnight.AddDate(0, 0, -1).Format(time.RFC3339)): "until",
		"?since=" + url.QueryEscape(midnight.Format(time.RFC3339)) + "&until=" + url.QueryEscape(midnight.Format(time.RFC3339)):                   "until",
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/spend"+q, "")
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if resp.StatusCode != http.StatusBadRequest || e.Error.Code != "invalid" || !strings.HasPrefix(e.Error.Message, param+" ") &&
			!strings.HasPrefix(e.Error.Message, param+"=") {
			t.Errorf("GET /admin/v1/spend%s: %d %s, want 400 invalid naming %s", q, resp.StatusCode, body, param)
		}
	}

	// The CLI: a table with a TOTAL line, the others row, --json, an empty period and a bad date.
	out := srv.MustCLI(t, "spend", "--by", "operation")
	if !strings.Contains(out, "billing.invoice") || !strings.Contains(out, "support.reply") || !strings.Contains(out, "TOTAL") {
		t.Fatalf("bobr spend --by operation:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "TOTAL") && !strings.Contains(line, "0.000088") {
			t.Fatalf("TOTAL line %q has no 0.000088:\n%s", line, out)
		}
	}
	if out := srv.MustCLI(t, "spend", "--by", "operation", "--limit", "1"); !strings.Contains(out, "(others)") {
		t.Fatalf("bobr spend --limit 1:\n%s", out)
	}
	if out := srv.MustCLI(t, "spend", "--since", tomorrow.Format(time.DateOnly)); !strings.Contains(out, "no calls in this period") {
		t.Fatalf("bobr spend --since tomorrow:\n%s", out)
	}
	if _, stderr, code := srv.CLI(t, "spend", "--since", "soon"); code != 2 || !strings.Contains(stderr, "--since") {
		t.Fatalf("bobr spend --since soon: exit %d, %s", code, stderr)
	}
}

// TestSpendTotalCountsACallOnce: a call that fell back from fake-a to fake-b is one call on each vendor's
// row, and one call in the total, in the API and on the CLI's TOTAL line.
func TestSpendTotalCountsACallOnce(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	fakeA.Script(fakevendor.Reply{Status: 429})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("call: %d, fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderFellBack), body)
	}

	v, total := spendAnswer(t, srv, "?by=vendor")
	if len(v) != 2 || v[0].Key != "fake-a" || v[0].Calls != 1 || v[1].Key != "fake-b" || v[1].Calls != 1 {
		t.Fatalf("by vendor: %+v", v)
	}
	if total.Calls != 1 || !spendNear(total.CostUSD, v[0].CostUSD+v[1].CostUSD) || total.Errors != 1 {
		t.Fatalf("by vendor, total: %+v", total)
	}
	if _, total := spendAnswer(t, srv, "?by=group"); total.Calls != 1 {
		t.Fatalf("by group, total: %+v", total)
	}

	out := srv.MustCLI(t, "spend", "--by", "vendor")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if f := strings.Fields(lines[len(lines)-1]); len(f) < 2 || f[0] != "TOTAL" || f[1] != "1" {
		t.Fatalf("bobr spend --by vendor: the TOTAL line counts %v calls, want 1:\n%s", f, out)
	}
}

// TestSpendByVariantEndToEnd: calls on an operation with no variants sum under the variant default, with
// the same calls and cost as the operation's own row, through the route and the CLI.
func TestSpendByVariantEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for range 2 {
		if code := spendCall(t, srv, "support.reply"); code != http.StatusOK {
			t.Fatalf("call on support.reply: status %d", code)
		}
	}

	op := spendGet(t, srv, "?by=operation&operation=support.reply")
	if len(op) != 1 || op[0].Key != "support.reply" || op[0].Calls != 2 {
		t.Fatalf("by operation: %+v", op)
	}
	v, total := spendAnswer(t, srv, "?by=variant&operation=support.reply")
	if len(v) != 1 || v[0].Key != "default" || v[0].Calls != op[0].Calls || !spendNear(v[0].CostUSD, op[0].CostUSD) ||
		v[0].InputTokens != op[0].InputTokens || total.Calls != 2 || !spendNear(total.CostUSD, op[0].CostUSD) {
		t.Fatalf("by variant: %+v, total %+v, want one row default like %+v", v, total, op[0])
	}

	var ans struct {
		Rows []core.SpendRow `json:"rows"`
	}
	out := srv.MustCLI(t, "spend", "--by", "variant", "--op", "support.reply", "--json")
	if err := json.Unmarshal([]byte(out), &ans); err != nil || len(ans.Rows) != 1 || ans.Rows[0].Key != "default" || ans.Rows[0].Calls != 2 {
		t.Fatalf("bobr spend --by variant --op support.reply --json: %v\n%s", err, out)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/spend?by=nope", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"by must be group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller")
}
