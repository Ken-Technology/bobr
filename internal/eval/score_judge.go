// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	// The package is named evaljudge here: a test of this package declares a func judge.
	evaljudge "github.com/Ken-Technology/bobr/internal/eval/judge"
	"github.com/Ken-Technology/bobr/internal/eval/stats"
)

// The judge scorer: a classify judge answers every criterion of its rubric for one output, in one
// call through the gateway, its answer forced into the rubric's menu. An answer outside the menu, or
// none, is a grader error, never a fail or a pass. An earlier verdict on the same output is reused
// before any call. A judge with a panel asks each of its models in turn and reduces their answers
// (judge.Reduce); the run reports how far the members agreed as Krippendorff's alpha.

func init() {
	RegisterScorer(core.ScorerJudge, newJudgeScorer)
	RegisterEndHook(panelAlphaHook)
}

// judgeScorer is a judge scorer as built for one run. It is read by several items at once and never changed.
type judgeScorer struct {
	spec         core.ScorerSpec
	rj           core.RunJudge
	members      []judgeModel // the judge's model, or its panel's models in panel order
	modelVersion int64        // the model's version, or the sum of the panel's
	tmpl         string       // the judge's template, or the built-in one
}

// judgeModel is one model a judge asks.
type judgeModel struct {
	name     string
	jsonMode bool // the model follows a JSON schema
}

// panel reports whether the judge has a panel.
func (s *judgeScorer) panel() bool { return len(s.rj.Spec.Panel) > 0 }

// newJudgeScorer builds the judge scorer of a suite entry. A judge this version does not run fails
// the run, naming the scorer and the judge.
func newJudgeScorer(x *Exec, spec core.ScorerSpec) (Scorer, error) {
	rj, ok := x.Run.Specs.Judges[spec.Judge]
	switch {
	case !ok:
		return nil, fmt.Errorf("scorer %s: judge %s is not in the run's specs", spec.Name, spec.Judge)
	case rj.Spec.Kind != core.JudgeClassify:
		return nil, fmt.Errorf("scorer %s: judge %s is %s; a judge scorer runs classify judges", spec.Name, spec.Judge, rj.Spec.Kind)
	case rj.Spec.Runner != "":
		return nil, fmt.Errorf("scorer %s: judge %s runs on a subscription runner, which only bobr eval run can start", spec.Name, spec.Judge)
	case len(rj.Rubric.Criteria) == 0:
		return nil, fmt.Errorf("scorer %s: the rubric %s of judge %s has no criteria", spec.Name, rj.Spec.Rubric, spec.Judge)
	case len(rj.Rubric.Codes) > 0 && slices.ContainsFunc(rj.Rubric.Criteria, func(c core.Criterion) bool { return c.Name == "codes" }):
		// The answer's codes property would take that criterion's place.
		return nil, fmt.Errorf("scorer %s: the rubric %s of judge %s names a criterion codes, which its codes take", spec.Name, rj.Spec.Rubric, spec.Judge)
	}
	snap, err := x.Svc.registry.Snapshot(x.Run.Project)
	if err != nil {
		return nil, fmt.Errorf("scorer %s: %w", spec.Name, err)
	}
	names := []string{rj.Spec.Model}
	if len(rj.Spec.Panel) > 0 {
		names = rj.Spec.Panel
	}
	s := &judgeScorer{spec: spec, rj: rj, tmpl: rj.Spec.Template}
	for _, name := range names {
		m, ok := judgeModelSpec(snap, name)
		if !ok {
			return nil, fmt.Errorf("scorer %s: model %s does not exist", spec.Name, name)
		}
		s.members = append(s.members, judgeModel{name: name, jsonMode: m.Capabilities.JSONSchema || m.Capabilities.Tools})
		s.modelVersion += rj.ModelVersions[name]
	}
	if s.tmpl == "" && traceSubject(rj.Rubric.Subject) {
		s.tmpl = evaljudge.TraceTemplate
	}
	if s.tmpl == "" {
		s.tmpl = evaljudge.ClassifyTemplate
	}
	return s, nil
}

// judgeModelSpec answers the spec of the model a judge names: the model of that name, else the current
// model of the family of that name, which the gateway runs for the family.
func judgeModelSpec(snap *core.Snapshot, name string) (core.ModelSpec, bool) {
	if m, ok := snap.Models[name]; ok {
		return m, true
	}
	if fam, ok := snap.Families[name]; ok && fam.Current != "" {
		m, ok := snap.Models[fam.Current]
		return m, ok
	}
	return core.ModelSpec{}, false
}

// keepBudget answers the budget mark of a scorer that made several calls, given the mark so far and the
// next call's: a blocked mark is kept, as the stop rules act on it, else the last mark that is not nil.
func keepBudget(cur, next *core.BudgetMark) *core.BudgetMark {
	if next == nil || (cur != nil && cur.Action == core.BudgetBlocked) {
		return cur
	}
	return next
}

// traceSubject reports whether a rubric or suite subject is trace or session.
func traceSubject(subject string) bool {
	return subject == core.SubjectTrace || subject == core.SubjectSession
}

// Score asks the judge about one output, or reuses an earlier verdict on it.
func (s *judgeScorer) Score(ctx context.Context, x *Exec, it *Item, out *core.Response) (Scored, error) {
	run, rj := x.Run, s.rj
	tr := it.Case.Trace
	if tr == nil && traceSubject(rj.Rubric.Subject) {
		// A trace or session rubric grades a transcript: with none, no call is made.
		scores, state, value := verdictScores(s.spec, s.spec.Judge, rj, s.modelVersion, evaljudge.PanelVerdict{Verdict: missingVerdict(rj.Rubric)}, "")
		for i := range scores {
			scores[i].Reason = "the item has no transcript"
		}
		return Scored{State: state, Value: value, Scores: scores}, nil
	}
	mac := judgeMAC(x.Svc.keys, run.Project, rj.RubricVersion, it.Case, out)
	mv := s.modelVersion

	if r := x.Reuser(); r != nil && mac != "" {
		found, err := r.Verdict(ctx, x, core.VerdictKey{Judge: s.spec.Judge, JudgeVersion: rj.Version,
			JudgeModelVersion: mv, CaseID: it.Case.ID, OutputMAC: mac, Repeat: it.Repeat})
		if err != nil {
			return Scored{}, err
		}
		if len(found) > 0 {
			scores := make([]core.Score, len(found))
			for i, sc := range found {
				// The store sets the ids and the time of this result's copy.
				sc.ID, sc.ResultID, sc.RunID, sc.CallID, sc.Project, sc.CreatedAt = "", "", "", "", "", time.Time{}
				sc.Name = s.spec.Name
				scores[i] = sc
			}
			state, value := criteriaState(rj.Rubric, scores)
			return Scored{State: state, Value: value, Scores: scores}, nil
		}
	}

	if !s.panel() {
		v, failure, cost, budget := s.ask(ctx, x, it, out, s.members[0])
		scores, state, value := verdictScores(s.spec, s.spec.Judge, rj, mv, evaljudge.PanelVerdict{Verdict: v}, mac)
		if failure != "" {
			for i := range scores {
				scores[i].Reason = failure
			}
		}
		return Scored{State: state, Value: value, Scores: scores, CostUSD: cost, Budget: budget}, nil
	}

	// A panel: each member in panel order, then the reduced answer. A panel cut short by the run's end
	// asks no more members and decides nothing: its answers count for nothing.
	verdicts := make([]evaljudge.Verdict, len(s.members))
	var cost float64
	var budget *core.BudgetMark
	for i, m := range s.members {
		if err := ctx.Err(); err != nil {
			return Scored{}, err
		}
		v, _, c, b := s.ask(ctx, x, it, out, m)
		verdicts[i], cost, budget = v, cost+c, keepBudget(budget, b)
	}
	if err := ctx.Err(); err != nil {
		return Scored{}, err
	}
	tallyPanel(run.ID, s.spec.Judge, rj.Rubric, verdicts)
	scores, state, value := verdictScores(s.spec, s.spec.Judge, rj, mv, evaljudge.Reduce(rj.Rubric, verdicts), mac)
	return Scored{State: state, Value: value, Scores: scores, CostUSD: cost, Budget: budget}, nil
}

// ask asks one model of the judge about one output, with a fresh nonce and the answer text of the
// model's mode. failure is why every criterion is a grader error ("" when the answer was read); the
// verdict then lists every criterion in Missing.
func (s *judgeScorer) ask(ctx context.Context, x *Exec, it *Item, out *core.Response, m judgeModel) (v evaljudge.Verdict, failure string, cost float64, budget *core.BudgetMark) {
	rj := s.rj
	input, steps, turns := evaljudge.InputText(it.Case.Input), "", ""
	if tr := it.Case.Trace; tr != nil {
		input, steps, turns = tr.Input, evaljudge.StepsText(tr), evaljudge.TurnsText(tr)
	}
	prompt := evaljudge.Fill(s.tmpl, map[string]string{
		"input":        input,
		"steps":        steps,
		"turns":        turns,
		"output":       outputText(out),
		"expected":     evaljudge.ExpectedText(it.Case.Expected),
		"criteria":     evaljudge.CriteriaText(rj.Rubric),
		"instructions": rj.Rubric.Instructions,
		"nonce":        evaljudge.NewNonce(),
	}) + "\n\n" + evaljudge.AnswerText(rj.Rubric, rj.Spec.Reasoning, m.jsonMode)

	text, cost, budget, errKind := callJudge(ctx, x, s.spec.Judge, rj, m.name, prompt, m.jsonMode)
	v, failure = readVerdict(rj.Rubric, text, errKind, m.jsonMode)
	return v, failure, cost, budget
}

// readVerdict reads a judge's answer to r: in JSON mode with ParseJSON, else with ParseText. A failed
// call (errKind set) or a JSON-mode answer that is not the JSON object asked for answers a verdict
// with every criterion in Missing, and failure says why.
func readVerdict(r core.RubricSpec, text, errKind string, jsonMode bool) (v evaljudge.Verdict, failure string) {
	switch {
	case errKind != "":
		failure = "the judge call failed: " + errKind
	case jsonMode:
		var ok bool
		if v, ok = evaljudge.ParseJSON(r, text); !ok {
			failure = "the judge's answer is not the JSON object asked for"
		}
	default:
		v = evaljudge.ParseText(r, text)
	}
	if failure != "" {
		v = missingVerdict(r)
	}
	return v, failure
}

// judgeMAC is the verdict fingerprint of an output: judge.VerdictMAC, and on an item with a transcript the MAC
// over it and the transcript, so a verdict on a trace is reused only for the same transcript.
func judgeMAC(k core.EvalKeys, project string, rubricVersion int64, c core.Case, out *core.Response) string {
	mac := evaljudge.VerdictMAC(k, project, rubricVersion, c, out)
	if c.Trace != nil && mac != "" {
		b, _ := json.Marshal(c.Trace) // a transcript always marshals
		mac = k.MAC(project, []byte("trace-verdict"), []byte(mac), b)
	}
	return mac
}

// missingVerdict is a verdict with every criterion of r in Missing.
func missingVerdict(r core.RubricSpec) evaljudge.Verdict {
	var v evaljudge.Verdict
	for _, c := range r.Criteria {
		v.Missing = append(v.Missing, c.Name)
	}
	return v
}

// callJudge makes one judge call through the gateway: operation "eval.judge." + judgeName, with the
// run's tag, source eval, the response cache off, as the run's principal, and the judge's model,
// thinking, max tokens and temperature as the override, with no capture. The name is never registered:
// a tagged call registers no operation. errKind is "" when the call answered, else its error kind.
func callJudge(ctx context.Context, x *Exec, judgeName string, rj core.RunJudge, model string, prompt string, jsonMode bool) (text string, cost float64, budget *core.BudgetMark, errKind string) {
	if x.Caller == nil {
		return "", 0, nil, "error"
	}
	req := &core.Request{Messages: []core.Message{{Role: "user", Content: []core.ContentPart{{Type: core.PartText, Text: prompt}}}}}
	if jsonMode {
		req.ResponseFormat = &core.ResponseFormat{Type: "json_schema", Name: "verdict", Schema: evaljudge.Schema(rj.Rubric, rj.Spec.Reasoning), Strict: true}
	}
	capture := false
	res := x.Caller.Call(ctx, api.CallInput{
		Principal: RunPrincipal(x.Run), Operation: "eval.judge." + judgeName, Model: model, Request: req,
		Run: x.Run.ID, Source: core.SourceEval, CacheControl: core.CacheControl{NoCache: true, NoStore: true},
		Override: &core.Settings{Model: model, Thinking: rj.Spec.Thinking, MaxTokens: rj.Spec.MaxTokens,
			Temperature: rj.Spec.Temperature, Capture: &capture},
	})
	if res.Err != nil {
		return "", res.CostUSD, res.Budget, errorKind(res.Err)
	}
	if res.Response == nil {
		return "", res.CostUSD, res.Budget, "error"
	}
	return outputText(res.Response), res.CostUSD, res.Budget, ""
}

// verdictScores builds one score per criterion of the judge's rubric from a verdict: a criterion in
// v.Missing is a grader error with the reason "no answer in the menu" ("no panel member answered in
// the menu" for a panel), one in v.Unscored is unscored with no value and the reason "the panel has no
// majority", every other is scored with its choice's score as the value. Codes go on every score, and
// core.CodePanelSplit on the score of a criterion in v.Split. The item is grader_error with value 0
// when any criterion is, else unscored when any is, else scored with the mean of the values weighted
// by each criterion's weight. A single model passes judge.PanelVerdict{Verdict: v}.
func verdictScores(spec core.ScorerSpec, judgeName string, rj core.RunJudge, modelVersion int64, v evaljudge.PanelVerdict, mac string) (scores []core.Score, state string, value float64) {
	missingReason := "no answer in the menu"
	if len(rj.Spec.Panel) > 0 {
		missingReason = "no panel member answered in the menu"
	}
	for _, c := range rj.Rubric.Criteria {
		sc := core.Score{
			Name: spec.Name, Criterion: c.Name, Source: core.ScoreSourceJudge,
			Rubric: rj.Spec.Rubric, RubricVersion: rj.RubricVersion,
			Judge: judgeName, JudgeVersion: rj.Version, JudgeModelVersion: modelVersion,
			Codes: append([]string(nil), v.Codes...), OutputMAC: mac,
		}
		if slices.Contains(v.Split, c.Name) {
			sc.Codes = append(sc.Codes, core.CodePanelSplit)
		}
		key, answered := v.Choices[c.Name]
		switch {
		case slices.Contains(v.Missing, c.Name):
			sc.State, sc.Reason = core.StateGraderError, missingReason
		case slices.Contains(v.Unscored, c.Name):
			sc.State, sc.Reason = core.StateUnscored, "the panel has no majority"
		case !answered:
			sc.State, sc.Reason = core.StateGraderError, missingReason
		default:
			val := choiceScore(c, key)
			sc.State, sc.Choice, sc.Value, sc.Reason = core.StateScored, key, &val, v.Reasons[c.Name]
		}
		scores = append(scores, sc)
	}
	state, value = criteriaState(rj.Rubric, scores)
	return scores, state, value
}

// criteriaState decides an item from its criteria's scores: grader_error with value 0 when any is a
// grader error, else unscored with value 0 when any is unscored, else scored with the mean of the
// values weighted by each criterion's weight (0 counts as 1).
func criteriaState(r core.RubricSpec, scores []core.Score) (string, float64) {
	weights := make(map[string]float64, len(r.Criteria))
	for _, c := range r.Criteria {
		w := c.Weight
		if w == 0 {
			w = 1
		}
		weights[c.Name] = w
	}
	unscored := false
	var sum, total float64
	for _, sc := range scores {
		switch sc.State {
		case core.StateScored:
		case core.StateUnscored:
			unscored = true
			continue
		default:
			return core.StateGraderError, 0
		}
		w, ok := weights[sc.Criterion]
		if !ok {
			w = 1
		}
		if sc.Value != nil {
			sum += w * *sc.Value
		}
		total += w
	}
	if unscored {
		return core.StateUnscored, 0
	}
	if total == 0 {
		return core.StateGraderError, 0
	}
	return core.StateScored, sum / total
}

// choiceScore answers the score of the criterion's choice key.
func choiceScore(c core.Criterion, key string) float64 {
	for _, ch := range c.Choices {
		if ch.Key == key {
			return ch.Score
		}
	}
	return 0
}

// The panel tally: each panel judge's answers, kept in memory while a run executes, for the alpha
// the run reports. After a resume it covers the items judged since the resume.

// panelTallies maps a run id to its *panelTally.
var panelTallies sync.Map

// panelTally is one run's panel answers, by judge name.
type panelTally struct {
	mu      sync.Mutex
	units   map[string][][]float64 // one unit per (item, criterion): each member's value, NaN when it gave none
	ordinal map[string]bool        // every criterion of the judge's rubric is ordinal
}

// tallyPanel adds a panel's answers on one item: one unit per criterion of r, each member's value the
// score of the choice it gave in the menu, NaN when it gave none.
func tallyPanel(runID, judgeName string, r core.RubricSpec, members []evaljudge.Verdict) {
	v, _ := panelTallies.LoadOrStore(runID, &panelTally{units: map[string][][]float64{}, ordinal: map[string]bool{}})
	t := v.(*panelTally)
	ordinal := true
	units := make([][]float64, 0, len(r.Criteria))
	for _, c := range r.Criteria {
		ordinal = ordinal && c.Ordinal
		unit := make([]float64, len(members))
		for i, m := range members {
			unit[i] = math.NaN()
			if key, ok := verdictChoice(m, c.Name); ok {
				unit[i] = choiceScore(c, key)
			}
		}
		units = append(units, unit)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.units[judgeName] = append(t.units[judgeName], units...)
	t.ordinal[judgeName] = ordinal
}

// panelAlphaHook puts in the run's summary Krippendorff's alpha of each panel judge the run called,
// over the answers tallied while it executed: ordinal when every criterion of the judge's rubric is,
// else nominal. A judge whose alpha is undefined has no entry.
func panelAlphaHook(_ context.Context, x *Exec) error {
	v, ok := panelTallies.LoadAndDelete(x.Run.ID)
	if !ok {
		return nil
	}
	t := v.(*panelTally)
	t.mu.Lock()
	defer t.mu.Unlock()
	for judgeName, units := range t.units {
		alpha, ok := stats.Alpha(units, t.ordinal[judgeName])
		if !ok {
			continue
		}
		if x.Run.Summary == nil {
			x.Run.Summary = &core.RunSummary{}
		}
		if x.Run.Summary.PanelAlpha == nil {
			x.Run.Summary.PanelAlpha = map[string]float64{}
		}
		x.Run.Summary.PanelAlpha[judgeName] = alpha
	}
	return nil
}
