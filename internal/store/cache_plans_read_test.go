// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// insertCachePlan inserts one cache_plans row and returns its id.
func insertCachePlan(t *testing.T, st *store.PG, project, operation, variant, plan, levers string, active bool, created time.Time, ended *time.Time) int64 {
	t.Helper()
	var id int64
	endReason := ""
	if ended != nil {
		endReason = "replaced"
	}
	err := st.Pool().QueryRow(context.Background(), `
		INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share, saving_usd_day, levers, reason,
			active, created_at, ended_at, end_reason)
		VALUES ($1, $2, $3, $4, 0.6, 1.25, $5, 'computed', $6, $7, $8, $9) RETURNING id`,
		project, operation, variant, plan, levers, active, created, ended, endReason).Scan(&id)
	if err != nil {
		t.Fatalf("insert cache plan: %v", err)
	}
	return id
}

func TestActiveCachePlans(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	got, err := st.ActiveCachePlans(ctx)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty table: %v %v, want an empty slice", got, err)
	}

	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	ended := at.Add(time.Hour)
	levers := `[{"lever":"ttl","value":"long","read_share":0.6,"usd_day":3.5},{"lever":"affinity","value":"tenant","read_share":0.4,"usd_day":4}]`
	zeta := insertCachePlan(t, st, "zeta", "support.reply", "default",
		`{"ttl":"long","breakpoints":["system","message:-1"],"affinity":"tenant","affinity_split":4}`, levers, true, at, nil)
	insertCachePlan(t, st, "alpha", "support.reply", "default", `{"affinity":"signature","affinity_split":1}`, `[]`, false, at, &ended)
	alpha := insertCachePlan(t, st, "alpha", "support.reply", "b", `{"affinity":"signature","affinity_split":1}`, `[]`, true, ended, nil)

	got, err = st.ActiveCachePlans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != alpha || got[1].ID != zeta {
		t.Fatalf("plans %+v, want %d (alpha) then %d (zeta)", got, alpha, zeta)
	}
	want := core.CachePlanRecord{
		ID: zeta, Project: "zeta", Operation: "support.reply", Variant: "default",
		Plan:              core.CachePlan{TTL: core.CacheTTLLong, Breakpoints: []string{"system", "message:-1"}, Affinity: "tenant", AffinitySplit: 4},
		ExpectedReadShare: 0.6, SavingUSDDay: 1.25,
		Levers: []core.CacheLeverResult{{Lever: "ttl", Value: "long", ReadShare: 0.6, USDDay: 3.5},
			{Lever: "affinity", Value: "tenant", ReadShare: 0.4, USDDay: 4}},
		Reason: "computed", Active: true, CreatedAt: at,
	}
	if !reflect.DeepEqual(got[1], want) {
		t.Errorf("zeta plan\n got %+v\nwant %+v", got[1], want)
	}
	if a := got[0]; a.Project != "alpha" || a.Variant != "b" || a.Plan.Affinity != "signature" || a.Plan.AffinitySplit != 1 ||
		a.Levers == nil || len(a.Levers) != 0 || !a.CreatedAt.Equal(ended) {
		t.Errorf("alpha plan %+v", a)
	}
}

func TestActiveCachePlansSkipsBadRows(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	insertCachePlan(t, st, "demo", "support.reply", "a", `{"affinity_split":"four"}`, `[]`, true, at, nil)
	if got, err := st.ActiveCachePlans(ctx); err == nil {
		t.Fatalf("only a bad row: %+v, want an error", got)
	}
	good := insertCachePlan(t, st, "demo", "support.reply", "b", `{"affinity":"tenant"}`, `[]`, true, at, nil)
	insertCachePlan(t, st, "demo", "support.reply", "c", `{"affinity":"tenant"}`, `{"not":"a list"}`, true, at, nil)
	got, err := st.ActiveCachePlans(ctx)
	if err != nil || len(got) != 1 || got[0].ID != good {
		t.Errorf("one good row of three: %+v %v, want plan %d and no error", got, err, good)
	}
}
