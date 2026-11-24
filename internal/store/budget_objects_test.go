// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestLoadSnapshotBudgets checks that the snapshot holds each live budget with its defaults filled, and no deleted one.
func TestLoadSnapshotBudgets(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for _, in := range []core.PutObject{
		{Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{}`)},
		{Kind: core.KindBudget, Name: "support-monthly", Spec: json.RawMessage(`{"match":{"group":["support"]},"limit":300,"hard":true}`)},
		{Kind: core.KindBudget, Name: "gone", Spec: json.RawMessage(`{"limit":5}`)},
		{Kind: core.KindBudget, Name: "gone", Delete: true},
	} {
		in.Project, in.Reason, in.Actor, in.ActorKind = "demo", "test", "admin", "key"
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", in.Kind, in.Name, err)
		}
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]core.BudgetSpec{"support-monthly": {Match: core.BudgetScope{Group: []string{"support"}}, Limit: 300, Hard: true,
		Metric: core.BudgetUSD, Window: core.BudgetMonth, Timezone: "UTC", Mode: core.BudgetEnforce, AlertAt: []float64{0.8},
		Fail: core.BudgetFailClosed}}
	if !reflect.DeepEqual(snap.Budgets, want) {
		t.Errorf("snapshot budgets:\n got  %+v\n want %+v", snap.Budgets, want)
	}

	empty := testdb.Store(t)
	newProject(t, empty, "demo")
	if snap, err := empty.LoadSnapshot(ctx, "demo"); err != nil || snap.Budgets == nil || len(snap.Budgets) != 0 {
		t.Errorf("a project with no budgets: %v %v, want an empty map", snap.Budgets, err)
	}
}
