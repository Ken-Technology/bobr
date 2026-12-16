// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/store"
)

var evalAudit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}

// rowCount answers the count(*) query q.
func rowCount(t *testing.T, st *store.PG, q string) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// wantCounts checks each count(*) query of want.
func wantCounts(t *testing.T, st *store.PG, want map[string]int) {
	t.Helper()
	for q, n := range want {
		if got := rowCount(t, st, q); got != n {
			t.Errorf("%s = %d, want %d", q, got, n)
		}
	}
}

// execAll runs each statement of qs, which must succeed.
func execAll(t *testing.T, st *store.PG, qs ...string) {
	t.Helper()
	for _, q := range qs {
		if _, err := st.Pool().Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestRenameMovesSuiteAndJudgeState(t *testing.T) {
	ctx := context.Background()
	// refsStore writes vendor fake-a, model small-1, group support and operation support.reply to project demo; the
	// evals fixtures add model judge-1, rubric helpful, judge helpful (version 1) and a suite whose judge scorer
	// names judge helpful.
	st := refsStore(t)
	evalsPut(t, st, core.KindModel, "judge-1", evalsModel)
	evalsPut(t, st, core.KindRubric, "helpful", evalsRubric)
	evalsPut(t, st, core.KindJudge, "helpful", evalsJudge)
	evalsPut(t, st, core.KindSuite, "support-quality", evalsSuite)
	execAll(t, st,
		`INSERT INTO eval_runs (id, project, kind, suite, suite_version, specs, candidates, executor, status, cap_usd, created_by, created_by_kind)
			VALUES (gen_random_uuid(), 'demo', 'run', 'support-quality', 1, '{}', '[]', 'server', 'done', 1, 'admin', 'key')`,
		`INSERT INTO eval_runs (id, project, kind, suite, suite_version, specs, candidates, executor, status, cap_usd, created_by, created_by_kind)
			VALUES (gen_random_uuid(), 'demo', 'online', 'support-quality', 1, '{}', '[]', 'server', 'running', 1, 'admin', 'key')`,
		`INSERT INTO eval_scores (id, project, call_id, name, source, judge, judge_version, state)
			VALUES (gen_random_uuid(), 'demo', gen_random_uuid(), 'helpful', 'judge', 'helpful', 1, 'scored')`,
		`INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version, judge_model_version, metrics, status)
			VALUES (gen_random_uuid(), 'demo', 'helpful', 1, 1, 1, '{}', 'gate')`,
		`INSERT INTO registry_changes (project, kind, name, version, after, reason, actor, actor_kind, created_at)
			VALUES ('demo', 'judge_status', 'helpful', 1, '{"status":"gate"}', 'test', 'evals', 'system', now())`,
	)

	// A suite is named by nothing: it renames alone, and its runs, the online one too, move with it.
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindSuite, "support-quality", "help-quality", evalsSuite)}); err != nil {
		t.Fatalf("rename suite: %v", err)
	}
	// A judge is named by the suite's scorer: the rename route writes both in one batch, as here.
	renamed := strings.Replace(evalsSuite, `"judge":"helpful"`, `"judge":"kind-judge"`, 1)
	_, changes, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindJudge, "helpful", "kind-judge", evalsJudge),
		objPut(core.KindSuite, "help-quality", renamed)})
	if err != nil {
		t.Fatalf("rename judge: %v", err)
	}
	if changes[0].Name != "kind-judge" || changes[0].Version != 2 || changes[0].RenamedFrom != "helpful" {
		t.Fatalf("the judge's rename change: %+v", changes[0])
	}
	wantCounts(t, st, map[string]int{
		`SELECT count(*) FROM eval_runs WHERE project = 'demo' AND suite = 'help-quality'`:                               2,
		`SELECT count(*) FROM eval_runs WHERE project = 'demo' AND suite = 'support-quality'`:                            0,
		`SELECT count(*) FROM eval_scores WHERE project = 'demo' AND judge = 'kind-judge'`:                               1,
		`SELECT count(*) FROM eval_calibrations WHERE project = 'demo' AND judge = 'kind-judge'`:                         2,
		`SELECT count(*) FROM registry_changes WHERE project = 'demo' AND kind = 'judge_status' AND name = 'kind-judge'`: 1,
		`SELECT count(*) FROM registry_changes WHERE project = 'demo' AND kind = 'judge_status' AND name = 'helpful'`:    0,
		// The rename keeps the judge's spec, so its verdicts of version 1 are reused at version 2.
		`SELECT count(*) FROM eval_scores WHERE project = 'demo' AND judge = 'kind-judge' AND judge_version = 2`: 1,
	})
	// A calibrated judge stays calibrated: its calibration belongs to the version the rename wrote.
	cal, err := st.LatestCalibration(ctx, "demo", "kind-judge", 2)
	if err != nil || cal.Status != core.JudgeGate {
		t.Fatalf("the renamed judge's calibration: %+v %v", cal, err)
	}
}

// A rename that also changes the spec makes another judge: its calibration and verdicts stay with the version that
// earned them.
func TestRenameJudgeWithNewSpecKeepsCalibrationVersion(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	evalsPut(t, st, core.KindModel, "judge-1", evalsModel)
	evalsPut(t, st, core.KindRubric, "helpful", evalsRubric)
	evalsPut(t, st, core.KindJudge, "helpful", evalsJudge)
	execAll(t, st, `INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version, judge_model_version, metrics, status)
		VALUES (gen_random_uuid(), 'demo', 'helpful', 1, 1, 1, '{}', 'gate')`)
	panel := `{"rubric":"helpful","kind":"classify","panel":["judge-1","small-1"]}`
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindJudge, "helpful", "kind-judge", panel)}); err != nil {
		t.Fatalf("rename judge with a new spec: %v", err)
	}
	if _, err := st.LatestCalibration(ctx, "demo", "kind-judge", 2); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("version 2 is another judge, so it has no calibration: %v", err)
	}
	if _, err := st.LatestCalibration(ctx, "demo", "kind-judge", 1); err != nil {
		t.Fatalf("version 1's calibration moved to the new name: %v", err)
	}
}

// A run that copied judge helpful v1 finds the calibration it ran with after the judge is renamed to kind-judge, and
// after it is renamed back; the judge stays calibrated at each version a rename writes, and another rubric or model
// version is not what the run ran.
func TestRenameJudgeKeepsPastRunsCalibration(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	evalsPut(t, st, core.KindModel, "judge-1", evalsModel)
	evalsPut(t, st, core.KindRubric, "helpful", evalsRubric)
	evalsPut(t, st, core.KindJudge, "helpful", evalsJudge)
	execAll(t, st, `INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version, judge_model_version, metrics, status)
		VALUES (gen_random_uuid(), 'demo', 'helpful', 1, 1, 1, '{}', 'gate')`)
	ran := func(when, judge string, version int64) {
		t.Helper()
		c, err := st.CalibrationFor(ctx, "demo", judge, version, 1, 1)
		if err != nil || c.Status != core.JudgeGate || c.JudgeVersion != version {
			t.Errorf("%s, a run that copied %s v%d: %+v %v, want its gate calibration", when, judge, version, c, err)
		}
	}
	ran("before the rename", "helpful", 1)

	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindJudge, "helpful", "kind-judge", evalsJudge)}); err != nil {
		t.Fatalf("rename judge: %v", err)
	}
	ran("after the rename", "helpful", 1)
	if cal, err := st.LatestCalibration(ctx, "demo", "kind-judge", 2); err != nil || cal.Status != core.JudgeGate {
		t.Fatalf("the renamed judge at the version the rename wrote: %+v %v", cal, err)
	}

	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindJudge, "kind-judge", "helpful", evalsJudge)}); err != nil {
		t.Fatalf("rename back: %v", err)
	}
	ran("after renaming back", "helpful", 1)
	ran("after renaming back", "kind-judge", 2)
	if cal, err := st.LatestCalibration(ctx, "demo", "helpful", 3); err != nil || cal.Status != core.JudgeGate {
		t.Fatalf("the judge renamed back, at v3: %+v %v", cal, err)
	}
	for _, v := range [][2]int64{{2, 1}, {1, 2}} {
		if _, err := st.CalibrationFor(ctx, "demo", "helpful", 1, v[0], v[1]); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("rubric version %d, model version %d: %v, want not found", v[0], v[1], err)
		}
	}
	// Each version keeps one row: the copies are not copied again.
	wantCounts(t, st, map[string]int{
		`SELECT count(*) FROM eval_calibrations WHERE project = 'demo' AND judge = 'helpful' AND judge_version = 1`: 1,
		`SELECT count(*) FROM eval_calibrations WHERE project = 'demo' AND judge = 'helpful' AND judge_version = 2`: 1,
		`SELECT count(*) FROM eval_calibrations WHERE project = 'demo' AND judge = 'helpful' AND judge_version = 3`: 1,
	})
}

// CalibrationFor answers the newest calibration taken on exactly the judge version, rubric version and model version
// asked, whatever is newer on others; through a former name only while the judge it names is live.
func TestCalibrationForReadsWhatARunRan(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	evalsPut(t, st, core.KindModel, "judge-1", evalsModel)
	evalsPut(t, st, core.KindRubric, "helpful", evalsRubric)
	evalsPut(t, st, core.KindJudge, "helpful", evalsJudge)
	execAll(t, st, `INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version, judge_model_version, metrics, status, reason, created_at)
		VALUES (gen_random_uuid(), 'demo', 'helpful', 1, 1, 1, '{}', 'gate', 'first', now() - interval '3 hours'),
		       (gen_random_uuid(), 'demo', 'helpful', 1, 1, 1, '{}', 'advisory', 'again', now() - interval '2 hours'),
		       (gen_random_uuid(), 'demo', 'helpful', 1, 2, 1, '{}', 'gate', 'reworded', now() - interval '1 hour')`)
	want := func(judge string, rubricVersion, modelVersion int64, reason string) {
		t.Helper()
		c, err := st.CalibrationFor(ctx, "demo", judge, 1, rubricVersion, modelVersion)
		if reason == "" {
			if !errors.Is(err, core.ErrNotFound) {
				t.Errorf("%s v1 on rubric %d, model %d: %+v %v, want not found", judge, rubricVersion, modelVersion, c, err)
			}
			return
		}
		if err != nil || c.Reason != reason || c.Judge != "helpful" {
			t.Errorf("%s v1 on rubric %d, model %d: %+v %v, want helpful's %q", judge, rubricVersion, modelVersion, c, err, reason)
		}
	}
	want("helpful", 1, 1, "again")
	want("helpful", 2, 1, "reworded")
	want("helpful", 1, 2, "")
	want("old-helpful", 1, 1, "")

	if err := st.RecordRename(ctx, "demo", core.KindJudge, "old-helpful", "helpful"); err != nil {
		t.Fatal(err)
	}
	want("old-helpful", 1, 1, "again")
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindJudge, Name: "helpful", Delete: true, Reason: "test",
		Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	want("old-helpful", 1, 1, "") // a former name of a deleted judge is no one's
	want("helpful", 1, 1, "again")
}

// datasetStore is a store with project demo, its vendor, model, group and operation support.reply, datasets
// support-gold (one case), support-silver and old-set (deleted).
func datasetStore(t *testing.T) *store.PG {
	t.Helper()
	ctx := context.Background()
	st := refsStore(t)
	for _, name := range []string{"support-gold", "support-silver", "old-set"} {
		if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: name, Operation: "support.reply"}, evalAudit, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.DeleteDataset(ctx, "demo", "old-set", evalAudit, false); err != nil {
		t.Fatal(err)
	}
	execAll(t, st, `INSERT INTO eval_cases (project, dataset, id, valid_from, split, content_mac, input)
		VALUES ('demo', 'support-gold', 'c1', now(), 'dev', 'mac', '\x00'::bytea)`)
	return st
}

func TestRenameDataset(t *testing.T) {
	ctx := context.Background()
	st := datasetStore(t)
	set, changes, err := st.RenameDataset(ctx, "demo", "support-gold", "support-gold-v2", evalAudit, true)
	if err != nil || len(changes) != 1 || changes[0].ID != 0 || set != nil {
		t.Fatalf("dry run: %+v %+v %v", set, changes, err)
	}
	if _, err := st.GetDataset(ctx, "demo", "support-gold"); err != nil {
		t.Fatalf("the dry run renamed it: %v", err)
	}
	set, changes, err = st.RenameDataset(ctx, "demo", "support-gold", "support-gold-v2", evalAudit, false)
	if err != nil || set != nil || len(changes) != 1 || changes[0].Kind != core.KindDataset || changes[0].ID == 0 ||
		changes[0].Name != "support-gold-v2" || changes[0].RenamedFrom != "support-gold" || changes[0].Version != 2 {
		t.Fatalf("rename: %+v %+v %v", set, changes, err)
	}
	d, err := st.GetDataset(ctx, "demo", "support-gold-v2")
	if err != nil || d.Cases != 1 || d.Operation != "support.reply" {
		t.Fatalf("the renamed dataset: %+v %v", d, err)
	}
	if _, err := st.GetDataset(ctx, "demo", "support-gold"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the old name: %v", err)
	}
	// The history moved: the create and the rename, under the new name.
	hist, err := st.ListChanges(ctx, "demo", core.KindDataset, "support-gold-v2", 0, 10)
	if err != nil || len(hist) != 2 {
		t.Fatalf("the history under the new name: %+v %v", hist, err)
	}
	wantCounts(t, st, map[string]int{
		`SELECT count(*) FROM registry_changes WHERE project = 'demo' AND kind = 'dataset' AND name = 'support-gold'`: 0,
	})
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if cur, ok := snap.FormerNames.Current(core.KindDataset, "support-gold"); !ok || cur != "support-gold-v2" {
		t.Fatalf("former name: %q %v", cur, ok)
	}
	// Renaming it back undoes the rename.
	if _, _, err := st.RenameDataset(ctx, "demo", "support-gold-v2", "support-gold", evalAudit, false); err != nil {
		t.Fatalf("rename back: %v", err)
	}
	if d, err := st.GetDataset(ctx, "demo", "support-gold"); err != nil || d.Cases != 1 {
		t.Fatalf("renamed back: %+v %v", d, err)
	}
}

func TestRenameDatasetRewritesSuites(t *testing.T) {
	ctx := context.Background()
	st := datasetStore(t)
	suite := func(dataset string) string {
		return `{"operation":"support.reply","dataset":"` + dataset + `","scorers":[{"name":"non-empty","type":"regex","pattern":"\\S"}]}`
	}
	evalsPut(t, st, core.KindSuite, "gold-quality", suite("support-gold"))
	evalsPut(t, st, core.KindSuite, "gold-tone", suite("support-gold"))
	evalsPut(t, st, core.KindSuite, "silver-quality", suite("support-silver"))
	execAll(t, st,
		`INSERT INTO eval_runs (id, project, kind, suite, suite_version, specs, dataset, candidates, executor, status, cap_usd, created_by, created_by_kind)
			VALUES (gen_random_uuid(), 'demo', 'run', 'gold-quality', 1, '{}', 'support-gold', '[]', 'server', 'done', 1, 'admin', 'key')`,
		`INSERT INTO ab_replays (project, experiment, phase, run_id, dataset) VALUES ('demo', 'reply-test', 1, 'r1', 'support-gold')`,
	)

	set, changes, err := st.RenameDataset(ctx, "demo", "support-gold", "support-gold-v2", evalAudit, true)
	if err != nil || set == nil || set.ID != 0 || len(changes) != 3 {
		t.Fatalf("dry run: %+v %+v %v", set, changes, err)
	}
	for _, c := range changes {
		if c.ID != 0 || c.ChangeSet != nil {
			t.Fatalf("a dry run's change has an id or a set: %+v", c)
		}
	}
	if rowCount(t, st, `SELECT count(*) FROM registry_change_sets WHERE project = 'demo'`) != 0 {
		t.Fatal("the dry run wrote a change set")
	}

	set, changes, err = st.RenameDataset(ctx, "demo", "support-gold", "support-gold-v2", core.Audit{Reason: "split by product",
		Actor: "admin", ActorKind: "key", OnBehalfOf: "ops"}, false)
	if err != nil || set == nil || set.ID == 0 || set.Title != "Rename dataset support-gold to support-gold-v2" ||
		set.Size != 3 || set.Note != "split by product" || len(changes) != 3 {
		t.Fatalf("rename: %+v %+v %v", set, changes, err)
	}
	if changes[0].Kind != core.KindDataset || changes[1].Kind != core.KindSuite || changes[1].Name != "gold-quality" ||
		changes[2].Name != "gold-tone" {
		t.Fatalf("changes: the dataset's first, then each suite by name: %+v", changes)
	}
	for _, c := range changes {
		if c.ChangeSet == nil || *c.ChangeSet != set.ID || c.OnBehalfOf != "ops" {
			t.Fatalf("change %+v is not in set %d", c, set.ID)
		}
	}
	got, members, err := st.GetChangeSet(ctx, "demo", set.ID)
	if err != nil || got.Size != 3 || len(members) != 3 {
		t.Fatalf("the stored set: %+v %+v %v", got, members, err)
	}
	for name, want := range map[string]string{"gold-quality": "support-gold-v2", "gold-tone": "support-gold-v2", "silver-quality": "support-silver"} {
		obj, err := st.GetObject(ctx, "demo", core.KindSuite, name)
		if err != nil {
			t.Fatal(err)
		}
		var spec core.SuiteSpec
		if err := json.Unmarshal(obj.Spec, &spec); err != nil || spec.Dataset != want {
			t.Fatalf("suite %s after the rename: %s %v", name, obj.Spec, err)
		}
	}
	wantCounts(t, st, map[string]int{
		`SELECT count(*) FROM eval_runs WHERE project = 'demo' AND dataset = 'support-gold-v2'`:  1,
		`SELECT count(*) FROM ab_replays WHERE project = 'demo' AND dataset = 'support-gold-v2'`: 1,
		`SELECT count(*) FROM eval_cases WHERE project = 'demo' AND dataset = 'support-gold-v2'`: 1,
		`SELECT count(*) FROM eval_cases WHERE project = 'demo' AND dataset = 'support-gold'`:    0,
	})
}

func TestRenameDatasetRefusals(t *testing.T) {
	ctx := context.Background()
	st := datasetStore(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO eval_datasets (project, name, kind, rubric) VALUES ('demo', 'labels.helpful', 'labels', 'helpful')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		from, to string
		is       error
		want     string
	}{
		{"ghost", "x", core.ErrNotFound, "dataset ghost does not exist"},
		{"old-set", "x", core.ErrNotFound, "dataset old-set does not exist"},
		{"support-gold", "support-gold", core.ErrInvalid, "dataset support-gold is already named support-gold"},
		{"support-gold", "Bad Name", core.ErrInvalid, `dataset name "Bad Name" must be`},
		{"support-gold", "labels.helpful-2", core.ErrInvalid, "dataset names starting with labels. are kept for rubrics' labelled examples"},
		{"labels.helpful", "helpful-labels", core.ErrInvalid, "dataset labels.helpful holds the labelled examples of rubric helpful"},
		{"support-gold", "support-silver", core.ErrConflict, "dataset support-silver already exists"},
		{"support-gold", "old-set", core.ErrConflict, "dataset old-set was deleted, and its history keeps the name; pick another name"},
	} {
		if _, _, err := st.RenameDataset(ctx, "demo", tc.from, tc.to, evalAudit, false); !errors.Is(err, tc.is) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s -> %s: %v, want %q", tc.from, tc.to, err, tc.want)
		}
	}
	if _, _, err := st.RenameDataset(ctx, "demo", "support-gold", "support-gold-v2", core.Audit{Reason: "test"}, false); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no actor: %v", err)
	}
	// Nothing moved.
	if d, err := st.GetDataset(ctx, "demo", "support-gold"); err != nil || d.Cases != 1 {
		t.Fatalf("support-gold after the refusals: %+v %v", d, err)
	}
}

// A renamed judge's stored verdicts are found by the reader a run reuses them through, under the new name and the
// version the rename wrote; another judge's verdicts and calibration at the same version stay where they were.
func TestRenameJudgeKeepsVerdictReuse(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	master := bytes.Repeat([]byte{0x42}, 32)
	box, err := secretbox.New(master, "evals")
	if err != nil {
		t.Fatal(err)
	}
	keys := core.NewEvalKeys(box, master)
	evalsPut(t, st, core.KindModel, "judge-1", evalsModel)
	evalsPut(t, st, core.KindRubric, "helpful", evalsRubric)
	evalsPut(t, st, core.KindJudge, "helpful", evalsJudge)
	evalsPut(t, st, core.KindJudge, "tone", evalsJudge)
	vf := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	put(t, st, keys, judged(reusable(reuseRun(t, st, "demo"), "variant:default", vf, "a reply"), "helpful's reason"))
	toned := judged(reusable(reuseRun(t, st, "demo"), "variant:default", vf, "a reply"), "tone's reason")
	for i := range toned.Scores {
		if toned.Scores[i].Judge != "" {
			toned.Scores[i].Judge = "tone"
		}
	}
	put(t, st, keys, toned)
	execAll(t, st, `INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version, judge_model_version, metrics, status)
		VALUES (gen_random_uuid(), 'demo', 'helpful', 1, 1, 1, '{}', 'gate'), (gen_random_uuid(), 'demo', 'tone', 1, 1, 1, '{}', 'gate')`)

	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindJudge, "helpful", "kind-judge", evalsJudge)}); err != nil {
		t.Fatalf("rename judge: %v", err)
	}
	verdict := func(judge string, version int64) core.VerdictKey {
		return core.VerdictKey{Judge: judge, JudgeVersion: version, JudgeModelVersion: 1, CaseID: "c01", OutputMAC: "m1"}
	}
	got, err := st.FindVerdict(ctx, keys, "demo", verdict("kind-judge", 2))
	if err != nil || len(got) != 2 {
		t.Fatalf("the renamed judge's verdicts at version 2: %+v %v", got, err)
	}
	for _, sc := range got {
		if sc.Judge != "kind-judge" || sc.JudgeVersion != 2 || sc.Reason != "helpful's reason" {
			t.Fatalf("a reused verdict: %+v", sc)
		}
	}
	for name, k := range map[string]core.VerdictKey{"the old name": verdict("helpful", 1), "the version it left": verdict("kind-judge", 1)} {
		if got, err := st.FindVerdict(ctx, keys, "demo", k); err != nil || len(got) != 0 {
			t.Errorf("verdicts under %s: %+v %v, want none", name, got, err)
		}
	}
	// Judge tone is at version 1 too: its rows are not the renamed judge's, so nothing of them moved.
	if got, err := st.FindVerdict(ctx, keys, "demo", verdict("tone", 1)); err != nil || len(got) != 2 || got[0].Reason != "tone's reason" {
		t.Fatalf("judge tone's verdicts: %+v %v", got, err)
	}
	if cal, err := st.LatestCalibration(ctx, "demo", "tone", 1); err != nil || cal.Status != core.JudgeGate {
		t.Fatalf("judge tone's calibration: %+v %v", cal, err)
	}
	if _, err := st.LatestCalibration(ctx, "demo", "tone", 2); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("judge tone has a version 2 calibration: %v", err)
	}
}

// A renamed dataset keeps its case history: undoing its newest write, and reverting to a time before the rename,
// read the rows written under the old name. The rename is no case write, and another dataset's cases stay.
func TestRenameDatasetKeepsCaseHistory(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	between := rvHistory(t, st, k)
	if _, _, err := st.CreateDataset(ctx, "demo", core.Dataset{Name: "silver", Operation: "support.reply"}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutCases(ctx, k, "demo", "silver", []core.Case{rvCase("s", "silver s")}, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RenameDataset(ctx, "demo", "gold", "gold-v2", dsAudit, false); err != nil {
		t.Fatalf("rename: %v", err)
	}
	// The newest case write is the delete of a, before the rename: undoing it brings a back.
	counts, _, err := st.RevertDataset(ctx, "demo", "gold-v2", time.Time{}, dsAudit, false)
	if err != nil || counts != (core.CaseCounts{Added: 1, Unchanged: 2}) {
		t.Fatalf("undo the newest write: %+v %v", counts, err)
	}
	counts, _, err = st.RevertDataset(ctx, "demo", "gold-v2", between, dsAudit, false)
	if err != nil || counts != (core.CaseCounts{Changed: 1, Removed: 1, Unchanged: 1}) {
		t.Fatalf("revert to before the rename: %+v %v", counts, err)
	}
	cases, _, err := st.ListCases(ctx, k, "demo", "gold-v2", core.CaseFilter{})
	if err != nil || len(cases) != 2 {
		t.Fatalf("gold-v2's cases: %+v %v", cases, err)
	}
	for _, c := range cases {
		if text := c.Input.Messages[0].Content[0].Text; text != "first "+c.ID {
			t.Errorf("case %s reads %q after the revert, want %q", c.ID, text, "first "+c.ID)
		}
	}
	if _, _, err := st.RevertDataset(ctx, "demo", "gold", between, dsAudit, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("revert under the old name: %v", err)
	}
	if d, err := st.GetDataset(ctx, "demo", "silver"); err != nil || d.Cases != 1 {
		t.Fatalf("silver after gold's rename: %+v %v", d, err)
	}
}
