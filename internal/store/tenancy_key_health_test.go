// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// keyRow is one ledger row of an attempt on tenant key id, at at, with status and error kind.
func keyRow(project, id string, at time.Time, status string, kind core.ErrorKind) core.CallRow {
	r := spendRow(project, core.NewID(), 1, at, "support.reply", "support", "fake-k", status, 0, core.Usage{})
	r.TenantKeyID, r.Payer, r.ErrorKind = id, core.PayerTenant, kind
	return r
}

func TestTenantKeyHealth(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	since := now.AddDate(0, 0, -30)
	rows := []core.CallRow{
		keyRow("health-p1", "tk_1", now.Add(-2*time.Hour), "ok", ""),
		keyRow("health-p1", "tk_1", now.Add(-time.Hour), "error", core.ErrAuth),
		keyRow("health-p1", "tk_1", now.AddDate(0, 0, -40), "ok", ""),
		keyRow("health-p1", "tk_1", now.AddDate(0, 0, -35), "error", core.ErrServer),
		keyRow("health-p2", "tk_3", now.Add(-time.Hour), "ok", ""),
		// A row of the operator's key in the same project counts for no tenant key.
		spendRow("health-p1", core.NewID(), 1, now.Add(-time.Minute), "support.reply", "support", "fake-k", "error", 0, core.Usage{}),
	}
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert: %d, %v", n, err)
	}

	got, err := st.TenantKeyHealth(ctx, "health-p1", []string{"tk_1", "tk_2", "tk_3"}, since)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d entries, want 3: %+v", len(got), got)
	}
	h := got["tk_1"]
	if h.LastOKAt == nil || !h.LastOKAt.Equal(now.Add(-2*time.Hour)) || h.LastOKAt.Location() != time.UTC {
		t.Errorf("tk_1 last ok %v, want %v in UTC", h.LastOKAt, now.Add(-2*time.Hour))
	}
	if h.LastErrorAt == nil || !h.LastErrorAt.Equal(now.Add(-time.Hour)) || h.LastErrorAt.Location() != time.UTC {
		t.Errorf("tk_1 last error %v, want %v in UTC", h.LastErrorAt, now.Add(-time.Hour))
	}
	if h.LastErrorKind != core.ErrAuth || h.Calls30d != 2 {
		t.Errorf("tk_1 last error kind %q, calls %d, want auth and 2", h.LastErrorKind, h.Calls30d)
	}
	for _, id := range []string{"tk_2", "tk_3"} {
		h, ok := got[id]
		if !ok {
			t.Errorf("%s has no entry", id)
			continue
		}
		if h != (core.KeyHealth{}) {
			t.Errorf("%s: %+v, want no calls and no times", id, h)
		}
	}

	// The window starts at since: with since after both tk_1 rows of the last 30 days, it has none.
	got, err = st.TenantKeyHealth(ctx, "health-p1", []string{"tk_1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got["tk_1"] != (core.KeyHealth{}) {
		t.Errorf("tk_1 since now: %+v, want nothing", got["tk_1"])
	}
}

func TestTenantKeyHealthRefusedRowsAreNotErrors(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	rows := []core.CallRow{
		keyRow("health-p1", "tk_1", now.Add(-3*time.Hour), "error", core.ErrRateLimit),
		keyRow("health-p1", "tk_1", now.Add(-time.Hour), "refused", core.ErrPrivacy),
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.TenantKeyHealth(ctx, "health-p1", []string{"tk_1"}, now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	h := got["tk_1"]
	if h.Calls30d != 2 {
		t.Errorf("calls %d, want 2: the refused row counts", h.Calls30d)
	}
	if h.LastOKAt != nil {
		t.Errorf("last ok %v, want none: a refused row is not a success", h.LastOKAt)
	}
	if h.LastErrorAt == nil || !h.LastErrorAt.Equal(now.Add(-3*time.Hour)) || h.LastErrorKind != core.ErrRateLimit {
		t.Errorf("last error %v %q, want %v rate_limit: a refused row is not the last error", h.LastErrorAt, h.LastErrorKind, now.Add(-3*time.Hour))
	}
}

func TestTenantKeyHealthLimits(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	since := time.Now().AddDate(0, 0, -30)

	for _, ids := range [][]string{nil, {}} {
		got, err := st.TenantKeyHealth(ctx, "health-p1", ids, since)
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("ids %#v: %v, %v, want an empty map", ids, got, err)
		}
	}

	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("tk_%d", i)
	}
	if _, err := st.TenantKeyHealth(ctx, "health-p1", many, since); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("501 ids: %v, want ErrInvalid", err)
	}
	got, err := st.TenantKeyHealth(ctx, "health-p1", many[:500], since)
	if err != nil || len(got) != 500 {
		t.Errorf("500 ids: %d entries, %v, want 500", len(got), err)
	}

	if _, err := st.InsertCalls(ctx, []core.CallRow{keyRow("health-p1", "tk_1", time.Now().Add(-time.Hour), "ok", "")}); err != nil {
		t.Fatal(err)
	}
	got, err = st.TenantKeyHealth(ctx, "health-p1", []string{"tk_1", "tk_1"}, since)
	if err != nil || len(got) != 1 || got["tk_1"].Calls30d != 1 {
		t.Errorf("a duplicated id: %+v, %v, want one entry with 1 call", got, err)
	}
}
