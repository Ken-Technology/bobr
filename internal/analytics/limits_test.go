// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestLimits crosses each limit: the range (400 days, 31 with interval hour), two by, limit 50, and four queries at
// once per key.
func TestLimits(t *testing.T) {
	until := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	days := func(n int) time.Time { return until.Add(-time.Duration(n) * 24 * time.Hour) }
	calls := []string{"calls"}
	for _, c := range []struct {
		name string
		q    core.QuerySpec
		msg  string // "" passes
	}{
		{"400 days", core.QuerySpec{Measures: calls, Since: days(400), Until: until}, ""},
		{"401 days", core.QuerySpec{Measures: calls, Since: days(401), Until: until},
			"a query covers at most 400 days (31 with interval hour); this one covers 401 days"},
		{"400 days and a second", core.QuerySpec{Measures: calls, Since: days(400).Add(-time.Second), Until: until},
			"a query covers at most 400 days (31 with interval hour); this one covers 401 days"},
		{"400 days by day", core.QuerySpec{Measures: calls, Since: days(400), Until: until, Interval: "day"}, ""},
		{"31 days by hour", core.QuerySpec{Measures: calls, Since: days(31), Until: until, Interval: "hour"}, ""},
		{"32 days by hour", core.QuerySpec{Measures: calls, Since: days(32), Until: until, Interval: "hour"},
			"a query covers at most 400 days (31 with interval hour); this one covers 32 days"},
		{"two by", core.QuerySpec{Measures: calls, Since: days(1), Until: until, By: []string{"vendor", "model"}}, ""},
		{"three by", core.QuerySpec{Measures: calls, Since: days(1), Until: until, By: []string{"vendor", "model", "tier"}},
			"by takes at most two dimensions"},
		{"limit 50", core.QuerySpec{Measures: calls, Since: days(1), Until: until, Limit: 50}, ""},
		{"limit 0", core.QuerySpec{Measures: calls, Since: days(1), Until: until}, ""},
		{"limit 51", core.QuerySpec{Measures: calls, Since: days(1), Until: until, Limit: 51}, "limit must be from 1 to 50, got 51"},
		{"limit -1", core.QuerySpec{Measures: calls, Since: days(1), Until: until, Limit: -1}, "limit must be from 1 to 50, got -1"},
	} {
		err := checkLimits(c.q)
		if c.msg == "" {
			if err != nil {
				t.Errorf("%s: %v, want it to pass", c.name, err)
			}
		} else if !errors.Is(err, core.ErrInvalid) || err.Error() != c.msg {
			t.Errorf("%s: %v, want ErrInvalid %q", c.name, err, c.msg)
		}
		// Run refuses the same queries before it runs any statement.
		f := &fakeRunner{totals: []any{0.0}}
		_, err = Run(context.Background(), "demo", c.q, until, f.run)
		if c.msg != "" && (err == nil || err.Error() != c.msg || len(f.sql) != 0) {
			t.Errorf("%s: Run answered %v after %d statements, want %q before any", c.name, err, len(f.sql), c.msg)
		}
	}

	if MaxRangeDays != 400 || MaxRangeDaysHourly != 31 || MaxBy != 2 || MaxLimit != 50 || StatementTimeout != 15*time.Second ||
		MaxConcurrent != 4 {
		t.Fatal("a limit moved from the spec's number")
	}

	g := NewGate(MaxConcurrent)
	var leaves []func()
	for i := range 4 {
		leave, ok := g.Enter("demo")
		if !ok {
			t.Fatalf("slot %d refused", i+1)
		}
		leaves = append(leaves, leave)
	}
	if _, ok := g.Enter("demo"); ok {
		t.Fatal("a fifth query for one project got in")
	}
	other, ok := g.Enter("other")
	if !ok {
		t.Fatal("another project was refused")
	}
	other()
	leaves[0]()
	leaves[0]() // a second leave gives back nothing more
	if _, ok := g.Enter("demo"); !ok {
		t.Fatal("no slot after a leave")
	}
	if _, ok := g.Enter("demo"); ok {
		t.Fatal("a double leave gave back two slots")
	}
}
