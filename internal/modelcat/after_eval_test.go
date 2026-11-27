// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
)

// evalFakeEvaluator is a scripted core.MoveEvaluator. It records each call. An operation has a test set when
// tests names it; hasErr and compareErr make those calls fail for an operation. Compare answers run runs[op]
// (else "run-<op>"), cases (else 3) and a cap of capUSD (else 5), or the request's MaxCapUSD when that is lower.
// Result answers the run's script in order and repeats its last step; onResult runs before each answer.
type evalFakeEvaluator struct {
	tests      map[string]bool
	hasErr     map[string]error
	compareErr map[string]error
	runs       map[string]string
	cases      int
	capUSD     float64
	results    map[string][]evalFakeStep
	onResult   func(run string)

	checked  []string
	compares []core.CompareRequest
	reads    []string
}

type evalFakeStep struct {
	res core.CompareResult
	err error
}

func (f *evalFakeEvaluator) HasTestSet(ctx context.Context, _, operation string) (bool, error) {
	if _, ok := ctx.Deadline(); !ok {
		return false, errors.New("has test set called with no deadline")
	}
	f.checked = append(f.checked, operation)
	if err := f.hasErr[operation]; err != nil {
		return false, err
	}
	return f.tests[operation], nil
}

func (f *evalFakeEvaluator) Compare(ctx context.Context, req core.CompareRequest) (core.CompareResult, error) {
	if _, ok := ctx.Deadline(); !ok {
		return core.CompareResult{}, errors.New("compare called with no deadline")
	}
	f.compares = append(f.compares, req)
	if err := f.compareErr[req.Operation]; err != nil {
		return core.CompareResult{}, err
	}
	run := f.runs[req.Operation]
	if run == "" {
		run = "run-" + req.Operation
	}
	cases, capUSD := f.cases, f.capUSD
	if cases == 0 {
		cases = 3
	}
	if capUSD == 0 {
		capUSD = 5
	}
	if req.MaxCapUSD > 0 && req.MaxCapUSD < capUSD {
		capUSD = req.MaxCapUSD
	}
	return core.CompareResult{ID: run, Operation: req.Operation, Cases: cases, CapUSD: capUSD,
		From: core.CompareSide{Model: req.From}, To: core.CompareSide{Model: req.To}}, nil
}

func (f *evalFakeEvaluator) Result(ctx context.Context, _, id string) (core.CompareResult, error) {
	if _, ok := ctx.Deadline(); !ok {
		return core.CompareResult{}, errors.New("result called with no deadline")
	}
	f.reads = append(f.reads, id)
	if f.onResult != nil {
		f.onResult(id)
	}
	steps := f.results[id]
	if len(steps) == 0 {
		return core.CompareResult{ID: id}, nil
	}
	step := steps[0]
	if len(steps) > 1 {
		f.results[id] = steps[1:]
	}
	return step.res, step.err
}

// evalOnlyHook keeps no registered pass and only this file's after-move hook for one test.
func evalOnlyHook(t *testing.T) {
	t.Helper()
	savedPasses, savedHooks := passes, afterMoves
	passes = nil
	afterMoves = slices.DeleteFunc(slices.Clone(afterMoves), func(h afterMoveHook) bool { return h.name != "eval" })
	if len(afterMoves) != 1 || afterMoves[0].order != 20 {
		t.Fatalf("after-move hooks %+v, want hook 20 eval", afterMoves)
	}
	t.Cleanup(func() { passes, afterMoves = savedPasses, savedHooks })
}

// evalMovePlan is family swift's plan, ready to move from swift-2 to swift-3, with the operations given following
// the family and the evaluator given.
func evalMovePlan(t *testing.T, ev core.MoveEvaluator, ops ...string) (*Service, *catStore, *famPlan) {
	t.Helper()
	onlyGates(t, basicAndBuild)
	evalOnlyHook(t)
	s, st, p := swiftPlan(t, listing("fake-a", "swift-3", "acme/swift-3"))
	s.Estimator = unknownEstimator{}
	if ev != nil {
		s.Evaluator = ev
	}
	p.Snap.Operations = map[string]core.OperationSpec{}
	for _, op := range ops {
		p.Snap.Operations[op] = core.OperationSpec{Settings: core.Settings{Model: "swift"}}
	}
	return s, st, p
}

// evalMove runs the plan, which moves the family, and answers the stored move and its family.moved notice.
func evalMove(t *testing.T, s *Service, st *catStore, p *famPlan) (core.Move, core.MoveMessage, core.Notice) {
	t.Helper()
	before := len(st.moves)
	if err := s.planFamily(context.Background(), p, &RunResult{}); err != nil {
		t.Fatal(err)
	}
	if len(st.moves) != before+1 {
		t.Fatalf("stored moves %+v, want one more", st.moves)
	}
	var moved []core.Notice
	for _, n := range st.notices {
		if n.Type == "family.moved" {
			moved = append(moved, n)
		}
	}
	if len(moved) != 1 {
		t.Fatalf("notices %+v, want one family.moved", st.notices)
	}
	var msg core.MoveMessage
	if err := json.Unmarshal(moved[0].Data, &msg); err != nil {
		t.Fatal(err)
	}
	return st.moves[0], msg, moved[0]
}

func TestEvalHookStartsComparesAndAddsLines(t *testing.T) {
	ev := &evalFakeEvaluator{tests: map[string]bool{"support.reply": true}, runs: map[string]string{"support.reply": "41"}}
	s, st, p := evalMovePlan(t, ev, "support.reply", "support.summary")
	mv, msg, n := evalMove(t, s, st, p)

	if len(ev.compares) != 1 {
		t.Fatalf("compares %+v, want one", ev.compares)
	}
	want := core.CompareRequest{Project: "demo", Operation: "support.reply", From: "swift-2", To: "swift-3", Family: "swift",
		MoveID: mv.ID, MaxCapUSD: 100}
	if ev.compares[0] != want {
		t.Errorf("compare %+v, want %+v", ev.compares[0], want)
	}
	if wantLines := []string{"running on support.reply (3 cases, cap $5.00)", "support.summary has no test set"}; !slices.Equal(msg.Evals, wantLines) {
		t.Errorf("eval lines %q, want %q", msg.Evals, wantLines)
	}
	if !strings.Contains(n.Text, "\nEval: running on support.reply (3 cases, cap $5.00).\nEval: support.summary has no test set.\n") {
		t.Errorf("family.moved text:\n%s", n.Text)
	}
	if len(mv.Evals) != 1 {
		t.Fatalf("stored evals %+v, want one", mv.Evals)
	}
	e := mv.Evals[0]
	if e.ID != "41" || e.Operation != "support.reply" || evalStatus(e) != "running" || e.Cases != 3 || e.CapUSD != 5 {
		t.Errorf("stored eval %+v (status %s), want support.reply running on run 41, 3 cases, cap 5", e, evalStatus(e))
	}
	if len(st.updates) != 1 {
		t.Errorf("UpdateMove calls %d, want 1", len(st.updates))
	}
}

func TestEvalHookWithoutEvaluator(t *testing.T) {
	s, st, p := evalMovePlan(t, nil, "support.reply")
	if s.Evaluator != nil {
		t.Fatal("the service has an evaluator")
	}
	mv, msg, n := evalMove(t, s, st, p)
	if len(msg.Evals) != 0 || len(mv.Evals) != 0 || len(st.updates) != 0 {
		t.Errorf("lines %q, evals %+v, updates %d: want none", msg.Evals, mv.Evals, len(st.updates))
	}
	if !strings.Contains(n.Text, "\nEval: support.reply has no test set") {
		t.Errorf("family.moved text:\n%s", n.Text)
	}
}

func TestEvalHookStartsAtMostTwenty(t *testing.T) {
	ev := &evalFakeEvaluator{tests: map[string]bool{}}
	var ops []string
	for i := 1; i <= 25; i++ {
		op := fmt.Sprintf("op.%02d", i)
		ops = append(ops, op)
		ev.tests[op] = true
	}
	s, st, p := evalMovePlan(t, ev, ops...)
	p.Snap.Settings.Catalog.EvalMonthlyCapUSD = 1000
	mv, msg, _ := evalMove(t, s, st, p)
	if len(ev.compares) != 20 || len(mv.Evals) != 20 {
		t.Fatalf("%d compares, %d stored evals, want 20", len(ev.compares), len(mv.Evals))
	}
	if len(msg.Evals) != 25 {
		t.Fatalf("eval lines %q, want 25", msg.Evals)
	}
	for i, line := range msg.Evals[20:] {
		if want := ops[20+i] + " not run: a move starts at most 20 evals"; line != want {
			t.Errorf("line %q, want %q", line, want)
		}
	}
}

func TestEvalHookKeepsTheMonthlyCap(t *testing.T) {
	ev := &evalFakeEvaluator{tests: map[string]bool{"a.one": true, "b.two": true, "c.three": true}}
	s, st, p := evalMovePlan(t, ev, "a.one", "b.two", "c.three")
	p.Snap.Settings.Catalog.EvalMonthlyCapUSD = 12
	// Last month: a compare that spent 100 counts for nothing. This month: one that ended with 3 spent, one
	// running with cap 5 and one lost with cap 2 hold 10.
	st.moves = []core.Move{
		{ID: 2, Project: "demo", Family: "swift", FromModel: "swift-1", ToModel: "swift-2", Status: "moved", CreatedAt: now.AddDate(0, 0, -5),
			Evals: []core.CompareResult{{ID: "r-2", Operation: "x", Done: true, CapUSD: 5, SpendUSD: 3}, {ID: "r-3", Operation: "y", CapUSD: 5},
				{ID: "r-4", Operation: "z", CapUSD: 2, Error: "eval run r-4 does not exist"}}},
		{ID: 1, Project: "demo", Family: "swift", FromModel: "swift-0", ToModel: "swift-1", Status: "moved", CreatedAt: now.AddDate(0, -1, 0),
			Evals: []core.CompareResult{{ID: "r-1", Operation: "x", Done: true, CapUSD: 500, SpendUSD: 100}}},
	}
	mv, msg, _ := evalMove(t, s, st, p)
	if len(ev.compares) != 1 || ev.compares[0].Operation != "a.one" || ev.compares[0].MaxCapUSD != 2 {
		t.Fatalf("compares %+v, want one for a.one with MaxCapUSD 2", ev.compares)
	}
	want := []string{"running on a.one (3 cases, cap $2.00)",
		"b.two not run: move evals reached this month's cap of $12.00",
		"c.three not run: move evals reached this month's cap of $12.00"}
	if !slices.Equal(msg.Evals, want) {
		t.Errorf("eval lines %q, want %q", msg.Evals, want)
	}
	if len(mv.Evals) != 1 || mv.Evals[0].CapUSD != 2 {
		t.Errorf("stored evals %+v, want one with cap 2", mv.Evals)
	}
}

// Room under a cent starts no run: its cap would stop it at once.
func TestEvalHookTinyRoomIsNoRoom(t *testing.T) {
	ev := &evalFakeEvaluator{tests: map[string]bool{"a.one": true}}
	s, st, p := evalMovePlan(t, ev, "a.one")
	p.Snap.Settings.Catalog.EvalMonthlyCapUSD = 12
	st.moves = []core.Move{{ID: 1, Project: "demo", Family: "swift", FromModel: "swift-1", ToModel: "swift-2", Status: "moved",
		CreatedAt: now.AddDate(0, 0, -5), Evals: []core.CompareResult{{ID: "r-1", Operation: "x", Done: true, CapUSD: 12, SpendUSD: 11.995}}}}
	_, msg, _ := evalMove(t, s, st, p)
	if len(ev.compares) != 0 {
		t.Errorf("compares %+v, want none with $0.005 left", ev.compares)
	}
	if want := []string{"a.one not run: move evals reached this month's cap of $12.00"}; !slices.Equal(msg.Evals, want) {
		t.Errorf("eval lines %q, want %q", msg.Evals, want)
	}
}

// The month's moves are read once per hook call, one read per family, however many operations it checks.
func TestEvalHookReadsTheMonthOnce(t *testing.T) {
	ops := []string{"a.one", "b.two", "c.three"}
	ev := &evalFakeEvaluator{tests: map[string]bool{"a.one": true, "b.two": true, "c.three": true}}
	s, st, p := evalMovePlan(t, ev, ops...)
	es := &evalStore{catStore: st}
	s.store = es
	if _, ok := p.Snap.Families["swift"]; !ok {
		t.Fatalf("the snapshot's families %v lack swift", p.Snap.Families)
	}
	ms := &moveState{Plan: p, Move: &core.Move{ID: 9, Project: "demo", Family: "swift", FromModel: "swift-2", ToModel: "swift-3"},
		Msg: &core.MoveMessage{Moved: ops}}
	s.evalStart(context.Background(), ms)
	if len(ev.compares) != 3 {
		t.Fatalf("compares %+v, want 3", ev.compares)
	}
	if es.lists != len(p.Snap.Families) {
		t.Errorf("%d ListMoves calls for %d families, want one per family", es.lists, len(p.Snap.Families))
	}
}

// An evaluator that gives a run more than the room asked is counted with the cap it gave.
func TestEvalHookCountsTheCapGiven(t *testing.T) {
	ev := &evalGreedyEvaluator{evalFakeEvaluator{tests: map[string]bool{"a.one": true, "b.two": true}}}
	s, st, p := evalMovePlan(t, ev, "a.one", "b.two")
	p.Snap.Settings.Catalog.EvalMonthlyCapUSD = 30
	_, msg, _ := evalMove(t, s, st, p)
	if len(ev.compares) != 1 || ev.compares[0].MaxCapUSD != 30 {
		t.Fatalf("compares %+v, want one asked with MaxCapUSD 30", ev.compares)
	}
	if want := "b.two not run: move evals reached this month's cap of $30.00"; len(msg.Evals) != 2 || msg.Evals[1] != want {
		t.Errorf("eval lines %q, want the second %q", msg.Evals, want)
	}
}

// evalGreedyEvaluator gives each run a cap of 50, whatever it was asked.
type evalGreedyEvaluator struct{ evalFakeEvaluator }

func (f *evalGreedyEvaluator) Compare(ctx context.Context, req core.CompareRequest) (core.CompareResult, error) {
	res, err := f.evalFakeEvaluator.Compare(ctx, req)
	res.CapUSD = 50
	return res, err
}

func TestEvalHookMonthlyCapDefault(t *testing.T) {
	ev := &evalFakeEvaluator{tests: map[string]bool{"support.reply": true}}
	s, st, p := evalMovePlan(t, ev, "support.reply")
	evalMove(t, s, st, p)
	if len(ev.compares) != 1 || ev.compares[0].MaxCapUSD != 100 {
		t.Errorf("compares %+v, want one asked with MaxCapUSD 100", ev.compares)
	}
}

// A store that cannot read this month's moves starts no compare.
func TestEvalHookUnreadMonth(t *testing.T) {
	ev := &evalFakeEvaluator{tests: map[string]bool{"support.reply": true}}
	s, st, p := evalMovePlan(t, ev, "support.reply", "support.summary")
	es := &evalStore{catStore: st, listErr: errors.New("the moves could not be read")}
	s.store = es
	mv, msg, _ := evalMove(t, s, st, p)
	if len(ev.compares) != 0 || len(mv.Evals) != 0 {
		t.Errorf("compares %+v, evals %+v, want none", ev.compares, mv.Evals)
	}
	want := []string{"support.reply not run: this month's move eval spend could not be read", "support.summary has no test set"}
	if !slices.Equal(msg.Evals, want) {
		t.Errorf("eval lines %q, want %q", msg.Evals, want)
	}
}

func TestEvalHookNeverStopsTheMove(t *testing.T) {
	// The text goes to the project's channels: an error bobr names a kind for keeps its reason, any other, such as a
	// database error naming a host and a user, does not.
	ev := &evalFakeEvaluator{tests: map[string]bool{"b.compare": true, "c.fine": true, "d.slow": true},
		hasErr: map[string]error{"a.check": core.Errorf(core.ErrInvalid, "suites are not readable")},
		compareErr: map[string]error{"b.compare": errors.New("dial tcp db.internal:5432: user bobr_eval: connection refused"),
			"d.slow": fmt.Errorf("start: %w", context.DeadlineExceeded)}}
	s, st, p := evalMovePlan(t, ev, "a.check", "b.compare", "c.fine", "d.slow")
	mv, msg, n := evalMove(t, s, st, p)
	want := []string{"a.check could not be checked: suites are not readable",
		"b.compare did not start: an internal error; the server log has the details",
		"running on c.fine (3 cases, cap $5.00)",
		"d.slow did not start: the evals service did not answer in time"}
	if !slices.Equal(msg.Evals, want) {
		t.Errorf("eval lines %q, want %q", msg.Evals, want)
	}
	if st.snap.Families["swift"].Current != "swift-3" || mv.Status != "moved" || len(mv.Evals) != 1 {
		t.Errorf("family %+v, move %+v", st.snap.Families["swift"], mv)
	}
	if !strings.Contains(n.Text, "Eval: a.check could not be checked: suites are not readable") {
		t.Errorf("family.moved text:\n%s", n.Text)
	}
}

// evalStore is catStore with the projects list, an error for ListMoves when listErr is set, and a hook run before
// each UpdateMove.
type evalStore struct {
	*catStore
	listErr      error
	beforeUpdate func()
	lists        int // ListMoves calls
}

func (e *evalStore) ListProjects(context.Context) ([]string, error) { return []string{"demo"}, nil }

func (e *evalStore) ListMoves(ctx context.Context, project, family string) ([]core.Move, error) {
	e.lists++
	if e.listErr != nil {
		return nil, e.listErr
	}
	return e.catStore.ListMoves(ctx, project, family)
}

func (e *evalStore) UpdateMove(ctx context.Context, m core.Move) error {
	if e.beforeUpdate != nil {
		e.beforeUpdate()
	}
	return e.catStore.UpdateMove(ctx, m)
}

// evalPollService is project demo with family swift and the moves given, and the evaluator given.
func evalPollService(t *testing.T, ev core.MoveEvaluator, moves ...core.Move) (*Service, *evalStore) {
	t.Helper()
	st := newCatStore()
	st.moves = moves
	es := &evalStore{catStore: st}
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: es, Registry: registry.New(es, time.Minute, log), Client: &http.Client{}, Clock: fakeClock{now}, Log: log})
	s.Evaluator = ev
	return s, es
}

// evalRunningMove is move 7 of family swift, made an hour ago, with a running compare on support.reply as run 41.
func evalRunningMove() core.Move {
	return core.Move{ID: 7, Project: "demo", Family: "swift", FromModel: "swift-2", ToModel: "swift-3", Status: "moved",
		CreatedAt: now.Add(-time.Hour), Evals: []core.CompareResult{{ID: "41", Operation: "support.reply", Cases: 3, CapUSD: 5}}}
}

func evalDoneResult() core.CompareResult {
	return core.CompareResult{ID: "41", Operation: "support.reply", Cases: 3, CapUSD: 5, Done: true, SpendUSD: 0.0123, Gate: "pass",
		From: core.CompareSide{Model: "swift-2", Score: 0.82, ScoreLow: 0.71, ScoreHigh: 0.9, CostPerCallUSD: 0.0012, P50LatencyMS: 840},
		To:   core.CompareSide{Model: "swift-3", Score: 0.86, ScoreLow: 0.76, ScoreHigh: 0.93, CostPerCallUSD: 0.0018, P50LatencyMS: 910}}
}

func TestPollEvalsReportsOnceWhenDone(t *testing.T) {
	ev := &evalFakeEvaluator{results: map[string][]evalFakeStep{"41": {
		{res: core.CompareResult{ID: "41", Operation: "support.reply", Cases: 3, CapUSD: 5, SpendUSD: 0.004}},
		{res: evalDoneResult()},
	}}}
	s, st := evalPollService(t, ev, evalRunningMove())
	ctx := context.Background()

	if err := s.PollEvals(ctx); err != nil {
		t.Fatal(err)
	}
	if len(ev.reads) != 1 || len(st.updates) != 0 || len(st.notices) != 0 || evalStatus(st.moves[0].Evals[0]) != "running" {
		t.Fatalf("a round while it runs: reads %v, updates %+v, notices %+v", ev.reads, st.updates, st.notices)
	}

	if err := s.PollEvals(ctx); err != nil {
		t.Fatal(err)
	}
	e := st.moves[0].Evals[0]
	if evalStatus(e) != "done" || e.ID != "41" || e.Operation != "support.reply" || e.SpendUSD != 0.0123 || e.To.Score != 0.86 || e.Gate != "pass" {
		t.Errorf("stored eval %+v (status %s), want the done result", e, evalStatus(e))
	}
	if len(st.updates) != 1 || len(st.notices) != 1 {
		t.Fatalf("updates %d, notices %+v, want one each", len(st.updates), st.notices)
	}
	n := st.notices[0]
	if n.Project != "demo" || n.Type != "family.eval_reported" || n.Subject != "family:swift" {
		t.Errorf("notice %+v", n)
	}
	var data evalReport
	if err := json.Unmarshal(n.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.MoveID != 7 || data.Family != "swift" || data.Operation != "support.reply" || data.FromModel != "swift-2" ||
		data.ToModel != "swift-3" || data.Run != "41" || data.Result.From != evalDoneResult().From || data.Result.To != evalDoneResult().To ||
		data.Result.SpendUSD != 0.0123 {
		t.Errorf("notice data %s", n.Data)
	}
	if !strings.HasPrefix(n.Text, "swift eval on support.reply ended: swift-2 against swift-3 (run 41).") {
		t.Errorf("notice text:\n%s", n.Text)
	}

	if err := s.PollEvals(ctx); err != nil {
		t.Fatal(err)
	}
	if len(ev.reads) != 2 || len(st.updates) != 1 || len(st.notices) != 1 {
		t.Errorf("a round after it ended: reads %v, updates %d, notices %d", ev.reads, len(st.updates), len(st.notices))
	}
}

func TestPollEvalsMarksLostRuns(t *testing.T) {
	mv := evalRunningMove()
	mv.Evals = append(mv.Evals, core.CompareResult{ID: "42", Operation: "support.summary", Cases: 2, CapUSD: 5})
	ev := &evalFakeEvaluator{results: map[string][]evalFakeStep{
		"41": {{err: core.Errorf(core.ErrNotFound, "eval run 41 does not exist")}},
		"42": {{err: errors.New("the eval store is down")}},
	}}
	s, st := evalPollService(t, ev, mv)
	if err := s.PollEvals(context.Background()); err != nil {
		t.Fatal(err)
	}
	lost, flaky := st.moves[0].Evals[0], st.moves[0].Evals[1]
	if evalStatus(lost) != "lost" || lost.Error != "eval run 41 does not exist" || lost.CapUSD != 5 {
		t.Errorf("a run that is gone: %+v (status %s), want lost with the error", lost, evalStatus(lost))
	}
	if evalStatus(flaky) != "running" || flaky.Error != "" {
		t.Errorf("a run that could not be read: %+v (status %s), want running", flaky, evalStatus(flaky))
	}
	if len(st.notices) != 0 {
		t.Errorf("notices %+v, want none", st.notices)
	}
}

// The measure writes measured on the same rows: a round writes its evals on the move as it stands at the write.
func TestPollEvalsKeepsOtherFields(t *testing.T) {
	ev := &evalFakeEvaluator{results: map[string][]evalFakeStep{"41": {{res: evalDoneResult()}}}}
	s, st := evalPollService(t, ev, evalRunningMove())
	measured := json.RawMessage(`{"delta_monthly_usd":1.5}`)
	at := now
	ev.onResult = func(string) { // after the round read the move
		st.moves[0].Measured, st.moves[0].MeasuredAt = measured, &at
	}
	if err := s.PollEvals(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := st.moves[0]
	if string(m.Measured) != string(measured) || m.MeasuredAt == nil || evalStatus(m.Evals[0]) != "done" {
		t.Errorf("move %+v, want the measure kept and the eval done", m)
	}
}

func TestPollEvalsSkipsOldMoves(t *testing.T) {
	old := evalRunningMove()
	old.CreatedAt = now.AddDate(0, 0, -31)
	ev := &evalFakeEvaluator{results: map[string][]evalFakeStep{"41": {{res: evalDoneResult()}}}}
	s, st := evalPollService(t, ev, old)
	if err := s.PollEvals(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ev.reads) != 0 || len(st.updates) != 0 || len(st.notices) != 0 {
		t.Errorf("reads %v, updates %d, notices %d: want none", ev.reads, len(st.updates), len(st.notices))
	}
}

// A run another round marked as ended between this round's read and its write is not reported twice.
func TestPollEvalsWritesOnTheMoveAsItStands(t *testing.T) {
	ev := &evalFakeEvaluator{results: map[string][]evalFakeStep{"41": {{res: evalDoneResult()}}}}
	s, st := evalPollService(t, ev, evalRunningMove())
	ev.onResult = func(string) {
		st.moves[0].Evals = []core.CompareResult{evalDoneResult()}
	}
	if err := s.PollEvals(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(st.notices) != 0 {
		t.Errorf("notices %+v, want none: the run had ended already", st.notices)
	}
}

func TestPollEvalsWithoutEvaluator(t *testing.T) {
	s, st := evalPollService(t, nil, evalRunningMove())
	if err := s.PollEvals(context.Background()); err != nil || len(st.updates) != 0 {
		t.Errorf("PollEvals: %v, updates %d", err, len(st.updates))
	}
}

// A round reads each project's moves once, every family's, families the snapshot lacks too.
func TestPollEvalsReadsEachProjectOnce(t *testing.T) {
	quill := evalRunningMove()
	quill.ID, quill.Family, quill.Evals = 8, "quill", []core.CompareResult{{ID: "51", Operation: "triage", Cases: 2, CapUSD: 5}}
	ev := &evalFakeEvaluator{}
	s, st := evalPollService(t, ev, evalRunningMove(), quill)
	if err := s.PollEvals(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st.lists != 1 {
		t.Errorf("%d ListMoves calls, want 1", st.lists)
	}
	slices.Sort(ev.reads)
	if !slices.Equal(ev.reads, []string{"41", "51"}) {
		t.Errorf("runs read %v, want both families' runs", ev.reads)
	}
}

func TestPollEvalsStoreNotBuilt(t *testing.T) {
	ev := &evalFakeEvaluator{}
	s, st := evalPollService(t, ev, evalRunningMove())
	st.listErr = fmt.Errorf("moves: %w", store.ErrNotBuilt)
	if err := s.PollEvals(context.Background()); err != nil {
		t.Errorf("PollEvals on a store whose moves are not built: %v, want nil", err)
	}
	if len(ev.reads) != 0 {
		t.Errorf("runs read %v, want none", ev.reads)
	}
}
