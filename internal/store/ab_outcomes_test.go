// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// outcomeStore is a migrated store with the projects named.
func outcomeStore(t *testing.T, projects ...string) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	for _, p := range projects {
		if _, err := st.CreateProject(context.Background(), p, adminKey(p), "hash-"+p, false); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// outcomeAt is the time the outcome tests use, plus sec seconds.
func outcomeAt(sec int) time.Time {
	return time.Date(2026, 11, 24, 10, 0, sec, 0, time.UTC)
}

func insertOutcomes(t *testing.T, st *store.PG, project string, outs []core.Outcome, wantInserted, wantDuplicates int64) {
	t.Helper()
	ins, dup, err := st.InsertOutcomes(context.Background(), project, outs)
	if err != nil || ins != wantInserted || dup != wantDuplicates {
		t.Fatalf("InsertOutcomes(%d outcomes) = %d, %d, %v; want %d, %d", len(outs), ins, dup, err, wantInserted, wantDuplicates)
	}
}

// allOutcomes lists every outcome of project with filter f, one page of up to 500.
func allOutcomes(t *testing.T, st *store.PG, project string, f core.OutcomeFilter) []core.Outcome {
	t.Helper()
	f.Limit = 500
	outs, next, err := st.ListOutcomes(context.Background(), project, f)
	if err != nil || next != "" {
		t.Fatalf("ListOutcomes: next %q, %v", next, err)
	}
	return outs
}

func TestInsertOutcomesCountsDuplicates(t *testing.T) {
	st := outcomeStore(t, "demo")
	batch := []core.Outcome{
		{Name: "reply", Unit: "u1", Value: 1, At: outcomeAt(1), ExternalID: "reply-u1"},
		{Name: "reply", Unit: "u2", Value: 1, At: outcomeAt(2), ExternalID: "reply-u2"},
		{Name: "booked", Unit: "u1", Value: 1, At: outcomeAt(3)},
	}
	insertOutcomes(t, st, "demo", batch, 3, 0)
	// Again: the one without an external id inserts again, the two with one are duplicates.
	insertOutcomes(t, st, "demo", batch, 1, 2)
	if n := len(allOutcomes(t, st, "demo", core.OutcomeFilter{})); n != 4 {
		t.Fatalf("%d outcomes stored, want 4", n)
	}
	// One external id twice in one batch: the first wins, the second is a duplicate.
	twice := []core.Outcome{
		{Name: "reply", Unit: "u3", Value: 1, At: outcomeAt(4), ExternalID: "reply-u3"},
		{Name: "reply", Unit: "u3", Value: 5, At: outcomeAt(5), ExternalID: "reply-u3"},
	}
	insertOutcomes(t, st, "demo", twice, 1, 1)
	got := allOutcomes(t, st, "demo", core.OutcomeFilter{Unit: "u3"})
	if len(got) != 1 || got[0].Value != 1 || !got[0].At.Equal(outcomeAt(4)) || got[0].ExternalID != "reply-u3" {
		t.Fatalf("u3 outcomes = %+v, want the first of the two", got)
	}
	insertOutcomes(t, st, "demo", nil, 0, 0)
}

// outcomeCallRow is one ledger attempt of call in project, for unit u1, tenant t1 and entity e1.
func outcomeCallRow(call, project string, attempt int) core.CallRow {
	id := call
	if attempt > 1 {
		id = core.NewID()
	}
	return core.CallRow{ID: id, CallID: call, Attempt: attempt, Project: project, StartedAt: outcomeAt(attempt),
		Operation: "support.draft", Group: "support", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
		Status: "ok", CostSource: core.CostPriceTable, CacheStatus: core.CacheOff, UnitKey: "u1", Tenant: "t1", Entity: "e1",
		Trusted: true, Source: "gateway"}
}

func TestInsertOutcomesCopiesCallSubject(t *testing.T) {
	st := outcomeStore(t, "demo", "other")
	call, otherCall := core.NewID(), core.NewID()
	insertRows(t, st, outcomeCallRow(call, "demo", 1), outcomeCallRow(call, "demo", 2), outcomeCallRow(otherCall, "other", 1))

	insertOutcomes(t, st, "demo", []core.Outcome{
		{Name: "reply", CallID: call, Value: 1, At: outcomeAt(10)},
		{Name: "booked", CallID: otherCall, Value: 1, At: outcomeAt(11)},
		{Name: "deal", CallID: "abc", Value: 1, At: outcomeAt(12)},
		{Name: "won", CallID: strings.ToUpper(call), Value: 1, At: outcomeAt(13)},
	}, 4, 0)

	byName := map[string]core.Outcome{}
	for _, o := range allOutcomes(t, st, "demo", core.OutcomeFilter{}) {
		byName[o.Name] = o
	}
	if o := byName["reply"]; o.Unit != "u1" || o.Tenant != "t1" || o.Entity != "e1" || o.CallID != call {
		t.Errorf("by a call of the project: %+v, want unit u1, tenant t1, entity e1 and the call id", o)
	}
	if o := byName["booked"]; o.Unit != "" || o.Tenant != "" || o.Entity != "" || o.CallID != otherCall {
		t.Errorf("by a call of another project: %+v, want only the call id", o)
	}
	if o := byName["deal"]; o.Unit != "" || o.Tenant != "" || o.Entity != "" || o.CallID != "abc" {
		t.Errorf("by a call id that is not a UUID: %+v, want it stored as given", o)
	}
	if o := byName["won"]; o.Unit != "u1" || o.Tenant != "t1" || o.Entity != "e1" || o.CallID != call {
		t.Errorf("by the call id in upper case: %+v, want it lower case with unit u1, tenant t1 and entity e1", o)
	}
	// The unit filter finds the outcomes by call: the server filled their unit.
	if got := allOutcomes(t, st, "demo", core.OutcomeFilter{Unit: "u1"}); len(got) != 2 || got[0].Name != "won" || got[1].Name != "reply" {
		t.Errorf("unit u1: %+v, want the won and the reply", got)
	}
}

func TestInsertOutcomesProjectPinned(t *testing.T) {
	st := outcomeStore(t, "demo", "other")
	one := []core.Outcome{{Name: "reply", Unit: "u1", Value: 1, At: outcomeAt(1), ExternalID: "reply-u1"}}
	insertOutcomes(t, st, "demo", one, 1, 0)
	insertOutcomes(t, st, "other", one, 1, 0)
	insertOutcomes(t, st, "other", one, 0, 1)
}

func TestInsertOutcomesRefusesBadOutcomes(t *testing.T) {
	st := outcomeStore(t, "demo")
	for name, o := range map[string]core.Outcome{
		"no subject": {Name: "reply", Value: 1, At: outcomeAt(1)},
		"bad name":   {Name: "Reply!", Unit: "u1", Value: 1, At: outcomeAt(1)},
	} {
		good := core.Outcome{Name: "reply", Unit: "u2", Value: 1, At: outcomeAt(2)}
		if _, _, err := st.InsertOutcomes(context.Background(), "demo", []core.Outcome{good, o}); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if got := allOutcomes(t, st, "demo", core.OutcomeFilter{}); len(got) != 0 {
		t.Fatalf("a refused batch stored %+v", got)
	}
}

func TestListOutcomesFiltersAndPages(t *testing.T) {
	st := outcomeStore(t, "demo", "other")
	insertOutcomes(t, st, "demo", []core.Outcome{
		{Name: "reply", Unit: "u1", Value: 1, At: outcomeAt(1), ExternalID: "x1"},
		{Name: "reply", Unit: "u2", Value: 1, At: outcomeAt(2)},
		{Name: "booked", Tenant: "t1", Value: 2, At: outcomeAt(3)},
		{Name: "deal", Entity: "e1", Value: 3.5, At: outcomeAt(4)},
		{Name: "reply", CallID: "c1", Value: 1, At: outcomeAt(5)},
	}, 5, 0)
	insertOutcomes(t, st, "other", []core.Outcome{{Name: "reply", Unit: "u1", Value: 1, At: outcomeAt(6)}}, 1, 0)

	ats := func(outs []core.Outcome) []int {
		out := []int{}
		for _, o := range outs {
			out = append(out, o.At.Second())
		}
		return out
	}
	all := allOutcomes(t, st, "demo", core.OutcomeFilter{})
	if got := ats(all); !slices.Equal(got, []int{5, 4, 3, 2, 1}) {
		t.Fatalf("all outcomes at seconds %v, want newest first 5 4 3 2 1", got)
	}
	first := all[4]
	if first.Name != "reply" || first.Unit != "u1" || first.ExternalID != "x1" || first.Value != 1 || !core.ValidID(first.ID) ||
		first.ReceivedAt.IsZero() || first.At.Location() != time.UTC {
		t.Fatalf("first outcome = %+v", first)
	}

	for name, tc := range map[string]struct {
		f    core.OutcomeFilter
		want []int
	}{
		"name":   {core.OutcomeFilter{Name: "reply"}, []int{5, 2, 1}},
		"unit":   {core.OutcomeFilter{Unit: "u2"}, []int{2}},
		"tenant": {core.OutcomeFilter{Tenant: "t1"}, []int{3}},
		"entity": {core.OutcomeFilter{Entity: "e1"}, []int{4}},
		"since":  {core.OutcomeFilter{Since: outcomeAt(3)}, []int{5, 4, 3}},
		"both":   {core.OutcomeFilter{Name: "reply", Since: outcomeAt(2)}, []int{5, 2}},
		"none":   {core.OutcomeFilter{Name: "nope"}, []int{}},
	} {
		if got := ats(allOutcomes(t, st, "demo", tc.f)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: seconds %v, want %v", name, got, tc.want)
		}
	}

	// Pages of two: 5 4, 3 2, then 1 with no next cursor.
	var pages [][]int
	f := core.OutcomeFilter{Limit: 2}
	for range 4 {
		outs, next, err := st.ListOutcomes(context.Background(), "demo", f)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, ats(outs))
		if next == "" {
			break
		}
		f.Cursor = next
	}
	if len(pages) != 3 || !slices.Equal(pages[0], []int{5, 4}) || !slices.Equal(pages[1], []int{3, 2}) || !slices.Equal(pages[2], []int{1}) {
		t.Fatalf("pages = %v, want [5 4] [3 2] [1]", pages)
	}

	if _, _, err := st.ListOutcomes(context.Background(), "demo", core.OutcomeFilter{Cursor: "not-a-cursor"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a bad cursor: %v, want ErrInvalid", err)
	}
	if got := allOutcomes(t, st, "nobody", core.OutcomeFilter{}); got == nil || len(got) != 0 {
		t.Fatalf("a project with no outcomes: %#v, want an empty slice", got)
	}
	if got := allOutcomes(t, st, "other", core.OutcomeFilter{}); len(got) != 1 || got[0].At.Second() != 6 {
		t.Fatalf("project other: %+v, want only its own outcome", got)
	}
}
