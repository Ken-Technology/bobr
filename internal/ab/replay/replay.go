// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package replay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/core"
)

// A replay runs both arms of a phase on the same captured inputs: it builds an evals dataset from the phase's
// captured calls, a share per arm, and starts an evals run of the suite on it with the control as the baseline.
// The run's candidates run the arms as the registry holds them at run time.

// The sample a replay takes when the request gives none, and the most it takes.
const (
	defaultSample = 50
	maxSample     = 1000
)

// pageSize is the most changes one ListChanges read answers.
const pageSize = 500

// Env is what a replay needs. The API handler builds it for each request from its parts.
type Env struct {
	Store  core.Store      // the wrapped store
	Runner core.EvalRunner // api.Parts.Evals
	// CreateDataset creates an empty dataset on an operation: the code putDataset runs.
	CreateDataset func(ctx context.Context, p core.Principal, a core.Audit, name, operation string) error
	// AddFromCalls fills a dataset from captured production calls: the code addCasesFromCalls runs.
	AddFromCalls func(ctx context.Context, p core.Principal, a core.Audit, dataset string, f FromCalls) (core.CaseCounts, error)
	Now          func() time.Time
}

// FromCalls is the part of addCasesFromCalls's body a replay sets.
type FromCalls struct {
	Operation, Variant, Experiment string
	Since, Until                   time.Time
	Sample                         int
}

// Input is one replay request.
type Input struct {
	Project    string
	Principal  core.Principal
	Audit      core.Audit
	Experiment string
	Phase      int // 0 means the newest phase
	Suite      string
	Sample     int // 0 means 50
	DryRun     bool
}

// Started is what a replay did, or would do on a dry run.
type Started struct {
	RunID      string         `json:"run_id"`     // "" on a dry run (the answer schema requires the field)
	Dataset    string         `json:"dataset"`    // ab.<experiment>.p<phase>-<unix seconds>
	Phase      int            `json:"phase"`      // the phase replayed
	Cases      map[string]int `json:"cases"`      // cases added per arm; the arm's share on a dry run
	Baseline   string         `json:"baseline"`   // "variant:<control>"
	Candidates []string       `json:"candidates"` // "variant:<arm>", the control first
	Changed    []string       `json:"changed"`    // arms whose settings changed since the phase
	CapUSD     float64        `json:"cap_usd"`    // the run's spend cap
}

// Start replays one phase of an experiment on a suite: it checks the request, creates the dataset and fills it
// from the phase's captured calls, a share of the sample per arm, starts the evals run under the replay's cap and
// records the replay. A dry run checks the request and answers what it would do, writing nothing. Every refusal
// wraps core.ErrInvalid, a missing experiment or suite core.ErrNotFound, and a dataset name another replay took in
// the same second core.ErrConflict.
func Start(ctx context.Context, env Env, in Input) (*Started, error) {
	st, project, name := env.Store, in.Project, in.Experiment

	// The experiment and the phase.
	spec, err := readExperiment(ctx, st, project, name)
	if err != nil {
		return nil, err
	}
	if spec.State == core.ExperimentDraft {
		return nil, core.Errorf(core.ErrInvalid, "experiment %s has not started", name)
	}
	phases, err := phase.New(st).Phases(ctx, project, name, spec)
	if err != nil {
		return nil, err
	}
	if len(phases) == 0 {
		return nil, core.Errorf(core.ErrInvalid, "experiment %s has not started", name)
	}
	n := in.Phase
	if n == 0 {
		n = len(phases)
	}
	if n < 1 || n > len(phases) {
		return nil, core.Errorf(core.ErrInvalid, "experiment %s has no phase %d", name, n)
	}
	ph := phases[n-1]

	// The operation: a sensitive one has no captures.
	op := spec.Operation
	opObj, err := st.GetObject(ctx, project, core.KindOperation, op)
	if err != nil {
		return nil, err
	}
	var opSpec core.OperationSpec
	if err := json.Unmarshal(opObj.Spec, &opSpec); err != nil {
		return nil, fmt.Errorf("operation %s: its spec does not decode: %w", op, err)
	}
	if opSpec.Sensitive {
		return nil, core.Errorf(core.ErrInvalid, "operation %s is sensitive: it has no captures to replay", op)
	}

	// The suite, on the experiment's operation.
	if in.Suite == "" {
		return nil, core.Errorf(core.ErrInvalid, "suite is required")
	}
	suiteObj, err := st.GetObject(ctx, project, core.KindSuite, in.Suite)
	if err != nil {
		return nil, err
	}
	var suite core.SuiteSpec
	if err := json.Unmarshal(suiteObj.Spec, &suite); err != nil {
		return nil, fmt.Errorf("suite %s: its spec does not decode: %w", in.Suite, err)
	}
	if suite.Operation != op {
		return nil, core.Errorf(core.ErrInvalid, "suite %s runs on operation %s, not %s", in.Suite, suite.Operation, op)
	}

	// The arms, the sample and each arm's share.
	arms := armsOf(spec.Control, ph)
	if len(arms) == 0 || arms[0] != spec.Control {
		return nil, core.Errorf(core.ErrInvalid, "the control %s had weight 0 in phase %d", spec.Control, n)
	}
	sample := in.Sample
	if sample == 0 {
		sample = defaultSample
	}
	if sample < 1 || sample > maxSample {
		return nil, core.Errorf(core.ErrInvalid, "sample must be between 1 and 1000")
	}
	share := (sample + len(arms) - 1) / len(arms)

	// The dataset's name, the cap, and what changed since the phase.
	now := env.Now()
	dataset := fmt.Sprintf("ab.%s.p%d-%d", name, n, now.Unix())
	if !core.ValidName(dataset) {
		return nil, core.Errorf(core.ErrInvalid, "dataset name %s is too long; use a shorter experiment name", dataset)
	}
	capUSD, err := replayCap(ctx, st, project)
	if err != nil {
		return nil, err
	}
	changed, err := changedArms(ctx, st, project, op, ph, arms, now)
	if err != nil {
		return nil, err
	}
	out := &Started{Dataset: dataset, Phase: n, Cases: map[string]int{}, Baseline: candidate(spec.Control),
		Candidates: make([]string, len(arms)), Changed: changed, CapUSD: capUSD}
	for i, arm := range arms {
		out.Candidates[i] = candidate(arm)
	}
	if in.DryRun {
		for _, arm := range arms {
			out.Cases[arm] = share
		}
		return out, nil
	}

	// The dataset, filled from the phase's captured calls, a share per arm. A dataset of that name is another
	// replay of the phase in the same second: creating it again would answer that one as it is.
	switch _, err := st.GetDataset(ctx, project, dataset); {
	case err == nil:
		return nil, core.Errorf(core.ErrConflict, "dataset %s already exists; try again in a second", dataset)
	case !errors.Is(err, core.ErrNotFound):
		return nil, err
	}
	if err := env.CreateDataset(ctx, in.Principal, in.Audit, dataset, op); err != nil {
		return nil, err
	}
	until := now
	if ph.End != nil {
		until = *ph.End
	}
	total := 0
	for _, arm := range arms {
		counts, err := env.AddFromCalls(ctx, in.Principal, in.Audit, dataset, FromCalls{
			Operation: op, Variant: arm, Experiment: name, Since: ph.Start, Until: until, Sample: share,
		})
		if err != nil {
			return nil, err
		}
		out.Cases[arm] = counts.Added
		total += counts.Added
	}
	if total == 0 {
		return nil, core.Errorf(core.ErrInvalid, "phase %d of experiment %s has no captured calls to replay", n, name)
	}

	// The run: the control is the baseline, which the run puts first, and each other arm is a candidate. It scores
	// every replayed call, so it names split all: a run that names none starts on the split the suite's gate reads.
	run, err := env.Runner.Start(ctx, in.Principal, core.StartRun{
		Suite: in.Suite, Dataset: dataset, Candidates: out.Candidates[1:], Baseline: out.Baseline, Split: core.SplitAll, CapUSD: capUSD,
	})
	if err != nil {
		return nil, err
	}
	if err := st.SaveReplay(ctx, project, name, n, run.ID, dataset); err != nil {
		return nil, err
	}
	out.RunID = run.ID
	return out, nil
}

// candidate is the evals candidate that runs variant arm.
func candidate(arm string) string { return core.CandidateVariant + ":" + arm }

// readExperiment reads one experiment's spec, defaults applied. A missing one is an error wrapping core.ErrNotFound.
func readExperiment(ctx context.Context, st core.Store, project, name string) (core.ExperimentSpec, error) {
	obj, err := st.GetObject(ctx, project, core.KindExperiment, name)
	if err != nil {
		return core.ExperimentSpec{}, err
	}
	var spec core.ExperimentSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return core.ExperimentSpec{}, fmt.Errorf("experiment %s: its spec does not decode: %w", name, err)
	}
	return spec.WithDefaults(), nil
}

// armsOf lists the phase's arms, the variants with weight above 0: the control first when it is one, then the
// others by name.
func armsOf(control string, ph core.Phase) []string {
	var arms []string
	for _, v := range ph.Variants {
		if v.Weight > 0 && !slices.Contains(arms, v.Name) {
			arms = append(arms, v.Name)
		}
	}
	slices.Sort(arms)
	if i := slices.Index(arms, control); i > 0 {
		arms = append([]string{control}, slices.Delete(arms, i, i+1)...)
	}
	return arms
}

// replayCap is a replay run's spend cap: the smaller of the project's ab.replay_cap_usd and tests.run_cap_usd,
// each with its default (2 and 5) when the settings object or the field is missing.
func replayCap(ctx context.Context, st core.Store, project string) (float64, error) {
	var spec core.SettingsSpec
	obj, err := st.GetObject(ctx, project, core.KindSettings, "project")
	switch {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return 0, err
	default:
		if err := json.Unmarshal(obj.Spec, &spec); err != nil {
			return 0, fmt.Errorf("the settings of project %s do not decode: %w", project, err)
		}
	}
	return min(spec.AB.ReplayCap(), spec.Tests.RunCapOrDefault()), nil
}

// changedArms lists the arms, in their order, whose settings in the operation as it was during the phase (at its
// start) differ from those in the operation as it was at at, or whose variant the operation no longer has then. An
// arm's settings are what its calls run: its variant's settings over the operation's own, merged as a call merges
// them, so a move of the operation's model changes every arm that sets no model of its own. eval_gate, which no
// call reads, does not count. The phase side takes the variants from the phase finder's Variants. The operation
// as it was at a time is the After of its newest change row created at or before then. Settings are compared as
// decoded JSON, so key order does not matter. It answers an empty list, not nil, when no arm changed.
func changedArms(ctx context.Context, st core.Store, project, operation string, ph core.Phase, arms []string, at time.Time) ([]string, error) {
	during, err := operationAt(ctx, st, project, operation, ph.Start)
	if err != nil {
		return nil, err
	}
	then, err := operationAt(ctx, st, project, operation, at)
	if err != nil {
		return nil, err
	}
	var base core.Settings
	if during != nil {
		base = during.Settings
	}
	out := []string{}
	for _, arm := range arms {
		i := slices.IndexFunc(ph.Variants, func(v core.Variant) bool { return v.Name == arm })
		j := -1
		if then != nil {
			j = slices.IndexFunc(then.Variants, func(v core.Variant) bool { return v.Name == arm })
		}
		if i < 0 || j < 0 {
			out = append(out, arm)
			continue
		}
		same, err := sameSettings(armSettings(base, ph.Variants[i].Settings), armSettings(then.Settings, then.Variants[j].Settings))
		if err != nil {
			return nil, err
		}
		if !same {
			out = append(out, arm)
		}
	}
	return out, nil
}

// armSettings is what an arm's calls run of the operation: the variant's settings over the operation's, eval_gate
// aside.
func armSettings(operation, variant core.Settings) core.Settings {
	s := core.MergeSettings(operation, variant)
	s.EvalGate = ""
	return s
}

// operationAt answers the operation as its newest change row created at or before at holds it (the row's After),
// reading newest first a page at a time; nil when no such row exists or that row deleted it. An operation with no
// variants has default at 100, as the phase finder reads it.
func operationAt(ctx context.Context, st core.Store, project, operation string, at time.Time) (*core.OperationSpec, error) {
	var before int64
	for {
		page, err := st.ListChanges(ctx, project, core.KindOperation, operation, before, pageSize)
		if err != nil {
			return nil, err
		}
		for _, c := range page {
			if c.CreatedAt.After(at) {
				continue
			}
			if s := bytes.TrimSpace(c.After); len(s) == 0 || string(s) == "null" {
				return nil, nil
			}
			var op core.OperationSpec
			if err := json.Unmarshal(c.After, &op); err != nil {
				return nil, fmt.Errorf("operation %s: a change row's spec does not decode: %w", operation, err)
			}
			if len(op.Variants) == 0 {
				op.Variants = []core.Variant{{Name: core.DefaultVariant, Weight: 100}}
			}
			return &op, nil
		}
		if len(page) < pageSize {
			return nil, nil
		}
		before = page[len(page)-1].ID
	}
}

// sameSettings reports whether two settings are the same once each is written as JSON and decoded again.
func sameSettings(a, b core.Settings) (bool, error) {
	var da, db any
	for _, side := range []struct {
		s   core.Settings
		out *any
	}{{a, &da}, {b, &db}} {
		raw, err := json.Marshal(side.s)
		if err != nil {
			return false, err
		}
		if err := json.Unmarshal(raw, side.out); err != nil {
			return false, err
		}
	}
	return reflect.DeepEqual(da, db), nil
}
