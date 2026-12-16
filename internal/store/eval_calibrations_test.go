// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// calibration is a calibration of judge helpful at version, with one criterion's numbers.
func calibration(version int64, status string) core.Calibration {
	kappa, lower, upper, acc := 0.9, 0.7, 1.0, 0.95
	yes := 1.0
	same := false
	return core.Calibration{ID: core.NewID(), Project: "demo", Judge: "helpful", JudgeVersion: version, RubricVersion: 3,
		JudgeModelVersion: 4, Status: status, Reason: "criterion helpful: 9 of 10 held-out labels",
		Metrics: core.CalibrationMetrics{
			Criteria: []core.CriterionMetrics{{Criterion: "helpful", HeldOut: 19, Kappa: &kappa, KappaLower: &lower, KappaUpper: &upper,
				Accuracy: &acc, Choices: []string{"yes", "no"}, Confusion: [][]int{{17, 0}, {1, 1}},
				Precision: map[string]*float64{"yes": &yes, "no": nil}, Recall: map[string]*float64{"yes": &yes, "no": nil},
				Codes: map[string]*float64{"invented_fact": nil}}},
			PeopleItems: 2, Bias: core.CalibrationBias{SameFamily: &same}, Dev: core.CalibrationDev{Pairs: 14, Disagreements: 1, GraderErrors: 1},
			ChoiceKeys: map[string][]string{"helpful": {"yes", "no"}},
		}}
}

// statusRow is a judge_status change row from before to after.
func statusRow(c core.Calibration, before string) *core.Change {
	b, _ := json.Marshal(map[string]string{"status": before})
	a, _ := json.Marshal(map[string]string{"status": c.Status, "reason": c.Reason, "calibration": c.ID})
	return &core.Change{Project: "demo", Kind: core.KindJudgeStatus, Name: c.Judge, Version: c.JudgeVersion, Before: b, After: a,
		Reason: "calibration " + c.ID, Actor: "evals", ActorKind: "system"}
}

func judgeStatusRows(t *testing.T, st *store.PG) []core.Change {
	t.Helper()
	rows, err := st.ListChanges(context.Background(), "demo", core.KindJudgeStatus, "helpful", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestPutCalibrationWithStatusChange(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	run := runFixture(t, st)
	c := calibration(2, core.JudgeGate)
	c.RunID = run.ID
	ch := statusRow(c, core.JudgeUncalibrated)
	if err := st.PutCalibration(ctx, c, "", ch); err != nil {
		t.Fatal(err)
	}
	if ch.ID == 0 || ch.CreatedAt.IsZero() {
		t.Fatalf("the change's id %d and time %v were not filled", ch.ID, ch.CreatedAt)
	}
	rows := judgeStatusRows(t, st)
	if len(rows) != 1 || rows[0].ID != ch.ID || rows[0].Kind != core.KindJudgeStatus || rows[0].ActorKind != "system" ||
		rows[0].Actor != "evals" || rows[0].Version != 2 || rows[0].Reason != "calibration "+c.ID {
		t.Fatalf("judge_status rows %+v, want the one written as %+v", rows, ch)
	}
	var after map[string]string
	if err := json.Unmarshal(rows[0].After, &after); err != nil || after["status"] != core.JudgeGate || after["calibration"] != c.ID {
		t.Fatalf("after %s: %v", rows[0].After, err)
	}

	got, err := st.LatestCalibration(ctx, "demo", "helpful", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("created_at was not read")
	}
	c.CreatedAt = got.CreatedAt
	if !reflect.DeepEqual(*got, c) {
		t.Fatalf("read back\n%+v\nwant\n%+v", *got, c)
	}

	// Without a change: the calibration only.
	again := calibration(2, core.JudgeGate)
	if err := st.PutCalibration(ctx, again, c.ID, nil); err != nil {
		t.Fatal(err)
	}
	if rows := judgeStatusRows(t, st); len(rows) != 1 {
		t.Fatalf("%d judge_status rows after a write with no change, want 1", len(rows))
	}
	if err := st.PutCalibration(ctx, calibration(2, "unknown"), again.ID, nil); err == nil || errors.Is(err, core.ErrConflict) {
		t.Fatalf("a calibration with an unknown status: %v, want refused by its status", err)
	}
	if err := st.PutCalibration(ctx, core.Calibration{ID: "not-an-id", Project: "demo", Judge: "helpful", Status: core.JudgeGate}, "", nil); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a calibration with a bad id: %v, want invalid", err)
	}
}

func TestPutCalibrationRollsBackTogether(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	c := calibration(1, core.JudgeAdvisory)
	ch := statusRow(c, core.JudgeUncalibrated)
	ch.Project = "nowhere" // the change row's project does not exist: the transaction fails as a whole
	if err := st.PutCalibration(ctx, c, "", ch); err == nil {
		t.Fatal("a change row of a project that does not exist was written")
	}
	if _, err := st.LatestCalibration(ctx, "demo", "helpful", 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the calibration of a failed write: %v, want not found", err)
	}
}

func TestLatestAndListCalibrations(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	var written []core.Calibration
	latest := map[int64]string{}
	for _, v := range []int64{1, 2, 1, 2} {
		c := calibration(v, core.JudgeAdvisory)
		if err := st.PutCalibration(ctx, c, latest[v], nil); err != nil {
			t.Fatal(err)
		}
		written = append(written, c)
		latest[v] = c.ID
	}
	other := calibration(1, core.JudgeGate)
	other.Judge = "tone"
	if err := st.PutCalibration(ctx, other, "", nil); err != nil {
		t.Fatal(err)
	}

	for v, want := range map[int64]string{1: written[2].ID, 2: written[3].ID} {
		got, err := st.LatestCalibration(ctx, "demo", "helpful", v)
		if err != nil || got.ID != want {
			t.Fatalf("latest of v%d: %+v %v, want %s", v, got, err, want)
		}
	}
	if _, err := st.LatestCalibration(ctx, "demo", "helpful", 3); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("latest of v3: %v, want not found", err)
	}

	list, err := st.ListCalibrations(ctx, "demo", "helpful", 0)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	want := []string{written[3].ID, written[2].ID, written[1].ID, written[0].ID}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("list %v, want newest first %v", ids, want)
	}
	if list, err := st.ListCalibrations(ctx, "demo", "helpful", 2); err != nil || len(list) != 2 || list[0].ID != written[3].ID {
		t.Fatalf("list with limit 2: %d calibrations, %v", len(list), err)
	}
	if list, err := st.ListCalibrations(ctx, "demo", "nobody", 0); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("list of a judge with none: %v %v, want an empty list", list, err)
	}
}

// CalibrationFor answers the newest calibration of exactly the judge version, rubric version and model version
// asked, whatever is newer on another rubric or model version; under the name asked, else under the live judge that
// name is a former name of. A former name whose judge is gone is no one's.
func TestCalibrationFor(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	evalsPut(t, st, core.KindModel, "judge-1", evalsModel)
	evalsPut(t, st, core.KindRubric, "helpful", evalsRubric)
	evalsPut(t, st, core.KindJudge, "helpful", evalsJudge)
	measured, reworded, again := calibration(2, core.JudgeGate), calibration(2, core.JudgeGate), calibration(2, core.JudgeAdvisory)
	reworded.RubricVersion = 4
	prev := ""
	for _, c := range []core.Calibration{measured, reworded, again} {
		if err := st.PutCalibration(ctx, c, prev, nil); err != nil {
			t.Fatal(err)
		}
		prev = c.ID
	}
	check := func(when, judge string, rubric, model int64, want string) {
		t.Helper()
		got, err := st.CalibrationFor(ctx, "demo", judge, 2, rubric, model)
		switch {
		case want == "" && !errors.Is(err, core.ErrNotFound):
			t.Errorf("%s, %s v2 on rubric %d and model %d: %+v %v, want not found", when, judge, rubric, model, got, err)
		case want != "" && (err != nil || got.ID != want):
			t.Errorf("%s, %s v2 on rubric %d and model %d: %+v %v, want %s", when, judge, rubric, model, got, err, want)
		}
	}
	check("as written", "helpful", 3, 4, again.ID)
	check("as written", "helpful", 4, 4, reworded.ID)
	check("as written", "helpful", 3, 5, "")
	check("before any rename", "old-name", 3, 4, "")

	if err := st.RecordRename(ctx, "demo", core.KindJudge, "old-name", "helpful"); err != nil {
		t.Fatal(err)
	}
	check("old-name is a former name of helpful", "old-name", 3, 4, again.ID)
	check("old-name is a former name of helpful", "old-name", 3, 5, "")

	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindJudge, Name: "helpful", Delete: true,
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	check("helpful is deleted", "old-name", 3, 4, "")
	check("helpful is deleted", "helpful", 3, 4, again.ID)
}

// Two calibrations of one judge version read the same latest calibration: the second write is refused, with
// nothing written, so its judge_status row is never one read against an older calibration.
func TestPutCalibrationRefusesAStaleRead(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	first, second := calibration(2, core.JudgeGate), calibration(2, core.JudgeAdvisory)
	if err := st.PutCalibration(ctx, first, "", statusRow(first, core.JudgeUncalibrated)); err != nil {
		t.Fatal(err)
	}
	// second was measured when the judge had no calibration, so its row says uncalibrated to advisory.
	if err := st.PutCalibration(ctx, second, "", statusRow(second, core.JudgeUncalibrated)); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("a write after a stale read: %v, want a conflict", err)
	}
	if got, err := st.LatestCalibration(ctx, "demo", "helpful", 2); err != nil || got.ID != first.ID {
		t.Fatalf("latest after the refused write: %+v %v, want %s", got, err, first.ID)
	}
	if rows := judgeStatusRows(t, st); len(rows) != 1 {
		t.Fatalf("%d judge_status rows, want the first write's only", len(rows))
	}
	// Read again: gate to advisory.
	if err := st.PutCalibration(ctx, second, first.ID, statusRow(second, core.JudgeGate)); err != nil {
		t.Fatal(err)
	}
	if got, err := st.LatestCalibration(ctx, "demo", "helpful", 2); err != nil || got.ID != second.ID {
		t.Fatalf("latest: %+v %v, want %s", got, err, second.ID)
	}
	// Another version's calibrations are not this one's.
	if err := st.PutCalibration(ctx, calibration(3, core.JudgeGate), "", nil); err != nil {
		t.Fatalf("the first calibration of v3: %v", err)
	}
}
