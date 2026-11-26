// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// rvState is a dataset's cases with their content macs, live now or as of a time, by id.
type rvState map[string]struct {
	Split, Mac, Text string
	Meta             core.CaseMeta
	Recorded         string
}

func rvRead(t *testing.T, st *store.PG, k core.EvalKeys, asOf time.Time) rvState {
	t.Helper()
	ctx := context.Background()
	cases, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{AsOf: asOf})
	if err != nil {
		t.Fatal(err)
	}
	where := `valid_to IS NULL`
	args := []any{}
	if !asOf.IsZero() {
		where = `valid_from <= $1 AND (valid_to IS NULL OR valid_to > $1)`
		args = append(args, asOf)
	}
	macs := map[string]string{}
	rows, _ := st.Pool().Query(ctx, `SELECT id, content_mac FROM eval_cases WHERE project = 'demo' AND dataset = 'gold' AND `+where, args...)
	var id, mac string
	for rows.Next() {
		if err := rows.Scan(&id, &mac); err != nil {
			t.Fatal(err)
		}
		macs[id] = mac
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	out := rvState{}
	for _, c := range cases {
		rec, _ := json.Marshal(c.Recorded)
		out[c.ID] = struct {
			Split, Mac, Text string
			Meta             core.CaseMeta
			Recorded         string
		}{c.Split, macs[c.ID], c.Input.Messages[0].Content[0].Text, c.Meta, string(rec)}
	}
	if len(out) != len(macs) {
		t.Fatalf("%d cases listed, %d rows", len(out), len(macs))
	}
	return out
}

// rvCase is a case with a recorded output and meta, so the copies are checked field by field.
func rvCase(id, text string) core.Case {
	c := dsCase(id, text)
	c.Recorded = &core.Response{ID: "r-" + id, Content: []core.ContentPart{{Type: "text", Text: "recorded " + text}}}
	c.Meta = core.CaseMeta{Tenant: "acme", CallID: "call-" + id}
	return c
}

// rvHistory writes A and B, then (at T2) changes B and adds C, then deletes A. It answers a time
// between the first write and the second.
func rvHistory(t *testing.T, st *store.PG, k core.EvalKeys) time.Time {
	t.Helper()
	ctx := context.Background()
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{rvCase("a", "first a"), rvCase("b", "first b")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	between := dbNow(t, st)
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{rvCase("b", "second b"), rvCase("c", "new c")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteCase(ctx, "demo", "gold", "a", dsAudit, false); err != nil {
		t.Fatal(err)
	}
	return between
}

func TestRevertDatasetTo(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	between := rvHistory(t, st, k)
	want := rvRead(t, st, k, between)
	if len(want) != 2 || want["a"].Text != "first a" || want["b"].Text != "first b" {
		t.Fatalf("as of between: %+v", want)
	}
	changes := len(dsChanges(t, st, "gold"))

	counts, ch, err := st.RevertDataset(ctx, "demo", "gold", between, dsAudit, false)
	if err != nil {
		t.Fatal(err)
	}
	if counts != (core.CaseCounts{Added: 1, Changed: 1, Removed: 1}) {
		t.Fatalf("counts %+v, want a added, b changed, c removed", counts)
	}
	if got := rvRead(t, st, k, time.Time{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("live after the revert:\n%+v\nwant as of between:\n%+v", got, want)
	}
	all := dsChanges(t, st, "gold")
	if ch == nil || ch.ID == 0 || ch.Kind != core.KindDataset || len(all) != changes+1 || all[0].ID != ch.ID {
		t.Fatalf("change %+v; %d change rows, had %d", ch, len(all), changes)
	}
	if before, after := dsSnapshot(t, ch.Before), dsSnapshot(t, ch.After); before["cases"] != 2.0 || after["cases"] != 2.0 {
		t.Fatalf("change before %s after %s", ch.Before, ch.After)
	}
	// The new rows and the change row share the transaction's time.
	var fresh int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM eval_cases WHERE project = 'demo' AND dataset = 'gold'
		AND valid_to IS NULL AND valid_from = $1`, ch.CreatedAt).Scan(&fresh); err != nil || fresh != 2 {
		t.Fatalf("%d live rows from the change's time, want 2 (a and b): %v", fresh, err)
	}
	var closed int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM eval_cases WHERE project = 'demo' AND dataset = 'gold'
		AND valid_to = $1`, ch.CreatedAt).Scan(&closed); err != nil || closed != 2 {
		t.Fatalf("%d rows closed at the change's time, want 2 (b and c): %v", closed, err)
	}
}

func TestRevertDatasetDefault(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{rvCase("a", "first a"), rvCase("b", "first b")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	first := rvRead(t, st, k, time.Time{})
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{rvCase("b", "second b"), rvCase("c", "new c")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	second := rvRead(t, st, k, time.Time{})

	counts, ch, err := st.RevertDataset(ctx, "demo", "gold", time.Time{}, dsAudit, false)
	if err != nil || ch == nil {
		t.Fatalf("revert: %v", err)
	}
	if counts != (core.CaseCounts{Changed: 1, Removed: 1, Unchanged: 1}) {
		t.Fatalf("counts %+v, want b changed, c removed, a unchanged", counts)
	}
	if got := rvRead(t, st, k, time.Time{}); !reflect.DeepEqual(got, first) {
		t.Fatalf("live after undoing the newest write:\n%+v\nwant\n%+v", got, first)
	}
	// The newest write is now the revert: undoing it puts the second write back.
	counts, _, err = st.RevertDataset(ctx, "demo", "gold", time.Time{}, dsAudit, false)
	if err != nil || counts != (core.CaseCounts{Added: 1, Changed: 1, Unchanged: 1}) {
		t.Fatalf("undo the revert: %+v %v", counts, err)
	}
	if got := rvRead(t, st, k, time.Time{}); !reflect.DeepEqual(got, second) {
		t.Fatalf("live after undoing the revert:\n%+v\nwant\n%+v", got, second)
	}
}

func TestRevertDatasetNoChange(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	// A dataset with no rows: nothing to undo.
	counts, ch, err := st.RevertDataset(ctx, "demo", "gold", time.Time{}, dsAudit, false)
	if err != nil || ch != nil || counts != (core.CaseCounts{}) {
		t.Fatalf("an empty dataset: %+v %+v %v", counts, ch, err)
	}
	rvHistory(t, st, k)
	changes := len(dsChanges(t, st, "gold"))
	counts, ch, err = st.RevertDataset(ctx, "demo", "gold", dbNow(t, st), dsAudit, false)
	if err != nil || ch != nil || counts != (core.CaseCounts{Unchanged: 2}) {
		t.Fatalf("revert to now: %+v %+v %v", counts, ch, err)
	}
	if n := len(dsChanges(t, st, "gold")); n != changes {
		t.Fatalf("revert to now wrote a change row: %d, had %d", n, changes)
	}
	if _, _, err := st.RevertDataset(ctx, "demo", "nope", time.Time{}, dsAudit, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a missing dataset: %v", err)
	}
	if _, _, err := st.RevertDataset(ctx, "demo", "gold", time.Time{}, core.Audit{}, false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("no reason: %v", err)
	}
}

func TestRevertDatasetFuture(t *testing.T) {
	st, _ := dsSetup(t)
	_, _, err := st.RevertDataset(context.Background(), "demo", "gold", time.Now().Add(time.Hour), dsAudit, false)
	if !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a future to: %v", err)
	}
}

func TestRevertDatasetDryRun(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	between := rvHistory(t, st, k)
	live := rvRead(t, st, k, time.Time{})
	changes := len(dsChanges(t, st, "gold"))
	var rows int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM eval_cases WHERE project = 'demo'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}

	counts, ch, err := st.RevertDataset(ctx, "demo", "gold", between, dsAudit, true)
	if err != nil || counts != (core.CaseCounts{Added: 1, Changed: 1, Removed: 1}) || ch == nil || ch.ID != 0 {
		t.Fatalf("dry run: %+v %+v %v", counts, ch, err)
	}
	var after int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM eval_cases WHERE project = 'demo'`).Scan(&after); err != nil || after != rows {
		t.Fatalf("%d rows after the dry run, had %d: %v", after, rows, err)
	}
	if got := rvRead(t, st, k, time.Time{}); !reflect.DeepEqual(got, live) || len(dsChanges(t, st, "gold")) != changes {
		t.Fatalf("the dry run changed the dataset: %+v", got)
	}
}

// A revert never reaches back past the dataset's creation: the cases of a deleted dataset of the same name stay
// closed.
func TestRevertDatasetBeforeCreated(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{rvCase("a", "old a"), rvCase("b", "old b")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	old := dbNow(t, st)
	if _, err := st.DeleteDataset(ctx, "demo", "gold", dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "gold", Operation: "support.other"}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	changes := len(dsChanges(t, st, "gold"))

	// The newest write is the delete, which belongs to the old dataset: nothing to undo.
	counts, ch, err := st.RevertDataset(ctx, "demo", "gold", time.Time{}, dsAudit, false)
	if err != nil || ch != nil || counts != (core.CaseCounts{}) {
		t.Fatalf("undo the newest write of a re-created dataset: %+v %+v %v", counts, ch, err)
	}
	_, _, err = st.RevertDataset(ctx, "demo", "gold", old, dsAudit, false)
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "to is before dataset gold was created") {
		t.Fatalf("a to before the creation: %v", err)
	}
	if got := rvRead(t, st, k, time.Time{}); len(got) != 0 || len(dsChanges(t, st, "gold")) != changes {
		t.Fatalf("the old cases came back: %+v", got)
	}

	// A write to the new dataset is still undone, back to its empty start.
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{rvCase("c", "new c")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	counts, _, err = st.RevertDataset(ctx, "demo", "gold", time.Time{}, dsAudit, false)
	if err != nil || counts != (core.CaseCounts{Removed: 1}) {
		t.Fatalf("undo the new write: %+v %v", counts, err)
	}
	if got := rvRead(t, st, k, time.Time{}); len(got) != 0 {
		t.Fatalf("live after undoing the new write: %+v", got)
	}
}
