// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package eval runs evals: it plans a run's items, generates each output through the gateway, scores
// it, records it and summarizes the run. Parts register themselves from init() in their own file.
package eval

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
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

// errRunsNotBuilt is what Start, Stop and Resume answer until evals task 04 builds them.
var errRunsNotBuilt = core.Errorf(core.ErrNotFound, "eval runs are not built yet")

// Start checks the caller, the references and the caps, writes the run and executes a server run in
// the background. Built by evals task 04.
func (s *Service) Start(ctx context.Context, p core.Principal, in core.StartRun) (*core.EvalRun, error) {
	return nil, errRunsNotBuilt
}

// Stop stops a running or paused run. Built by evals task 04.
func (s *Service) Stop(ctx context.Context, p core.Principal, project, id string) error {
	return errRunsNotBuilt
}

// Resume takes a paused or running run back to running and executes it, keeping finished results.
// Built by evals task 04.
func (s *Service) Resume(ctx context.Context, project, id string) error {
	return errRunsNotBuilt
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
