// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// The tests in this file change minJobEvery and stopWait, so none of them runs in parallel.

// lowerWaits sets minJobEvery and stopWait until the test ends.
func lowerWaits(t *testing.T, every, wait time.Duration) {
	t.Helper()
	oldEvery, oldWait := minJobEvery, stopWait
	minJobEvery, stopWait = every, wait
	t.Cleanup(func() { minJobEvery, stopWait = oldEvery, oldWait })
}

// events records what happened, in order.
type events struct {
	mu   sync.Mutex
	list []string
}

func (e *events) add(s string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, s)
}

func (e *events) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.list)
}

// orderLedger records when the ledger's Close has returned.
type orderLedger struct {
	core.Ledger
	ev *events
}

func (l orderLedger) Close(ctx context.Context) error {
	err := l.Ledger.Close(ctx)
	l.ev.add("ledger closed")
	return err
}

// logBuffer keeps the log lines of a test; slog handlers write to it from many goroutines.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// hasLine reports whether one log line holds every part.
func (l *logBuffer) hasLine(parts ...string) bool {
	for _, line := range strings.Split(l.String(), "\n") {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(line, p)
		}
		if all && line != "" {
			return true
		}
	}
	return false
}

func newLog() (*slog.Logger, *logBuffer) {
	b := &logBuffer{}
	return slog.New(slog.NewTextHandler(b, nil)), b
}

// start builds a server on st with the tweaks and runs Background. The test's end calls stop too.
func start(t *testing.T, st core.Store, log *slog.Logger, tweaks ...func(*api.Parts)) (*Server, func()) {
	t.Helper()
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	s, err := Build(config.Config{MasterKey: master, Listen: "127.0.0.1:0"}, st, log, "test", tweaks...)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	stop := s.Background(context.Background())
	t.Cleanup(stop)
	return s, stop
}

func addJob(j api.Job) func(*api.Parts) {
	return func(p *api.Parts) { p.Jobs = append(p.Jobs, j) }
}

// waitFor polls cond until it holds or d has passed.
func waitFor(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("after %s: %s", d, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A job runs a round when Background starts and then every Every, with the server's API.
func TestJobRunsAtStartAndEveryRound(t *testing.T) {
	lowerWaits(t, 10*time.Millisecond, 2*time.Second)
	log, _ := newLog()
	var rounds atomic.Int32
	var mu sync.Mutex
	var seen []*api.API
	s, _ := start(t, testdb.Store(t), log, addJob(api.Job{Name: "tick", Every: 50 * time.Millisecond,
		Run: func(_ context.Context, a *api.API) error {
			mu.Lock()
			seen = append(seen, a)
			mu.Unlock()
			rounds.Add(1)
			return nil
		}}))
	// Three rounds take about 100ms; the bound only has to outlast a loaded CI host.
	waitFor(t, 10*time.Second, "the job did not run at start and twice more", func() bool { return rounds.Load() >= 3 })
	mu.Lock()
	defer mu.Unlock()
	for i, a := range seen {
		if a == nil || a != s.API {
			t.Fatalf("round %d got API %p, want srv.API %p", i+1, a, s.API)
		}
	}
}

// A job that is not PerProcess runs in one process at a time among the servers on one database; a
// PerProcess job runs in each.
func TestLockedJobRunsInOneProcessAtATime(t *testing.T) {
	lowerWaits(t, 10*time.Millisecond, 2*time.Second)
	u := testdb.New(t)
	var running, overlaps, lockedRounds atomic.Int32
	locked := api.Job{Name: "sweep", Every: 10 * time.Millisecond, Run: func(context.Context, *api.API) error {
		if running.Add(1) > 1 {
			overlaps.Add(1)
		}
		time.Sleep(30 * time.Millisecond)
		running.Add(-1)
		lockedRounds.Add(1)
		return nil
	}}
	var perProcess [2]atomic.Int32
	var stops []func()
	for i := range 2 {
		st, err := store.Open(context.Background(), u)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(st.Close)
		log, _ := newLog()
		_, stop := start(t, st, log, addJob(locked), addJob(api.Job{Name: "renew", Every: 10 * time.Millisecond, PerProcess: true,
			Run: func(context.Context, *api.API) error {
				perProcess[i].Add(1)
				return nil
			}}))
		stops = append(stops, stop)
	}
	// Each locked round takes the lock through the database, so a starved host or a slow database runs
	// the three rounds late: wait for them, not for a fixed time.
	waitFor(t, 60*time.Second, "the locked job did not run 3 rounds, or the per-process job did not run in each server", func() bool {
		return lockedRounds.Load() >= 3 && perProcess[0].Load() > 0 && perProcess[1].Load() > 0
	})
	for _, stop := range stops {
		stop()
	}
	if n := overlaps.Load(); n != 0 {
		t.Fatalf("the locked job ran in both servers at once %d times", n)
	}
}

// A round that panics or fails is logged with the job's name, and the next round runs as planned.
func TestJobRunsAgainAfterAPanicOrAnError(t *testing.T) {
	lowerWaits(t, 10*time.Millisecond, 2*time.Second)
	log, logs := newLog()
	var n atomic.Int32
	third := make(chan struct{})
	start(t, testdb.Store(t), log, addJob(api.Job{Name: "flaky", Every: 10 * time.Millisecond,
		Run: func(context.Context, *api.API) error {
			switch n.Add(1) {
			case 1:
				panic("round one broke")
			case 2:
				return errors.New("the vendor is down")
			case 3:
				close(third)
			}
			return nil
		}}))
	select {
	case <-third:
	case <-time.After(5 * time.Second):
		t.Fatalf("the job ran %d rounds and stopped after a panic or an error", n.Load())
	}
	if !logs.hasLine("level=ERROR", "job=flaky", "round one broke", "stack=") {
		t.Errorf("no error line with the job's name, the panic and the stack:\n%s", logs)
	}
	if !logs.hasLine("level=WARN", "job=flaky", "the vendor is down") {
		t.Errorf("no warning with the job's name and its error:\n%s", logs)
	}
}

// Drain runs once at stop, after the job's last round returned and before the ledger closes, and the
// work a round left running ends before it. A job with no Drain stops as before.
func TestJobDrainRunsBeforeTheLedgerCloses(t *testing.T) {
	lowerWaits(t, 10*time.Millisecond, 5*time.Second)
	log, _ := newLog()
	ev := &events{}
	var started atomic.Bool
	workDone := make(chan struct{})
	var drains atomic.Int32
	tick := api.Job{Name: "tick", Every: 10 * time.Millisecond, PerProcess: true,
		Run: func(ctx context.Context, _ *api.API) error {
			if started.CompareAndSwap(false, true) {
				go func() { // work the round starts that outlives it
					<-ctx.Done()
					time.Sleep(50 * time.Millisecond)
					ev.add("work done")
					close(workDone)
				}()
			}
			<-ctx.Done() // the round is still running when stop starts
			time.Sleep(30 * time.Millisecond)
			ev.add("round returned")
			return nil
		},
		Drain: func(ctx context.Context) {
			drains.Add(1)
			ev.add("drain")
			select {
			case <-workDone:
			case <-ctx.Done():
			}
			ev.add("drained")
		}}
	var plainStarted atomic.Bool
	plain := api.Job{Name: "plain", Every: 10 * time.Millisecond, Run: func(ctx context.Context, _ *api.API) error {
		plainStarted.Store(true)
		<-ctx.Done()
		ev.add("plain returned")
		return nil
	}}
	_, stop := start(t, testdb.Store(t), log, addJob(tick), addJob(plain), func(p *api.Parts) {
		p.Ledger = orderLedger{Ledger: p.Ledger, ev: ev}
	})
	waitFor(t, 5*time.Second, "the jobs did not start", func() bool { return started.Load() && plainStarted.Load() })
	stop()
	stop()
	got := ev.all()
	at := func(s string) int {
		i := slices.Index(got, s)
		if i < 0 {
			t.Fatalf("%q never happened: %v", s, got)
		}
		return i
	}
	if d := drains.Load(); d != 1 {
		t.Fatalf("Drain ran %d times, want once", d)
	}
	if !(at("round returned") < at("drain") && at("work done") < at("drained") && at("drained") < at("ledger closed") &&
		at("plain returned") < at("ledger closed")) {
		t.Fatalf("order %v: want the round to return before Drain starts, the work to end before Drain returns, "+
			"and both jobs to end before the ledger closes", got)
	}
}

// stop waits for a job that ends when its context does, and leaves one that ignores it after stopWait.
func TestStopWaitsForJobs(t *testing.T) {
	t.Run("a job that ends on its context", func(t *testing.T) {
		lowerWaits(t, 10*time.Millisecond, 5*time.Second)
		log, _ := newLog()
		var running, returned atomic.Bool
		_, stop := start(t, testdb.Store(t), log, addJob(api.Job{Name: "slow-end", Every: 10 * time.Millisecond, PerProcess: true,
			Run: func(ctx context.Context, _ *api.API) error {
				running.Store(true)
				<-ctx.Done()
				time.Sleep(100 * time.Millisecond)
				returned.Store(true)
				return ctx.Err()
			}}))
		waitFor(t, 5*time.Second, "the job did not start", running.Load)
		began := time.Now()
		stop()
		if !returned.Load() {
			t.Fatal("stop returned before the job did")
		}
		if d := time.Since(began); d > 3*time.Second {
			t.Fatalf("stop took %s for a job that returned after 100ms", d)
		}
	})
	t.Run("a job that ignores its context", func(t *testing.T) {
		const wait = 300 * time.Millisecond
		lowerWaits(t, 10*time.Millisecond, wait)
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		log, logs := newLog()
		var running atomic.Bool
		_, stop := start(t, testdb.Store(t), log, addJob(api.Job{Name: "stuck", Every: 10 * time.Millisecond, PerProcess: true,
			Run: func(context.Context, *api.API) error {
				running.Store(true)
				<-release
				return nil
			}}))
		waitFor(t, 5*time.Second, "the job did not start", running.Load)
		began := time.Now()
		stop()
		if d := time.Since(began); d < wait-50*time.Millisecond || d > wait+3*time.Second {
			t.Fatalf("stop took %s, want about stopWait (%s)", d, wait)
		}
		if !logs.hasLine("level=WARN", "job=stuck") {
			t.Fatalf("no warning naming the job left running:\n%s", logs)
		}
	})
}

// Build refuses a job with no name, a name another job has, an Every under minJobEvery, or no Run.
func TestBuildRefusesBadJobs(t *testing.T) {
	st := testdb.Store(t)
	log, _ := newLog()
	run := func(context.Context, *api.API) error { return nil }
	for _, tc := range []struct {
		name string
		jobs []api.Job
		want string
	}{
		{"two jobs with one name", []api.Job{{Name: "sweep", Every: time.Second, Run: run}, {Name: "sweep", Every: time.Minute, Run: run}}, "job sweep"},
		{"every under the least", []api.Job{{Name: "fast", Every: 500 * time.Millisecond, Run: run}}, "job fast"},
		{"no run", []api.Job{{Name: "idle", Every: time.Second}}, "job idle"},
		{"no name", []api.Job{{Name: "fine", Every: time.Second, Run: run}, {Every: time.Second, Run: run}}, "job 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Build(config.Config{MasterKey: make([]byte, 32), Listen: "127.0.0.1:0"}, st, log, "test",
				func(p *api.Parts) { p.Jobs = tc.jobs })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build = %v, want an error naming %q", err, tc.want)
			}
		})
	}
}

// A Server not made by Build has no API, and runs no job.
func TestNoJobRunsWithoutTheAPI(t *testing.T) {
	var ran atomic.Bool
	log, _ := newLog()
	s := &Server{Parts: api.Parts{Log: log, Jobs: []api.Job{{Name: "tick", Every: time.Second, PerProcess: true,
		Run: func(context.Context, *api.API) error { ran.Store(true); return nil }}}}}
	stop := s.Background(context.Background())
	time.Sleep(50 * time.Millisecond)
	stop()
	if ran.Load() {
		t.Fatal("a job ran on a Server with no API")
	}
}

// The closers run once at stop, after the ledger closed, last added first; one that panics is logged
// and the rest still run.
func TestClosersRunAfterTheLedgerLastFirst(t *testing.T) {
	log, logs := newLog()
	ev := &events{}
	_, stop := start(t, testdb.Store(t), log, func(p *api.Parts) {
		p.Ledger = orderLedger{Ledger: p.Ledger, ev: ev}
		p.Closers = append(p.Closers,
			func(context.Context) { ev.add("closer 1") },
			func(context.Context) { panic("closer two broke") },
			func(ctx context.Context) {
				if _, ok := ctx.Deadline(); !ok {
					ev.add("closer 3 has no deadline")
				}
				ev.add("closer 3")
			})
	})
	stop()
	stop()
	if got, want := ev.all(), []string{"ledger closed", "closer 3", "closer 1"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if !logs.hasLine("level=ERROR", "closer two broke") {
		t.Fatalf("no error line for the closer that panicked:\n%s", logs)
	}
}

// Each Bind func gets the built API once, and the API's parts have the default hooks filled.
func TestBindGetsTheBuiltAPI(t *testing.T) {
	log, _ := newLog()
	var bound []*api.API
	s, _ := start(t, testdb.Store(t), log, func(p *api.Parts) {
		p.Notifier = nil // a server built with no notifier
		p.Bind = append(p.Bind, func(a *api.API) { bound = append(bound, a) })
	})
	if len(bound) != 1 || bound[0] != s.API || s.API == nil {
		t.Fatalf("Bind was called with %v, want once with srv.API %p", bound, s.API)
	}
	if s.API.Parts().Notifier == nil {
		t.Fatal("the API's parts have no notifier")
	}
}

// lockStore is a store whose TryLock a test sets.
type lockStore struct {
	core.Store
	tryLock func(ctx context.Context, name string) (func(), bool, error)
}

func (s lockStore) TryLock(ctx context.Context, name string) (func(), bool, error) {
	return s.tryLock(ctx, name)
}

// A round whose lock panics or answers an error is skipped and logged with the job's name, and the next
// round runs as planned.
func TestRoundSkippedWhenTheLockPanicsOrFails(t *testing.T) {
	lowerWaits(t, 10*time.Millisecond, 2*time.Second)
	log, logs := newLog()
	var calls, callsAtRun atomic.Int32
	ran := make(chan struct{})
	var once sync.Once
	start(t, testdb.Store(t), log, func(p *api.Parts) {
		inner := p.Store
		p.Store = lockStore{Store: inner, tryLock: func(ctx context.Context, name string) (func(), bool, error) {
			if name != "job:sweep" {
				return inner.TryLock(ctx, name) // another job's lock, such as a workstream's job
			}
			switch calls.Add(1) {
			case 1:
				panic("the lock broke")
			case 2:
				return nil, false, errors.New("the lock is down")
			}
			return inner.TryLock(ctx, name)
		}}
	}, addJob(api.Job{Name: "sweep", Every: 10 * time.Millisecond, Run: func(context.Context, *api.API) error {
		once.Do(func() { callsAtRun.Store(calls.Load()); close(ran) })
		return nil
	}}))
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatalf("the job never ran after %d tries of the lock", calls.Load())
	}
	if n := callsAtRun.Load(); n < 3 {
		t.Fatalf("the job ran on try %d of the lock, want the two that broke skipped", n)
	}
	if !logs.hasLine("level=ERROR", "job=sweep", "the lock broke", "stack=") {
		t.Errorf("no error line with the job's name and the lock's panic:\n%s", logs)
	}
	if !logs.hasLine("level=WARN", "job=sweep", "the lock is down") {
		t.Errorf("no warning with the job's name and the lock's error:\n%s", logs)
	}
}

// A Drain that panics is logged at Error with the job's name, and stop still closes the ledger. A Drain
// still running when the window ends is logged at Warn with the job's name and left behind.
func TestDrainPanicsAndOverrunsAreLogged(t *testing.T) {
	t.Run("a Drain that panics", func(t *testing.T) {
		lowerWaits(t, 10*time.Millisecond, 2*time.Second)
		log, logs := newLog()
		ev := &events{}
		var running atomic.Bool
		_, stop := start(t, testdb.Store(t), log, func(p *api.Parts) {
			p.Ledger = orderLedger{Ledger: p.Ledger, ev: ev}
		}, addJob(api.Job{Name: "tick", Every: 10 * time.Millisecond, PerProcess: true,
			Run:   func(context.Context, *api.API) error { running.Store(true); return nil },
			Drain: func(context.Context) { ev.add("drain"); panic("drain broke") }}))
		waitFor(t, 5*time.Second, "the job did not start", running.Load)
		stop()
		if got, want := ev.all(), []string{"drain", "ledger closed"}; !slices.Equal(got, want) {
			t.Fatalf("order %v, want %v", got, want)
		}
		if !logs.hasLine("level=ERROR", "job=tick", "drain broke", "stack=") {
			t.Fatalf("no error line with the job's name and the Drain's panic:\n%s", logs)
		}
	})
	t.Run("a Drain that ignores its context", func(t *testing.T) {
		const wait = 300 * time.Millisecond
		lowerWaits(t, 10*time.Millisecond, wait)
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		log, logs := newLog()
		var running atomic.Bool
		_, stop := start(t, testdb.Store(t), log, addJob(api.Job{Name: "batch", Every: 10 * time.Millisecond, PerProcess: true,
			Run:   func(context.Context, *api.API) error { running.Store(true); return nil },
			Drain: func(context.Context) { <-release }}))
		waitFor(t, 5*time.Second, "the job did not start", running.Load)
		began := time.Now()
		stop()
		if d := time.Since(began); d < wait-50*time.Millisecond || d > wait+3*time.Second {
			t.Fatalf("stop took %s, want about stopWait (%s)", d, wait)
		}
		if !logs.hasLine("level=WARN", "job=batch", "drain still running") {
			t.Fatalf("no warning naming the job whose Drain was left running:\n%s", logs)
		}
	})
}

// A closer still running when the closers' window ends is logged and left behind, with the closers
// after it, and stop returns.
func TestClosersLeftBehindAfterTheirWindow(t *testing.T) {
	const wait = 200 * time.Millisecond
	old := closeWait
	closeWait = wait
	t.Cleanup(func() { closeWait = old })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	log, logs := newLog()
	ev := &events{}
	_, stop := start(t, testdb.Store(t), log, func(p *api.Parts) {
		p.Closers = append(p.Closers,
			func(context.Context) { ev.add("closer 1") },
			func(context.Context) { ev.add("closer 2"); <-release })
	})
	began := time.Now()
	stop()
	if d := time.Since(began); d < wait-50*time.Millisecond || d > wait+3*time.Second {
		t.Fatalf("stop took %s, want about closeWait (%s)", d, wait)
	}
	if got, want := ev.all(), []string{"closer 2"}; !slices.Equal(got, want) {
		t.Fatalf("closers %v, want %v: the one after the stuck closer is left behind", got, want)
	}
	if !logs.hasLine("level=WARN", "closers still running") {
		t.Fatalf("no warning for the closer left running:\n%s", logs)
	}
}
