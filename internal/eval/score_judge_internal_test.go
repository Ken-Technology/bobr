// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	evaljudge "github.com/Ken-Technology/bobr/internal/eval/judge"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// helpfulRubric is a rubric of one yes/no criterion, helpful.
var helpfulRubric = core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful", Question: "Does it help?",
	Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}}

// snapStore answers LoadSnapshot with its snapshot; any other call panics.
type snapStore struct {
	core.Store
	snap core.Snapshot
}

func (s *snapStore) LoadSnapshot(context.Context, string) (*core.Snapshot, error) {
	snap := s.snap
	return &snap, nil
}

// judgeExec is a run of project demo whose specs hold judge j, its service on a registry of the models
// and families.
func judgeExec(rj core.RunJudge, models map[string]core.ModelSpec, families map[string]core.FamilySpec) *Exec {
	st := &snapStore{snap: core.Snapshot{Project: "demo", Models: models, Families: families}}
	svc := New(Options{Store: st, Registry: registry.New(st, time.Hour, slog.New(slog.DiscardHandler))})
	return &Exec{Run: &core.EvalRun{ID: "run-1", Project: "demo", Fresh: true,
		Specs: core.RunSpecs{Judges: map[string]core.RunJudge{"j": rj}}}, Svc: svc}
}

// TestJudgeScorersRunFamilies: a judge may name a family where it names a model, as the start check
// allows. Its scorers run it with the JSON mode of the family's current model.
func TestJudgeScorersRunFamilies(t *testing.T) {
	models := map[string]core.ModelSpec{"judge-2": {Capabilities: core.Capabilities{JSONSchema: true}}}
	families := map[string]core.FamilySpec{"judges": {CatalogFamily: "acme/judge", Current: "judge-2"}, "unset": {CatalogFamily: "acme/unset"}}
	spec := core.ScorerSpec{Name: "s", Judge: "j"}

	classify := core.RunJudge{Spec: core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judges"}, Rubric: helpfulRubric}
	sc, err := newJudgeScorer(judgeExec(classify, models, families), spec)
	if err != nil {
		t.Fatalf("a classify judge on family judges: %v", err)
	}
	if js := sc.(*judgeScorer); len(js.members) != 1 || js.members[0] != (judgeModel{name: "judges", jsonMode: true}) {
		t.Errorf("a classify judge on family judges asks %+v, want judges in JSON mode", js.members)
	}

	pairwise := core.RunJudge{Spec: core.JudgeSpec{Rubric: "helpful", Kind: core.JudgePairwise, Model: "judges"}, Rubric: helpfulRubric}
	ps, err := newPairwiseScorer(judgeExec(pairwise, models, families), spec)
	if err != nil {
		t.Fatalf("a pairwise judge on family judges: %v", err)
	}
	if p := ps.(*pairwiseScorer); p.model != "judges" || !p.jsonMode {
		t.Errorf("a pairwise judge on family judges asks %s (JSON mode %v), want judges in JSON mode", p.model, p.jsonMode)
	}

	for _, name := range []string{"unset", "nothing"} {
		classify.Spec.Model = name
		if _, err := newJudgeScorer(judgeExec(classify, models, families), spec); err == nil || err.Error() != "scorer s: model "+name+" does not exist" {
			t.Errorf("a classify judge on %s: %v, want model %s does not exist", name, err, name)
		}
	}
}

// TestJudgeScorerRefusesCodesCriterion: a rubric with codes cannot name a criterion codes, as the answer's
// codes property takes its place; without codes it can.
func TestJudgeScorerRefusesCodesCriterion(t *testing.T) {
	models := map[string]core.ModelSpec{"judge-1": {}}
	rubric := core.RubricSpec{Criteria: []core.Criterion{{Name: "codes", Question: "Does it cite the codes?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}}
	rj := core.RunJudge{Spec: core.JudgeSpec{Rubric: "cites", Kind: core.JudgeClassify, Model: "judge-1"}, Rubric: rubric}
	if _, err := newJudgeScorer(judgeExec(rj, models, nil), core.ScorerSpec{Name: "s", Judge: "j"}); err != nil {
		t.Fatalf("a criterion codes in a rubric with no codes: %v, want it built", err)
	}
	rj.Rubric.Codes = []core.Code{{Key: "invented_fact", Description: "states a fact the input does not hold"}}
	_, err := newJudgeScorer(judgeExec(rj, models, nil), core.ScorerSpec{Name: "s", Judge: "j"})
	if want := "scorer s: the rubric cites of judge j names a criterion codes, which its codes take"; err == nil || err.Error() != want {
		t.Fatalf("a criterion codes in a rubric with codes: %v, want %q", err, want)
	}
}

// scriptedCaller answers the nth call with results[n] (the last one past the end) and counts the
// calls. With cancel set, the first call cancels the run's context and fails.
type scriptedCaller struct {
	mu      sync.Mutex
	calls   int
	results []*api.CallResult
	cancel  context.CancelFunc
}

func (c *scriptedCaller) Call(context.Context, api.CallInput) *api.CallResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.cancel != nil {
		c.cancel()
		return &api.CallResult{Err: context.Canceled}
	}
	return c.results[min(c.calls, len(c.results))-1]
}

func (c *scriptedCaller) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// panelScorer is a judge scorer of a three-model text panel on the helpful rubric.
func panelScorer() *judgeScorer {
	members := []string{"m1", "m2", "m3"}
	s := &judgeScorer{spec: core.ScorerSpec{Name: "s", Judge: "j"}, tmpl: evaljudge.ClassifyTemplate,
		rj: core.RunJudge{Spec: core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Panel: members}, Rubric: helpfulRubric}}
	for _, m := range members {
		s.members = append(s.members, judgeModel{name: m})
	}
	return s
}

// pairScorerOf is a pairwise scorer on model m1 and the helpful rubric.
func pairScorerOf() *pairwiseScorer {
	rj := core.RunJudge{Spec: core.JudgeSpec{Rubric: "helpful", Kind: core.JudgePairwise, Model: "m1"}, Rubric: helpfulRubric}
	prj := rj
	prj.Rubric = evaljudge.PairRubric(rj.Rubric)
	return &pairwiseScorer{spec: core.ScorerSpec{Name: "pair", Judge: "j"}, rj: rj, prj: prj, model: "m1", tmpl: evaljudge.PairwiseTemplate}
}

// callerExec is a fresh run of project demo whose calls go to c.
func callerExec(c Caller) *Exec {
	return &Exec{Run: &core.EvalRun{ID: core.NewID(), Project: "demo", Fresh: true}, Svc: &Service{}, Caller: c}
}

// TestJudgeCallsStopAtRunEnd: a panel or a pair cut short by the run's end makes no more judge calls and
// answers the context's error, not grader errors.
func TestJudgeCallsStopAtRunEnd(t *testing.T) {
	it := &Item{ResultID: "res-1", Case: core.Case{ID: "c01"}}

	ctx, cancel := context.WithCancel(context.Background())
	caller := &scriptedCaller{cancel: cancel}
	x := callerExec(caller)
	ans, err := panelScorer().Score(ctx, x, it, nil)
	if !errors.Is(err, context.Canceled) || caller.count() != 1 {
		t.Errorf("a panel cut short at its first member: %+v, %v after %d calls; want the context's error after 1 call", ans, err, caller.count())
	}
	if _, kept := panelTallies.LoadAndDelete(x.Run.ID); kept {
		t.Errorf("a panel cut short was tallied")
	}

	ctx, cancel = context.WithCancel(context.Background())
	caller = &scriptedCaller{cancel: cancel}
	out := &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GOOD reply"}}}
	pair, err := pairScorerOf().ScorePair(ctx, callerExec(caller), it, it, out, out)
	if !errors.Is(err, context.Canceled) || caller.count() != 1 || len(pair.Scores) != 0 {
		t.Errorf("a pair cut short at its first order: %+v, %v after %d calls; want the context's error after 1 call", pair, err, caller.count())
	}
}

// TestJudgeKeepsBlockedBudget: of the budget marks of a scorer's calls, a blocked one is kept, so the
// stop rules see it, though a later call has another mark.
func TestJudgeKeepsBlockedBudget(t *testing.T) {
	blocked := &core.BudgetMark{Action: core.BudgetBlocked, Budget: core.TestDailyBudget}
	over := &core.BudgetMark{Action: core.BudgetOver, Budget: "other"}
	yes := &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GRADE helpful: yes"}}}
	refused := &api.CallResult{Err: core.Errorf(core.ErrForbidden, "budget"), Budget: blocked}
	it := &Item{ResultID: "res-1", Case: core.Case{ID: "c01"}}

	caller := &scriptedCaller{results: []*api.CallResult{refused, {Response: yes, Budget: over}, {Response: yes}}}
	x := callerExec(caller)
	ans, err := panelScorer().Score(context.Background(), x, it, nil)
	panelTallies.Delete(x.Run.ID)
	if err != nil || ans.Budget != blocked {
		t.Errorf("a panel whose first member was refused: budget %+v (%v), want the blocked mark", ans.Budget, err)
	}

	pairYes := &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GRADE helpful: a"}}}
	caller = &scriptedCaller{results: []*api.CallResult{refused, {Response: pairYes, Budget: over}}}
	pair, err := pairScorerOf().ScorePair(context.Background(), callerExec(caller), it, it, yes, yes)
	if err != nil || pair.Budget != blocked {
		t.Errorf("a pair whose first order was refused: budget %+v (%v), want the blocked mark", pair.Budget, err)
	}
	if keepBudget(nil, over) != over || keepBudget(over, nil) != over || keepBudget(over, blocked) != blocked || keepBudget(blocked, over) != blocked {
		t.Errorf("keepBudget does not keep the first blocked mark, else the last mark")
	}
}
