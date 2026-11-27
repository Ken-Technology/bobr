// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var dsAudit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}

// dsSetup is a fresh database with project demo, the eval keys over a test box, and an empty
// cases dataset gold for support.reply.
func dsSetup(t *testing.T) (*store.PG, core.EvalKeys) {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	master := bytes.Repeat([]byte{0x42}, 32)
	box, err := secretbox.New(master, "evals")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateDataset(context.Background(), "demo", core.Dataset{Name: "gold", Operation: "support.reply"}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	return st, core.NewEvalKeys(box, master)
}

// dsCase is a case with one user message.
func dsCase(id, text string) core.Case {
	return core.Case{ID: id, Input: core.Request{Messages: []core.Message{
		{Role: "user", Content: []core.ContentPart{{Type: "text", Text: text}}},
	}}}
}

// dsChanges answers the project's dataset change rows of name, newest first.
func dsChanges(t *testing.T, st *store.PG, name string) []core.Change {
	t.Helper()
	ch, err := st.ListChanges(context.Background(), "demo", core.KindDataset, name, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func dsSnapshot(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("snapshot %s: %v", raw, err)
	}
	return m
}

func dsIDs(cases []core.Case) []string {
	ids := make([]string, len(cases))
	for i, c := range cases {
		ids[i] = c.ID
	}
	return ids
}

func TestCreateDatasetIdempotent(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	d := core.Dataset{Name: "smoke", Kind: core.DatasetCases, Operation: "support.reply", Description: "a few cases"}

	got, ch, err := st.CreateDataset(ctx, "demo", d, dsAudit, false)
	if err != nil || ch == nil || ch.ID == 0 {
		t.Fatalf("create: %+v %+v %v", got, ch, err)
	}
	if got.Name != "smoke" || got.Kind != "cases" || got.Operation != "support.reply" || got.Cases != 0 || got.CreatedAt.IsZero() {
		t.Fatalf("created %+v", got)
	}
	rows := dsChanges(t, st, "smoke")
	if len(rows) != 1 || rows[0].Kind != core.KindDataset || rows[0].Before != nil || rows[0].Version != 1 {
		t.Fatalf("change rows after create: %+v", rows)
	}
	if after := dsSnapshot(t, rows[0].After); after["kind"] != "cases" || after["operation"] != "support.reply" || after["cases"] != 0.0 {
		t.Fatalf("after = %s", rows[0].After)
	}

	again, ch, err := st.CreateDataset(ctx, "demo", d, dsAudit, false)
	if err != nil || ch != nil || again.Name != "smoke" || !again.CreatedAt.Equal(got.CreatedAt) {
		t.Fatalf("create again: %+v %+v %v", again, ch, err)
	}
	if n := len(dsChanges(t, st, "smoke")); n != 1 {
		t.Fatalf("create again wrote a change row: %d rows", n)
	}

	other := d
	other.Operation = "support.classify"
	if _, _, err := st.CreateDataset(ctx, "demo", other, dsAudit, false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("create with another operation: %v, want ErrConflict", err)
	}
	other = d
	other.Description = "another"
	if _, _, err := st.CreateDataset(ctx, "demo", other, dsAudit, false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("create with another description: %v, want ErrConflict", err)
	}

	if _, err := st.DeleteDataset(ctx, "demo", "smoke", dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetDataset(ctx, "demo", "smoke"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	revived, ch, err := st.CreateDataset(ctx, "demo", other, dsAudit, false)
	if err != nil || ch == nil || ch.Before != nil || revived.Description != "another" {
		t.Fatalf("create after delete: %+v %+v %v", revived, ch, err)
	}
	if n := len(dsChanges(t, st, "smoke")); n != 3 {
		t.Fatalf("%d change rows after create, delete, create; want 3", n)
	}
}

func TestCreateDatasetRefusesBadNames(t *testing.T) {
	st, _ := dsSetup(t)
	for _, c := range []struct {
		d    core.Dataset
		want string
	}{
		{core.Dataset{Name: "Gold", Operation: "support.reply"},
			`dataset name "Gold" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`},
		{core.Dataset{Name: "x", Kind: "rows", Operation: "support.reply"}, "dataset kind must be cases or labels"},
		{core.Dataset{Name: "x", Kind: core.DatasetCases}, "a cases dataset needs an operation"},
		{core.Dataset{Name: "labels.helpful", Operation: "support.reply"}, "dataset names starting with labels. are kept for rubrics' labelled examples"},
		{core.Dataset{Name: "labels.other", Kind: core.DatasetLabels, Rubric: "helpful"}, "a labels dataset is named labels.<rubric>"},
		{core.Dataset{Name: "labels.", Kind: core.DatasetLabels}, "a labels dataset is named labels.<rubric>"},
	} {
		_, _, err := st.CreateDataset(context.Background(), "demo", c.d, dsAudit, false)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("create %+v: %v, want %q", c.d, err, c.want)
		}
	}
	if _, _, err := st.CreateDataset(context.Background(), "demo", core.Dataset{Name: "x", Operation: "support.reply"}, core.Audit{}, false); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("create with no audit: %v", err)
	}
}

func TestPutCasesUpsert(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	three := []core.Case{dsCase("a1", "one"), dsCase("a2", "two"), dsCase("a3", "three")}

	counts, ch, err := st.PutCases(ctx, k, "demo", "gold", three, dsAudit, false)
	if err != nil || counts != (core.CaseCounts{Added: 3}) || ch == nil || ch.ID == 0 {
		t.Fatalf("first put: %+v %+v %v", counts, ch, err)
	}
	rows := len(dsChanges(t, st, "gold"))

	counts, ch, err = st.PutCases(ctx, k, "demo", "gold", three, dsAudit, false)
	if err != nil || counts != (core.CaseCounts{Unchanged: 3}) || ch != nil {
		t.Fatalf("same put: %+v %+v %v", counts, ch, err)
	}
	if n := len(dsChanges(t, st, "gold")); n != rows {
		t.Fatalf("the same put wrote a change row: %d rows, had %d", n, rows)
	}

	// The expected answer, compacted, is part of the fingerprint: an equal one spaced differently is unchanged.
	withExp := dsCase("a1", "one")
	withExp.Expected = json.RawMessage(`{"answer": "x"}`)
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{withExp}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	withExp.Expected = json.RawMessage(`{"answer":"x"}`)
	if counts, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{withExp}, dsAudit, false); err != nil || counts != (core.CaseCounts{Unchanged: 1}) {
		t.Fatalf("the same expected answer, compacted: %+v %v", counts, err)
	}

	rows = len(dsChanges(t, st, "gold"))
	counts, ch, err = st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("a2", "two, edited"), withExp, dsCase("a4", "four")}, dsAudit, false)
	if err != nil || counts != (core.CaseCounts{Added: 1, Changed: 1, Unchanged: 1}) || ch == nil {
		t.Fatalf("mixed put: %+v %+v %v", counts, ch, err)
	}
	all := dsChanges(t, st, "gold")
	if len(all) != rows+1 {
		t.Fatalf("mixed put: %d change rows, want %d", len(all), rows+1)
	}
	if before, after := dsSnapshot(t, all[0].Before), dsSnapshot(t, all[0].After); before["cases"] != 3.0 || after["cases"] != 4.0 {
		t.Fatalf("mixed put change: before %s after %s", all[0].Before, all[0].After)
	}
	d, err := st.GetDataset(ctx, "demo", "gold")
	if err != nil || d.Cases != 4 || d.Dev+d.Holdout != 4 {
		t.Fatalf("dataset after: %+v %v", d, err)
	}

	for _, bad := range []struct {
		cases []core.Case
		want  string
	}{
		{[]core.Case{dsCase("A1", "x")}, `case id "A1" must be 1-128 characters of a-z, 0-9, '.', '_' and '-'`},
		{[]core.Case{dsCase("b1", "x"), dsCase("b1", "y")}, "case b1 appears twice"},
		{[]core.Case{{ID: "b2"}}, "case b2 has no messages"},
		{make([]core.Case, 5001), "at most 5000 cases per write"},
	} {
		if _, _, err := st.PutCases(ctx, k, "demo", "gold", bad.cases, dsAudit, false); !errors.Is(err, core.ErrInvalid) || err.Error() != bad.want {
			t.Errorf("put: %v, want %q", err, bad.want)
		}
	}
	if _, _, err := st.PutCases(ctx, k, "demo", "nope", three, dsAudit, false); !errors.Is(err, core.ErrNotFound) || err.Error() != "dataset nope not found" {
		t.Errorf("put into a missing dataset: %v", err)
	}
}

func TestPutCasesHistory(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("a1", "first"), dsCase("a2", "kept")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	between := dbNow(t, st)
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("a1", "second")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	text := func(cases []core.Case, id string) string {
		for _, c := range cases {
			if c.ID == id {
				return c.Input.Messages[0].Content[0].Text
			}
		}
		return ""
	}
	then, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{AsOf: between})
	if err != nil || text(then, "a1") != "first" || text(then, "a2") != "kept" {
		t.Fatalf("as of between the writes: %+v %v", then, err)
	}
	now, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{})
	if err != nil || text(now, "a1") != "second" || len(now) != 2 {
		t.Fatalf("now: %+v %v", now, err)
	}
	if !now[0].ValidFrom.After(between) || now[0].ValidFrom.Location() != time.UTC {
		t.Fatalf("a1's valid_from %v, want after %v and in UTC", now[0].ValidFrom, between)
	}

	beforeDelete := dbNow(t, st)
	ch, err := st.DeleteCase(ctx, "demo", "gold", "a2", dsAudit, false)
	if err != nil || ch == nil {
		t.Fatalf("delete case: %v", err)
	}
	if before, after := dsSnapshot(t, ch.Before), dsSnapshot(t, ch.After); before["cases"] != 2.0 || after["cases"] != 1.0 {
		t.Fatalf("delete case change: %s %s", ch.Before, ch.After)
	}
	now, _, _ = st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{})
	if slices.Contains(dsIDs(now), "a2") {
		t.Fatalf("a2 is live after its delete: %v", dsIDs(now))
	}
	then, _, _ = st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{AsOf: beforeDelete})
	if text(then, "a2") != "kept" {
		t.Fatalf("a2 as of before the delete: %v", dsIDs(then))
	}
	if _, err := st.DeleteCase(ctx, "demo", "gold", "a2", dsAudit, false); !errors.Is(err, core.ErrNotFound) || err.Error() != "case a2 not found in dataset gold" {
		t.Fatalf("delete a2 again: %v", err)
	}

	// Nothing is ever deleted from eval_cases: a1 has two rows, a2 one closed row.
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM eval_cases WHERE project = 'demo' AND dataset = 'gold'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d rows in eval_cases, want 3: %v", n, err)
	}
	if _, err := st.DeleteDataset(ctx, "demo", "gold", dsAudit, false); err != nil {
		t.Fatal(err)
	}
	var live int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE valid_to IS NULL) FROM eval_cases WHERE project = 'demo'`).Scan(&n, &live); err != nil || n != 3 || live != 0 {
		t.Fatalf("after deleting the dataset: %d rows, %d live: %v", n, live, err)
	}
}

// dbNow is the database's clock, between two writes.
func dbNow(t *testing.T, st *store.PG) time.Time {
	t.Helper()
	var now time.Time
	if err := st.Pool().QueryRow(context.Background(), `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

func TestCasesSealed(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	c := dsCase("s1", "my secret question")
	c.Expected = json.RawMessage(`"the secret answer"`)
	c.Recorded = &core.Response{ID: "r1", VendorModel: "small-1", FinishReason: "stop",
		Content: []core.ContentPart{{Type: "text", Text: "the secret recording"}}}
	c.Meta = core.CaseMeta{Tenant: "t1", CallID: "call-9"}
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{c}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	var in, exp, rec []byte
	var mac string
	if err := st.Pool().QueryRow(ctx, `SELECT input, expected, recorded, content_mac FROM eval_cases WHERE id = 's1'`).Scan(&in, &exp, &rec, &mac); err != nil {
		t.Fatal(err)
	}
	for name, col := range map[string][]byte{"input": in, "expected": exp, "recorded": rec} {
		if len(col) == 0 || bytes.Contains(col, []byte("secret")) {
			t.Errorf("column %s holds the text or nothing: %q", name, col)
		}
	}
	if len(mac) != 64 || strings.Contains(mac, "secret") {
		t.Errorf("content_mac %q", mac)
	}

	got, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{IDs: []string{"s1"}})
	if err != nil || len(got) != 1 {
		t.Fatalf("list: %+v %v", got, err)
	}
	g := got[0]
	if !reflect.DeepEqual(g.Input, c.Input) || string(g.Expected) != `"the secret answer"` || !reflect.DeepEqual(g.Recorded, c.Recorded) || g.Meta != c.Meta {
		t.Fatalf("read back %+v, want %+v", g, c)
	}
	if g.Split != core.CaseSplit("s1") {
		t.Fatalf("split %q, want %q", g.Split, core.CaseSplit("s1"))
	}
}

func TestListCasesPages(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	var cases []core.Case
	// c09 is held out, the other four dev.
	for _, id := range []string{"c09", "c01", "c04", "c02", "c03"} {
		cases = append(cases, dsCase(id, "q "+id))
	}
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", cases, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	var pages [][]string
	cursor := ""
	for range 5 {
		page, next, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, dsIDs(page))
		if next == "" {
			break
		}
		cursor = next
	}
	want := [][]string{{"c01", "c02"}, {"c03", "c04"}, {"c09"}}
	if !reflect.DeepEqual(pages, want) {
		t.Fatalf("pages %v, want %v", pages, want)
	}

	for _, split := range []string{core.SplitDev, core.SplitHoldout} {
		got, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{Split: split})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"c01", "c02", "c03", "c04"}
		if split == core.SplitHoldout {
			want = []string{"c09"}
		}
		if ids := dsIDs(got); !slices.Equal(ids, want) {
			t.Errorf("split %s: %v, want %v", split, ids, want)
		}
		for _, c := range got {
			if c.Split != split {
				t.Errorf("split %s answered %s on %s", split, c.Split, c.ID)
			}
		}
	}
	all, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{Split: core.SplitAll})
	if err != nil || len(all) != 5 {
		t.Fatalf("split all: %d cases, %v", len(all), err)
	}
	if _, _, err := st.ListCases(ctx, k, "demo", "nope", core.CaseFilter{}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a missing dataset: %v", err)
	}
	empty, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{IDs: []string{}})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("no ids: %#v %v", empty, err)
	}
}

func TestDatasetDryRun(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	count := func() (datasets, cases, changes int) {
		t.Helper()
		err := st.Pool().QueryRow(ctx, `SELECT (SELECT count(*) FROM eval_datasets WHERE NOT deleted), (SELECT count(*) FROM eval_cases),
			(SELECT count(*) FROM registry_changes WHERE kind = 'dataset')`).Scan(&datasets, &cases, &changes)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	d0, c0, ch0 := count()

	d, ch, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "dry", Operation: "support.reply"}, dsAudit, true)
	if err != nil || ch == nil || ch.ID != 0 || ch.Before != nil || d.Name != "dry" {
		t.Fatalf("dry create: %+v %+v %v", d, ch, err)
	}
	counts, ch, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("a1", "x"), dsCase("a2", "y")}, dsAudit, true)
	if err != nil || counts != (core.CaseCounts{Added: 2}) || ch == nil || ch.ID != 0 {
		t.Fatalf("dry put: %+v %+v %v", counts, ch, err)
	}
	if after := dsSnapshot(t, ch.After); after["cases"] != 2.0 {
		t.Fatalf("dry put after: %s", ch.After)
	}
	if d1, c1, ch1 := count(); d1 != d0 || c1 != c0 || ch1 != ch0 {
		t.Fatalf("a dry run wrote: datasets %d->%d, cases %d->%d, changes %d->%d", d0, d1, c0, c1, ch0, ch1)
	}

	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("a1", "x")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	d0, c0, ch0 = count()
	if ch, err := st.DeleteCase(ctx, "demo", "gold", "a1", dsAudit, true); err != nil || ch == nil || ch.ID != 0 {
		t.Fatalf("dry delete case: %+v %v", ch, err)
	}
	if ch, err := st.DeleteDataset(ctx, "demo", "gold", dsAudit, true); err != nil || ch == nil || ch.ID != 0 || ch.After != nil {
		t.Fatalf("dry delete dataset: %+v %v", ch, err)
	}
	if d1, c1, ch1 := count(); d1 != d0 || c1 != c0 || ch1 != ch0 {
		t.Fatalf("a dry delete wrote: datasets %d->%d, cases %d->%d, changes %d->%d", d0, d1, c0, c1, ch0, ch1)
	}
	live, _, _ := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{})
	if len(live) != 1 {
		t.Fatalf("a dry delete closed a case: %v", dsIDs(live))
	}
}

func TestLabelsDatasetSplit(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: core.LabelsDataset("helpful"), Kind: core.DatasetLabels, Rubric: "helpful"}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if core.LabelSplit("c12") != core.SplitHoldout {
		t.Fatal("the test needs LabelSplit(c12) held out")
	}
	// Each own id is on the dev side by both rules, so only the source can put it on the held-out side.
	var ids []string
	for _, id := range []string{"x1", "x2", "x3", "x4", "x5", "x6", "x7", "x8"} {
		if core.CaseSplit(id) == core.SplitDev && core.LabelSplit(id) == core.SplitDev {
			ids = append(ids, id)
		}
	}
	if len(ids) < 2 {
		t.Fatalf("too few ids on the dev side by both rules: %v", ids)
	}
	bySource := dsCase(ids[0], "labelled")
	bySource.Meta.SourceCase = "c12"
	byCall := dsCase(ids[1], "labelled")
	byCall.Meta.CallID = "c12"
	if _, _, err := st.PutCases(ctx, k, "demo", "labels.helpful", []core.Case{bySource, byCall}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	got, _, err := st.ListCases(ctx, k, "demo", "labels.helpful", core.CaseFilter{})
	if err != nil || len(got) != 2 {
		t.Fatalf("list: %+v %v", got, err)
	}
	for _, c := range got {
		if c.Split != core.SplitHoldout {
			t.Errorf("%s: split %s, want holdout by LabelSplit(c12)", c.ID, c.Split)
		}
	}
	d, err := st.GetDataset(ctx, "demo", "labels.helpful")
	if err != nil || d.Holdout != 2 || d.Dev != 0 || d.Kind != core.DatasetLabels || d.Rubric != "helpful" {
		t.Fatalf("labels dataset: %+v %v", d, err)
	}
}

func TestDatasetChangeRowHoldsNoText(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	c := dsCase("t1", "words never logged")
	c.Expected = json.RawMessage(`"an answer never logged"`)
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{c}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteCase(ctx, "demo", "gold", "t1", dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteDataset(ctx, "demo", "gold", dsAudit, false); err != nil {
		t.Fatal(err)
	}
	allowed := []string{"kind", "operation", "rubric", "description", "cases", "dev", "holdout"}
	rows := dsChanges(t, st, "gold")
	if len(rows) != 4 {
		t.Fatalf("%d change rows, want 4 (create, put, delete case, delete)", len(rows))
	}
	for _, ch := range rows {
		for _, raw := range []json.RawMessage{ch.Before, ch.After} {
			if raw == nil {
				continue
			}
			if bytes.Contains(raw, []byte("never logged")) || bytes.Contains(raw, []byte("t1")) {
				t.Errorf("change %d holds case text or ids: %s", ch.ID, raw)
			}
			for key := range dsSnapshot(t, raw) {
				if !slices.Contains(allowed, key) {
					t.Errorf("change %d holds %q: %s", ch.ID, key, raw)
				}
			}
		}
	}
	if rows[0].After != nil || rows[0].Before == nil {
		t.Errorf("the delete's change: before %s after %s; want after null", rows[0].Before, rows[0].After)
	}
}

func TestListDatasets(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "alpha", Operation: "support.reply"}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("c09", "x"), dsCase("c01", "y")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListDatasets(ctx, "demo")
	if err != nil || len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "gold" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if g := list[1]; g.Cases != 2 || g.Dev != 1 || g.Holdout != 1 {
		t.Fatalf("gold counts: %+v (c09 is held out, c01 dev)", g)
	}
	if a := list[0]; a.Cases != 0 || a.Dev != 0 || a.Holdout != 0 {
		t.Fatalf("alpha counts: %+v", a)
	}
	newProject(t, st, "empty")
	none, err := st.ListDatasets(ctx, "empty")
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("empty project: %#v %v", none, err)
	}
}

// A dataset's subject: trace and session datasets name no operation, a call dataset needs one, and another
// subject for a live name is the conflict.
func TestDatasetSubject(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	d, ch, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "agent-gold", Subject: core.SubjectTrace}, dsAudit, false)
	if err != nil || ch == nil || d.Subject != core.SubjectTrace || d.Operation != "" || d.Kind != core.DatasetCases {
		t.Fatalf("create a trace dataset: %+v %+v %v", d, ch, err)
	}
	if after := dsSnapshot(t, dsChanges(t, st, "agent-gold")[0].After); after["subject"] != "trace" {
		t.Errorf("the change's after: %v", after)
	}
	if after := dsSnapshot(t, dsChanges(t, st, "gold")[0].After); after["subject"] != nil {
		t.Errorf("a call dataset's change names its subject: %v", after)
	}
	got, err := st.GetDataset(ctx, "demo", "agent-gold")
	if err != nil || got.Subject != core.SubjectTrace {
		t.Fatalf("get: %+v %v", got, err)
	}
	all, err := st.ListDatasets(ctx, "demo")
	if err != nil || len(all) != 2 || all[0].Name != "agent-gold" || all[0].Subject != "trace" || all[1].Subject != core.SubjectCall {
		t.Fatalf("list: %+v %v", all, err)
	}
	if again, ch, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "agent-gold", Subject: core.SubjectTrace}, dsAudit, false); err != nil || ch != nil || again.Subject != "trace" {
		t.Fatalf("create again: %+v %+v %v", again, ch, err)
	}
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "agent-gold", Subject: core.SubjectSession}, dsAudit, false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("another subject: %v, want the conflict", err)
	}
	for _, c := range []struct {
		d    core.Dataset
		want string
	}{
		{core.Dataset{Name: "x", Subject: core.SubjectTrace, Operation: "support.reply"}, "a trace dataset names no operation"},
		{core.Dataset{Name: "x", Subject: core.SubjectSession, Operation: "support.reply"}, "a session dataset names no operation"},
		{core.Dataset{Name: "x", Subject: core.SubjectCall}, "a cases dataset needs an operation"},
		{core.Dataset{Name: "x", Subject: "robot", Operation: "support.reply"}, "dataset subject must be call, trace or session"},
	} {
		if _, _, err := st.CreateDataset(ctx, "demo", c.d, dsAudit, false); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.d, err, c.want)
		}
	}
}

// A trace case keeps its transcript sealed; a call case's MAC is evals 03's; each dataset holds its own subject's
// cases only; a revert keeps the transcript.
func TestTraceCaseStorage(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "agent-gold", Subject: core.SubjectTrace}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	const id = "t-0af7651916cd43dd8448eb211c80319c"
	tr := &core.TraceTranscript{TraceID: "0af7651916cd43dd8448eb211c80319c", Input: "Where is order 1234?", Output: "Order 1234 ships today.",
		DurationMS: 2000, Steps: []core.TranscriptStep{{SpanID: "00f067aa0ba90204", Depth: 1, Type: "tool", Name: "execute_tool refund",
			Status: "error", Input: `{"order_id":"1234"}`}}}
	c := dsCase(id, "Where is order 1234?")
	c.Trace, c.Meta.TraceID = tr, tr.TraceID
	if counts, _, err := st.PutCases(ctx, k, "demo", "agent-gold", []core.Case{c}, dsAudit, false); err != nil || counts.Added != 1 {
		t.Fatalf("put: %+v %v", counts, err)
	}
	if counts, _, err := st.PutCases(ctx, k, "demo", "agent-gold", []core.Case{c}, dsAudit, false); err != nil || counts.Unchanged != 1 {
		t.Fatalf("put again: %+v %v", counts, err)
	}
	read := func() *core.TraceTranscript {
		t.Helper()
		cases, _, err := st.ListCases(ctx, k, "demo", "agent-gold", core.CaseFilter{})
		if err != nil || len(cases) != 1 || cases[0].ID != id {
			t.Fatalf("list: %+v %v", cases, err)
		}
		return cases[0].Trace
	}
	if got := read(); !reflect.DeepEqual(got, tr) {
		t.Fatalf("transcript %+v, want %+v", got, tr)
	}
	var raw []byte
	var mac string
	if err := st.Pool().QueryRow(ctx, `SELECT trace, content_mac FROM eval_cases WHERE project = 'demo' AND dataset = 'agent-gold'
		AND valid_to IS NULL`).Scan(&raw, &mac); err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal(c.Input)
	meta, _ := json.Marshal(c.Meta)
	if len(raw) == 0 || bytes.Contains(raw, []byte("order 1234")) || bytes.Contains(raw, []byte("refund")) ||
		mac == k.MAC("demo", []byte("case"), in, nil, nil, meta) {
		t.Fatalf("the trace column is not sealed, or the MAC leaves the transcript out: %q", raw)
	}

	// A call case fingerprints exactly as before, and keeps no transcript.
	call := dsCase("c-plain", "hello")
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{call}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	raw = []byte("x")
	if err := st.Pool().QueryRow(ctx, `SELECT trace, content_mac FROM eval_cases WHERE project = 'demo' AND dataset = 'gold'
		AND id = 'c-plain'`).Scan(&raw, &mac); err != nil {
		t.Fatal(err)
	}
	in, _ = json.Marshal(call.Input)
	meta, _ = json.Marshal(call.Meta)
	if raw != nil || mac != k.MAC("demo", []byte("case"), in, nil, nil, meta) {
		t.Fatalf("a call case: trace %q, mac %s", raw, mac)
	}

	for _, w := range []struct {
		dataset string
		c       core.Case
		want    string
	}{
		{"gold", c, "case " + id + " has a trace: dataset gold holds call cases"},
		{"agent-gold", call, "case c-plain has no trace: dataset agent-gold holds trace cases"},
	} {
		if _, _, err := st.PutCases(ctx, k, "demo", w.dataset, []core.Case{w.c}, dsAudit, false); !errors.Is(err, core.ErrInvalid) || err.Error() != w.want {
			t.Errorf("%s into %s: %v, want %q", w.c.ID, w.dataset, err, w.want)
		}
	}

	changed := *tr
	changed.Output = "Order 1234 ships tomorrow."
	c.Trace = &changed
	if counts, _, err := st.PutCases(ctx, k, "demo", "agent-gold", []core.Case{c}, dsAudit, false); err != nil || counts.Changed != 1 {
		t.Fatalf("change the transcript: %+v %v", counts, err)
	}
	if got := read(); got.Output != changed.Output {
		t.Fatalf("changed transcript %+v", got)
	}
	if counts, _, err := st.RevertDataset(ctx, "demo", "agent-gold", time.Time{}, dsAudit, false); err != nil || counts.Changed != 1 {
		t.Fatalf("revert: %+v %v", counts, err)
	}
	if got := read(); !reflect.DeepEqual(got, tr) {
		t.Fatalf("after the revert: %+v, want %+v", got, tr)
	}
}

// A description or a meta value with a NUL, an escape sequence or bytes that are not UTF-8 is refused as
// invalid, not left to Postgres; a meta value is at most 256 bytes; a description keeps its newlines and tabs.
func TestDatasetTextChecks(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	for _, desc := range []string{"a\x00b", "red \x1b[31mtext", "bad \xff byte"} {
		_, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "notes", Operation: "support.reply", Description: desc}, dsAudit, false)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != "description must be text with no control characters but newline and tab" {
			t.Errorf("description %q: %v", desc, err)
		}
	}
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "notes", Operation: "support.reply", Description: "line one\n\tline two"}, dsAudit, false); err != nil {
		t.Fatalf("a description with a newline and a tab: %v", err)
	}
	for _, c := range []struct {
		meta core.CaseMeta
		want string
	}{
		{core.CaseMeta{Tenant: "acme\x00"}, "case a1: meta.tenant must be at most 256 bytes of text with no control characters"},
		{core.CaseMeta{Entity: "e\x1b[2J"}, "case a1: meta.entity must be at most 256 bytes of text with no control characters"},
		{core.CaseMeta{Unit: strings.Repeat("u", 257)}, "case a1: meta.unit must be at most 256 bytes of text with no control characters"},
		{core.CaseMeta{SourceCase: "\xff"}, "case a1: meta.source_case must be at most 256 bytes of text with no control characters"},
	} {
		bad := dsCase("a1", "one")
		bad.Meta = c.meta
		if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{bad}, dsAudit, false); !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("meta %+v: %v, want %q", c.meta, err, c.want)
		}
	}
	good := dsCase("a1", "one")
	good.Meta = core.CaseMeta{Tenant: "acme", Unit: strings.Repeat("u", 256)}
	if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{good}, dsAudit, false); err != nil {
		t.Fatalf("meta of 256 bytes: %v", err)
	}
}

// A write dates its rows with the time it holds the project's lock, not the time its transaction began: a
// write that waited behind another one dates its cases, and its change row, after the wait.
func TestCaseTimeAfterLock(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	hold, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('bobr.changes'), hashtext('demo'))"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("a1", "one")}, dsAudit, false)
		done <- err
	}()
	// Wait until the write waits for the lock.
	for deadline := time.Now().Add(10 * time.Second); ; {
		var waiting int
		if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the write never waited for the project's lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	during := dbNow(t, st)
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	cases, _, err := st.ListCases(ctx, k, "demo", "gold", core.CaseFilter{})
	if err != nil || len(cases) != 1 {
		t.Fatalf("list: %+v %v", cases, err)
	}
	if !cases[0].ValidFrom.After(during) {
		t.Fatalf("a1's valid_from %v is not after %v, a time while the write waited for the lock", cases[0].ValidFrom, during)
	}
	if ch := dsChanges(t, st, "gold"); len(ch) == 0 || !ch[0].CreatedAt.Equal(cases[0].ValidFrom) {
		t.Fatalf("the write's change row %+v is not dated with a1's valid_from %v", ch, cases[0].ValidFrom)
	}
}

// In a labels dataset, a write merges each example's labels into the ones it holds: another labeler's
// label is kept, the same labeler's is replaced.
func TestPutCasesMergesLabels(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: core.LabelsDataset("helpful"), Kind: core.DatasetLabels, Rubric: "helpful"}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	put := func(labels ...core.CaseLabel) {
		t.Helper()
		c := dsCase("x1", "labelled")
		c.Meta.SourceCase = "c01"
		var err error
		if c.Expected, err = json.Marshal(labels); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.PutCases(ctx, k, "demo", "labels.helpful", []core.Case{c}, dsAudit, false); err != nil {
			t.Fatal(err)
		}
	}
	put(core.CaseLabel{Labeler: "ann", Choices: map[string]string{"helpful": "yes"}, At: at})
	put(core.CaseLabel{Labeler: "bob", Choices: map[string]string{"helpful": "no"}, At: at})
	put(core.CaseLabel{Labeler: "ann", Choices: map[string]string{"helpful": "partly"}, At: at})
	got, _, err := st.ListCases(ctx, k, "demo", "labels.helpful", core.CaseFilter{})
	if err != nil || len(got) != 1 {
		t.Fatalf("list: %+v %v", got, err)
	}
	var labels []core.CaseLabel
	if err := json.Unmarshal(got[0].Expected, &labels); err != nil {
		t.Fatal(err)
	}
	want := []core.CaseLabel{
		{Labeler: "ann", Choices: map[string]string{"helpful": "partly"}, At: at},
		{Labeler: "bob", Choices: map[string]string{"helpful": "no"}, At: at},
	}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("labels %+v, want %+v", labels, want)
	}
}
