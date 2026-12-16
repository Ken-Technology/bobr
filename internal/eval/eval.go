// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package eval runs evals: it plans a run's items, generates each output through the gateway, scores
// it, records it and summarizes the run. Parts register themselves from init() in their own file.
package eval

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Options builds the eval service.
type Options struct {
	Store     core.Store
	Registry  *registry.Memory
	Ledger    core.Ledger
	Pricer    core.Pricer
	Box       core.SecretBox // the box of purpose "evals"
	MasterKey []byte         // the fingerprint key is derived from it
	Clock     core.Clock
	Log       *slog.Logger
	Owner     string // this process's lease name; "" means "<hostname>/<pid>"
}

// Service runs evals and implements core.EvalRunner. Parts in this package read its fields.
type Service struct {
	store    core.Store
	registry *registry.Memory
	ledger   core.Ledger
	pricer   core.Pricer
	keys     core.EvalKeys // core.NewEvalKeys(o.Box, o.MasterKey)
	clock    core.Clock
	log      *slog.Logger
	owner    string
	api      atomic.Pointer[api.API]
	exec     *runQueue // the runs this process executes, and those waiting for the executor
}

var _ core.EvalRunner = (*Service)(nil)

// New builds the service on o.
func New(o Options) *Service {
	owner := o.Owner
	if owner == "" {
		host, err := os.Hostname()
		if err != nil || host == "" {
			host = "unknown"
		}
		owner = host + "/" + strconv.Itoa(os.Getpid())
	}
	return &Service{
		store:    o.Store,
		registry: o.Registry,
		ledger:   o.Ledger,
		pricer:   o.Pricer,
		keys:     core.NewEvalKeys(o.Box, o.MasterKey),
		clock:    o.Clock,
		log:      o.Log,
		owner:    owner,
		exec:     newRunQueue(),
	}
}

// Bind keeps the built API. A part reads the resolver and every other hook part from
// s.API().Parts() when it runs, never from a value taken earlier.
func (s *Service) Bind(a *api.API) { s.api.Store(a) }

// API answers the API Bind kept; nil before Bind.
func (s *Service) API() *api.API { return s.api.Load() }

// Jobs answers one api.Job per registered loop: Name "eval." + loop name, its Every and PerProcess,
// and a Run that calls the loop's Run with s.
func (s *Service) Jobs() []api.Job {
	jobs := make([]api.Job, 0, len(loops))
	for _, l := range loops {
		run := l.Run
		jobs = append(jobs, api.Job{
			Name:       "eval." + l.Name,
			Every:      l.Every,
			PerProcess: l.PerProcess,
			Run:        func(ctx context.Context, _ *api.API) error { return run(ctx, s) },
		})
	}
	return jobs
}

// errNotBound is what Start answers before Bind.
var errNotBound = errors.New("the eval service is not bound")

// Start checks the request, copies the suite's spec and every judge and rubric its scorers name into
// the run, pins the dataset at now, sets the cap, runs the start checks, keeps what each candidate runs
// (describeCandidates), writes the run and hands a server run to the executor. Every refusal wraps
// core.ErrInvalid and names what is wrong.
func (s *Service) Start(ctx context.Context, p core.Principal, in core.StartRun) (*core.EvalRun, error) {
	run, err := s.prepare(ctx, p, in, false)
	if err != nil {
		return nil, err
	}
	if err := s.store.CreateRun(ctx, run); err != nil {
		return nil, err
	}
	if run.Executor == core.ExecutorServer && run.Status == core.RunRunning {
		s.exec.add(run.Project, run.ID)
	}
	return run, nil
}

// prepare builds the run Start writes for in: every check, the start checks and what each candidate runs. With
// dryRun the start checks write nothing (Exec.DryRun). Every refusal is Start's.
func (s *Service) prepare(ctx context.Context, p core.Principal, in core.StartRun, dryRun bool) (*core.EvalRun, error) {
	a := s.API()
	if a == nil {
		return nil, errNotBound
	}
	kind := cmp.Or(in.Kind, core.RunKindRun)
	if _, ok := plannerFor(kind); !ok {
		return nil, core.Errorf(core.ErrInvalid, "run kind %s is not supported", kind)
	}
	executor := cmp.Or(in.Executor, core.ExecutorServer)
	if executor != core.ExecutorServer && executor != core.ExecutorClient {
		return nil, core.Errorf(core.ErrInvalid, "executor must be server or client")
	}
	project := p.Project

	// The suite, and the dataset of a run: the request's, else the suite's own.
	var suite *core.SuiteSpec
	var suiteVersion int64
	var dataset string
	switch kind {
	case core.RunKindRun, core.RunKindBackfill, core.RunKindOnline, core.RunKindRescore:
		if in.Suite == "" {
			return nil, core.Errorf(core.ErrInvalid, "suite is required")
		}
	}
	if in.Dataset != "" && kind != core.RunKindRun {
		return nil, core.Errorf(core.ErrInvalid, "dataset is only for a run of kind run")
	}
	if in.Suite != "" {
		obj, err := s.store.GetObject(ctx, project, core.KindSuite, in.Suite)
		if err != nil {
			return nil, missing(err, "suite %s does not exist", in.Suite)
		}
		suite = new(core.SuiteSpec)
		if err := json.Unmarshal(obj.Spec, suite); err != nil {
			return nil, fmt.Errorf("suite %s: its spec does not decode: %w", in.Suite, err)
		}
		suiteVersion = obj.Version
		dataset = cmp.Or(in.Dataset, suite.Dataset)
		if kind == core.RunKindRun {
			d, err := s.store.GetDataset(ctx, project, dataset)
			if err != nil {
				return nil, missing(err, "dataset %s does not exist", dataset)
			}
			if in.Dataset != "" && d.Operation != "" && d.Operation != suite.Operation {
				return nil, core.Errorf(core.ErrInvalid, "dataset %s is for operation %s; suite %s runs on %s",
					dataset, d.Operation, in.Suite, suite.Operation)
			}
		}
	}

	// The candidates: the baseline first, then the others in order.
	raws := in.Candidates
	if in.Baseline != "" {
		raws = append([]string{in.Baseline}, in.Candidates...)
	}
	var cands []core.Candidate
	var baseline string
	seen := map[string]bool{}
	for i, raw := range raws {
		c, err := core.ParseCandidate(raw)
		if err != nil {
			return nil, err
		}
		if seen[c.Raw] {
			return nil, core.Errorf(core.ErrInvalid, "candidate %s appears twice", c.Raw)
		}
		seen[c.Raw] = true
		// A client run's candidates run on the client: only a server run needs a generator here.
		if _, ok := generatorFor(c.Kind); !ok && executor == core.ExecutorServer {
			return nil, core.Errorf(core.ErrInvalid, "candidate %s: kind %s does not run on the server", c.Raw, c.Kind)
		}
		if i == 0 && in.Baseline != "" {
			baseline = c.Raw
		}
		cands = append(cands, c)
	}
	if len(cands) == 0 && kind != core.RunKindCalibration {
		return nil, core.Errorf(core.ErrInvalid, "at least one candidate is required")
	}

	split, err := s.startSplit(ctx, project, kind, suite, dataset, in.Split)
	if err != nil {
		return nil, err
	}
	repeats := in.Repeats
	if repeats == 0 && suite != nil {
		repeats = suite.RepeatsOrDefault()
	}
	if repeats == 0 {
		repeats = 1
	}
	if repeats < 1 || repeats > 10 {
		return nil, core.Errorf(core.ErrInvalid, "repeats must be 1 to 10")
	}
	if in.Sample < 0 {
		return nil, core.Errorf(core.ErrInvalid, "sample must be at least 0")
	}
	if in.Precision < 0 {
		return nil, core.Errorf(core.ErrInvalid, "precision must be at least 0")
	}
	if in.Parent != "" && !core.ValidID(in.Parent) {
		return nil, core.Errorf(core.ErrInvalid, "parent must be a run id")
	}

	// The cap: the request's, else the suite's, else the project's run cap.
	capUSD := in.CapUSD
	if capUSD == 0 && suite != nil {
		capUSD = suite.CapUSD
	}
	if capUSD == 0 {
		ts, err := s.TestSettings(ctx, project)
		if err != nil {
			return nil, err
		}
		capUSD = ts.RunCapOrDefault()
	}
	if capUSD < 0 || capUSD > core.MaxCapUSD {
		return nil, core.Errorf(core.ErrInvalid, "cap_usd must be between 0 and %d", core.MaxCapUSD)
	}

	// The specs: the suite and every judge its scorers name, and the request's judge.
	specs := core.RunSpecs{Suite: suite}
	var judges []string
	if suite != nil {
		for _, sc := range suite.Scorers {
			if sc.Type == core.ScorerJudge || sc.Type == core.ScorerPairwise {
				if sc.Judge == "" {
					return nil, core.Errorf(core.ErrInvalid, "scorer %s names no judge", sc.Name)
				}
				judges = append(judges, sc.Judge)
			}
		}
	}
	if in.Judge != "" {
		judges = append(judges, in.Judge)
	}
	for _, name := range judges {
		if _, done := specs.Judges[name]; done {
			continue
		}
		rj, err := s.runJudge(ctx, project, name)
		if err != nil {
			return nil, err
		}
		if specs.Judges == nil {
			specs.Judges = map[string]core.RunJudge{}
		}
		specs.Judges[name] = rj
	}

	now := s.clock.Now().UTC()
	run := &core.EvalRun{
		ID: core.NewID(), Project: project, Kind: kind, Suite: in.Suite, SuiteVersion: suiteVersion, Specs: specs,
		DatasetAsOf: &now, Split: split, SampleN: in.Sample, SampleSeed: in.Seed, Repeats: repeats, Fresh: in.Fresh,
		StopPrecision: in.Precision, Candidates: cands, Baseline: baseline, CallFilter: in.Calls, Executor: executor,
		Status: core.RunRunning, CapUSD: capUSD, Owner: s.owner, HeartbeatAt: &now, ParentRun: in.Parent,
		CreatedBy: p.Name, CreatedByKind: p.Kind,
	}
	if suite != nil {
		run.Dataset = dataset
	}
	x := &Exec{Run: run, Svc: s, Caller: a, Files: in.Files, DryRun: dryRun}
	for _, check := range startChecks {
		if err := check(ctx, x, p); err != nil {
			return nil, err
		}
	}
	x.Files = nil
	s.describeCandidates(ctx, x)
	return run, nil
}

// startSplit answers the split a run starts on: the one the request names, as it is. A run of kind run that names
// none starts on the split its suite's gate reads, so its result can be decided, unless its dataset holds no case
// on that split: then it runs on all, rather than on no case. Every other kind that names none runs on all.
func (s *Service) startSplit(ctx context.Context, project, kind string, suite *core.SuiteSpec, dataset, asked string) (string, error) {
	switch asked {
	case core.SplitDev, core.SplitHoldout, core.SplitAll:
		return asked, nil
	case "":
	default:
		return "", core.Errorf(core.ErrInvalid, "split must be dev, holdout or all")
	}
	if kind != core.RunKindRun || suite == nil {
		return core.SplitAll, nil
	}
	gate := evalgate.GateOf(suite.Gate).Split
	if gate == core.SplitAll {
		return gate, nil
	}
	n, err := s.store.CountDatasetCases(ctx, project, dataset, gate, nil)
	if err != nil {
		return "", missing(err, "dataset %s does not exist", dataset)
	}
	if n == 0 {
		return core.SplitAll, nil
	}
	return gate, nil
}

// missing answers a lookup's error: one wrapping core.ErrNotFound becomes core.ErrInvalid with the
// message, any other is answered as it is.
func missing(err error, format string, args ...any) error {
	if errors.Is(err, core.ErrNotFound) {
		return core.Errorf(core.ErrInvalid, format, args...)
	}
	return err
}

// runJudge copies one judge, its rubric and the versions of its models, as a run keeps them. A model
// name that is a family's keeps the family's version, as the start checks accept a family name.
func (s *Service) runJudge(ctx context.Context, project, name string) (core.RunJudge, error) {
	obj, err := s.store.GetObject(ctx, project, core.KindJudge, name)
	if err != nil {
		return core.RunJudge{}, missing(err, "judge %s does not exist", name)
	}
	rj := core.RunJudge{Version: obj.Version}
	if err := json.Unmarshal(obj.Spec, &rj.Spec); err != nil {
		return core.RunJudge{}, fmt.Errorf("judge %s: its spec does not decode: %w", name, err)
	}
	robj, err := s.store.GetObject(ctx, project, core.KindRubric, rj.Spec.Rubric)
	if err != nil {
		return core.RunJudge{}, missing(err, "rubric %s does not exist", rj.Spec.Rubric)
	}
	rj.RubricVersion = robj.Version
	if err := json.Unmarshal(robj.Spec, &rj.Rubric); err != nil {
		return core.RunJudge{}, fmt.Errorf("rubric %s: its spec does not decode: %w", rj.Spec.Rubric, err)
	}
	models := rj.Spec.Panel
	if rj.Spec.Model != "" {
		models = append([]string{rj.Spec.Model}, models...)
	}
	for _, m := range models {
		mobj, err := s.store.GetObject(ctx, project, core.KindModel, m)
		if errors.Is(err, core.ErrNotFound) {
			mobj, err = s.store.GetObject(ctx, project, core.KindFamily, m)
		}
		if err != nil {
			return core.RunJudge{}, missing(err, "model %s does not exist", m)
		}
		if rj.ModelVersions == nil {
			rj.ModelVersions = map[string]int64{}
		}
		rj.ModelVersions[m] = mobj.Version
	}
	return rj, nil
}

// Stop stops a running or paused run with reason requested. A run this process executes is
// cancelled now, and its execution ends it. A running server run another process holds a live lease
// on is ended by that process, which sees the status within 2 seconds. Any other run (a paused one,
// one no process executes, a client run) is ended here as the executor ends a stopped run: its unrun
// items get skipped results, its summary is written and the end hooks run, which close its test spend
// counter.
func (s *Service) Stop(ctx context.Context, p core.Principal, project, id string) error {
	run, err := s.store.GetEvalRun(ctx, project, id)
	if err != nil {
		return err
	}
	from := run.Status
	if from != core.RunRunning && from != core.RunPaused {
		return core.Errorf(core.ErrConflict, "run %s is already %s", id, run.Status)
	}
	now := s.clock.Now().UTC()
	run.Status, run.StopReason, run.FinishedAt = core.RunStopped, core.StopRequested, &now
	if err := s.store.UpdateRun(ctx, run, core.RunRunning, core.RunPaused); err != nil {
		return err
	}
	if s.exec.cancel(id, errRunStopped) || from == core.RunRunning && s.leasedElsewhere(run, now) {
		return nil
	}
	s.endStopped(ctx, run)
	return nil
}

// leasedElsewhere reports whether another process holds a live lease on the server run at now.
func (s *Service) leasedElsewhere(run *core.EvalRun, now time.Time) bool {
	return run.Executor == core.ExecutorServer && run.Owner != s.owner && run.HeartbeatAt != nil &&
		now.Sub(*run.HeartbeatAt) < leaseStale
}

// Resume takes a paused or running server run back to running and executes it, keeping finished results.
func (s *Service) Resume(ctx context.Context, project, id string) error {
	run, err := s.store.GetEvalRun(ctx, project, id)
	if err != nil {
		return err
	}
	switch {
	case run.Executor != core.ExecutorServer:
		return core.Errorf(core.ErrConflict, "run %s runs on a client", id)
	case run.Status != core.RunRunning && run.Status != core.RunPaused:
		return core.Errorf(core.ErrConflict, "run %s is already %s", id, run.Status)
	}
	run.Status, run.StopReason, run.ResumeAt = core.RunRunning, "", nil
	if err := s.store.UpdateRun(ctx, run, core.RunRunning, core.RunPaused); err != nil {
		return err
	}
	s.exec.add(project, id)
	return nil
}

// Item is one (case, candidate, repeat) of a run's plan.
type Item struct {
	ResultID  string // core.ResultID(run, case, candidate, repeat)
	Case      core.Case
	Candidate core.Candidate
	Repeat    int
	Split     string
	CallID    string           // an item over a call (backfill, online); also Case.ID
	Output    *core.Response   // set by a planner that already holds the output: nothing is generated
	Labels    []core.CaseLabel // a calibration item: the people's labels
	NoStore   bool             // its output and reasons are never stored (sensitive or zero-retention)
}

// Generation is what a generator answers for one item.
type Generation struct {
	Output    *core.Response
	GenCallID string
	CostUSD   float64
	LatencyMS int64
	ErrorKind string           // "" when Output is good; else the call's error kind and Output is nil
	Budget    *core.BudgetMark // the call's budget mark, for the stop rules
	NoStore   bool             // the call's operation is sensitive, or its row has a zero-retention privacy
}

// Generator produces outputs for one candidate kind.
type Generator interface {
	// ConfigHash answers what identifies the candidate's call for the item without making it;
	// "" means its output is never reused.
	ConfigHash(ctx context.Context, x *Exec, it *Item) (string, error)
	Generate(ctx context.Context, x *Exec, it *Item) (Generation, error)
}

// Scored is what a scorer answers for one item. Scores hold Reason as plain text: the store seals it.
type Scored struct {
	State   string  // core.StateScored, StateUnscored or StateGraderError
	Value   float64 // in [0, 1] when State is scored
	Scores  []core.Score
	CostUSD float64
	Budget  *core.BudgetMark // the mark of a call it made, for the stop rules
}

// Scorer scores one item's output. An error stops the run; a scorer that cannot decide answers
// a state instead.
type Scorer interface {
	Score(ctx context.Context, x *Exec, it *Item, out *core.Response) (Scored, error)
}

// ScorerFactory builds a scorer from its suite entry, once per run.
type ScorerFactory func(x *Exec, spec core.ScorerSpec) (Scorer, error)

// PairScored is what a pair scorer answers for one case and repeat; Scores go on the candidate's result.
type PairScored struct {
	Scores  []core.Score
	CostUSD float64
	Budget  *core.BudgetMark
}

// PairScorer compares a candidate's output (a) with the baseline's (b). It never decides an item's score.
type PairScorer interface {
	ScorePair(ctx context.Context, x *Exec, a, b *Item, outA, outB *core.Response) (PairScored, error)
}

// PairScorerFactory builds a pair scorer from its suite entry, once per run.
type PairScorerFactory func(x *Exec, spec core.ScorerSpec) (PairScorer, error)

// Planner lists a run's items.
type Planner interface {
	Plan(ctx context.Context, x *Exec) ([]*Item, error)
}

// Reuser finds earlier outputs and verdicts.
type Reuser interface {
	Output(ctx context.Context, x *Exec, it *Item, configHash string) (*core.EvalResult, error)
	Verdict(ctx context.Context, x *Exec, key core.VerdictKey) ([]core.Score, error)
}

// Outcome is one finished item: the result to record, its Scores included, and the budget marks
// of every call the item made.
type Outcome struct {
	Item    *Item
	Result  core.EvalResult
	Budgets []core.BudgetMark
}

// Stop ends or pauses a run.
type Stop struct {
	Status   string     // core.RunStopped or core.RunPaused
	Reason   string     // stop_reason
	ResumeAt *time.Time // a pause's resume time
}

// StopRule sees each finished item, one at a time, and may stop or pause the run.
type StopRule func(x *Exec, o *Outcome) *Stop

// StartCheck sees a new run (x.Run) before its row is written. It may change any field of the
// run, and the row is written as it leaves it; an error refuses the start.
type StartCheck func(ctx context.Context, x *Exec, p core.Principal) error

// EndHook runs with an ended run (x.Run, its status and summary set) before the run's last update.
type EndHook func(ctx context.Context, x *Exec) error

// Loop is background work, run by the server as the api.Job "eval." + Name.
type Loop struct {
	Name       string
	Every      time.Duration
	PerProcess bool
	Run        func(ctx context.Context, s *Service) error
}

// Caller makes one call through the gateway: *api.API in process, or the CLI's HTTP caller.
type Caller interface {
	Call(ctx context.Context, in api.CallInput) *api.CallResult
}

var _ Caller = (*api.API)(nil)

// Exec is one run as the executor runs it, handed to every part.
type Exec struct {
	Run    *core.EvalRun
	Svc    *Service
	Caller Caller
	Files  map[string]string // the text of the files the start request sent, by name; nil after Start
	DryRun bool              // a preview (Service.Preview): the start checks write nothing

	parent *core.EvalRun // a rescore's parent, which its start check read; nil for any other run

	mu       sync.Mutex
	finished []Outcome
}

// Finished answers a copy of the outcomes recorded so far, those kept from before a resume included.
func (x *Exec) Finished() []Outcome {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]Outcome(nil), x.finished...)
}

// Reuser answers the registered reuser, or nil when none is set or the run is fresh.
func (x *Exec) Reuser() Reuser {
	if reuser == nil || (x.Run != nil && x.Run.Fresh) {
		return nil
	}
	return reuser
}

// The registries. Parts register from init(), before anything reads them, so they take no lock.
var (
	generators  = map[string]Generator{}
	scorers     = map[string]ScorerFactory{}
	pairScorers = map[string]PairScorerFactory{}
	planners    = map[string]Planner{}
	stopRules   []StopRule
	startChecks []StartCheck
	endHooks    []EndHook
	loops       []Loop
	loopNames   = map[string]bool{}
	reuser      Reuser
)

// register puts v in m under name, and panics on an empty name, a nil value or a name registered
// twice, naming what (such as "scorer type") and the name.
func register[V any](m map[string]V, what, name string, v V, isNil bool) {
	switch _, taken := m[name]; {
	case name == "":
		panic(fmt.Sprintf("eval: an empty %s registered", what))
	case isNil:
		panic(fmt.Sprintf("eval: %s %q registered with a nil value", what, name))
	case taken:
		panic(fmt.Sprintf("eval: %s %q registered twice", what, name))
	}
	m[name] = v
}

// RegisterGenerator makes g the generator of the candidate kind.
func RegisterGenerator(candidateKind string, g Generator) {
	register(generators, "candidate kind", candidateKind, g, g == nil)
}

// RegisterScorer makes f the factory of the scorer type.
func RegisterScorer(scorerType string, f ScorerFactory) {
	register(scorers, "scorer type", scorerType, f, f == nil)
}

// RegisterPairScorer makes f the factory of the pair scorer type.
func RegisterPairScorer(scorerType string, f PairScorerFactory) {
	register(pairScorers, "pair scorer type", scorerType, f, f == nil)
}

// RegisterPlanner makes p the planner of the run kind.
func RegisterPlanner(runKind string, p Planner) {
	register(planners, "run kind", runKind, p, p == nil)
}

// RegisterStopRule adds r to the stop rules, which see each finished item in registration order.
func RegisterStopRule(r StopRule) {
	if r == nil {
		panic("eval: a nil stop rule registered")
	}
	stopRules = append(stopRules, r)
}

// RegisterStartCheck adds c to the start checks, which see a new run in registration order.
func RegisterStartCheck(c StartCheck) {
	if c == nil {
		panic("eval: a nil start check registered")
	}
	startChecks = append(startChecks, c)
}

// RegisterEndHook adds h to the end hooks, which see an ended run in registration order.
func RegisterEndHook(h EndHook) {
	if h == nil {
		panic("eval: a nil end hook registered")
	}
	endHooks = append(endHooks, h)
}

// RegisterLoop adds l to the loops Jobs answers.
func RegisterLoop(l Loop) {
	switch {
	case l.Name == "":
		panic("eval: a loop with an empty name registered")
	case l.Run == nil:
		panic(fmt.Sprintf("eval: loop %q registered with a nil Run", l.Name))
	case l.Every < time.Second:
		panic(fmt.Sprintf("eval: loop %q registered with Every %s, under one second", l.Name, l.Every))
	case loopNames[l.Name]:
		panic(fmt.Sprintf("eval: loop %q registered twice", l.Name))
	}
	loopNames[l.Name] = true
	loops = append(loops, l)
}

// SetReuser makes r the reuser. Setting a second one panics.
func SetReuser(r Reuser) {
	switch {
	case r == nil:
		panic("eval: a nil reuser set")
	case reuser != nil:
		panic("eval: the reuser set twice")
	}
	reuser = r
}

// generatorFor answers the generator of the candidate kind.
func generatorFor(kind string) (Generator, bool) {
	g, ok := generators[kind]
	return g, ok
}

// scorerFor answers the factory of the scorer type.
func scorerFor(typ string) (ScorerFactory, bool) {
	f, ok := scorers[typ]
	return f, ok
}

// pairScorerFor answers the factory of the pair scorer type.
func pairScorerFor(typ string) (PairScorerFactory, bool) {
	f, ok := pairScorers[typ]
	return f, ok
}

// plannerFor answers the planner of the run kind.
func plannerFor(kind string) (Planner, bool) {
	p, ok := planners[kind]
	return p, ok
}
