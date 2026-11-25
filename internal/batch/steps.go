// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The scheduler's steps. Each is called at one place in the round (scheduler.go) and has a default here. A later
// task puts its own step in place of a default from init() in its own file, with registerStep, and never edits
// this file.

// Tick is one round of the scheduler: what each step gets.
type Tick struct {
	API   *api.API
	Parts api.Parts // API.Parts(), read once per round
	Env   *Env
	Now   time.Time
	Node  string // this process's name in leases and events
}

// store is the round's store: Parts.Store, else the one the package was built with.
func (t *Tick) store() core.Store {
	if t.Parts.Store != nil {
		return t.Parts.Store
	}
	return t.Env.Store
}

// log is the round's logger: Parts.Log, else the one the package was built with.
func (t *Tick) log() *slog.Logger {
	if t.Parts.Log != nil {
		return t.Parts.Log
	}
	return t.Env.Log
}

// Steps are the scheduler's steps. New sets each to its default, then runs every registered func.
type Steps struct {
	Planner    core.Planner
	Stats      Stats
	Outcome    Outcome
	Escalator  Escalator
	Executor   Executor
	Spooler    Spooler
	Capper     Capper
	Recoverer  Recoverer
	Cleaner    Cleaner
	Orderer    Orderer
	Warmer     Warmer
	Announcer  Announcer
	Accountant Accountant
}

// stepFuncs are what the init() funcs of the package's files registered, in order.
var stepFuncs []func(s *Steps, d Deps)

// registerStep adds a func that puts a step in place of its default. A later task calls it from init()
// in its own file: registerStep(func(s *Steps, d Deps) { s.Cleaner = &sweeper{} }).
func registerStep(set func(s *Steps, d Deps)) {
	stepFuncs = append(stepFuncs, set)
}

// defaultSteps are the steps before any registered func runs.
func defaultSteps() Steps {
	return Steps{
		Planner:    planV0{},
		Stats:      priorOnly{},
		Outcome:    failRows{},
		Escalator:  noEscalation{},
		Executor:   noExecutor{},
		Spooler:    noSpool{},
		Capper:     noCap{},
		Recoverer:  noRecovery{},
		Cleaner:    noCleaning{},
		Orderer:    seqOrder{},
		Warmer:     noWarming{},
		Announcer:  noAnnouncer{},
		Accountant: noAccountant{},
	}
}

// buildSteps is the defaults with every registered func run on them, in order.
func buildSteps(d Deps) Steps {
	s := defaultSteps()
	for _, set := range stepFuncs {
		set(&s, d)
	}
	return s
}

// Stats answers a target's stats at confidence; prior until it has 10 samples. OutputTokens answers the
// operation's median output tokens over the last 7 days; 0 when unknown (the default always answers 0).
type Stats interface {
	Stats(ctx context.Context, project string, k core.TargetKey, model string, confidence float64, prior core.TargetStats) core.TargetStats
	OutputTokens(ctx context.Context, project, operation string) int
}

// RowFailure is one failed attempt of a row on a target. Its ledger row is recorded and its attempt
// appended (the row stays running) before the Outcome step gets it.
type RowFailure struct {
	Row     core.BatchRow
	Chunk   *core.BatchChunk // nil when the row failed outside a chunk; when the whole vendor batch failed, already moved to failed
	Target  core.TargetKey
	Kind    core.ErrorKind
	Message string // the vendor's or bobr's, cut to 500 characters; never request text
}

// Outcome decides what follows failed attempts: a row fails, or goes back to queued with the target
// excluded. Default: each row moves running -> failed with its kind and message.
// IngestFailed is told when an ended vendor batch's results could not be read; the chunk stays running
// and is read again at its next poll. Default: a Warn line and the next poll in 30 seconds.
// Polled is told after each status read of a running vendor batch, with what the vendor said. Default: nothing.
type Outcome interface {
	RowsFailed(ctx context.Context, t *Tick, job *core.BatchJob, failed []RowFailure) error
	IngestFailed(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk, err error) error
	Polled(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk, st core.VendorBatchStatus) error
}

// Escalate is called each round with the job's running batch chunks. Late is called once per round,
// before any job, for vendor batches of any job that were cancelled or abandoned. Default: nothing.
type Escalator interface {
	Escalate(ctx context.Context, t *Tick, job *core.BatchJob, running []core.BatchChunk) error
	Late(ctx context.Context, t *Tick) error
}

// Executor runs sync and flex chunks. Run returns at once; the calls run in the executor's own
// goroutines under ctx. Wait returns when every call it started returned, or ctx ended.
type Executor interface {
	Run(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk) error
	Wait(ctx context.Context)
}

// Spooler reports whether an open job's queued rows wait for more before they are planned.
type Spooler interface {
	Wait(t *Tick, job *core.BatchJob, queued []core.BatchRow) bool
}

// Capper checks the job's cost cap. A non-nil error refuses: at start the jobs part answers it (a
// *core.VendorError of kind budget is 409 budget_exceeded).
type Capper interface {
	AtStart(ctx context.Context, t *Tick, job *core.BatchJob) error
	BeforeEscalation(ctx context.Context, t *Tick, job *core.BatchJob, extraUSD float64) error
}

// Recoverer is told when this process takes a job over from another (Taken, with the other's node), and is
// called for every job it leases, each round (Each). Default: nothing.
type Recoverer interface {
	Taken(ctx context.Context, t *Tick, job *core.BatchJob, from string) error
	Each(ctx context.Context, t *Tick, job *core.BatchJob) error
}

// Cleaner runs once per round, before any job. Default: nothing.
type Cleaner interface {
	Clean(ctx context.Context, t *Tick) error
}

// Orderer answers the order to submit items in, as a permutation of their indexes.
type Orderer interface {
	Order(items []core.BatchItem) []int
}

// Warmer runs before the submit of a vendor-batch chunk; rows are in the same order as items.
type Warmer interface {
	Warm(ctx context.Context, t *Tick, job *core.BatchJob, ch *core.BatchChunk, rows []core.BatchRow, items []core.BatchItem)
}

// Announcer is told when a job ends (completed, or canceled after it started).
type Announcer interface {
	Announce(ctx context.Context, t *Tick, job *core.BatchJob)
}

// Accountant prices usage u at the sync entry of vendor in res's model, else the route's first sync
// entry; false when there is none.
type Accountant interface {
	SyncEquivalent(t *Tick, res *core.Resolved, vendor string, u core.Usage) (float64, bool)
}

// The defaults.

// priorOnly answers the prior it is given, and no output estimate.
type priorOnly struct{}

func (priorOnly) Stats(_ context.Context, _ string, _ core.TargetKey, _ string, _ float64, prior core.TargetStats) core.TargetStats {
	return prior
}

func (priorOnly) OutputTokens(context.Context, string, string) int { return 0 }

// failRows moves each failed row to failed with its kind and message.
type failRows struct{}

func (failRows) RowsFailed(ctx context.Context, t *Tick, job *core.BatchJob, failed []RowFailure) error {
	if len(failed) == 0 {
		return nil
	}
	moves := make([]core.RowMove, len(failed))
	for i, f := range failed {
		// From the row's own state: running in a chunk, queued when its group did not resolve.
		moves[i] = core.RowMove{Seq: f.Row.Seq, From: f.Row.State, To: core.RowFailed, ErrorKind: f.Kind, ErrorMessage: cut(f.Message, maxMessage)}
	}
	_, err := t.store().MoveRows(ctx, job.ID, moves)
	return err
}

func (failRows) IngestFailed(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk, err error) error {
	t.log().Warn("batch: the results of a vendor batch could not be read; they are read again at the next poll",
		"job", job.ID, "chunk", c.ID, "err", err)
	return t.store().SetChunkPoll(ctx, c.ID, t.Now.Add(pollFirst), int(pollFirst/time.Second))
}

func (failRows) Polled(context.Context, *Tick, *core.BatchJob, core.BatchChunk, core.VendorBatchStatus) error {
	return nil
}

type noEscalation struct{}

func (noEscalation) Escalate(context.Context, *Tick, *core.BatchJob, []core.BatchChunk) error {
	return nil
}
func (noEscalation) Late(context.Context, *Tick) error { return nil }

// msgNoExecutor is the error of each row of a sync or flex chunk until the executor is built.
const msgNoExecutor = "the sync and flex lanes are not built yet"

// noExecutor fails every row of a sync or flex chunk and ends the chunk.
type noExecutor struct{}

func (noExecutor) Run(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk) error {
	rows, err := t.store().ChunkRows(ctx, c.ID)
	if err != nil {
		return err
	}
	var moves []core.RowMove
	for _, r := range rows {
		if r.State == core.RowRunning {
			moves = append(moves, core.RowMove{Seq: r.Seq, From: core.RowRunning, To: core.RowFailed,
				ErrorKind: core.ErrBadRequest, ErrorMessage: msgNoExecutor})
		}
	}
	if _, err := t.store().MoveRows(ctx, job.ID, moves); err != nil {
		return err
	}
	_, err = t.store().MoveChunk(ctx, c.ID, core.ChunkRunning, core.ChunkEnded, core.ChunkMove{EndedAt: &t.Now})
	return err
}

func (noExecutor) Wait(context.Context) {}

type noSpool struct{}

func (noSpool) Wait(*Tick, *core.BatchJob, []core.BatchRow) bool { return false }

type noCap struct{}

func (noCap) AtStart(context.Context, *Tick, *core.BatchJob) error                   { return nil }
func (noCap) BeforeEscalation(context.Context, *Tick, *core.BatchJob, float64) error { return nil }

type noRecovery struct{}

func (noRecovery) Taken(context.Context, *Tick, *core.BatchJob, string) error { return nil }
func (noRecovery) Each(context.Context, *Tick, *core.BatchJob) error          { return nil }

type noCleaning struct{}

func (noCleaning) Clean(context.Context, *Tick) error { return nil }

// seqOrder keeps the items in the order given: the rows' sequence order.
type seqOrder struct{}

func (seqOrder) Order(items []core.BatchItem) []int {
	out := make([]int, len(items))
	for i := range out {
		out[i] = i
	}
	return out
}

type noWarming struct{}

func (noWarming) Warm(context.Context, *Tick, *core.BatchJob, *core.BatchChunk, []core.BatchRow, []core.BatchItem) {
}

type noAnnouncer struct{}

func (noAnnouncer) Announce(context.Context, *Tick, *core.BatchJob) {}

type noAccountant struct{}

func (noAccountant) SyncEquivalent(*Tick, *core.Resolved, string, core.Usage) (float64, bool) {
	return 0, false
}
