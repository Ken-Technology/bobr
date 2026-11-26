// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Run leases: a running server run belongs to the process named in its owner (Start sets it), which
// renews heartbeat_at every round of the loop "leases", in every process. A run whose owner has not
// renewed it for leaseStale is taken by the first process whose round sees it, and resumed there:
// the plan is computed again from the run row and finished results are kept, so nothing is paid twice.
// A run left running by a stopped or crashed process so resumes within about 75 seconds, in the same
// host after a restart too, since a new process id is a new owner. A restart that keeps the owner name
// (a container's process 1) finds the run its own but idle, and resumes it at its next round. Client
// runs are not leased.

const (
	leaseEvery = 15 * time.Second
	leaseStale = time.Minute
	leasePage  = 200
)

// errLeaseLost is the cause a run is cancelled with when another process took its lease.
var errLeaseLost = errors.New("another process took the run's lease")

func init() {
	RegisterLoop(Loop{Name: "leases", Every: leaseEvery, PerProcess: true,
		Run: func(ctx context.Context, s *Service) error { return s.keepLeases(ctx) }})
}

// keepLeases does one round: for every running server run of every project, it renews the lease of a
// run this process owns and takes a run whose owner's lease is stale.
func (s *Service) keepLeases(ctx context.Context) error {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		f := core.RunFilter{Status: core.RunRunning, Executor: core.ExecutorServer, Limit: leasePage}
		for {
			runs, next, err := s.store.ListEvalRuns(ctx, project, f)
			if err != nil {
				return err
			}
			for i := range runs {
				if err := s.lease(ctx, &runs[i]); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					s.log.Warn("eval: a run's lease could not be kept", "run", runs[i].ID, "err", err)
				}
			}
			if next == "" {
				break
			}
			f.Cursor = next
		}
	}
	return nil
}

// lease renews or takes one run's lease, or stops this process's work on a run another process took.
func (s *Service) lease(ctx context.Context, run *core.EvalRun) error {
	switch {
	case run.Owner == s.owner:
		held, err := s.store.HeartbeatRun(ctx, run.Project, run.ID, s.owner)
		if err != nil {
			return err
		}
		if held {
			// The owner name outlives this process's work on the run: a restarted container keeps its
			// host and process id, and an execution that could not read the run ended at once.
			if s.exec.adopt(run.Project, run.ID) {
				s.log.Info("eval: resumed a run this process owns but did not execute", "run", run.ID)
			}
			return nil
		}
		// The run ended, or another process took it since it was listed. Only the second stops this
		// process's work: an ended run is finished by its own execution.
		now, err := s.store.GetEvalRun(ctx, run.Project, run.ID)
		if err != nil {
			return err
		}
		if now.Owner != s.owner {
			s.leaseLost(run.ID)
		}
		return nil
	case s.exec.executing(run.ID):
		s.leaseLost(run.ID)
		return nil
	}
	claimed, err := s.store.ClaimRun(ctx, run.Project, run.ID, s.owner, leaseStale)
	if err != nil || !claimed {
		return err
	}
	s.log.Info("eval: took over a run whose lease was stale", "run", run.ID)
	return s.Resume(ctx, run.Project, run.ID)
}

// leaseLost stops this process's execution of a run another process took. The execution ends as a
// server stop does: it writes no end, and the run stays running for its new owner.
func (s *Service) leaseLost(id string) {
	s.log.Warn("eval: another process took a run's lease; its work here stops", "run", id)
	s.exec.cancel(id, errLeaseLost)
}

// adopt queues a run this process neither executes nor holds waiting, and reports whether it did.
func (q *runQueue) adopt(project, id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running[id] != nil || slices.ContainsFunc(q.waiting, func(r runRef) bool { return r.id == id }) {
		return false
	}
	q.waiting = append(q.waiting, runRef{project, id})
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return true
}

// executing reports whether this process executes the run now.
func (q *runQueue) executing(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.running[id] != nil
}
