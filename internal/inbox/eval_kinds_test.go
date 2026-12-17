// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// newEvalStore is project demo on a fresh database, with vendor fake-a, model large-1 and rubric tone (min_labels 20).
func newEvalStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(context.Background(), "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	evalPut(t, st, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	evalPut(t, st, core.KindModel, "large-1", `{"types":["chat"],"capabilities":{"json_schema":true},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	evalPut(t, st, core.KindRubric, "tone", `{"criteria":[{"name":"tone","question":"Is the reply polite?",
		"choices":[{"key":"yes","score":1},{"key":"no","score":0}],"weight":1}],"calibration":{"min_labels":20}}`)
	return st
}

// evalPut writes one object of demo and answers it.
func evalPut(t *testing.T, st *store.PG, kind core.Kind, name, spec string) *core.Object {
	t.Helper()
	obj, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
	return obj
}

func evalCollect(t *testing.T, st *store.PG, build func(Deps) Collector, now time.Time) map[string]core.InboxItem {
	t.Helper()
	items, err := build(Deps{Store: st})(context.Background(), "demo", now)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]core.InboxItem{}
	for _, it := range items {
		out[it.ID] = it
	}
	return out
}

func evalIDs(m map[string]core.InboxItem) []string {
	ids := []string{}
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// evalSide is a candidate's numbers: n items, none errored, scoring 1 [0.867, 1].
func evalSide(candidate string, n int) core.CandidateSummary {
	f := func(v float64) *float64 { return &v }
	return core.CandidateSummary{Candidate: candidate, N: n, Scored: n, CodeScored: n, Generated: n, Score: f(1), Low: f(0.867), High: f(1),
		Interval: "wilson", CodeScore: f(1), CodeLow: f(0.867), CodeHigh: f(1)}
}

// evalDiff is candidate against stable on n cases: diff 0 in [lo, hi].
func evalDiff(candidate string, n int, lo, hi float64) core.PairedDiff {
	f := func(v float64) *float64 { return &v }
	return core.PairedDiff{Candidate: candidate, Baseline: core.CandidateStable, N: n, Diff: f(0), Low: f(lo), High: f(hi)}
}

// evalRun writes a done run of suite support-suite (operation support.reply, one regex scorer, min_n 20) with
// stable as baseline and the given candidates, kind and finish time.
func evalRun(t *testing.T, st *store.PG, kind string, finished time.Time, sum *core.RunSummary, candidates ...string) *core.EvalRun {
	t.Helper()
	return evalRunEdit(t, st, kind, finished, sum, nil, candidates...)
}

// evalRunEdit is evalRun with edit, when not nil, applied to the run before it is written.
func evalRunEdit(t *testing.T, st core.Store, kind string, finished time.Time, sum *core.RunSummary, edit func(*core.EvalRun),
	candidates ...string) *core.EvalRun {
	t.Helper()
	suite := core.SuiteSpec{Operation: "support.reply", Dataset: "support-gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}}, Gate: core.GateSpec{MinN: 20}}
	cands := []core.Candidate{{Kind: core.CandidateStable, Raw: core.CandidateStable}}
	for _, raw := range candidates {
		c, err := core.ParseCandidate(raw)
		if err != nil {
			t.Fatal(err)
		}
		cands = append(cands, c)
	}
	run := &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: kind, Suite: "support-suite", Specs: core.RunSpecs{Suite: &suite},
		Dataset: "support-gold", Split: core.SplitHoldout, Repeats: 1, Candidates: cands, Baseline: core.CandidateStable,
		Executor: core.ExecutorServer, Status: core.RunDone, CapUSD: 1, Summary: sum, CreatedBy: "admin", CreatedByKind: "key",
		CreatedAt: finished.Add(-time.Minute), FinishedAt: &finished}
	if edit != nil {
		edit(run)
	}
	if err := st.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestEvalGateKind(t *testing.T) {
	st := newEvalStore(t)
	now := time.Now().UTC().Truncate(time.Second) // whole seconds: the store keeps microseconds
	hourAgo := now.Add(-time.Hour)
	// large-1 has 8 cases against stable: min_n 20 asks for 12 more. small-1 has 25 and its diff clears: pass.
	mixed := evalRun(t, st, core.RunKindRun, hourAgo, &core.RunSummary{
		Candidates: []core.CandidateSummary{evalSide(core.CandidateStable, 25), evalSide("model:large-1", 8), evalSide("model:small-1", 25)},
		Diffs:      []core.PairedDiff{evalDiff("model:large-1", 8, -0.1, 0.1), evalDiff("model:small-1", 25, 0, 0)},
	}, "model:large-1", "model:small-1")
	empty := evalRun(t, st, core.RunKindRun, hourAgo, nil, "model:large-1")
	// Undecided too, but finished 40 days ago, or a calibration run: no item.
	evalRun(t, st, core.RunKindRun, now.Add(-40*24*time.Hour), nil, "model:large-1")
	evalRun(t, st, core.RunKindCalibration, hourAgo, nil, "model:large-1")
	// A run with its baseline alone has no candidate to decide on.
	evalRun(t, st, core.RunKindRun, hourAgo, nil)

	got := evalCollect(t, st, evalGateCollector, now)
	mixedID, emptyID := "eval_gate:"+mixed.ID+":model:large-1", "eval_gate:"+empty.ID+":model:large-1"
	if ids := evalIDs(got); !slices.Equal(ids, evalIDs(map[string]core.InboxItem{mixedID: {}, emptyID: {}})) {
		t.Fatalf("ids %v, want %s and %s", ids, mixedID, emptyID)
	}
	m := got[mixedID]
	if m.Kind != core.InboxEvalGate || m.Title != fmt.Sprintf("The eval run %s could not decide on large-1: about 12 more cases would settle it.", mixed.ID) ||
		m.Subject != (core.InboxRef{Kind: "eval_run", Name: mixed.ID}) || !m.CreatedAt.Equal(*mixed.FinishedAt) ||
		!slices.Equal(m.Touches, []core.InboxRef{{Kind: "operation", Name: "support.reply"}}) ||
		!slices.Equal(m.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("mixed %+v", m)
	}
	if e := got[emptyID]; e.Title != fmt.Sprintf("The eval run %s could not decide on large-1: the run has no summary yet.", empty.ID) {
		t.Fatalf("empty %+v", e)
	}
}

// A run on another split than the gate reads says so in words, from the gate's own reason.
func TestEvalGateSaysTheSplit(t *testing.T) {
	if got, want := evalWhy(core.GateDecision{Reasons: []string{"the run is on split dev; the gate reads holdout", "the run has no summary yet"}}, nil),
		"it ran on the dev split, and the gate reads the holdout split"; got != want {
		t.Fatalf("evalWhy = %q, want %q", got, want)
	}
	if got := evalWhy(core.GateDecision{Reasons: []string{"the run has no summary yet."}}, nil); got != "the run has no summary yet" {
		t.Fatalf("evalWhy = %q, want any other reason as it is", got)
	}
	st := newEvalStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	run := evalRunEdit(t, st, core.RunKindRun, now.Add(-time.Hour), nil, func(r *core.EvalRun) { r.Split = core.SplitDev }, "model:large-1")
	got := evalCollect(t, st, evalGateCollector, now)
	want := fmt.Sprintf("The eval run %s could not decide on large-1: it ran on the dev split, and the gate reads the holdout split.", run.ID)
	if it := got["eval_gate:"+run.ID+":model:large-1"]; it.Title != want {
		t.Fatalf("title %q, want %q", it.Title, want)
	}
}

// The split in words changes only the reason evalWhy picks: what would settle the gate still comes first, and the
// code checks line and a judge's line are still passed over.
func TestEvalWhyKeepsItsOrder(t *testing.T) {
	split := "the run is on split dev; the gate reads holdout"
	for _, c := range []struct {
		dec  core.GateDecision
		skip []string
		want string
	}{
		{core.GateDecision{NeedMore: 3, Reasons: []string{split}}, nil, "about 3 more cases would settle it"},
		{core.GateDecision{NeedMore: 1, Reasons: []string{split}}, nil, "about 1 more case would settle it"},
		{core.GateDecision{Reasons: []string{evalgate.CodeChecks, "judge tone read 0.4", split}}, []string{"judge tone read 0.4"},
			"it ran on the dev split, and the gate reads the holdout split"},
		{core.GateDecision{Reasons: []string{"the baseline run-1 is an imported run", split}}, nil, "the baseline run-1 is an imported run"},
		{core.GateDecision{Reasons: []string{"the run is on split dev"}}, nil, "the run is on split dev"}, // only the gate's whole reason is reworded
	} {
		if got := evalWhy(c.dec, c.skip); got != c.want {
			t.Errorf("evalWhy(%+v, %v) = %q, want %q", c.dec, c.skip, got, c.want)
		}
	}
}

func TestJudgeLabelsKind(t *testing.T) {
	st := newEvalStore(t)
	ctx := context.Background()
	judge := func(name, kind string) *core.Object {
		return evalPut(t, st, core.KindJudge, name, `{"rubric":"tone","kind":"`+kind+`","model":"large-1"}`)
	}
	tone := judge("tone-check", core.JudgeClassify) // no calibration
	short := judge("short-check", core.JudgeClassify)
	ready := judge("ready-check", core.JudgeClassify)
	judge("versus", core.JudgePairwise) // never gates
	calibrate := func(j *core.Object, heldOut int, status string) core.Calibration {
		c := core.Calibration{ID: core.NewID(), Project: "demo", Judge: j.Name, JudgeVersion: j.Version, RubricVersion: 1,
			Metrics: core.CalibrationMetrics{Criteria: []core.CriterionMetrics{{Criterion: "tone", HeldOut: heldOut}}}, Status: status}
		if err := st.PutCalibration(ctx, c, "", nil); err != nil {
			t.Fatal(err)
		}
		return c
	}
	calibrate(short, 8, core.JudgeAdvisory)
	calibrate(ready, 25, core.JudgeAdvisory) // enough labels; its kappa is what holds it back, not a person's labels

	got := evalCollect(t, st, judgeLabelsCollector, time.Now())
	toneID := fmt.Sprintf("judge_labels:tone-check:%d", tone.Version)
	shortID := fmt.Sprintf("judge_labels:short-check:%d", short.Version)
	if ids := evalIDs(got); !slices.Equal(ids, []string{shortID, toneID}) {
		t.Fatalf("ids %v, want %s and %s", ids, shortID, toneID)
	}
	if s := got[shortID]; s.Kind != core.InboxJudgeLabels || s.Title != "The judge short-check needs 12 more labels before it can gate." ||
		s.Subject != (core.InboxRef{Kind: "judge", Name: "short-check"}) || s.CreatedAt.IsZero() ||
		!slices.Equal(s.Touches, []core.InboxRef{{Kind: "judge", Name: "short-check"}}) ||
		!slices.Equal(s.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("short-check %+v", s)
	}
	if tc := got[toneID]; tc.Title != "The judge tone-check has no calibration yet: it needs 20 held-out labels for each criterion before it can gate." ||
		tc.CreatedAt.Sub(tone.UpdatedAt).Abs() > time.Second {
		t.Fatalf("tone-check %+v", tc)
	}
}

// TestJudgeLabelsKindCountsTheCriterionWithTheFewest: with several criteria the count is the bar less the held-out
// labels of the criterion with the fewest, as the inbox counted before the rule moved to core; a judge whose every
// criterion is at the bar makes no item.
func TestJudgeLabelsKindCountsTheCriterionWithTheFewest(t *testing.T) {
	st := newEvalStore(t)
	calibrate := func(name string, held ...int) *core.Object {
		j := evalPut(t, st, core.KindJudge, name, `{"rubric":"tone","kind":"classify","model":"large-1"}`)
		c := core.Calibration{ID: core.NewID(), Project: "demo", Judge: j.Name, JudgeVersion: j.Version, RubricVersion: 1, Status: core.JudgeAdvisory}
		for i, h := range held {
			c.Metrics.Criteria = append(c.Metrics.Criteria, core.CriterionMetrics{Criterion: fmt.Sprintf("c%d", i), HeldOut: h})
		}
		if err := st.PutCalibration(context.Background(), c, "", nil); err != nil {
			t.Fatal(err)
		}
		return j
	}
	mixed := calibrate("mixed-check", 25, 7) // the bar is 20
	calibrate("full-check", 20, 31)

	got := evalCollect(t, st, judgeLabelsCollector, time.Now())
	mixedID := fmt.Sprintf("judge_labels:mixed-check:%d", mixed.Version)
	if ids := evalIDs(got); !slices.Equal(ids, []string{mixedID}) {
		t.Fatalf("ids %v, want only %s", ids, mixedID)
	}
	if it := got[mixedID]; it.Title != "The judge mixed-check needs 13 more labels before it can gate." {
		t.Fatalf("mixed-check %+v", it)
	}
}

// A suite whose judge is not calibrated is decided on its code checks. The judge's line says why the gate read those,
// not why it could not decide: the title gives the reason that held the gate back. With no code scorer, the judge's
// line is the reason and stays the title.
func TestEvalGateKindJudgeLineIsNotTheReason(t *testing.T) {
	st := newEvalStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	judgeScorer := core.ScorerSpec{Name: "polite", Type: core.ScorerJudge, Judge: "tone-check"}
	judges := map[string]core.RunJudge{"tone-check": {Version: 1, Spec: core.JudgeSpec{Rubric: "tone", Kind: core.JudgeClassify, Model: "large-1"}}}
	code := evalRunEdit(t, st, core.RunKindRun, now.Add(-time.Hour), nil, func(r *core.EvalRun) {
		r.Specs.Suite.Scorers, r.Specs.Judges = append(r.Specs.Suite.Scorers, judgeScorer), judges
	}, "model:large-1")
	judgeOnly := evalRunEdit(t, st, core.RunKindRun, now.Add(-time.Hour), nil, func(r *core.EvalRun) {
		r.Specs.Suite.Scorers, r.Specs.Judges = []core.ScorerSpec{judgeScorer}, judges
	}, "model:large-1")

	got := evalCollect(t, st, evalGateCollector, now)
	for id, want := range map[string]string{
		code.ID:      "the run has no summary yet",
		judgeOnly.ID: "judge tone-check v1 is uncalibrated: its scores are shown, not counted",
	} {
		want = fmt.Sprintf("The eval run %s could not decide on large-1: %s.", id, want)
		if it := got["eval_gate:"+id+":model:large-1"]; it.Title != want {
			t.Errorf("title %q, want %q", it.Title, want)
		}
	}
}

// Only an undecided answer makes an item: a regression, which the run's page already reports, makes none, and
// neither does a run that is not done.
func TestEvalGateKindOnlyUndecided(t *testing.T) {
	st := newEvalStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	f := func(v float64) *float64 { return &v }
	evalRun(t, st, core.RunKindRun, now.Add(-time.Hour), &core.RunSummary{
		Candidates: []core.CandidateSummary{evalSide(core.CandidateStable, 25), evalSide("model:large-1", 25)},
		Diffs: []core.PairedDiff{{Candidate: "model:large-1", Baseline: core.CandidateStable, N: 25,
			Diff: f(-0.4), Low: f(-0.5), High: f(-0.3)}},
	}, "model:large-1")
	evalRunEdit(t, st, core.RunKindRun, now.Add(-time.Hour), nil, func(r *core.EvalRun) { r.Status, r.FinishedAt = core.RunRunning, nil },
		"model:large-1")
	evalRunEdit(t, st, core.RunKindRun, now.Add(-time.Hour), nil, func(r *core.EvalRun) { r.Status = core.RunFailed }, "model:large-1")

	if got := evalCollect(t, st, evalGateCollector, now); len(got) != 0 {
		t.Fatalf("items %v, want none", evalIDs(got))
	}
}

// evalCalibrate writes a calibration of judge j's current version with heldOut labels on criterion tone.
func evalCalibrate(t *testing.T, st core.Store, j *core.Object, heldOut int, status string) {
	t.Helper()
	c := core.Calibration{ID: core.NewID(), Project: "demo", Judge: j.Name, JudgeVersion: j.Version, RubricVersion: 1,
		Metrics: core.CalibrationMetrics{Criteria: []core.CriterionMetrics{{Criterion: "tone", HeldOut: heldOut}}}, Status: status}
	if err := st.PutCalibration(context.Background(), c, "", nil); err != nil {
		t.Fatal(err)
	}
}

// One case and one label read singular; a rubric with no bar asks the default 30 labels; a judge at status gate makes
// no item; a run with no finish time dates its item at its creation, and a suite that names no operation touches
// nothing.
func TestEvalKindsEdges(t *testing.T) {
	st := newEvalStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	one := evalRun(t, st, core.RunKindRun, now.Add(-time.Hour), &core.RunSummary{
		Candidates: []core.CandidateSummary{evalSide(core.CandidateStable, 25), evalSide("model:large-1", 19)},
		Diffs:      []core.PairedDiff{evalDiff("model:large-1", 19, 0, 0)},
	}, "model:large-1")
	bare := evalRunEdit(t, st, core.RunKindRun, now.Add(-time.Hour), nil, func(r *core.EvalRun) {
		r.Specs.Suite.Operation, r.FinishedAt = "", nil
	}, "model:large-1")

	gates := evalCollect(t, st, evalGateCollector, now)
	if it := gates["eval_gate:"+one.ID+":model:large-1"]; it.Title != fmt.Sprintf("The eval run %s could not decide on large-1: about 1 more case would settle it.", one.ID) {
		t.Fatalf("one case: %+v", it)
	}
	if it := gates["eval_gate:"+bare.ID+":model:large-1"]; it.Touches == nil || len(it.Touches) != 0 || !it.CreatedAt.Equal(bare.CreatedAt) {
		t.Fatalf("no operation, no finish time: %+v", it)
	}

	evalPut(t, st, core.KindRubric, "plain", `{"criteria":[{"name":"tone","question":"Is the reply polite?",
		"choices":[{"key":"yes","score":1},{"key":"no","score":0}],"weight":1}]}`)
	judge := func(name, rubric string) *core.Object {
		return evalPut(t, st, core.KindJudge, name, `{"rubric":"`+rubric+`","kind":"classify","model":"large-1"}`)
	}
	plain := judge("plain-check", "plain")
	evalCalibrate(t, st, judge("near-check", "tone"), 19, core.JudgeAdvisory)
	evalCalibrate(t, st, judge("gate-check", "tone"), 25, core.JudgeGate)

	judges := evalCollect(t, st, judgeLabelsCollector, now)
	if ids := evalIDs(judges); !slices.Equal(ids, []string{"judge_labels:near-check:1", fmt.Sprintf("judge_labels:plain-check:%d", plain.Version)}) {
		t.Fatalf("ids %v", ids)
	}
	if it := judges["judge_labels:near-check:1"]; it.Title != "The judge near-check needs 1 more label before it can gate." {
		t.Fatalf("one label: %+v", it)
	}
	if it := judges[fmt.Sprintf("judge_labels:plain-check:%d", plain.Version)]; it.Title !=
		"The judge plain-check has no calibration yet: it needs 30 held-out labels for each criterion before it can gate." {
		t.Fatalf("default bar: %+v", it)
	}
}

// evalFailStore is a store whose eval run list or calibration reads fail.
type evalFailStore struct {
	core.Store
	runs, calibrations bool
}

func (s evalFailStore) ListEvalRuns(ctx context.Context, project string, f core.RunFilter) ([]core.EvalRun, string, error) {
	if s.runs {
		return nil, "", errors.New("the database is away")
	}
	return s.Store.ListEvalRuns(ctx, project, f)
}

func (s evalFailStore) LatestCalibration(ctx context.Context, project, judge string, version int64) (*core.Calibration, error) {
	if s.calibrations {
		return nil, errors.New("the database is away")
	}
	return s.Store.LatestCalibration(ctx, project, judge, version)
}

// A store error fails the collector, so the list names the kind unavailable and still answers; a gate that cannot
// read its judges' calibrations fails it too.
func TestEvalKindsStoreErrors(t *testing.T) {
	st := newEvalStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	evalRunEdit(t, st, core.RunKindRun, now.Add(-time.Hour), nil, func(r *core.EvalRun) {
		r.Specs.Suite.Scorers = append(r.Specs.Suite.Scorers, core.ScorerSpec{Name: "polite", Type: core.ScorerJudge, Judge: "tone-check"})
	}, "model:large-1")
	evalPut(t, st, core.KindJudge, "tone-check", `{"rubric":"tone","kind":"classify","model":"large-1"}`)

	for _, c := range []struct {
		name  string
		store evalFailStore
		build func(Deps) Collector
	}{
		{"runs", evalFailStore{Store: st, runs: true}, evalGateCollector},
		{"gate", evalFailStore{Store: st, calibrations: true}, evalGateCollector},
		{"judges", evalFailStore{Store: st, calibrations: true}, judgeLabelsCollector},
	} {
		if _, err := c.build(Deps{Store: c.store})(ctx, "demo", now); err == nil {
			t.Errorf("%s: no error", c.name)
		}
	}

	page, err := New(Deps{Store: evalFailStore{Store: st, runs: true, calibrations: true}}).List(ctx, "demo", ListQuery{})
	if err != nil || !slices.Contains(page.Unavailable, core.InboxEvalGate) || !slices.Contains(page.Unavailable, core.InboxJudgeLabels) {
		t.Fatalf("list: %v, unavailable %v", err, page.Unavailable)
	}
}
