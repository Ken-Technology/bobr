// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The executor: the loop "executor" runs every run Start or Resume hands it, each in its own
// goroutine, until the server stops. A run is planned, its items run at most itemsAtOnce at a time,
// and each finished item is recorded, seen by the stop rules and paired with the baseline, one at a
// time. Every rule a later task may change sits behind the registries of eval.go.

func init() {
	RegisterLoop(Loop{Name: "executor", Every: time.Second, PerProcess: true,
		Run: func(ctx context.Context, s *Service) error { return s.runExecutor(ctx) }})
	RegisterPlanner(core.RunKindRun, datasetPlanner{})
}

// itemsAtOnce is the most items of one run generated and scored at once.
const itemsAtOnce = 4

// statusEvery is how often a running run's status is read again, to see a stop made in another process.
const statusEvery = 2 * time.Second

// finishWait bounds the writes of a run's end, which run after the run's own context may have ended.
const finishWait = 30 * time.Second

// errRunStopped is the cause a run is cancelled with when Stop stops it in this process.
var errRunStopped = errors.New("the run was stopped")

// errRunEnding is the cause a run's items are cancelled with once the run has decided to end.
var errRunEnding = errors.New("the run is ending")

// runRef names one run.
type runRef struct{ project, id string }

// runQueue holds the runs waiting for the executor and the cancel func of each run it executes.
type runQueue struct {
	mu       sync.Mutex
	waiting  []runRef
	wake     chan struct{} // buffer 1: a send means "look at waiting"
	running  map[string]context.CancelCauseFunc
	released map[string]bool   // executing, but no longer cancelled: the execution ends nothing more (release)
	again    map[string]runRef // added while executing: queued again when that execution ends
}

func newRunQueue() *runQueue {
	return &runQueue{wake: make(chan struct{}, 1), running: map[string]context.CancelCauseFunc{}, released: map[string]bool{},
		again: map[string]runRef{}}
}

// add queues a run unless it is waiting, and wakes the executor. A run executing now is queued again
// when that execution ends, so a Resume that races the run's own pause is never lost; an execution
// that finds the run no longer running returns at once.
func (q *runQueue) add(project, id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.running[id] != nil:
		q.again[id] = runRef{project, id}
		return
	case slices.ContainsFunc(q.waiting, func(r runRef) bool { return r.id == id }):
		return
	}
	q.waiting = append(q.waiting, runRef{project, id})
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// cancel cancels a run this process executes, with cause, and reports whether it did; it does nothing
// for any other run, nor for one whose execution released it.
func (q *runQueue) cancel(id string, cause error) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.running[id]
	if c == nil || q.released[id] {
		return false
	}
	c(cause)
	return true
}

// release is called by an execution that will write nothing more of its run: from then on cancel leaves it
// alone, so Stop ends the run itself. It reports whether Stop cancelled the execution before: Stop then left
// the run's end to it.
func (q *runQueue) release(ctx context.Context, id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running[id] != nil {
		q.released[id] = true
	}
	return errors.Is(context.Cause(ctx), errRunStopped)
}

// startedRun is a run taken from the queue, with its context.
type startedRun struct {
	runRef
	ctx context.Context
}

// take moves every waiting run to running, each with a context made from parent.
func (q *runQueue) take(parent context.Context) []startedRun {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]startedRun, 0, len(q.waiting))
	for _, r := range q.waiting {
		ctx, cancel := context.WithCancelCause(parent)
		q.running[r.id] = cancel
		out = append(out, startedRun{runRef: r, ctx: ctx})
	}
	q.waiting = nil
	return out
}

// done ends a run's execution, and queues it again when add was called meanwhile and parent goes on.
func (q *runQueue) done(parent context.Context, id string) {
	q.mu.Lock()
	cancel := q.running[id]
	delete(q.running, id)
	delete(q.released, id)
	r, again := q.again[id]
	delete(q.again, id)
	q.mu.Unlock()
	if cancel != nil {
		cancel(nil)
	}
	if again && parent.Err() == nil {
		q.add(r.project, r.id)
	}
}

// runExecutor executes each run handed to the queue in its own goroutine until ctx ends, then
// cancels them and waits for every one.
func (s *Service) runExecutor(ctx context.Context) error {
	q := s.exec
	var wg sync.WaitGroup
	for {
		for _, r := range q.take(ctx) {
			wg.Go(func() {
				defer q.done(ctx, r.id)
				s.executeSafely(r.ctx, r.project, r.id)
			})
		}
		select {
		case <-ctx.Done():
			wg.Wait()
			return nil
		case <-q.wake:
		}
	}
}

// executeSafely is execute with a panic recovered: it is logged with the run id and fails the run.
func (s *Service) executeSafely(ctx context.Context, project, id string) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		s.log.Error("eval: a run panicked", "run", id, "panic", panicText(v), "stack", string(debug.Stack()))
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
		defer cancel()
		run, err := s.store.GetEvalRun(wctx, project, id)
		if err != nil {
			return
		}
		now := s.clock.Now().UTC()
		run.Status, run.StopReason, run.FinishedAt = core.RunFailed, "the run panicked", &now
		if err := s.store.UpdateRun(wctx, run, core.RunRunning); err != nil {
			s.log.Warn("eval: a run that panicked could not be failed", "run", id, "err", err)
		}
	}()
	s.execute(ctx, project, id)
}

// RunPrincipal is who a run's calls are made as: the run's creator with role change.
func RunPrincipal(r *core.EvalRun) core.Principal {
	return core.Principal{Project: r.Project, Name: r.CreatedBy, Kind: r.CreatedByKind, Role: core.RoleChange}
}

// TestSettings answers the project's tests settings (nil when the project has no settings object).
func (s *Service) TestSettings(ctx context.Context, project string) (*core.TestSettings, error) {
	obj, err := s.store.GetObject(ctx, project, core.KindSettings, "project")
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return nil, fmt.Errorf("the settings of project %s do not decode: %w", project, err)
	}
	return spec.Tests, nil
}

// builtPair is one suite entry with its pair scorer, built once per run.
type builtPair struct {
	Spec   core.ScorerSpec
	Scorer PairScorer
}

// itemDone is what one item's goroutine hands the run: its outcome, or nothing when the item was
// dropped because the run is ending, or an error that fails the run.
type itemDone struct {
	o       *Outcome
	out     *core.Response // the output in memory, for the pairs, even when it is not stored
	noStore bool
	err     error
}

// runEnd is how an execution ended.
type runEnd struct {
	status string // done, stopped, paused or failed; "" when the server stops
	stop   *Stop  // stopped and paused: the reason and resume time
	err    error  // failed
}

// execute runs one run until it ends or ctx ends. When it leaves the run without an end (it found the run
// not running, the server is stopping, or it wrote a pause), it releases the run: a Stop that cancelled it
// before, from its taking to its pause, left the run's end to it, so it ends the run as Stop would.
func (s *Service) execute(ctx context.Context, project, id string) {
	if s.executeRun(ctx, project, id) || !s.exec.release(ctx, id) {
		return
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
	defer cancel()
	run, err := s.store.GetEvalRun(wctx, project, id)
	if err != nil {
		s.log.Warn("eval: a stopped run could not be read to end it", "run", id, "err", err)
		return
	}
	if run.Status == core.RunStopped {
		s.endStopped(ctx, run)
	}
}

// executeRun runs one run until it ends or ctx ends, and reports whether it wrote the run's end.
func (s *Service) executeRun(ctx context.Context, project, id string) bool {
	run, err := s.store.GetEvalRun(ctx, project, id)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("eval: a run could not be read", "run", id, "err", err)
		}
		return false
	}
	if run.Status != core.RunRunning || run.Executor != core.ExecutorServer {
		return false
	}
	x := &Exec{Run: run, Svc: s}
	if a := s.API(); a != nil {
		x.Caller = a
	}
	plan, end := s.executeItems(ctx, x)
	if ctx.Err() != nil && !errors.Is(context.Cause(ctx), errRunStopped) {
		return false // the server is stopping: the run stays running and resumes later
	}
	if errors.Is(context.Cause(ctx), errRunStopped) {
		end = runEnd{status: core.RunStopped, stop: &Stop{Status: core.RunStopped, Reason: core.StopRequested}}
	}
	return s.finish(ctx, x, plan, end)
}

// executeItems plans the run and runs its remaining items. It answers the plan and how the run ended.
func (s *Service) executeItems(ctx context.Context, x *Exec) ([]*Item, runEnd) {
	run := x.Run
	failed := func(err error) runEnd { return runEnd{status: core.RunFailed, err: err} }
	ts, err := s.TestSettings(ctx, run.Project)
	if err != nil {
		return nil, failed(err)
	}
	plan, err := planItems(ctx, x)
	if err != nil {
		return nil, failed(err)
	}
	pairs, err := s.loadFinished(ctx, x, plan)
	if err != nil {
		return plan, failed(err)
	}

	// The suite's scorers, built once.
	var itemScorers []builtScorer
	var pairScorers []builtPair
	if suite := run.Specs.Suite; suite != nil {
		for _, spec := range suite.Scorers {
			if f, ok := scorerFor(spec.Type); ok {
				sc, err := f(x, spec)
				if err != nil {
					return plan, failed(err)
				}
				itemScorers = append(itemScorers, builtScorer{Spec: spec, Scorer: sc})
				continue
			}
			if f, ok := pairScorerFor(spec.Type); ok {
				ps, err := f(x, spec)
				if err != nil {
					return plan, failed(err)
				}
				pairScorers = append(pairScorers, builtPair{Spec: spec, Scorer: ps})
				continue
			}
			return plan, failed(fmt.Errorf("scorer %s: type %s is not built in this version", spec.Name, spec.Type))
		}
	}
	if err := s.scoreLeftPairs(ctx, x, pairs, pairScorers); err != nil {
		if ctx.Err() != nil {
			return plan, runEnd{} // the run is stopping, or the server is
		}
		return plan, failed(err)
	}

	var remaining []*Item
	for _, it := range plan {
		if _, done := pairs.index[it.ResultID]; !done {
			remaining = append(remaining, it)
		}
	}

	// The items run at most itemsAtOnce at a time; their outcomes come back one at a time.
	ictx, cancelItems := context.WithCancelCause(ctx)
	defer cancelItems(nil)
	results := make(chan itemDone, len(remaining))
	go func() {
		var wg sync.WaitGroup
		sem := make(chan struct{}, itemsAtOnce)
	feed:
		for _, it := range remaining {
			select {
			case sem <- struct{}{}:
			case <-ictx.Done():
				break feed
			}
			wg.Go(func() {
				d := s.runItemSafely(ictx, x, it, itemScorers, ts.OutputDaysOrDefault())
				<-sem
				results <- d
			})
		}
		wg.Wait()
		close(results)
	}()

	var end runEnd
	ending := func(e runEnd) {
		if end.status == "" {
			end = e
			cancelItems(errRunEnding)
		}
	}
	ticker := time.NewTicker(statusEvery)
	defer ticker.Stop()
	for results != nil {
		select {
		case d, ok := <-results:
			switch {
			case !ok:
				results = nil
			case d.err != nil:
				ending(failed(d.err))
			case d.o != nil:
				x.mu.Lock()
				x.finished = append(x.finished, *d.o)
				pairs.index[d.o.Result.ID] = len(x.finished) - 1
				x.mu.Unlock()
				if d.out != nil {
					pairs.keep(d.o.Result.ID, pairOutput{out: d.out, noStore: d.noStore})
				}
				if end.status != "" {
					continue // the run is ending: an item that finished meanwhile is kept, and nothing else runs
				}
				// The stop rules run in this one goroutine, the only writer of finished, so they may read x.Finished().
				for _, rule := range stopRules {
					if st := rule(x, d.o); st != nil {
						ending(runEnd{status: st.Status, stop: st})
						break
					}
				}
				if end.status == "" && ctx.Err() == nil {
					if err := s.scorePairs(ctx, x, d.o.Item, pairs, pairScorers); err != nil && ctx.Err() == nil {
						ending(failed(err))
					}
				}
			}
		case <-ticker.C:
			if end.status != "" || ctx.Err() != nil {
				continue
			}
			stored, err := s.store.GetEvalRun(ctx, run.Project, run.ID)
			if err != nil {
				if ctx.Err() == nil {
					s.log.Warn("eval: a run's status could not be read", "run", run.ID, "err", err)
				}
				continue
			}
			if stored.Status != core.RunRunning {
				// The run was stopped in another process: it ends as a stop does.
				ending(runEnd{status: core.RunStopped, stop: &Stop{Status: core.RunStopped, Reason: cmp.Or(stored.StopReason, core.StopRequested)}})
			}
		}
	}
	if end.status == "" {
		end = runEnd{status: core.RunDone}
	}
	return plan, end
}

// planItems answers the run's plan from the planner of its kind.
func planItems(ctx context.Context, x *Exec) ([]*Item, error) {
	planner, ok := plannerFor(x.Run.Kind)
	if !ok {
		return nil, fmt.Errorf("run kind %s is not supported", x.Run.Kind)
	}
	return planner.Plan(ctx, x)
}

// loadFinished puts the results of earlier executions in x.finished, each with its item of plan when
// the plan has it: they are finished, and their items are not run again. It answers the pair state
// that knows them.
func (s *Service) loadFinished(ctx context.Context, x *Exec, plan []*Item) (*pairState, error) {
	run := x.Run
	byID := make(map[string]*Item, len(plan))
	for _, it := range plan {
		byID[it.ResultID] = it
	}
	existing, _, err := s.store.ListResults(ctx, run.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		return nil, err
	}
	pairs := newPairState(run)
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, r := range existing {
		it := byID[r.ID]
		if it == nil {
			it = &Item{ResultID: r.ID, Case: core.Case{ID: r.CaseID}, Candidate: candidateOf(run, r.Candidate), Repeat: r.Repeat, Split: r.Split, CallID: r.CallID}
		}
		x.finished = append(x.finished, Outcome{Item: it, Result: r})
		pairs.index[r.ID] = len(x.finished) - 1
		if r.Status == core.ResultOK || r.Status == core.ResultReused {
			pairs.stored[r.ID] = true
		}
	}
	return pairs, nil
}

// scoreLeftPairs scores each pair whose candidate's result an earlier execution recorded with no score
// from a pair scorer, when the baseline's result is recorded too: that execution ended between the
// item that completed the pair and its pair scoring (a pause decided on that item, or the server
// stopping), so the pair is scored now, before any item runs.
func (s *Service) scoreLeftPairs(ctx context.Context, x *Exec, ps *pairState, scorers []builtPair) error {
	run := x.Run
	if run.Baseline == "" || len(scorers) == 0 || len(ps.stored) == 0 {
		return nil
	}
	names := make(map[string]bool, len(scorers))
	for _, b := range scorers {
		names[b.Spec.Name] = true
	}
	scores, err := s.store.ListScores(ctx, s.keys, run.Project, core.ScoreFilter{RunID: run.ID})
	if err != nil {
		return err
	}
	paired := map[string]bool{}
	for _, sc := range scores {
		if names[sc.Name] {
			paired[sc.ResultID] = true
		}
	}
	for _, o := range x.Finished() {
		if o.Result.Candidate == run.Baseline || paired[o.Result.ID] || !ps.stored[o.Result.ID] {
			continue
		}
		if err := s.scorePairs(ctx, x, o.Item, ps, scorers); err != nil {
			return err
		}
	}
	return nil
}

// candidateOf answers the run's candidate written raw, or one with only Raw set.
func candidateOf(run *core.EvalRun, raw string) core.Candidate {
	for _, c := range run.Candidates {
		if c.Raw == raw {
			return c
		}
	}
	return core.Candidate{Raw: raw}
}

// runItemSafely is runItem with a panic recovered: it is logged with the run and result ids and fails the run.
func (s *Service) runItemSafely(ctx context.Context, x *Exec, it *Item, scorers []builtScorer, outputDays int) (d itemDone) {
	defer func() {
		if v := recover(); v != nil {
			s.log.Error("eval: an item panicked", "run", x.Run.ID, "result", it.ResultID, "panic", panicText(v), "stack", string(debug.Stack()))
			d = itemDone{err: fmt.Errorf("result %s: the item panicked", it.ResultID)}
		}
	}()
	return s.runItem(ctx, x, it, scorers, outputDays)
}

// panicText is what a log line says of a panic value: a runtime error's text, else only its type,
// since any other value might hold eval text.
func panicText(v any) string {
	if re, ok := v.(runtime.Error); ok {
		return re.Error()
	}
	return fmt.Sprintf("a panic of type %T", v)
}

// runItem generates, scores and records one item.
func (s *Service) runItem(ctx context.Context, x *Exec, it *Item, scorers []builtScorer, outputDays int) itemDone {
	run := x.Run
	var (
		out                              *core.Response
		hash                             string
		status                           = core.ResultOK
		errorKind, genCallID, reusedFrom string
		genCost                          float64
		latency                          int64
		budgets                          []core.BudgetMark
		noStore                          = it.NoStore
		reusedExpiry                     *time.Time
	)
	if it.Output != nil {
		out = it.Output
	} else {
		gen, ok := generatorFor(it.Candidate.Kind)
		if !ok {
			return itemDone{err: fmt.Errorf("candidate %s: kind %s does not run on the server", it.Candidate.Raw, it.Candidate.Kind)}
		}
		h, err := gen.ConfigHash(ctx, x, it)
		switch {
		case err != nil && ctx.Err() != nil:
			return itemDone{} // the run is ending
		case err != nil:
			status, errorKind = core.ResultError, "invalid"
		default:
			hash = h
			r := x.Reuser()
			if r == nil && it.Candidate.Kind == core.CandidateRecordedRun {
				r = reuser // fresh turns reuse off, not the recorded run's outputs
			}
			if r != nil && hash != "" {
				prev, err := r.Output(ctx, x, it, hash)
				switch {
				case err != nil && ctx.Err() != nil:
					return itemDone{}
				case err != nil:
					return itemDone{err: err}
				case prev != nil && prev.Output != nil:
					out, status, reusedFrom, genCallID = prev.Output, core.ResultReused, prev.ID, prev.GenCallID
					reusedExpiry = prev.OutputExpiresAt
				}
			}
			if status == core.ResultOK {
				g, err := gen.Generate(ctx, x, it)
				switch {
				case ctx.Err() != nil && (err != nil || g.ErrorKind != ""):
					return itemDone{} // cut short by the run's end: no result for it
				case err != nil:
					status, errorKind = core.ResultError, "error"
				default:
					genCost, latency, genCallID, noStore = g.CostUSD, g.LatencyMS, g.GenCallID, noStore || g.NoStore
					if g.Budget != nil {
						budgets = append(budgets, *g.Budget)
					}
					if g.ErrorKind != "" {
						status, errorKind = core.ResultError, g.ErrorKind
					} else {
						out = g.Output
					}
				}
			}
		}
	}

	var sc itemScore
	if status != core.ResultError {
		// An output generated here is paid for: an end of the run that comes while it is scored still lets
		// it be scored and recorded, so it is never generated twice. Any other item is dropped.
		sctx := ctx
		if it.Output == nil && status == core.ResultOK {
			var cancel context.CancelFunc
			sctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), finishWait)
			defer cancel()
		}
		var err error
		sc, err = scoreItem(sctx, x, it, out, scorers)
		if sctx.Err() != nil {
			return itemDone{} // a scorer cut short decided nothing
		}
		if err != nil {
			return itemDone{err: err}
		}
		budgets = append(budgets, sc.Budgets...)
	}

	r := core.EvalResult{
		ID: it.ResultID, RunID: run.ID, Project: run.Project, CaseID: it.Case.ID, CallID: it.CallID,
		TraceID: it.Case.Meta.TraceID, SessionID: it.Case.Meta.SessionID,
		Candidate: it.Candidate.Raw, Repeat: it.Repeat, Split: it.Split, ConfigHash: hash, Status: status,
		ErrorKind: errorKind, GenCallID: genCallID, Score: sc.Score, CodeScore: sc.CodeScore, State: sc.State,
		DecidedBy: sc.DecidedBy, CostUSD: genCost + sc.CostUSD, GenCostUSD: genCost, LatencyMS: latency,
		ReusedFrom: reusedFrom, Output: out, Scores: sc.Scores,
	}
	if !it.Case.ValidFrom.IsZero() {
		t := it.Case.ValidFrom
		r.CaseValidFrom = &t
	}
	if out != nil {
		r.OutputMAC = s.keys.OutputMAC(run.Project, out)
	}
	expires := run.CreatedAt.AddDate(0, 0, outputDays)
	if reusedExpiry != nil && reusedExpiry.Before(expires) {
		expires = *reusedExpiry // a reused output keeps its origin's clock
	}
	r.OutputExpiresAt = &expires
	if noStore {
		r.Output = nil
		r.Scores = withoutText(r.Scores)
	}
	// The write outlives a stop that comes now: the item has finished and its calls are paid. It is
	// bounded as the run's end is, so a stuck database cannot hold the run.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
	defer cancel()
	if _, err := s.store.PutResults(wctx, s.keys, []core.EvalResult{r}); err != nil {
		return itemDone{err: err}
	}
	return itemDone{o: &Outcome{Item: it, Result: r, Budgets: budgets}, out: out, noStore: noStore}
}

// withoutText answers a copy of scores with no reason and no comment.
func withoutText(scores []core.Score) []core.Score {
	out := slices.Clone(scores)
	for i := range out {
		out[i].Reason, out[i].Comment = "", ""
	}
	return out
}

// pairOutput is an output of this execution, kept in memory for the pairs.
type pairOutput struct {
	out     *core.Response
	noStore bool
}

// pairState is what the pairs of one execution need: whether the run pairs, the outputs in memory, the
// results stored with an output before it, and where each finished result sits in x.finished.
type pairState struct {
	run    *core.EvalRun
	on     bool // the run has a baseline and its suite a pair scorer
	memory map[string]pairOutput
	stored map[string]bool
	index  map[string]int
}

func newPairState(run *core.EvalRun) *pairState {
	on := false
	if suite := run.Specs.Suite; suite != nil && run.Baseline != "" {
		on = slices.ContainsFunc(suite.Scorers, func(sc core.ScorerSpec) bool {
			_, item := scorerFor(sc.Type)
			_, pair := pairScorerFor(sc.Type)
			return pair && !item
		})
	}
	return &pairState{run: run, on: on, memory: map[string]pairOutput{}, stored: map[string]bool{}, index: map[string]int{}}
}

// keep holds a finished item's output for its pairs. A run that does not pair holds none.
func (ps *pairState) keep(id string, po pairOutput) {
	if ps.on {
		ps.memory[id] = po
	}
}

// output answers a finished item's output: from memory, or stored by an earlier execution. ok is
// false when it has none.
func (s *Service) pairOutput(ctx context.Context, ps *pairState, id string) (pairOutput, bool, error) {
	if po, ok := ps.memory[id]; ok {
		return po, true, nil
	}
	if !ps.stored[id] {
		return pairOutput{}, false, nil
	}
	r, err := s.store.GetResult(ctx, s.keys, ps.run.Project, id)
	if err != nil {
		return pairOutput{}, false, err
	}
	if r.Output == nil {
		return pairOutput{}, false, nil
	}
	po := pairOutput{out: r.Output}
	ps.memory[id] = po
	return po, true, nil
}

// scorePairs runs the pair scorers on each pair the item completes: with the baseline's item of the same
// case and repeat when it is a candidate's, with every candidate's when it is the baseline's. Each pair
// runs once, as soon as both outputs exist in this execution; its scores go on the candidate's result
// and its cost onto the candidate's outcome, so the run's spend counts it.
//
// A pair's cost lives only in memory: nothing updates a stored result's cost, so eval_results.cost_usd
// never counts it, and after a resume the pairs of earlier executions drop out of the candidates' cost
// in the summary and out of the spend a pause writes. The spend an ended run writes comes from its
// ledger rows (testSpendEnd), which count every pair's judge calls.
func (s *Service) scorePairs(ctx context.Context, x *Exec, it *Item, ps *pairState, scorers []builtPair) error {
	run := x.Run
	if run.Baseline == "" || len(scorers) == 0 {
		return nil
	}
	if _, ok := ps.memory[it.ResultID]; !ok && !ps.stored[it.ResultID] {
		return nil // an item with no output pairs with nothing
	}
	baseItem := func(cand *Item) *Item {
		return &Item{ResultID: core.ResultID(run.ID, cand.Case.ID, run.Baseline, cand.Repeat), Case: cand.Case,
			Candidate: candidateOf(run, run.Baseline), Repeat: cand.Repeat, Split: cand.Split, CallID: cand.CallID, NoStore: cand.NoStore}
	}
	var pairs [][2]*Item // candidate, baseline
	if it.Candidate.Raw == run.Baseline {
		for _, c := range run.Candidates {
			if c.Raw == run.Baseline {
				continue
			}
			pairs = append(pairs, [2]*Item{{ResultID: core.ResultID(run.ID, it.Case.ID, c.Raw, it.Repeat), Case: it.Case,
				Candidate: c, Repeat: it.Repeat, Split: it.Split, CallID: it.CallID, NoStore: it.NoStore}, it})
		}
	} else {
		pairs = append(pairs, [2]*Item{it, baseItem(it)})
	}
	for _, p := range pairs {
		cand, base := p[0], p[1]
		idx, finished := ps.index[cand.ResultID]
		if _, baseFinished := ps.index[base.ResultID]; !finished || !baseFinished {
			continue
		}
		candOut, ok, err := s.pairOutput(ctx, ps, cand.ResultID)
		if err != nil {
			return err
		}
		baseOut, baseOK, err := s.pairOutput(ctx, ps, base.ResultID)
		if err != nil {
			return err
		}
		if !ok || !baseOK {
			continue // one side has no output: the pair is not scored
		}
		noStore := candOut.noStore || baseOut.noStore || cand.NoStore || base.NoStore
		x.mu.Lock()
		candResult := x.finished[idx].Result
		x.mu.Unlock()
		for _, b := range scorers {
			ans, err := b.Scorer.ScorePair(ctx, x, cand, base, candOut.out, baseOut.out)
			if err != nil {
				return fmt.Errorf("scorer %s: %w", b.Spec.Name, err)
			}
			scores := slices.Clone(ans.Scores)
			for i := range scores {
				scores[i].Project, scores[i].RunID, scores[i].ResultID = run.Project, run.ID, cand.ResultID
				if candResult.CallID != "" {
					scores[i].CallID = candResult.CallID
				}
				scores[i].TraceID = cmp.Or(scores[i].TraceID, cand.Case.Meta.TraceID)
				scores[i].SessionID = cmp.Or(scores[i].SessionID, cand.Case.Meta.SessionID)
			}
			if noStore {
				scores = withoutText(scores)
			}
			if len(scores) > 0 {
				wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
				err := s.store.PutScores(wctx, s.keys, scores)
				cancel()
				if err != nil {
					return err
				}
			}
			x.mu.Lock()
			o := &x.finished[idx]
			o.Result.Scores = append(o.Result.Scores, scores...)
			o.Result.CostUSD += ans.CostUSD
			if ans.Budget != nil {
				o.Budgets = append(o.Budgets, *ans.Budget)
			}
			x.mu.Unlock()
		}
	}
	return nil
}

// finish writes how the run ended: skipped results for a stop, the summary, the end hooks and the
// run's last update. A pause writes its status and the summary so far, and runs no end hook. A stop
// written meanwhile (from another process, or after this execution decided its end) wins: a pause
// then ends as a stop does, and a done or failed run is written stopped with the stop's reason. It
// reports whether it ended the run: false when it wrote a pause, or tried to.
func (s *Service) finish(ctx context.Context, x *Exec, plan []*Item, end runEnd) bool {
	// The run's own context may have ended with a stop: its last writes do not.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
	defer cancel()
	run := x.Run
	if end.status == core.RunPaused {
		run.Status, run.StopReason, run.ResumeAt = core.RunPaused, end.stop.Reason, end.stop.ResumeAt
		run.Summary, run.SpentUSD = summarize(x), spent(x)
		err := s.store.UpdateRun(wctx, run, core.RunRunning)
		reason, stopped := s.stoppedMeanwhile(wctx, run, err)
		if !stopped {
			if err != nil {
				s.log.Warn("eval: a paused run could not be written", "run", run.ID, "err", err)
			}
			return false
		}
		end = runEnd{status: core.RunStopped, stop: &Stop{Status: core.RunStopped, Reason: reason}}
	}
	now := s.clock.Now().UTC()
	switch end.status {
	case core.RunStopped:
		if err := s.skipRest(wctx, x, plan); err != nil {
			s.log.Warn("eval: the skipped items of a stopped run could not be written", "run", run.ID, "err", err)
		}
		run.Status, run.StopReason, run.ResumeAt = core.RunStopped, end.stop.Reason, nil
	case core.RunFailed:
		// Errors of this package name run ids and case ids only, never eval text.
		run.Status, run.StopReason = core.RunFailed, end.err.Error()
	default:
		run.Status, run.StopReason = core.RunDone, ""
	}
	run.FinishedAt = &now
	run.Summary, run.SpentUSD = summarize(x), spent(x)
	for i, h := range endHooks {
		if err := h(wctx, x); err != nil {
			s.log.Warn("eval: an end hook failed", "run", run.ID, "hook", i, "err", err)
		}
	}
	ifStatus := []string{core.RunRunning}
	if run.Status == core.RunStopped {
		ifStatus = append(ifStatus, core.RunStopped) // Stop wrote the status first
	}
	err := s.store.UpdateRun(wctx, run, ifStatus...)
	if reason, stopped := s.stoppedMeanwhile(wctx, run, err); stopped {
		run.Status, run.StopReason = core.RunStopped, reason
		err = s.store.UpdateRun(wctx, run, core.RunStopped)
	}
	if err != nil {
		s.log.Warn("eval: the end of a run could not be written", "run", run.ID, "err", err)
	}
	return true
}

// stoppedMeanwhile reports whether err, from a write of the run's end, is a conflict with a stop
// written since, and answers that stop's reason.
func (s *Service) stoppedMeanwhile(ctx context.Context, run *core.EvalRun, err error) (string, bool) {
	if !errors.Is(err, core.ErrConflict) {
		return "", false
	}
	stored, err := s.store.GetEvalRun(ctx, run.Project, run.ID)
	if err != nil || stored.Status != core.RunStopped {
		return "", false
	}
	return cmp.Or(stored.StopReason, core.StopRequested), true
}

// endStopped ends a run Stop stopped that no execution ends: it plans the run again, takes the results
// it has, and ends it as finish ends a stopped run. When the plan or the results cannot be read, no
// item is skipped; the rest of the end is still written, so the end hooks close the run's counter.
// The pair costs of earlier executions are not in its summary (see scorePairs).
func (s *Service) endStopped(ctx context.Context, run *core.EvalRun) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
	defer cancel()
	x := &Exec{Run: run, Svc: s}
	if a := s.API(); a != nil {
		x.Caller = a
	}
	plan, err := planItems(wctx, x)
	if err != nil {
		s.log.Warn("eval: a stopped run could not be planned; no item is skipped", "run", run.ID, "err", err)
	}
	if _, err := s.loadFinished(wctx, x, plan); err != nil {
		s.log.Warn("eval: a stopped run's results could not be read; no item is skipped", "run", run.ID, "err", err)
		plan = nil
	}
	s.finish(wctx, x, plan, runEnd{status: core.RunStopped, stop: &Stop{Status: core.RunStopped, Reason: run.StopReason}})
}

// skipRest records a skipped result for every planned item that has none.
func (s *Service) skipRest(ctx context.Context, x *Exec, plan []*Item) error {
	run := x.Run
	x.mu.Lock()
	have := make(map[string]bool, len(x.finished))
	for _, o := range x.finished {
		have[o.Result.ID] = true
	}
	x.mu.Unlock()
	var skipped []Outcome
	var results []core.EvalResult
	for _, it := range plan {
		if have[it.ResultID] {
			continue
		}
		r := core.EvalResult{ID: it.ResultID, RunID: run.ID, Project: run.Project, CaseID: it.Case.ID, CallID: it.CallID,
			TraceID: it.Case.Meta.TraceID, SessionID: it.Case.Meta.SessionID,
			Candidate: it.Candidate.Raw, Repeat: it.Repeat, Split: it.Split, Status: core.ResultSkipped}
		if !it.Case.ValidFrom.IsZero() {
			t := it.Case.ValidFrom
			r.CaseValidFrom = &t
		}
		results = append(results, r)
		skipped = append(skipped, Outcome{Item: it, Result: r})
	}
	if len(results) == 0 {
		return nil
	}
	if _, err := s.store.PutResults(ctx, s.keys, results); err != nil {
		return err
	}
	x.mu.Lock()
	x.finished = append(x.finished, skipped...)
	x.mu.Unlock()
	return nil
}

// spent is the sum of the cost of every finished result.
func spent(x *Exec) float64 {
	var sum float64
	for _, o := range x.Finished() {
		sum += o.Result.CostUSD
	}
	return sum
}

// datasetPlanner plans a run of kind run: the dataset's cases as of the run's dataset time, in its
// split, sampled when asked, times the candidates times the repeats.
type datasetPlanner struct{}

func (datasetPlanner) Plan(ctx context.Context, x *Exec) ([]*Item, error) {
	run := x.Run
	if run.DatasetAsOf == nil {
		return nil, fmt.Errorf("run %s has no dataset time", run.ID)
	}
	cases, _, err := x.Svc.store.ListCases(ctx, x.Svc.keys, run.Project, run.Dataset, core.CaseFilter{AsOf: *run.DatasetAsOf, Split: run.Split})
	if err != nil {
		return nil, err
	}
	if 0 < run.SampleN && run.SampleN < len(cases) {
		cases = sampleCases(cases, run.SampleN, run.SampleSeed)
	}
	noStore := false
	if suite := run.Specs.Suite; suite != nil {
		obj, err := x.Svc.store.GetObject(ctx, run.Project, core.KindOperation, suite.Operation)
		switch {
		case err == nil:
			var op core.OperationSpec
			if err := json.Unmarshal(obj.Spec, &op); err != nil {
				return nil, fmt.Errorf("operation %s: its spec does not decode: %w", suite.Operation, err)
			}
			noStore = op.Sensitive
		case !errors.Is(err, core.ErrNotFound):
			return nil, err
		}
	}
	repeats := max(run.Repeats, 1)
	items := make([]*Item, 0, len(cases)*len(run.Candidates)*repeats)
	for _, c := range cases {
		for _, cand := range run.Candidates {
			for rep := range repeats {
				items = append(items, &Item{ResultID: core.ResultID(run.ID, c.ID, cand.Raw, rep), Case: c, Candidate: cand,
					Repeat: rep, Split: c.Split, NoStore: noStore})
			}
		}
	}
	return items, nil
}

// sampleCases keeps the n cases with the smallest sha256 of (seed in decimal, 0x00, case id), in id
// order, so a subset is stable for a seed.
func sampleCases(cases []core.Case, n int, seed int64) []core.Case {
	type keyed struct {
		key [sha256.Size]byte
		c   core.Case
	}
	prefix := strconv.FormatInt(seed, 10) + "\x00"
	ks := make([]keyed, len(cases))
	for i, c := range cases {
		ks[i] = keyed{sha256.Sum256([]byte(prefix + c.ID)), c}
	}
	slices.SortFunc(ks, func(a, b keyed) int { return bytes.Compare(a.key[:], b.key[:]) })
	ks = ks[:n]
	slices.SortFunc(ks, func(a, b keyed) int { return strings.Compare(a.c.ID, b.c.ID) })
	out := make([]core.Case, n)
	for i, k := range ks {
		out[i] = k.c
	}
	return out
}
