// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// countSpec decodes a budget spec from JSON, for the count tests.
func countSpec(t *testing.T, js string) BudgetSpec {
	t.Helper()
	var s BudgetSpec
	if err := json.Unmarshal([]byte(js), &s); err != nil {
		t.Fatalf("spec %s: %v", js, err)
	}
	return s
}

func TestCountHash(t *testing.T) {
	base := countSpec(t, `{"limit":5}`)
	if a, b := base.Defaults().CountHash(), countSpec(t, `{"metric":"usd","window":"month","timezone":"UTC","limit":5}`).CountHash(); a != b {
		t.Errorf("{} with defaults hashes %s, the defaults written out %s", a, b)
	}
	if base.CountHash() != base.Defaults().CountHash() {
		t.Error("the hash changes when the defaults are filled")
	}
	if a, b := countSpec(t, `{"match":{"vendor":["a","b"]},"limit":1}`).CountHash(), countSpec(t, `{"match":{"vendor":["b","a"]},"limit":1}`).CountHash(); a != b {
		t.Errorf("match.vendor [a,b] hashes %s, [b,a] %s", a, b)
	}
	h := base.CountHash()
	for _, js := range []string{
		`{"limit":9}`, `{"limit":5,"alert_at":[0.5,0.9]}`, `{"limit":5,"hard":true}`, `{"limit":5,"mode":"observe"}`,
		`{"limit":5,"fail":"closed","note":"x","notify":["ops"]}`,
	} {
		if got := countSpec(t, js).CountHash(); got != h {
			t.Errorf("%s changed the hash", js)
		}
	}
	for _, js := range []string{
		`{"limit":5,"match":{"vendor":["a"]}}`, `{"limit":5,"exclude":{"vendor":["a"]}}`, `{"limit":5,"split_by":["tenant"]}`,
		`{"limit":5,"window":"day"}`, `{"limit":5,"timezone":"America/New_York"}`, `{"limit":5,"metric":"calls"}`,
		`{"limit":5,"window":"total","starts_at":"2026-01-01T00:00:00Z"}`,
	} {
		if got := countSpec(t, js).CountHash(); got == h {
			t.Errorf("%s kept the hash", js)
		}
	}
	if a, b := countSpec(t, `{"limit":1,"split_by":["vendor","tenant"]}`).CountHash(), countSpec(t, `{"limit":1,"split_by":["tenant","vendor"]}`).CountHash(); a != b {
		t.Error("split_by order changed the hash")
	}
	if len(h) != 64 {
		t.Errorf("hash %q, want 64 hex characters", h)
	}

	// exempt: a spec with none keeps its hash (the one written before the field, pinned here); an entry
	// changes it; entries and their models hash the same in any order.
	if want := "1330048569c72034d3e506444b77f18771fdcee32a23fb625c7aec01f77dff9b"; h != want {
		t.Errorf("{limit 5} hashes %s, want %s as before exempt", h, want)
	}
	// The counting rule's version: calls hashes callsRule, so a calls budget counted under the rule before
	// it (the hash pinned here) recounts once; tokens and usd, whose rules never changed, keep theirs.
	if got, want := countSpec(t, `{"limit":5,"metric":"tokens"}`).CountHash(), "095fa6d851454b929efe91907656d86cb8e2acc27ee6a07de43dabe3a022b133"; got != want {
		t.Errorf("{limit 5, tokens} hashes %s, want %s as before the rule's version", got, want)
	}
	if got := countSpec(t, `{"limit":5,"metric":"calls"}`).CountHash(); got == "4f6d98143fe5fd2fff3fa9d837a0dcb3557b258bdd84efaf0567fb900965c8f8" {
		t.Errorf("{limit 5, calls} hashes %s, as before callsRule: its counters would never recount", got)
	}
	if got := countSpec(t, `{"limit":5,"exempt":[]}`).CountHash(); got != h {
		t.Error("an empty exempt changed the hash")
	}
	one := countSpec(t, `{"limit":5,"exempt":[{"models":["m1"],"until":"2026-12-21T00:00:00Z"}]}`).CountHash()
	if one == h {
		t.Error("an exempt entry kept the hash")
	}
	if got := countSpec(t, `{"limit":9,"exempt":[{"models":["m1"],"until":"2026-12-21T01:00:00+01:00"}]}`).CountHash(); got != one {
		t.Error("the same until in another zone, or another limit, changed the hash")
	}
	if got := countSpec(t, `{"limit":5,"exempt":[{"models":["m1"],"until":"2026-12-22T00:00:00Z"}]}`).CountHash(); got == one {
		t.Error("another until kept the hash")
	}
	ab := countSpec(t, `{"limit":5,"exempt":[{"models":["m1","m2"],"until":"2026-12-21T00:00:00Z"},{"models":["m3"],"until":"2026-11-30T00:00:00Z"}]}`)
	ba := countSpec(t, `{"limit":5,"exempt":[{"models":["m3"],"until":"2026-11-30T00:00:00Z"},{"models":["m2","m1"],"until":"2026-12-21T00:00:00Z"}]}`)
	if ab.CountHash() != ba.CountHash() {
		t.Error("two entries in another order, or an entry's models in another order, changed the hash")
	}
}

func TestWindow(t *testing.T) {
	utc := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v.UTC()
	}
	for _, c := range []struct {
		spec, at, start, end string
	}{
		// UTC: a Wednesday in March.
		{`{"window":"day"}`, "2026-03-11T15:04:05Z", "2026-03-11T00:00:00Z", "2026-03-12T00:00:00Z"},
		{`{"window":"week"}`, "2026-03-11T15:04:05Z", "2026-03-09T00:00:00Z", "2026-03-16T00:00:00Z"},
		{`{"window":"week"}`, "2026-03-15T23:59:59Z", "2026-03-09T00:00:00Z", "2026-03-16T00:00:00Z"}, // Sunday
		{`{"window":"week"}`, "2026-03-16T00:00:00Z", "2026-03-16T00:00:00Z", "2026-03-23T00:00:00Z"}, // Monday
		{`{}`, "2026-03-11T15:04:05Z", "2026-03-01T00:00:00Z", "2026-04-01T00:00:00Z"},
		{`{"window":"month"}`, "2026-12-31T23:00:00Z", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z"},
		// New York springs forward on Sunday 2026-03-08: EST (-5) before, EDT (-4) after.
		{`{"window":"day","timezone":"America/New_York"}`, "2026-03-08T12:00:00Z", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"},
		{`{"window":"day","timezone":"America/New_York"}`, "2026-03-09T03:30:00Z", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"},
		{`{"window":"week","timezone":"America/New_York"}`, "2026-03-08T12:00:00Z", "2026-03-02T05:00:00Z", "2026-03-09T04:00:00Z"},
		{`{"window":"month","timezone":"America/New_York"}`, "2026-03-20T00:00:00Z", "2026-03-01T05:00:00Z", "2026-04-01T04:00:00Z"},
		// 02:00 UTC on 1 April is still 31 March in New York.
		{`{"window":"month","timezone":"America/New_York"}`, "2026-04-01T02:00:00Z", "2026-03-01T05:00:00Z", "2026-04-01T04:00:00Z"},
	} {
		s := countSpec(t, c.spec)
		start, end := s.WindowAt(utc(c.at))
		if !start.Equal(utc(c.start)) || !end.Equal(utc(c.end)) {
			t.Errorf("%s at %s: window %s to %s, want %s to %s", c.spec, c.at, start, end, c.start, c.end)
		}
		if start.Location() != time.UTC || end.Location() != time.UTC {
			t.Errorf("%s: window not in UTC", c.spec)
		}
		if d2, e2 := s.Defaults().WindowAt(utc(c.at)); !d2.Equal(start) || !e2.Equal(end) {
			t.Errorf("%s: the defaults change the window", c.spec)
		}
		if !s.InWindow(utc(c.at)) {
			t.Errorf("%s: %s is not in its own window", c.spec, c.at)
		}
	}

	total := countSpec(t, `{"window":"total","starts_at":"2026-02-01T10:00:00+02:00"}`)
	start, end := total.WindowAt(utc("2026-05-01T00:00:00Z"))
	if !start.Equal(utc("2026-02-01T08:00:00Z")) || !end.IsZero() || start.Location() != time.UTC {
		t.Errorf("total window %s to %s, want starts_at and no end", start, end)
	}
	if total.InWindow(utc("2026-02-01T07:59:59Z")) {
		t.Error("InWindow is true before starts_at")
	}
	if !total.InWindow(utc("2026-02-01T08:00:00Z")) || !total.InWindow(utc("2030-01-01T00:00:00Z")) {
		t.Error("InWindow is false at or after starts_at")
	}
}

func TestMatchesRow(t *testing.T) {
	row := CallRow{Vendor: "fake-a", Model: "small-1", Group: "support", Operation: "support.reply", Tenant: "t1", Trusted: true}
	all := countSpec(t, `{"limit":1}`)
	if !all.MatchesRow(row) {
		t.Error("an empty scope does not match a trusted operator row")
	}
	untrusted := row
	untrusted.Trusted = false
	if all.MatchesRow(untrusted) {
		t.Error("an untrusted row counts")
	}
	op := row
	op.Payer = PayerOperator
	if !all.MatchesRow(op) {
		t.Error("an operator row does not count with no payer in match")
	}
	tenant := row
	tenant.Payer = PayerTenant
	if all.MatchesRow(tenant) {
		t.Error("a tenant-paid row counts with no payer in match")
	}
	if !countSpec(t, `{"match":{"payer":["tenant"]},"limit":1}`).MatchesRow(tenant) {
		t.Error("a tenant-paid row does not count with match.payer [tenant]")
	}
	if countSpec(t, `{"match":{"payer":["tenant"]},"limit":1}`).MatchesRow(row) {
		t.Error("an operator row counts with match.payer [tenant]")
	}
	if !countSpec(t, `{"match":{"vendor":["fake-a","fake-b"],"operation":["support.reply"]},"limit":1}`).MatchesRow(row) {
		t.Error("a row in match does not count")
	}
	if countSpec(t, `{"match":{"vendor":["fake-b"]},"limit":1}`).MatchesRow(row) {
		t.Error("a row out of match counts")
	}
	if countSpec(t, `{"match":{"vendor":["fake-a"]},"exclude":{"tenant":["t1"]},"limit":1}`).MatchesRow(row) {
		t.Error("exclude does not win over match")
	}
	if !countSpec(t, `{"match":{"vendor":["fake-a"]},"exclude":{"tenant":["t2"]},"limit":1}`).MatchesRow(row) {
		t.Error("an exclude that does not select the row drops it")
	}
	if countSpec(t, `{"exclude":{"vendor":["fake-a"],"tenant":["t1"]},"limit":1}`).MatchesRow(row) != false {
		t.Error("an exclude whose every field selects the row keeps it")
	}
	if !countSpec(t, `{"exclude":{"vendor":["fake-a"],"tenant":["t2"]},"limit":1}`).MatchesRow(row) {
		t.Error("an exclude with one field that does not select the row drops it: fields are AND")
	}
	// An exempt model: a row that starts before the entry's until does not count, one at or after it does.
	until := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	ex := countSpec(t, `{"limit":1,"exempt":[{"models":["other-1"],"until":"2099-01-01T00:00:00Z"},{"models":["small-1"],"until":"2026-12-21T00:00:00Z"}]}`)
	before, after, at := row, row, row
	before.StartedAt, after.StartedAt, at.StartedAt = until.Add(-time.Second), until.Add(time.Second), until
	if ex.MatchesRow(before) || !ex.MatchesRow(after) || !ex.MatchesRow(at) {
		t.Error("an exempt row counts before until, or does not count from until on")
	}
	if !ex.ExemptAt("small-1", until.Add(-time.Second)) || ex.ExemptAt("small-1", until) || ex.ExemptAt("small-2", until.Add(-time.Second)) {
		t.Error("ExemptAt does not follow the entries")
	}
	if !countSpec(t, `{"limit":1}`).MatchesRow(before) {
		t.Error("a budget with no exempt leaves a row out")
	}
	// MatchesCall: the same rules with the call's fields.
	c := CallScope{Project: "demo", Group: "support", Operation: "support.reply", Model: "small-1", Tenant: "t1"}
	if !countSpec(t, `{"match":{"vendor":["fake-a"]},"limit":1}`).MatchesCall(c, "fake-a", "") ||
		countSpec(t, `{"match":{"vendor":["fake-a"]},"limit":1}`).MatchesCall(c, "fake-b", PayerOperator) ||
		all.MatchesCall(c, "fake-a", PayerTenant) {
		t.Error("MatchesCall does not follow MatchesRow's rules")
	}
}

func TestBucketOf(t *testing.T) {
	s := countSpec(t, `{"split_by":["vendor","tenant"],"limit":1}`)
	c := CallScope{Operation: "support.reply", Model: "small-1", Tenant: "t1"}
	if b, ok := s.BucketOf(c, "fake-a"); !ok || b != "tenant=t1,vendor=fake-a" {
		t.Errorf("bucket %q %v, want tenant=t1,vendor=fake-a", b, ok)
	}
	if b, ok := s.BucketOfRow(CallRow{Vendor: "fake-a", Tenant: "t1"}); !ok || b != "tenant=t1,vendor=fake-a" {
		t.Errorf("row bucket %q %v", b, ok)
	}
	c.Tenant = ""
	if b, ok := s.BucketOf(c, "fake-a"); !ok || b != "tenant=,vendor=fake-a" {
		t.Errorf("no tenant: bucket %q %v, want tenant=,vendor=fake-a", b, ok)
	}
	c.Tenant = strings.Repeat("x", 129)
	if b, ok := s.BucketOf(c, "fake-a"); ok {
		t.Errorf("a 129-character tenant gave bucket %q", b)
	}
	if b, ok := countSpec(t, `{"limit":1}`).BucketOf(c, "fake-a"); !ok || b != "" {
		t.Errorf("no split_by: bucket %q %v, want \"\"", b, ok)
	}
	if b, ok := countSpec(t, `{"split_by":["model","group","operation"],"limit":1}`).BucketOf(CallScope{Group: "g", Operation: "o", Model: "m"}, "v"); !ok || b != "group=g,model=m,operation=o" {
		t.Errorf("bucket %q %v, want BudgetDims order", b, ok)
	}
}

func TestLimitFor(t *testing.T) {
	s := countSpec(t, `{"split_by":["tenant"],"limit":100,"bucket_limits":{"t-big":2000}}`)
	if got := s.LimitFor("tenant=t-big"); got != 2000 {
		t.Errorf("tenant=t-big limit %g, want 2000", got)
	}
	if got := s.LimitFor("tenant=t-small"); got != 100 {
		t.Errorf("tenant=t-small limit %g, want 100", got)
	}
	if got := countSpec(t, `{"limit":7}`).LimitFor(""); got != 7 {
		t.Errorf("unsplit limit %g, want 7", got)
	}
}

func TestRowAmount(t *testing.T) {
	row := CallRow{Vendor: "fake-a", Status: "ok", CostUSD: 1.25, Usage: Usage{InputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 4,
		CacheWriteLongTokens: 8, ReasoningTokens: 16, OutputTokens: 32}}
	if got := countSpec(t, `{"limit":1}`).RowAmount(row); got != 1.25 {
		t.Errorf("usd adds %g, want 1.25", got)
	}
	if got := countSpec(t, `{"metric":"tokens","limit":1}`).RowAmount(row); got != 63 {
		t.Errorf("tokens adds %g, want 63", got)
	}
	calls := countSpec(t, `{"metric":"calls","limit":1}`)
	for _, c := range []struct {
		status string
		kind   ErrorKind
		want   float64
	}{
		{"ok", "", 1}, {"error", ErrServer, 1}, {"error", ErrBudget, 0}, {"error", ErrLimited, 0},
		{"error", ErrCircuitOpen, 0}, {"error", ErrPrivacy, 0}, {"refused", "", 0},
	} {
		r := row
		r.Status, r.ErrorKind = c.status, c.kind
		if got := calls.RowAmount(r); got != c.want {
			t.Errorf("calls: status %s kind %s adds %g, want %g", c.status, c.kind, got, c.want)
		}
	}

	// A response-cache hit reached no vendor: its row, as the gateway writes it, names none, and adds 0 to
	// calls whether the replay finished or the caller went away during it.
	hit := CallRow{Status: "ok", CacheStatus: CacheHit, CacheHitOf: "c1", Usage: row.Usage}
	canceled := hit
	canceled.Status, canceled.ErrorKind = "error", ErrCanceled
	for name, r := range map[string]CallRow{"hit": hit, "canceled replay": canceled} {
		if got := calls.RowAmount(r); got != 0 {
			t.Errorf("calls: a cache %s adds %g, want 0", name, got)
		}
	}
}

// TestCountHashKeepsScopes pins the hash of a spec that sets match and exclude fields, as it was before the
// caller field: a new scope field must not recount any existing budget.
func TestCountHashKeepsScopes(t *testing.T) {
	s := countSpec(t, `{"limit":5,"match":{"vendor":["fake-a"],"tenant":["t-acme"]},"exclude":{"model":["small-1"]}}`)
	if got, want := s.CountHash(), "329e87dddc0739ca3d89cbccc754860add45773c3e4510b8259dabc58ca10f09"; got != want {
		t.Fatalf("hash %s, want %s", got, want)
	}
}
