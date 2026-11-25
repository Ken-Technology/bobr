// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// osT0 is the start of the phase the outcome sums tests read: experiment exp1 of project demo, one hour long,
// with an outcome window of 60 seconds.
var osT0 = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

// osStore is a store with the projects demo and other, which outcome rows need.
func osStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO projects (name) VALUES ('demo'), ('other')`); err != nil {
		t.Fatal(err)
	}
	return st
}

// osAt is osT0 plus d.
func osAt(d time.Duration) time.Time { return osT0.Add(d) }

// osRow is one call of unit in variant at, as the gateway writes it for exp1.
func osRow(unit, variant string, at time.Time) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.draft",
		Group: "support", Variant: variant, Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "a-small",
		Status: "ok", CostSource: core.CostPriceTable, CacheStatus: core.CacheOff, UnitKey: unit, Trusted: true,
		Source: "gateway", Experiment: "exp1"}
}

// osCall writes one call of unit in variant at, as the gateway writes it for exp1, after change edits the row.
// It returns the call id.
func osCall(t *testing.T, st *store.PG, unit, variant string, at time.Time, change ...func(r *core.CallRow)) string {
	t.Helper()
	r := osRow(unit, variant, at)
	for _, c := range change {
		c(&r)
	}
	if n, err := st.InsertCalls(context.Background(), []core.CallRow{r}); err != nil || n != 1 {
		t.Fatalf("insert call: %d, %v", n, err)
	}
	return r.CallID
}

// osSubject is who an outcome row is about: its unit_key, tenant, entity and call_id columns.
type osSubject struct{ unit, tenant, entity, call string }

// osOutcome writes one outcome row straight into ab_outcomes.
func osOutcome(t *testing.T, st *store.PG, project, name string, s osSubject, value float64, at time.Time) {
	t.Helper()
	_, err := st.Pool().Exec(context.Background(), `INSERT INTO ab_outcomes (id, project, name, unit_key, tenant, entity,
		call_id, value, occurred_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		core.NewID(), project, name, s.unit, s.tenant, s.entity, s.call, value, at)
	if err != nil {
		t.Fatalf("insert outcome: %v", err)
	}
}

// osQuery is the phase [osT0, osT0+1h) of exp1 by unit, window 60 s, read at osT0+1h.
func osQuery() core.SumsQuery {
	return core.SumsQuery{Experiment: "exp1", Unit: core.UnitUnit, Since: osT0, Until: osAt(time.Hour),
		Window: time.Minute, Now: osAt(time.Hour)}
}

// osSums reads the outcome name for q, by unit. Each unit is answered once.
func osSums(t *testing.T, st *store.PG, q core.SumsQuery, name string) map[string]core.UnitOutcome {
	t.Helper()
	rows, err := st.OutcomeSums(context.Background(), "demo", q, name)
	if err != nil {
		t.Fatal(err)
	}
	if rows == nil {
		t.Fatal("OutcomeSums answered nil, want a slice")
	}
	out := map[string]core.UnitOutcome{}
	for _, r := range rows {
		if _, ok := out[r.Unit]; ok {
			t.Fatalf("unit %s answered twice: %+v", r.Unit, rows)
		}
		out[r.Unit] = r
	}
	return out
}

// TestOutcomeSumsWindow: an outcome counts inside [first call, first call + window) only, and only of its name.
func TestOutcomeSumsWindow(t *testing.T) {
	st := osStore(t)
	osCall(t, st, "u1", "default", osAt(10*time.Second))
	osCall(t, st, "u9", "concise", osAt(15*time.Second))
	u1 := osSubject{unit: "u1"}
	osOutcome(t, st, "demo", "reply", u1, 5, osAt(9*time.Second)) // before the first call
	osOutcome(t, st, "demo", "reply", u1, 1, osAt(20*time.Second))
	osOutcome(t, st, "demo", "reply", u1, 2, osAt(69*time.Second))
	osOutcome(t, st, "demo", "reply", u1, 4, osAt(70*time.Second))                    // at the window's end
	osOutcome(t, st, "demo", "booked", u1, 8, osAt(30*time.Second))                   // another name
	osOutcome(t, st, "demo", "reply", osSubject{unit: "u9"}, 1, osAt(76*time.Second)) // u9's window ended at 75 s

	got := osSums(t, st, osQuery(), "reply")
	if len(got) != 2 {
		t.Fatalf("units %+v, want u1 and u9", got)
	}
	if u := got["u1"]; u.Variant != "default" || !u.Has || u.Value != 3 || !u.Matured {
		t.Errorf("u1 = %+v, want default, has it, value 3 (1 + 2), matured", u)
	}
	if u := got["u9"]; u.Variant != "concise" || u.Has || u.Value != 0 || !u.Matured {
		t.Errorf("u9 = %+v, want concise, no outcome, value 0, matured", u)
	}
	// The other name reads its own rows.
	if u := osSums(t, st, osQuery(), "booked")["u1"]; !u.Has || u.Value != 8 {
		t.Errorf("u1 booked = %+v, want has it, value 8", u)
	}
	// A name with no outcome at all still answers every unit.
	if got := osSums(t, st, osQuery(), "signup"); len(got) != 2 || got["u1"].Has || got["u9"].Has {
		t.Errorf("signup = %+v, want both units with no outcome", got)
	}
}

// TestOutcomeSumsMatured: a unit has matured once its first call plus the window is at or before the report's time.
func TestOutcomeSumsMatured(t *testing.T) {
	st := osStore(t)
	osCall(t, st, "u1", "default", osAt(10*time.Second))
	osOutcome(t, st, "demo", "reply", osSubject{unit: "u1"}, 1, osAt(20*time.Second))

	q := osQuery()
	q.Now, q.Until = osAt(69*time.Second), osAt(69*time.Second) // the phase still runs
	if u := osSums(t, st, q, "reply")["u1"]; u.Matured || !u.Has || u.Value != 1 {
		t.Errorf("at 69 s: u1 = %+v, want not matured, yet has its outcome", u)
	}
	q.Now, q.Until = osAt(70*time.Second), osAt(70*time.Second)
	if u := osSums(t, st, q, "reply")["u1"]; !u.Matured || !u.Has {
		t.Errorf("at 70 s: u1 = %+v, want matured", u)
	}
	// The window may pass the phase's end: a phase that ended at 30 s still counts u1 once 70 s have passed.
	q.Until = osAt(30 * time.Second)
	q.Now = osAt(2 * time.Hour)
	if u := osSums(t, st, q, "reply")["u1"]; !u.Matured || !u.Has {
		t.Errorf("phase ended at 30 s, read at 2 h: u1 = %+v, want matured with its outcome", u)
	}
}

// TestOutcomeSumsFirstCallAndArm: a unit is answered once, in the arm of its first call in the phase, and its
// window starts at that call. A call before the phase starts no window.
func TestOutcomeSumsFirstCallAndArm(t *testing.T) {
	st := osStore(t)
	// Written out of time order: ids grow with the time they are made, so the first call is not the first id.
	osCall(t, st, "u2", "default", osAt(6*time.Minute)) // a crossover
	osCall(t, st, "u2", "concise", osAt(5*time.Minute))
	osCall(t, st, "u2", "default", osAt(-30*time.Second)) // the phase before
	u2 := osSubject{unit: "u2"}
	osOutcome(t, st, "demo", "reply", u2, 4, osAt(10*time.Second))               // inside the earlier call's window only
	osOutcome(t, st, "demo", "reply", u2, 1, osAt(5*time.Minute+30*time.Second)) // inside
	osOutcome(t, st, "demo", "reply", u2, 2, osAt(6*time.Minute+10*time.Second)) // inside the crossover's window only

	got := osSums(t, st, osQuery(), "reply")
	if u, ok := got["u2"]; len(got) != 1 || !ok || u.Variant != "concise" || !u.Has || u.Value != 1 {
		t.Errorf("units %+v, want u2 once, in concise, value 1", got)
	}
}

// TestOutcomeSumsRowsRead: only trusted gateway rows of the experiment in the phase, with no run tag and no
// named variant, make a unit or move a unit's first call.
func TestOutcomeSumsRowsRead(t *testing.T) {
	st := osStore(t)
	osCall(t, st, "u1", "default", osAt(10*time.Second))
	excluded := []func(r *core.CallRow){
		func(r *core.CallRow) { r.Trusted = false },
		func(r *core.CallRow) { r.Source, r.Trusted = "ingest", false },
		func(r *core.CallRow) { r.Source = "ingest" },
		func(r *core.CallRow) { r.Source = "eval" },
		func(r *core.CallRow) { r.Source = "playground" },
		func(r *core.CallRow) { r.Run = "r1" },
		func(r *core.CallRow) { r.VariantForced = true },
		func(r *core.CallRow) { r.Experiment = "exp2" },
		func(r *core.CallRow) { r.Experiment = "" },
		func(r *core.CallRow) { r.StartedAt = osAt(-time.Millisecond) },
		func(r *core.CallRow) { r.StartedAt = osAt(time.Hour) },
	}
	for i, change := range excluded {
		unit := "x" + string(rune('a'+i))
		osCall(t, st, unit, "concise", osAt(20*time.Second), change)
		osOutcome(t, st, "demo", "reply", osSubject{unit: unit}, 1, osAt(30*time.Second))
		// The same kind of row for u1, earlier than its first call, in the other arm.
		osCall(t, st, "u1", "concise", osAt(2*time.Second), change)
	}
	osOutcome(t, st, "demo", "reply", osSubject{unit: "u1"}, 7, osAt(5*time.Second)) // before u1's first call that counts

	got := osSums(t, st, osQuery(), "reply")
	if u, ok := got["u1"]; len(got) != 1 || !ok || u.Variant != "default" || u.Has || u.Value != 0 {
		t.Errorf("units %+v, want u1 alone, in default, with no outcome", got)
	}
}

// TestOutcomeSumsUnitKinds: the experiment's unit picks the column an outcome is matched on, and a call with
// no key is its own unit, matched by its call id.
func TestOutcomeSumsUnitKinds(t *testing.T) {
	st := osStore(t)
	c1 := osCall(t, st, "k1", "default", osAt(10*time.Second), func(r *core.CallRow) { r.Tenant, r.Entity = "t1", "e1" })
	c2 := osCall(t, st, "", "concise", osAt(20*time.Second), func(r *core.CallRow) { r.Tenant = "t2" })
	at := osAt(30 * time.Second)
	osOutcome(t, st, "demo", "reply", osSubject{unit: "k1"}, 1, at)
	osOutcome(t, st, "demo", "reply", osSubject{tenant: "t1"}, 10, at)
	osOutcome(t, st, "demo", "reply", osSubject{unit: "t1"}, 1000, at) // a unit key that looks like the tenant
	osOutcome(t, st, "demo", "reply", osSubject{entity: "e1"}, 100, at)
	osOutcome(t, st, "demo", "reply", osSubject{call: c1}, 10000, at)
	osOutcome(t, st, "demo", "reply", osSubject{call: c2}, 100000, at)
	// None of these count for c2, whose window is [20 s, 80 s): another project may post any call id.
	osOutcome(t, st, "other", "reply", osSubject{call: c2}, 1, at)
	osOutcome(t, st, "demo", "booked", osSubject{call: c2}, 2, at)
	osOutcome(t, st, "demo", "reply", osSubject{call: c2}, 3, osAt(19*time.Second))
	osOutcome(t, st, "demo", "reply", osSubject{call: c2}, 4, osAt(80*time.Second))

	cases := []struct {
		unit core.UnitKind
		want map[string]float64 // by unit: the value
	}{
		{core.UnitUnit, map[string]float64{"k1": 1, c2: 100000}},
		{"", map[string]float64{"k1": 1, c2: 100000}}, // no unit is unit
		{core.UnitTenant, map[string]float64{"t1": 10, "t2": 0}},
		{core.UnitEntity, map[string]float64{"e1": 100, c2: 100000}},
		{core.UnitCall, map[string]float64{c1: 10000, c2: 100000}},
	}
	for _, tc := range cases {
		q := osQuery()
		q.Unit = tc.unit
		got := osSums(t, st, q, "reply")
		if len(got) != len(tc.want) {
			t.Errorf("unit %q: %+v, want %v", tc.unit, got, tc.want)
			continue
		}
		for unit, v := range tc.want {
			if u, ok := got[unit]; !ok || u.Value != v || u.Has != (v > 0) {
				t.Errorf("unit %q: %s = %+v, want value %v", tc.unit, unit, u, v)
			}
		}
	}

	// An unknown unit, or no window, is invalid before any query: a cancelled context would fail a query.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	q := osQuery()
	q.Unit = "household"
	if _, err := st.OutcomeSums(cancelled, "demo", q, "reply"); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit: %v, want invalid", err)
	}
	q = osQuery()
	q.Window = 0
	if _, err := st.OutcomeSums(cancelled, "demo", q, "reply"); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no window: %v, want invalid", err)
	}
}

// TestOutcomeSumsProjectPinned: calls and outcomes of another project never count.
func TestOutcomeSumsProjectPinned(t *testing.T) {
	st := osStore(t)
	osCall(t, st, "u1", "default", osAt(10*time.Second))
	osCall(t, st, "u8", "default", osAt(10*time.Second), func(r *core.CallRow) { r.Project = "other" })
	osOutcome(t, st, "other", "reply", osSubject{unit: "u1"}, 1, osAt(20*time.Second))

	got := osSums(t, st, osQuery(), "reply")
	if u, ok := got["u1"]; len(got) != 1 || !ok || u.Has || u.Value != 0 {
		t.Errorf("units %+v, want u1 alone, with no outcome", got)
	}
}

// TestOutcomeSumsSeveralAttempts: a call with two attempts is one call, and its unit's first call is the first
// attempt's start.
func TestOutcomeSumsSeveralAttempts(t *testing.T) {
	st := osStore(t)
	call := osCall(t, st, "u1", "default", osAt(10*time.Second), func(r *core.CallRow) { r.Status = "error" })
	osCall(t, st, "u1", "default", osAt(12*time.Second), func(r *core.CallRow) { r.CallID, r.Attempt = call, 2 })
	osOutcome(t, st, "demo", "reply", osSubject{unit: "u1"}, 1, osAt(11*time.Second)) // after the first attempt
	osOutcome(t, st, "demo", "reply", osSubject{unit: "u1"}, 2, osAt(71*time.Second)) // past the first attempt's window

	q := osQuery()
	q.Now = osAt(70 * time.Second)
	got := osSums(t, st, q, "reply")
	if u, ok := got["u1"]; len(got) != 1 || !ok || !u.Has || u.Value != 1 || !u.Matured {
		t.Errorf("units %+v, want u1 once, value 1, matured at 70 s", got)
	}

	// With no unit key, the two attempts are still one unit: the call.
	st = osStore(t)
	call = osCall(t, st, "", "default", osAt(10*time.Second))
	osCall(t, st, "", "default", osAt(12*time.Second), func(r *core.CallRow) { r.CallID, r.Attempt = call, 2 })
	if got := osSums(t, st, osQuery(), "reply"); len(got) != 1 {
		t.Errorf("units %+v, want the call once", got)
	}
}

// TestOutcomeSumsIndexes: each unit looks up the outcomes of its own subject through that subject's index. It
// never reads every outcome of the name inside its window (ab_outcomes_name_time) or the whole table: that cost
// grows with units times outcomes and ran past the report's timeout at moderate traffic. A call with no unit
// key, and an experiment by tenant, entity or call, each have an index of their own.
func TestOutcomeSumsIndexes(t *testing.T) {
	st := osStore(t)
	ctx := context.Background()
	// 1,000 calls with no unit key, each with a tenant and an entity of its own, all inside one second. Each
	// call has one outcome by call id, one by tenant and one by entity, so every outcome of the name is
	// inside every unit's window.
	calls := make([]core.CallRow, 1000)
	for i := range calls {
		calls[i] = osRow("", []string{"default", "concise"}[i%2], osAt(10*time.Second+time.Duration(i)*time.Millisecond))
		calls[i].Tenant, calls[i].Entity = fmt.Sprintf("t%04d", i), fmt.Sprintf("e%04d", i)
	}
	if n, err := st.InsertCalls(ctx, calls); err != nil || n != int64(len(calls)) {
		t.Fatalf("insert calls: %d, %v", n, err)
	}
	for _, col := range []string{"call_id", "tenant", "entity"} {
		if _, err := st.Pool().Exec(ctx, `INSERT INTO ab_outcomes (id, project, name, `+col+`, occurred_at)
			SELECT gen_random_uuid(), 'demo', 'reply', `+col+`::text, started_at + interval '1 second' FROM calls`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Pool().Exec(ctx, `ANALYZE calls, ab_outcomes`); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		unit core.UnitKind
		want []string // the indexes the lookups of ab_outcomes read
	}{
		{core.UnitUnit, []string{"ab_outcomes_call", "ab_outcomes_unit"}},
		{core.UnitTenant, []string{"ab_outcomes_call", "ab_outcomes_tenant"}},
		{core.UnitEntity, []string{"ab_outcomes_call", "ab_outcomes_entity"}},
		{core.UnitCall, []string{"ab_outcomes_call"}},
	} {
		q := osQuery()
		q.Unit = tc.unit
		var plan string
		if err := st.Pool().QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+store.OutcomeSumsSQL(tc.unit), "demo", q.Experiment,
			q.Since, q.Until, q.Window.Seconds(), q.Now, "reply").Scan(&plan); err != nil {
			t.Fatalf("unit %q: explain: %v", tc.unit, err)
		}
		if got := osOutcomeScans(t, plan); !slices.Equal(got, tc.want) {
			t.Errorf("unit %q: ab_outcomes read through %v, want %v; plan %s", tc.unit, got, tc.want, plan)
		}
		got := osSums(t, st, q, "reply")
		for _, u := range got {
			if !u.Has || u.Value != 1 || !u.Matured {
				t.Errorf("unit %q: %+v, want its one outcome", tc.unit, u)
				break
			}
		}
		if len(got) != len(calls) {
			t.Errorf("unit %q: %d units, want %d", tc.unit, len(got), len(calls))
		}
	}
}

// osOutcomeScans lists how an EXPLAIN (FORMAT JSON) plan reads ab_outcomes, sorted and once each: the name of
// each index it reads, and "Seq Scan" when it reads the whole table.
func osOutcomeScans(t *testing.T, plan string) []string {
	t.Helper()
	var root []struct{ Plan map[string]any }
	if err := json.Unmarshal([]byte(plan), &root); err != nil || len(root) != 1 {
		t.Fatalf("plan %s: %v", plan, err)
	}
	var out []string
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if name, _ := n["Index Name"].(string); strings.HasPrefix(name, "ab_outcomes") {
			out = append(out, name)
		}
		if n["Relation Name"] == "ab_outcomes" && n["Node Type"] == "Seq Scan" {
			out = append(out, "Seq Scan")
		}
		children, _ := n["Plans"].([]any)
		for _, c := range children {
			if c, ok := c.(map[string]any); ok {
				walk(c)
			}
		}
	}
	walk(root[0].Plan)
	slices.Sort(out)
	return slices.Compact(out)
}
