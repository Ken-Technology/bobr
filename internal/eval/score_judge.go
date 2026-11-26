// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"fmt"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	// The package is named evaljudge here: a test of this package declares a func judge.
	evaljudge "github.com/Ken-Technology/bobr/internal/eval/judge"
)

// The judge scorer: a classify judge answers every criterion of its rubric for one output, in one
// call through the gateway, its answer forced into the rubric's menu. An answer outside the menu, or
// none, is a grader error, never a fail or a pass. An earlier verdict on the same output is reused
// before any call.

func init() {
	RegisterScorer(core.ScorerJudge, newJudgeScorer)
}

// judgeScorer is a judge scorer as built for one run. It is read by several items at once and never changed.
type judgeScorer struct {
	spec     core.ScorerSpec
	rj       core.RunJudge
	model    string
	jsonMode bool   // the judge's model follows a JSON schema
	tmpl     string // the judge's template, or the built-in one
}

// newJudgeScorer builds the judge scorer of a suite entry. A judge this version does not run fails
// the run, naming the scorer and the judge.
func newJudgeScorer(x *Exec, spec core.ScorerSpec) (Scorer, error) {
	rj, ok := x.Run.Specs.Judges[spec.Judge]
	switch {
	case !ok:
		return nil, fmt.Errorf("scorer %s: judge %s is not in the run's specs", spec.Name, spec.Judge)
	case rj.Spec.Kind != core.JudgeClassify:
		return nil, fmt.Errorf("scorer %s: judge %s is %s; a judge scorer runs classify judges", spec.Name, spec.Judge, rj.Spec.Kind)
	case len(rj.Spec.Panel) > 0:
		return nil, fmt.Errorf("scorer %s: judge %s has a panel, which this version does not run", spec.Name, spec.Judge)
	case rj.Spec.Runner != "":
		return nil, fmt.Errorf("scorer %s: judge %s runs on a subscription runner, which only bobr eval run can start", spec.Name, spec.Judge)
	case len(rj.Rubric.Criteria) == 0:
		return nil, fmt.Errorf("scorer %s: the rubric %s of judge %s has no criteria", spec.Name, rj.Spec.Rubric, spec.Judge)
	}
	snap, err := x.Svc.registry.Snapshot(x.Run.Project)
	if err != nil {
		return nil, fmt.Errorf("scorer %s: %w", spec.Name, err)
	}
	m, ok := snap.Models[rj.Spec.Model]
	if !ok {
		return nil, fmt.Errorf("scorer %s: model %s does not exist", spec.Name, rj.Spec.Model)
	}
	tmpl := rj.Spec.Template
	if tmpl == "" {
		tmpl = evaljudge.ClassifyTemplate
	}
	return &judgeScorer{spec: spec, rj: rj, model: rj.Spec.Model, jsonMode: m.Capabilities.JSONSchema || m.Capabilities.Tools, tmpl: tmpl}, nil
}

// Score asks the judge about one output, or reuses an earlier verdict on it.
func (s *judgeScorer) Score(ctx context.Context, x *Exec, it *Item, out *core.Response) (Scored, error) {
	run, rj := x.Run, s.rj
	mac := evaljudge.VerdictMAC(x.Svc.keys, run.Project, rj.RubricVersion, it.Case, out)
	mv := rj.ModelVersions[s.model]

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

	prompt := evaljudge.Fill(s.tmpl, map[string]string{
		"input":        evaljudge.InputText(it.Case.Input),
		"output":       outputText(out),
		"expected":     evaljudge.ExpectedText(it.Case.Expected),
		"criteria":     evaljudge.CriteriaText(rj.Rubric),
		"instructions": rj.Rubric.Instructions,
		"nonce":        evaljudge.NewNonce(),
	}) + "\n\n" + evaljudge.AnswerText(rj.Rubric, rj.Spec.Reasoning, s.jsonMode)

	text, cost, budget, errKind := callJudge(ctx, x, s.spec.Judge, rj, s.model, prompt, s.jsonMode)
	var v evaljudge.Verdict
	failure := "" // the reason every criterion is a grader error; "" when the answer was read
	switch {
	case errKind != "":
		failure = "the judge call failed: " + errKind
	case s.jsonMode:
		var ok bool
		if v, ok = evaljudge.ParseJSON(rj.Rubric, text); !ok {
			failure = "the judge's answer is not the JSON object asked for"
		}
	default:
		v = evaljudge.ParseText(rj.Rubric, text)
	}
	if failure != "" {
		v = evaljudge.Verdict{}
		for _, c := range rj.Rubric.Criteria {
			v.Missing = append(v.Missing, c.Name)
		}
	}
	scores, state, value := verdictScores(s.spec, s.spec.Judge, rj, mv, v, mac)
	if failure != "" {
		for i := range scores {
			scores[i].Reason = failure
		}
	}
	return Scored{State: state, Value: value, Scores: scores, CostUSD: cost, Budget: budget}, nil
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
// v.Missing is a grader error with the reason "no answer in the menu", every other is scored with its
// choice's score as the value. Codes go on every score. The item is grader_error with value 0 when
// any criterion is, else scored with the mean of the values weighted by each criterion's weight.
func verdictScores(spec core.ScorerSpec, judgeName string, rj core.RunJudge, modelVersion int64, v evaljudge.Verdict, mac string) (scores []core.Score, state string, value float64) {
	missing := make(map[string]bool, len(v.Missing))
	for _, name := range v.Missing {
		missing[name] = true
	}
	for _, c := range rj.Rubric.Criteria {
		sc := core.Score{
			Name: spec.Name, Criterion: c.Name, Source: core.ScoreSourceJudge,
			Rubric: rj.Spec.Rubric, RubricVersion: rj.RubricVersion,
			Judge: judgeName, JudgeVersion: rj.Version, JudgeModelVersion: modelVersion,
			Codes: append([]string(nil), v.Codes...), OutputMAC: mac,
		}
		key, answered := v.Choices[c.Name]
		if missing[c.Name] || !answered {
			sc.State, sc.Reason = core.StateGraderError, "no answer in the menu"
		} else {
			val := choiceScore(c, key)
			sc.State, sc.Choice, sc.Value, sc.Reason = core.StateScored, key, &val, v.Reasons[c.Name]
		}
		scores = append(scores, sc)
	}
	state, value = criteriaState(rj.Rubric, scores)
	return scores, state, value
}

// criteriaState decides an item from its criteria's scores: grader_error with value 0 when any is a
// grader error, else scored with the mean of the values weighted by each criterion's weight (0 counts as 1).
func criteriaState(r core.RubricSpec, scores []core.Score) (string, float64) {
	weights := make(map[string]float64, len(r.Criteria))
	for _, c := range r.Criteria {
		w := c.Weight
		if w == 0 {
			w = 1
		}
		weights[c.Name] = w
	}
	var sum, total float64
	for _, sc := range scores {
		if sc.State != core.StateScored {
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
