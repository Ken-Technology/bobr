// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// historyCompact is raw JSON without spacing, as jsonb reads back with spaces after its colons and commas.
func historyCompact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return buf.String()
}

// historyLine is a change as one line: "<run> <subject> <field> <before> <after>".
func historyLine(t *testing.T, c core.CatalogChange) string {
	t.Helper()
	return fmt.Sprintf("%d %s %s %s %s", c.RunID, c.Subject, c.Field, historyCompact(t, c.Before), historyCompact(t, c.After))
}

// historyLines reads history and answers its lines.
func historyLines(t *testing.T, st *PG, q core.HistoryQuery) []string {
	t.Helper()
	changes, err := st.History(context.Background(), q)
	if err != nil {
		t.Fatalf("History(%+v): %v", q, err)
	}
	lines := make([]string, 0, len(changes))
	for _, c := range changes {
		lines = append(lines, historyLine(t, c))
	}
	return lines
}

func historyEqual(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d rows\n%q\nwant %d\n%q", what, len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: row %d is %q, want %q", what, i, got[i], want[i])
		}
	}
}

func TestHistoryAddAndRead(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	first, err := st.StartRun(ctx, "demo", "", catalogAt)
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.StartRun(ctx, "demo", "", catalogAt.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddHistory(ctx, first.ID, []core.CatalogChange{
		{Subject: "model:acme/swift-3", Field: "*", Before: json.RawMessage("null"), After: json.RawMessage(`{"id":"acme/swift-3","status":"ga"}`)},
		{Subject: "offer:demo-a/swift-3", Field: "*", After: json.RawMessage(`{"provider":"demo-a","provider_model":"swift-3"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddHistory(ctx, second.ID, []core.CatalogChange{
		{Subject: "offer:demo-a/swift-3", Field: "price.input", Before: json.RawMessage("3"), After: json.RawMessage("2.4")},
		{Subject: "offer:demo-a/swift-3", Field: "status", Before: json.RawMessage(`"ga"`), After: json.RawMessage(`"deprecated"`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddHistory(ctx, second.ID, nil); err != nil {
		t.Fatalf("no changes: %v", err)
	}

	f, s := first.ID, second.ID
	firstRows := []string{
		fmt.Sprintf(`%d offer:demo-a/swift-3 * null {"provider":"demo-a","provider_model":"swift-3"}`, f),
		fmt.Sprintf(`%d model:acme/swift-3 * null {"id":"acme/swift-3","status":"ga"}`, f),
	}
	secondRows := []string{
		fmt.Sprintf(`%d offer:demo-a/swift-3 status "ga" "deprecated"`, s),
		fmt.Sprintf(`%d offer:demo-a/swift-3 price.input 3 2.4`, s),
	}
	historyEqual(t, "every row, newest first", historyLines(t, st, core.HistoryQuery{}), append(secondRows, firstRows...)...)
	historyEqual(t, "RunID", historyLines(t, st, core.HistoryQuery{RunID: f}), firstRows...)
	historyEqual(t, "AfterRun", historyLines(t, st, core.HistoryQuery{AfterRun: f}), secondRows...)
	historyEqual(t, "Since between the runs", historyLines(t, st, core.HistoryQuery{Since: catalogAt.Add(time.Minute)}), secondRows...)
	historyEqual(t, "Since the first run's start", historyLines(t, st, core.HistoryQuery{Since: catalogAt}), append(secondRows, firstRows...)...)
	historyEqual(t, "Limit 1", historyLines(t, st, core.HistoryQuery{Limit: 1}), secondRows[0])
	historyEqual(t, "AfterRun the last run", historyLines(t, st, core.HistoryQuery{AfterRun: s}))

	// A null before is SQL NULL, and reads back as JSON null.
	var nulls int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM catalog_history WHERE before IS NULL`).Scan(&nulls); err != nil {
		t.Fatal(err)
	}
	if nulls != 2 {
		t.Errorf("%d rows store before as SQL NULL, want the 2 created rows", nulls)
	}
	changes, err := st.History(ctx, core.HistoryQuery{RunID: f})
	if err != nil || len(changes) != 2 || string(changes[0].Before) != "null" || string(changes[1].Before) != "null" {
		t.Fatalf("created rows read back %+v %v, want before null", changes, err)
	}
	if empty, err := st.History(ctx, core.HistoryQuery{RunID: s + 100}); err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("a run with no rows: %#v %v, want an empty list", empty, err)
	}

	for _, limit := range []int{-1, 5001} {
		_, err := st.History(ctx, core.HistoryQuery{Limit: limit})
		if !errors.Is(err, core.ErrInvalid) || err.Error() != "history limit must be from 1 to 5000" {
			t.Errorf("Limit %d: %v, want ErrInvalid", limit, err)
		}
	}
}

// More rows than one statement inserts keep the order they were given.
func TestHistoryManyRowsKeepOrder(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	run, err := st.StartRun(ctx, "demo", "", catalogAt)
	if err != nil {
		t.Fatal(err)
	}
	const n = 2*historyChunk + 500
	changes := make([]core.CatalogChange, n)
	for i := range changes {
		changes[i] = core.CatalogChange{Subject: fmt.Sprintf("offer:demo-a/m-%04d", i), Field: "*", After: json.RawMessage(fmt.Sprint(i))}
	}
	if err := st.AddHistory(ctx, run.ID, changes); err != nil {
		t.Fatal(err)
	}
	got, err := st.History(ctx, core.HistoryQuery{RunID: run.ID, Limit: 5000})
	if err != nil || len(got) != n {
		t.Fatalf("History: %d rows %v, want %d", len(got), err, n)
	}
	for i, c := range got {
		if want := changes[n-1-i].Subject; c.Subject != want || c.RunID != run.ID {
			t.Fatalf("row %d is %s of run %d, want %s of run %d", i, c.Subject, c.RunID, want, run.ID)
		}
	}
}

// A run's history is stored whole or not at all: a statement that fails after the first takes the earlier ones
// with it.
func TestHistoryAllOrNone(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	run, err := st.StartRun(ctx, "demo", "", catalogAt)
	if err != nil {
		t.Fatal(err)
	}
	changes := make([]core.CatalogChange, historyChunk+1)
	for i := range changes {
		changes[i] = core.CatalogChange{Subject: fmt.Sprintf("offer:demo-a/m-%04d", i), Field: "*", After: json.RawMessage("{}")}
	}
	// The first row of the second statement is not JSON.
	changes[historyChunk].Before = json.RawMessage("{not json")
	if err := st.AddHistory(ctx, run.ID, changes); err == nil {
		t.Fatal("AddHistory stored a value that is not JSON")
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM catalog_history`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d history rows after a failed write, want none", n)
	}
}
