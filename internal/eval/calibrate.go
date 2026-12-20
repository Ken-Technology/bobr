// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/stats"
)

// Calibration: a run of kind calibration scores the people's labelled examples of a judge's rubric
// (labels.<rubric>) with the judge, and its end hook compares the judge's choices with the people's on
// the held-out half of the labels. From those numbers it sets the judge version's status: gate when
// every criterion has enough held-out labels and a high enough kappa lower bound, else advisory. Each
// status change is a judge_status change row, written with the calibration, which the change webhook
// sends like any change. Errors and log lines name judge, run and case ids only.

func init() {
	RegisterPlanner(core.RunKindCalibration, calibrationPlanner{})
	RegisterStartCheck(calibrationStart)
	RegisterEndHook(calibrationEnd)
}

const (
	// calibrationResamples is how many bootstrap resamples the kappa interval draws.
	calibrationResamples = 1000
	// calibrationHistory is how many calibrations a judge's answer lists.
	calibrationHistory = 20
	// calibrationLookback is how many of the project's newest runs a short calibration looks through
	// for a run to take label items from.
	calibrationLookback = 50
)

// calibrationJudge answers the judge of a calibration run: the one judge its specs hold.
func calibrationJudge(run *core.EvalRun) (string, core.RunJudge, bool) {
	if len(run.Specs.Judges) != 1 {
		return "", core.RunJudge{}, false
	}
	for name, rj := range run.Specs.Judges {
		return name, rj, true
	}
	return "", core.RunJudge{}, false
}

// calibrationStart fills a calibration run: its dataset is the labelled examples of the judge's rubric,
// its one candidate the recorded output, and its suite one judge scorer named after the judge. Start has
// already copied the judge, its rubric and model versions into the run's specs (a missing judge is
// refused there). Every other kind passes.
func calibrationStart(ctx context.Context, x *Exec, _ core.Principal) error {
	run := x.Run
	if run.Kind != core.RunKindCalibration {
		return nil
	}
	if run.Suite != "" {
		return core.Errorf(core.ErrInvalid, "a calibration run takes a judge, not a suite")
	}
	name, rj, ok := calibrationJudge(run)
	if !ok {
		return core.Errorf(core.ErrInvalid, "judge is required")
	}
	if rj.Spec.Kind == core.JudgePairwise {
		return core.Errorf(core.ErrInvalid, "pairwise judges stay advisory: they are not calibrated yet")
	}
	dataset := core.LabelsDataset(rj.Spec.Rubric)
	d, err := x.Svc.store.GetDataset(ctx, run.Project, dataset)
	switch {
	case errors.Is(err, core.ErrNotFound) || (err == nil && d.Cases == 0):
		return core.Errorf(core.ErrInvalid, "no labels for rubric %s yet: label outputs in the app first", rj.Spec.Rubric)
	case err != nil:
		return err
	}
	cand, err := core.ParseCandidate(core.CandidateRecorded)
	if err != nil {
		return err
	}
	run.Dataset = dataset
	if run.Split != core.SplitHoldout {
		run.Split = core.SplitAll
	}
	run.Candidates, run.Baseline, run.Repeats = []core.Candidate{cand}, "", 1
	run.Specs.Suite = &core.SuiteSpec{Dataset: dataset, ItemPass: 0.5,
		Scorers: []core.ScorerSpec{{Name: name, Type: core.ScorerJudge, Judge: name}}}
	return nil
}

// calibrationPlanner plans a calibration run: one item per live labelled example (as of the run's
// dataset time) with a recorded output and at least one label, its output the recorded one, so nothing
// is generated, and its side the label split. A run of split holdout takes the held-out examples only.
type calibrationPlanner struct{}

func (calibrationPlanner) Plan(ctx context.Context, x *Exec) ([]*Item, error) {
	run := x.Run
	if len(run.Candidates) == 0 {
		return nil, fmt.Errorf("calibration run %s has no candidate", run.ID)
	}
	var asOf time.Time
	if run.DatasetAsOf != nil {
		asOf = *run.DatasetAsOf
	}
	cases, _, err := x.Svc.store.ListCases(ctx, x.Svc.keys, run.Project, run.Dataset, core.CaseFilter{AsOf: asOf})
	if err != nil {
		return nil, err
	}
	cand := run.Candidates[0]
	var items []*Item
	for _, c := range cases {
		if c.Recorded == nil || len(c.Expected) == 0 {
			continue
		}
		var labels []core.CaseLabel
		if err := json.Unmarshal(c.Expected, &labels); err != nil {
			x.Svc.log.Warn("eval: a labelled example's labels do not decode", "run", run.ID, "case", c.ID)
			continue
		}
		if len(labels) == 0 {
			continue
		}
		split := core.LabelSplit(cmp.Or(c.Meta.SourceCase, c.ID))
		if run.Split == core.SplitHoldout && split != core.SplitHoldout {
			continue
		}
		items = append(items, &Item{ResultID: core.ResultID(run.ID, c.ID, cand.Raw, 0), Case: c, Candidate: cand,
			Split: split, Output: c.Recorded, Labels: labels})
	}
	return items, nil
}

// calibItem is one labelled example as the metrics read it.
type calibItem struct {
	split  string
	labels []core.CaseLabel
	scores []core.Score // the judge's scores on the example
	length int          // the output's length in characters
	callID string       // the call the output answered, when known
}

// choiceIndex answers the index of key among the criterion's choices; -1 when it is none of them.
func choiceIndex(c core.Criterion, key string) int {
	return slices.IndexFunc(c.Choices, func(ch core.Choice) bool { return ch.Key == key })
}

// consensus answers the choice most of the labels picked for criterion; ok is false when no label picked
// one or two choices tie.
func consensus(labels []core.CaseLabel, criterion string) (key string, ok bool) {
	counts := map[string]int{}
	for _, l := range labels {
		if k, has := l.Choices[criterion]; has && k != "" {
			counts[k]++
		}
	}
	best, tie := 0, false
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		switch n := counts[k]; {
		case n > best:
			key, best, tie = k, n, false
		case n == best:
			tie = true
		}
	}
	return key, best > 0 && !tie
}

// codeConsensus answers whether code is on the example: on when more than half of the labels have it,
// off when fewer than half do; decided is false on a tie.
func codeConsensus(labels []core.CaseLabel, code string) (on, decided bool) {
	n := 0
	for _, l := range labels {
		if slices.Contains(l.Codes, code) {
			n++
		}
	}
	return 2*n > len(labels), 2*n != len(labels)
}

// judgeChoice answers the judge's choice for criterion: the choice of its scored score of it; ok is false
// for a grader error or no score.
func judgeChoice(scores []core.Score, criterion string) (string, bool) {
	for _, sc := range scores {
		if sc.Source == core.ScoreSourceJudge && sc.Criterion == criterion && sc.State == core.StateScored && sc.Choice != "" {
			return sc.Choice, true
		}
	}
	return "", false
}

// graderError reports whether a judge score of the example is a grader error.
func graderError(scores []core.Score) bool {
	return slices.ContainsFunc(scores, func(sc core.Score) bool {
		return sc.Source == core.ScoreSourceJudge && sc.State == core.StateGraderError
	})
}

// judgeCodes answers the codes on the judge's scores of the example.
func judgeCodes(scores []core.Score) []string {
	var out []string
	for _, sc := range scores {
		if sc.Source != core.ScoreSourceJudge {
			continue
		}
		for _, code := range sc.Codes {
			if !slices.Contains(out, code) {
				out = append(out, code)
			}
		}
	}
	return out
}

// answerPair answers the (people, judge) choice indexes of one example on criterion c; ok is false when
// either side has no answer among the criterion's choices.
func answerPair(c core.Criterion, it calibItem) ([2]int, bool) {
	pk, ok := consensus(it.labels, c.Name)
	if !ok {
		return [2]int{}, false
	}
	jk, ok := judgeChoice(it.scores, c.Name)
	if !ok {
		return [2]int{}, false
	}
	pi, ji := choiceIndex(c, pk), choiceIndex(c, jk)
	if pi < 0 || ji < 0 {
		return [2]int{}, false
	}
	return [2]int{pi, ji}, true
}

// allAgree reports whether every pair holds the same index twice.
func allAgree(pairs [][2]int) bool {
	for _, p := range pairs {
		if p[0] != p[1] {
			return false
		}
	}
	return true
}

// pairKappa is kappa where judge and people agree on every pair counted as 1.
func pairKappa(pairs [][2]int, k int, weighted bool) (float64, bool) {
	if len(pairs) > 0 && allAgree(pairs) {
		return 1, true
	}
	return stats.Kappa(pairs, k, weighted)
}

// calibrationSeed is the bootstrap seed of a calibration: the first 8 bytes, big-endian, of sha256 of its id.
func calibrationSeed(id string) uint64 {
	sum := sha256.Sum256([]byte(id))
	return binary.BigEndian.Uint64(sum[:8])
}

// kappaInterval answers the 95% bootstrap interval of the pairs' kappa: calibrationResamples resamples
// with replacement drawn with a PCG seeded by seed, those with kappa undefined dropped, and the kept
// values sorted, at indexes floor(0.025 m) and ceil(0.975 m) - 1 for m kept. Both are nil with fewer
// than 2 kept.
func kappaInterval(pairs [][2]int, k int, weighted bool, seed uint64) (lo, hi *float64) {
	n := len(pairs)
	if n == 0 {
		return nil, nil
	}
	rng := rand.New(rand.NewPCG(seed, 0))
	sample := make([][2]int, n)
	kept := make([]float64, 0, calibrationResamples)
	for range calibrationResamples {
		for i := range sample {
			sample[i] = pairs[rng.IntN(n)]
		}
		if v, ok := pairKappa(sample, k, weighted); ok {
			kept = append(kept, v)
		}
	}
	m := len(kept)
	if m < 2 {
		return nil, nil
	}
	slices.Sort(kept)
	// floor(0.025 m) = floor(m / 40) and ceil(0.975 m) = ceil(39 m / 40), in whole numbers.
	l, h := kept[m/40], kept[(39*m+39)/40-1]
	return &l, &h
}

// share answers n / d, or nil when d is 0.
func share(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := float64(n) / float64(d)
	return &v
}

// criterionMetrics measures the judge against people on criterion c over the held-out examples items.
func criterionMetrics(c core.Criterion, codes []core.Code, items []calibItem, seed uint64) core.CriterionMetrics {
	k := len(c.Choices)
	m := core.CriterionMetrics{Criterion: c.Name, Weighted: c.Ordinal, Choices: make([]string, k), Confusion: make([][]int, k),
		Precision: map[string]*float64{}, Recall: map[string]*float64{}}
	for i, ch := range c.Choices {
		m.Choices[i] = ch.Key
		m.Confusion[i] = make([]int, k)
	}
	var pairs [][2]int
	var paired []calibItem
	for _, it := range items {
		if p, ok := answerPair(c, it); ok {
			pairs, paired = append(pairs, p), append(paired, it)
		}
	}
	m.HeldOut = len(pairs)
	agree := 0
	for _, p := range pairs {
		m.Confusion[p[0]][p[1]]++
		if p[0] == p[1] {
			agree++
		}
	}
	for i, key := range m.Choices {
		row, col := 0, 0
		for j := range k {
			row += m.Confusion[i][j]
			col += m.Confusion[j][i]
		}
		m.Precision[key] = share(m.Confusion[i][i], col)
		m.Recall[key] = share(m.Confusion[i][i], row)
	}
	if len(codes) > 0 {
		m.Codes = map[string]*float64{}
		for _, code := range codes {
			same, n := 0, 0
			for _, it := range paired {
				on, decided := codeConsensus(it.labels, code.Key)
				if !decided {
					continue
				}
				n++
				if slices.Contains(judgeCodes(it.scores), code.Key) == on {
					same++
				}
			}
			m.Codes[code.Key] = share(same, n)
		}
	}
	if len(pairs) == 0 {
		return m
	}
	m.Accuracy = share(agree, len(pairs))
	if v, ok := pairKappa(pairs, k, c.Ordinal); ok {
		m.Kappa = &v
	}
	m.KappaLower, m.KappaUpper = kappaInterval(pairs, k, c.Ordinal, seed)
	return m
}

// alphaFunc is Krippendorff's alpha as stats.Alpha answers it.
type alphaFunc func(units [][]float64, ordinal bool) (float64, bool)

// safeAlpha calls alpha, answering nil when it panics (stats.Alpha before it is built), is undefined or NaN.
func safeAlpha(alpha alphaFunc, units [][]float64, ordinal bool) (out *float64) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	if v, ok := alpha(units, ordinal); ok && !math.IsNaN(v) {
		return &v
	}
	return nil
}

// peopleAlpha answers Krippendorff's alpha among people over every example with at least two labels
// (one unit per example and criterion, its values the labels' choice indexes, NaN for none), ordinal
// when every criterion is, and how many examples it covers. The alpha is nil with none.
func peopleAlpha(alpha alphaFunc, r core.RubricSpec, items []calibItem) (*float64, int) {
	var units [][]float64
	n := 0
	for _, it := range items {
		if len(it.labels) < 2 {
			continue
		}
		n++
		for _, c := range r.Criteria {
			unit := make([]float64, len(it.labels))
			for i, l := range it.labels {
				unit[i] = math.NaN()
				if idx := choiceIndex(c, l.Choices[c.Name]); idx >= 0 {
					unit[i] = float64(idx)
				}
			}
			units = append(units, unit)
		}
	}
	if n == 0 {
		return nil, 0
	}
	ordinal := len(r.Criteria) > 0 && !slices.ContainsFunc(r.Criteria, func(c core.Criterion) bool { return !c.Ordinal })
	return safeAlpha(alpha, units, ordinal), n
}

// itemScores answers the people's consensus score and the judge's score of an example: the weighted mean
// of the chosen choices' scores (weight 0 counts as 1). ok is false unless both answer every criterion.
func itemScores(r core.RubricSpec, it calibItem) (people, judge float64, ok bool) {
	var ps, js, total float64
	for _, c := range r.Criteria {
		p, ok := answerPair(c, it)
		if !ok {
			return 0, 0, false
		}
		w := c.Weight
		if w == 0 {
			w = 1
		}
		ps += w * c.Choices[p[0]].Score
		js += w * c.Choices[p[1]].Score
		total += w
	}
	if total == 0 {
		return 0, 0, false
	}
	return ps / total, js / total, true
}

// constant reports whether every value of xs is the same.
func constant(xs []float64) bool {
	return !slices.ContainsFunc(xs, func(x float64) bool { return x != xs[0] })
}

// pearson answers the Pearson correlation of x and y, which have the same length and vary.
func pearson(x, y []float64) float64 {
	n := float64(len(x))
	var mx, my float64
	for i := range x {
		mx += x[i]
		my += y[i]
	}
	mx, my = mx/n, my/n
	var sxy, sxx, syy float64
	for i := range x {
		dx, dy := x[i]-mx, y[i]-my
		sxy += dx * dy
		sxx += dx * dx
		syy += dy * dy
	}
	return sxy / math.Sqrt(sxx*syy)
}

// lengthBias answers, over the held-out examples both sides answer on every criterion, the Pearson
// correlation of the judge's score with the output's length minus the same for the people's; nil with
// fewer than 3 examples or a variance of 0.
func lengthBias(r core.RubricSpec, held []calibItem) *float64 {
	var lens, ps, js []float64
	for _, it := range held {
		p, j, ok := itemScores(r, it)
		if !ok {
			continue
		}
		lens, ps, js = append(lens, float64(it.length)), append(ps, p), append(js, j)
	}
	if len(lens) < 3 || constant(lens) || constant(ps) || constant(js) {
		return nil
	}
	v := pearson(js, lens) - pearson(ps, lens)
	return &v
}

// devCounts counts the judge against people on dev examples: pairs (an answer from both on some
// criterion), disagreements (pairs that differ on some criterion) and grader errors.
func devCounts(r core.RubricSpec, dev []calibItem) core.CalibrationDev {
	var d core.CalibrationDev
	for _, it := range dev {
		paired, differs := false, false
		for _, c := range r.Criteria {
			if p, ok := answerPair(c, it); ok {
				paired = true
				differs = differs || p[0] != p[1]
			}
		}
		if paired {
			d.Pairs++
			if differs {
				d.Disagreements++
			}
		}
		if graderError(it.scores) {
			d.GraderErrors++
		}
	}
	return d
}

// choiceKeys answers each criterion's choice keys, in rubric order.
func choiceKeys(r core.RubricSpec) map[string][]string {
	out := make(map[string][]string, len(r.Criteria))
	for _, c := range r.Criteria {
		keys := make([]string, len(c.Choices))
		for i, ch := range c.Choices {
			keys[i] = ch.Key
		}
		out[c.Name] = keys
	}
	return out
}

// calibrationMetrics measures a calibration with id over items, every number but the same-family check,
// which reads the ledger.
func calibrationMetrics(id string, r core.RubricSpec, items []calibItem) core.CalibrationMetrics {
	var held, dev []calibItem
	for _, it := range items {
		if it.split == core.SplitHoldout {
			held = append(held, it)
		} else {
			dev = append(dev, it)
		}
	}
	seed := calibrationSeed(id)
	m := core.CalibrationMetrics{Criteria: make([]core.CriterionMetrics, 0, len(r.Criteria)), ChoiceKeys: choiceKeys(r)}
	for _, c := range r.Criteria {
		m.Criteria = append(m.Criteria, criterionMetrics(c, r.Codes, held, seed))
	}
	m.PeopleAlpha, m.PeopleItems = peopleAlpha(stats.Alpha, r, items)
	m.Bias.LengthCorrDiff = lengthBias(r, held)
	m.Dev = devCounts(r, dev)
	return m
}

// calibrationStatus answers the status the metrics earn against the rubric's bar: gate when every
// criterion has at least min_labels held-out labels and a kappa lower bound of at least min_kappa, else
// advisory with the reason of the first criterion that falls short.
func calibrationStatus(m core.CalibrationMetrics, bar core.CalibrationBar) (status, reason string) {
	if len(m.Criteria) == 0 {
		return core.JudgeAdvisory, "the rubric has no criteria"
	}
	minLabels, minKappa := bar.MinLabelsOrDefault(), bar.MinKappaOrDefault()
	for _, c := range m.Criteria {
		switch {
		case c.HeldOut < minLabels:
			return core.JudgeAdvisory, fmt.Sprintf("criterion %s: %d of %d held-out labels", c.Criterion, c.HeldOut, minLabels)
		case c.KappaLower == nil:
			return core.JudgeAdvisory, fmt.Sprintf("criterion %s: no kappa", c.Criterion)
		case *c.KappaLower < minKappa:
			return core.JudgeAdvisory, fmt.Sprintf("criterion %s: kappa lower bound %.2f under %.2f", c.Criterion, *c.KappaLower, minKappa)
		}
	}
	return core.JudgeGate, ""
}

// shortOfLabels reports whether some criterion has fewer held-out labels than the bar asks.
func shortOfLabels(m core.CalibrationMetrics, bar core.CalibrationBar) bool {
	return slices.ContainsFunc(m.Criteria, func(c core.CriterionMetrics) bool { return c.HeldOut < bar.MinLabelsOrDefault() })
}

// modelVersions answers a judge's model version from versions by model name: its model's, or the sum of
// its panel models'.
func modelVersions(spec core.JudgeSpec, versions map[string]int64) int64 {
	if spec.Model != "" {
		return versions[spec.Model]
	}
	var sum int64
	for _, m := range spec.Panel {
		sum += versions[m]
	}
	return sum
}

// judgeModelVersion answers a judge's model version in the snapshot: its model object's version, or the
// sum of its panel models' versions.
func judgeModelVersion(spec core.JudgeSpec, snap *core.Snapshot) int64 {
	if snap == nil {
		return 0
	}
	return modelVersions(spec, snap.ModelVersion)
}

// statusNow answers what a judge version's latest calibration means now: its status and reason when its model
// answers as it did when measured (modelChanged false, judgeModelChange) and the rubric's choice keys are the same,
// else uncalibrated with no reason.
func statusNow(cal *core.Calibration, modelChanged bool, keys map[string][]string) (status, reason string) {
	if cal == nil || modelChanged || !maps.EqualFunc(cal.Metrics.ChoiceKeys, keys, slices.Equal) {
		return core.JudgeUncalibrated, ""
	}
	return cal.Status, cal.Reason
}

// versionStatus answers the latest calibration of the judge version (nil when it has none) and the status it reads
// as now, against what the judge's model answers now (judgeModelChange) and the rubric.
func versionStatus(ctx context.Context, s *Service, project, judge string, version int64, spec core.JudgeSpec, rubric core.RubricSpec) (*core.Calibration, string, string, error) {
	cal, err := s.store.LatestCalibration(ctx, project, judge, version)
	if errors.Is(err, core.ErrNotFound) {
		return nil, core.JudgeUncalibrated, "", nil
	}
	if err != nil {
		return nil, "", "", err
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, "", "", err
	}
	changed, _, err := judgeModelChange(ctx, s, project, judge, spec, cal, snap)
	if err != nil {
		return nil, "", "", err
	}
	status, reason := statusNow(cal, changed, choiceKeys(rubric))
	return cal, status, reason, nil
}

// judgeNow reads a judge's current version and spec, and its rubric's spec. A missing judge wraps
// core.ErrNotFound.
func judgeNow(ctx context.Context, s *Service, project, judge string) (int64, core.JudgeSpec, core.RubricSpec, error) {
	obj, err := s.store.GetObject(ctx, project, core.KindJudge, judge)
	if err != nil {
		return 0, core.JudgeSpec{}, core.RubricSpec{}, err
	}
	var spec core.JudgeSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return 0, core.JudgeSpec{}, core.RubricSpec{}, fmt.Errorf("judge %s: its spec does not decode: %w", judge, err)
	}
	rubric, _, err := s.labelRubric(ctx, project, spec.Rubric)
	if err != nil {
		return 0, core.JudgeSpec{}, core.RubricSpec{}, err
	}
	return obj.Version, spec, rubric, nil
}

// currentStatus answers the current version of a judge, its latest calibration (nil when it has none),
// and the status and reason that calibration reads as now: its own when its model answers as it did when
// measured and the rubric's choice keys are the same, else uncalibrated.
func currentStatus(ctx context.Context, s *Service, project, judge string) (version int64, cal *core.Calibration, status, reason string, err error) {
	version, spec, rubric, err := judgeNow(ctx, s, project, judge)
	if err != nil {
		return 0, nil, "", "", err
	}
	cal, status, reason, err = versionStatus(ctx, s, project, judge, version, spec, rubric)
	return version, cal, status, reason, err
}

// CalibrationAnswer answers a judge's current version and status, the bar of its rubric, its version's
// newest calibration and its newest calibrations of every version. A missing judge wraps core.ErrNotFound.
func (s *Service) CalibrationAnswer(ctx context.Context, p core.Principal, judge string) (*api.CalibrationAnswer, error) {
	version, spec, rubric, err := judgeNow(ctx, s, p.Project, judge)
	if err != nil {
		return nil, err
	}
	cal, status, reason, err := versionStatus(ctx, s, p.Project, judge, version, spec, rubric)
	if err != nil {
		return nil, err
	}
	history, err := s.store.ListCalibrations(ctx, p.Project, judge, calibrationHistory)
	if err != nil {
		return nil, err
	}
	return &api.CalibrationAnswer{Judge: judge, Version: version, Status: status, Reason: reason,
		MinLabels: rubric.Calibration.MinLabelsOrDefault(), MinKappa: rubric.Calibration.MinKappaOrDefault(),
		Calibration: cal, History: history}, nil
}

// calibrationItems answers the run's labelled examples, by case id, with the judge's scores. An outcome
// kept from before a resume holds no scores: the run's judge scores are read once for those.
func calibrationItems(ctx context.Context, s *Service, run *core.EvalRun, outcomes []Outcome) ([]calibItem, error) {
	slices.SortFunc(outcomes, func(a, b Outcome) int { return cmp.Compare(a.Result.CaseID, b.Result.CaseID) })
	var stored map[string][]core.Score
	items := make([]calibItem, 0, len(outcomes))
	for _, o := range outcomes {
		if o.Item == nil || len(o.Item.Labels) == 0 {
			continue
		}
		scores := o.Result.Scores
		if len(scores) == 0 && (o.Result.Status == core.ResultOK || o.Result.Status == core.ResultReused) {
			if stored == nil {
				list, err := s.store.ListScores(ctx, s.keys, run.Project, core.ScoreFilter{RunID: run.ID, Source: core.ScoreSourceJudge})
				if err != nil {
					return nil, err
				}
				stored = map[string][]core.Score{}
				for _, sc := range list {
					stored[sc.ResultID] = append(stored[sc.ResultID], sc)
				}
			}
			scores = stored[o.Result.ID]
		}
		items = append(items, calibItem{split: o.Item.Split, labels: o.Item.Labels, scores: scores,
			length: utf8.RuneCountInString(outputText(o.Item.Output)), callID: o.Item.Case.Meta.CallID})
	}
	return items, nil
}

// sameFamily answers whether the judge's model family (any panel model's, for a panel) is the family of
// a call some example's output answered: nil when no example names a call the ledger holds, or when the
// ledger cannot be read, which is logged and does not fail the calibration. It reads the ledger twice at
// most, whatever the number of examples.
func sameFamily(ctx context.Context, s *Service, project string, spec core.JudgeSpec, items []calibItem) *bool {
	var ids []string
	seen := map[string]bool{}
	for _, it := range items {
		if core.ValidID(it.callID) && !seen[it.callID] {
			seen[it.callID] = true
			ids = append(ids, it.callID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	answer, err := sameFamilyOf(ctx, s, project, spec, ids)
	if err != nil {
		s.log.Warn("eval: a calibration's same-family check could not read the ledger", "project", project, "err", err)
		return nil
	}
	return answer
}

// sameFamilyOf is sameFamily over the calls ids: the first attempt of a call holds its family, as GetCall
// reads it.
func sameFamilyOf(ctx context.Context, s *Service, project string, spec core.JudgeSpec, ids []string) (*bool, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	var families []string
	for _, m := range append([]string{spec.Model}, spec.Panel...) {
		if f := snap.Models[m].Family; m != "" && f != "" && !slices.Contains(families, f) {
			families = append(families, f)
		}
	}
	if len(families) > 0 {
		rows, _, err := s.store.ListCalls(ctx, project, core.CallFilter{IDs: ids, Limit: 1,
			Where: []core.Filter{{Key: "family", Op: core.FilterEq, Values: families}}})
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			yes := true
			return &yes, nil
		}
	}
	rows, _, err := s.store.ListCalls(ctx, project, core.CallFilter{IDs: ids, Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	no := false
	return &no, nil
}

// judgeStatusChange is the change row of a calibration that moves its judge version from before.
func judgeStatusChange(cal core.Calibration, before string) (*core.Change, error) {
	b, err := json.Marshal(struct {
		Status string `json:"status"`
	}{before})
	if err != nil {
		return nil, err
	}
	a, err := json.Marshal(struct {
		Status      string `json:"status"`
		Reason      string `json:"reason"`
		Calibration string `json:"calibration"`
	}{cal.Status, cal.Reason, cal.ID})
	if err != nil {
		return nil, err
	}
	return &core.Change{Project: cal.Project, Kind: core.KindJudgeStatus, Name: cal.Judge, Version: cal.JudgeVersion,
		Before: b, After: a, Reason: "calibration " + cal.ID, Actor: "evals", ActorKind: "system"}, nil
}

// calibrationEnd writes the calibration of a calibration run that ended done, with a judge_status change
// row when its status differs from the judge version's status before. When a criterion is short of
// held-out labels, it also enqueues the outputs of the newest done run that used the judge for labelling.
func calibrationEnd(ctx context.Context, x *Exec) error {
	run, s := x.Run, x.Svc
	if run.Kind != core.RunKindCalibration || run.Status != core.RunDone {
		return nil
	}
	name, rj, ok := calibrationJudge(run)
	if !ok {
		return fmt.Errorf("calibration run %s holds no single judge", run.ID)
	}
	items, err := calibrationItems(ctx, s, run, x.Finished())
	if err != nil {
		return err
	}
	cal := core.Calibration{ID: core.NewID(), Project: run.Project, Judge: name, JudgeVersion: rj.Version,
		RubricVersion: rj.RubricVersion, JudgeModelVersion: modelVersions(rj.Spec, rj.ModelVersions), RunID: run.ID}
	cal.Metrics = calibrationMetrics(cal.ID, rj.Rubric, items)
	cal.Metrics.Bias.SameFamily = sameFamily(ctx, s, run.Project, rj.Spec, items)
	cal.Status, cal.Reason = calibrationStatus(cal.Metrics, rj.Rubric.Calibration)
	if err := writeCalibration(ctx, s, run.Project, rj, cal); err != nil {
		return err
	}
	if shortOfLabels(cal.Metrics, rj.Rubric.Calibration) {
		enqueueForCalibration(ctx, s, run, name, rj.Spec.Rubric)
	}
	return nil
}

// calibrationWrites is how many times writeCalibration reads the judge's status and writes before it gives
// up: each refusal means another calibration of the judge was written meanwhile.
const calibrationWrites = 3

// writeCalibration writes cal, with a judge_status change row when its status differs from the status the
// judge version has now. The status is read against the latest calibration, and the write is refused when
// another calibration became the latest since: then it reads again, so two calibrations ending together
// write one change row each, each from the status the other left.
func writeCalibration(ctx context.Context, s *Service, project string, rj core.RunJudge, cal core.Calibration) error {
	rubric, _, err := s.labelRubric(ctx, project, rj.Spec.Rubric)
	if err != nil {
		return err
	}
	for try := 1; ; try++ {
		latest, before, _, err := versionStatus(ctx, s, project, cal.Judge, rj.Version, rj.Spec, rubric)
		if err != nil {
			return err
		}
		prev := ""
		if latest != nil {
			prev = latest.ID
		}
		var change *core.Change
		if before != cal.Status {
			if change, err = judgeStatusChange(cal, before); err != nil {
				return err
			}
		}
		err = s.store.PutCalibration(ctx, cal, prev, change)
		if !errors.Is(err, core.ErrConflict) || try == calibrationWrites {
			return err
		}
	}
}

// enqueueForCalibration enqueues for labelling the outputs of the newest done run of kind run, online or
// backfill, among the project's newest runs, whose specs hold the judge. A failure is a warning only.
func enqueueForCalibration(ctx context.Context, s *Service, run *core.EvalRun, judge, rubric string) {
	runs, _, err := s.store.ListEvalRuns(ctx, run.Project, core.RunFilter{Limit: calibrationLookback})
	if err != nil {
		s.log.Warn("eval: a short calibration could not list runs to label", "run", run.ID, "err", err)
		return
	}
	for _, r := range runs {
		if r.Status != core.RunDone || (r.Kind != core.RunKindRun && r.Kind != core.RunKindOnline && r.Kind != core.RunKindBackfill) {
			continue
		}
		if _, ok := r.Specs.Judges[judge]; !ok {
			continue
		}
		p := core.Principal{Project: run.Project, Name: "evals", Kind: "key", Role: core.RoleChange}
		if _, err := s.EnqueueRunLabels(ctx, p, rubric, r.ID); err != nil {
			s.log.Warn("eval: a short calibration could not enqueue labels", "run", run.ID, "source", r.ID, "err", err)
		}
		return
	}
}
