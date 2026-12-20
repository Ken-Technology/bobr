// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func h8(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:])[:8] }

func TestQuotaBudgetName(t *testing.T) {
	long := strings.Repeat("a", 200)
	for _, c := range []struct{ field, value, want string }{
		{"caller", "ci-bot", "quota.caller.ci-bot"},
		{"caller", "ci_bot", "quota.caller.ci-bot." + h8("ci_bot")},
		{"caller", "ops@acme.example", "quota.caller.ops-acme-example." + h8("ops@acme.example")},
		{"caller", "@@", "quota.caller." + h8("@@")},
		{"caller", long, "quota.caller." + strings.Repeat("a", 48) + "." + h8(long)},
		{"caller", strings.Repeat("a", 47) + "-b", "quota.caller." + strings.Repeat("a", 47) + "." + h8(strings.Repeat("a", 47)+"-b")},
		{"tenant", "t-acme", "quota.tenant.t-acme"},
		{"tenant", "T-Acme", "quota.tenant.t-acme." + h8("T-Acme")},
		{"tenant", "-x-", "quota.tenant.x." + h8("-x-")},
	} {
		got := QuotaBudgetName(c.field, c.value)
		if got != c.want || !ValidName(got) {
			t.Errorf("QuotaBudgetName(%s, %q) = %q (valid %v), want %q", c.field, c.value, got, ValidName(got), c.want)
		}
	}
}

func TestQuotaShape(t *testing.T) {
	alert := 0.5
	for _, c := range []struct {
		req  QuotaRequest
		want Quota
	}{
		{QuotaRequest{LimitUSD: 50, Window: BudgetMonth, AtLimit: QuotaBlock},
			Quota{Budget: "quota.caller.ci-bot", Caller: "ci-bot", LimitUSD: 50, Window: BudgetMonth, AlertAt: 0.8, AtLimit: QuotaBlock}},
		{QuotaRequest{LimitUSD: 5, Window: BudgetDay, AtLimit: QuotaSwitch, SwitchTo: "small-1", AlertAt: &alert},
			Quota{Budget: "quota.caller.ci-bot", Caller: "ci-bot", LimitUSD: 5, Window: BudgetDay, AlertAt: 0.5, AtLimit: QuotaSwitch, SwitchTo: "small-1"}},
		{QuotaRequest{LimitUSD: 1, Window: BudgetMonth, AtLimit: QuotaAlert},
			Quota{Budget: "quota.caller.ci-bot", Caller: "ci-bot", LimitUSD: 1, Window: BudgetMonth, AlertAt: 0.8, AtLimit: QuotaAlert}},
	} {
		spec := QuotaSpec(BudgetSpec{}, "caller", "ci-bot", c.req)
		raw, _ := json.Marshal(spec)
		if _, err := DecodeSpec(KindBudget, raw); err != nil {
			t.Fatalf("%s: the quota's spec is not a valid budget: %v", raw, err)
		}
		for _, s := range []BudgetSpec{spec, spec.Defaults()} { // as stored, and as the snapshot holds it
			if got, ok := QuotaOf("quota.caller.ci-bot", s); !ok || got != c.want {
				t.Errorf("QuotaOf(%s) = %+v %v, want %+v", raw, got, ok, c.want)
			}
		}
	}
	spec := QuotaSpec(BudgetSpec{}, "tenant", "t-acme", QuotaRequest{LimitUSD: 9, Window: BudgetMonth, AtLimit: QuotaBlock})
	if q, ok := QuotaOf("quota.tenant.t-acme", spec); !ok || q.Tenant != "t-acme" || q.Caller != "" || !spec.Hard {
		t.Fatalf("tenant quota: %+v %v (%+v)", q, ok, spec)
	}
	// Budgets that are not quotas.
	base := QuotaSpec(BudgetSpec{}, "caller", "ci-bot", QuotaRequest{LimitUSD: 1, Window: BudgetMonth, AtLimit: QuotaBlock})
	for name, edit := range map[string]func(*BudgetSpec){
		"another field in match":   func(s *BudgetSpec) { s.Match.Model = []string{"small-1"} },
		"a caller and a tenant":    func(s *BudgetSpec) { s.Match.Tenant = []string{"t-acme"} },
		"two callers":              func(s *BudgetSpec) { s.Match.Caller = []string{"ci-bot", "nightly-job"} },
		"an exclude":               func(s *BudgetSpec) { s.Exclude.Tenant = []string{"t-acme"} },
		"a split":                  func(s *BudgetSpec) { s.SplitBy = []BudgetDim{BudgetDimTenant} },
		"a week":                   func(s *BudgetSpec) { s.Window = BudgetWeek },
		"tokens":                   func(s *BudgetSpec) { s.Metric = BudgetTokens },
		"soft, no switch, enforce": func(s *BudgetSpec) { s.Hard = false },
		"two alert levels":         func(s *BudgetSpec) { s.AlertAt = []float64{0.5, 0.9} },
	} {
		s := base
		s.Match.Caller = []string{"ci-bot"}
		edit(&s)
		if q, ok := QuotaOf("quota.caller.ci-bot", s); ok {
			t.Errorf("%s: read as quota %+v", name, q)
		}
	}
	if _, ok := QuotaOf("ci-bot-cap", base); ok {
		t.Error("a budget not named for its caller read as a quota")
	}
	if _, ok := QuotaOf("quota.tenant.ci-bot", base); ok {
		t.Error("a caller's budget named for a tenant read as a quota")
	}
}

func TestQuotaSpecKeepsHandFields(t *testing.T) {
	base := BudgetSpec{Match: BudgetScope{Model: []string{"small-1"}}, SplitBy: []BudgetDim{BudgetDimModel}, Limit: 3,
		Window: BudgetWeek, Timezone: "Europe/Berlin", Notify: []string{"ops-hook"}, Note: "set by hand", Fail: BudgetFailOpen,
		Hard: true, AlertAt: []float64{0.5, 0.9}, BucketLimits: map[string]float64{"small-1": 2}}
	s := QuotaSpec(base, "caller", "ci-bot", QuotaRequest{LimitUSD: 7, Window: BudgetMonth, AtLimit: QuotaAlert})
	if s.Timezone != "Europe/Berlin" || len(s.Notify) != 1 || s.Note != "set by hand" || s.Fail != BudgetFailOpen {
		t.Errorf("hand fields lost: %+v", s)
	}
	if len(s.Match.Model) != 0 || len(s.Match.Caller) != 1 || len(s.SplitBy) != 0 || s.BucketLimits != nil || s.Limit != 7 ||
		s.Window != BudgetMonth || s.Hard || s.Mode != BudgetObserve || s.AlertAt != nil {
		t.Errorf("quota fields not set: %+v", s)
	}
}

func TestQuotaRequestCheck(t *testing.T) {
	ok := QuotaRequest{Callers: []string{"ci-bot"}, LimitUSD: 1, Window: BudgetMonth, AtLimit: QuotaBlock}
	if err := ok.Check(); err != nil {
		t.Fatalf("a good request: %v", err)
	}
	zero, one, half := 0.0, 1.0, 0.5
	many := make([]string, 1001)
	for i := range many {
		many[i] = strings.Repeat("x", 1+i%100) + string(rune('a'+i%26)) + strings.Repeat("y", i/100)
	}
	for _, c := range []struct {
		edit func(*QuotaRequest)
		want string
	}{
		{func(r *QuotaRequest) { r.Callers = nil }, "name at least one caller or tenant"},
		{func(r *QuotaRequest) { r.Callers = many }, "at most 1000 callers and tenants in one write, not 1001"},
		{func(r *QuotaRequest) { r.Callers = []string{"ci-bot", "ci-bot"} }, `caller "ci-bot" is named twice`},
		{func(r *QuotaRequest) { r.Tenants = []string{"a,b"} }, `tenant "a,b" must be at most 128 printable characters with no comma`},
		{func(r *QuotaRequest) { r.Callers = []string{""} }, "a caller name must not be empty"},
		{func(r *QuotaRequest) { r.LimitUSD = 0 }, "limit_usd must be a number above 0"},
		{func(r *QuotaRequest) { r.Window = BudgetWeek }, `window must be day or month, not "week"`},
		{func(r *QuotaRequest) { r.AlertAt = &zero }, "alert_at must be above 0 and below 1"},
		{func(r *QuotaRequest) { r.AlertAt = &one }, "alert_at must be above 0 and below 1"},
		{func(r *QuotaRequest) { r.AtLimit = "stop" }, `at_limit must be block, switch or alert, not "stop"`},
		{func(r *QuotaRequest) { r.AtLimit = QuotaSwitch }, "switch_to is required when at_limit is switch"},
		{func(r *QuotaRequest) { r.SwitchTo = "small-1" }, "switch_to goes only with at_limit switch"},
	} {
		r := ok
		r.AlertAt = &half
		c.edit(&r)
		err := r.Check()
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("want %q, got %v", c.want, err)
		}
	}
	if got := QuotaTitle(3, 0); got != "Set quota for 3 callers" {
		t.Errorf("QuotaTitle(3, 0) = %q", got)
	}
	if got := QuotaTitle(1, 0); got != "Set quota for 1 caller" {
		t.Errorf("QuotaTitle(1, 0) = %q", got)
	}
	if got := QuotaTitle(1, 2); got != "Set quota for 1 caller and 2 tenants" {
		t.Errorf("QuotaTitle(1, 2) = %q", got)
	}
	if got := QuotaTitle(0, 1); got != "Set quota for 1 tenant" {
		t.Errorf("QuotaTitle(0, 1) = %q", got)
	}
}

// TestQuotaSpecKeepsTheDefaultAlert: a quota set again with the alert it reads already (0.8, the alert of a budget that
// names none) writes the same spec, so the write changes nothing; any other alert, or a budget that names one, is written.
func TestQuotaSpecKeepsTheDefaultAlert(t *testing.T) {
	eight, half := 0.8, 0.5
	r := QuotaRequest{LimitUSD: 5, Window: BudgetMonth, AtLimit: QuotaBlock}
	base := QuotaSpec(BudgetSpec{}, "caller", "ci-bot", r)
	r.AlertAt = &eight
	if got := QuotaSpec(base, "caller", "ci-bot", r); got.AlertAt != nil {
		t.Errorf("alert_at %v, want none: 0.8 is what the budget reads already", got.AlertAt)
	}
	r.AlertAt = &half
	if got := QuotaSpec(base, "caller", "ci-bot", r); !slices.Equal(got.AlertAt, []float64{0.5}) {
		t.Errorf("alert_at %v, want [0.5]", got.AlertAt)
	}
	named := base
	named.AlertAt = []float64{0.5}
	r.AlertAt = &eight
	if got := QuotaSpec(named, "caller", "ci-bot", r); !slices.Equal(got.AlertAt, []float64{0.8}) {
		t.Errorf("alert_at %v, want [0.8]", got.AlertAt)
	}
}
