// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
)

// minJobEvery is the shortest Every a job may have. Tests in this package may lower it.
var minJobEvery = time.Second

// stopWait is how long stop waits for the calls in flight and the jobs, in one window. Tests in this
// package may lower it.
var stopWait = 10 * time.Second

// closeWait is how long stop waits for the closers, all together. Tests in this package may lower it.
var closeWait = 10 * time.Second

// checkJobs refuses a job with no name, a name another job has, an Every under minJobEvery, or no Run.
func checkJobs(jobs []api.Job) error {
	seen := map[string]bool{}
	for i, j := range jobs {
		switch {
		case j.Name == "":
			return fmt.Errorf("job %d of %d has no name", i+1, len(jobs))
		case seen[j.Name]:
			return fmt.Errorf("job %s: two jobs have this name", j.Name)
		case j.Every < minJobEvery:
			return fmt.Errorf("job %s: Every is %s, under the least, %s", j.Name, j.Every, minJobEvery)
		case j.Run == nil:
			return fmt.Errorf("job %s has no Run", j.Name)
		}
		seen[j.Name] = true
	}
	return nil
}

// runningJob is a job whose goroutine Background started.
type runningJob struct {
	api.Job
	done chan struct{} // closed when the goroutine has returned
}

// startJobs starts one goroutine per job, each running rounds until ctx ends. With no API (a Server
// not made by Build), it starts none.
func (s *Server) startJobs(ctx context.Context) []*runningJob {
	if s.API == nil {
		return nil
	}
	var out []*runningJob
	for _, j := range s.Parts.Jobs {
		rj := &runningJob{Job: j, done: make(chan struct{})}
		go func() {
			defer close(rj.done)
			for ctx.Err() == nil {
				s.round(ctx, j)
				select {
				case <-ctx.Done():
				case <-time.After(j.Every):
				}
			}
		}()
		out = append(out, rj)
	}
	return out
}

// round runs one round of j: under the lock "job:"+j.Name unless j is PerProcess. A round that cannot
// take the lock is skipped. An error and a panic are logged, and the next round runs as planned.
func (s *Server) round(ctx context.Context, j api.Job) {
	log := s.Parts.Log
	// First, so it also catches a panic in TryLock or in unlock, which runs before it.
	defer func() {
		if v := recover(); v != nil {
			log.Error("job: round panicked", "job", j.Name, "panic", v, "stack", string(debug.Stack()))
		}
	}()
	if !j.PerProcess {
		unlock, ok, err := s.Parts.Store.TryLock(ctx, "job:"+j.Name)
		if err != nil {
			if ctx.Err() == nil {
				log.Warn("job: round skipped, the lock did not answer", "job", j.Name, "err", err)
			}
			return
		}
		if !ok {
			return // another process runs it
		}
		defer unlock()
	}
	if err := j.Run(ctx, s.API); err != nil && (ctx.Err() == nil || !errors.Is(err, ctx.Err())) {
		log.Warn("job: round failed", "job", j.Name, "err", err)
	}
}

// waitJobs waits, until ctx ends, for each job's goroutine to return and then for its Drain, which it
// runs once with ctx. A job or a Drain still running when ctx ends is logged and left behind.
func (s *Server) waitJobs(ctx context.Context, jobs []*runningJob) {
	log := s.Parts.Log
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() {
			select {
			case <-j.done:
			case <-ctx.Done():
				log.Warn("job: still running at stop, left behind", "job", j.Name)
				return
			}
			if j.Drain == nil {
				return
			}
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				defer func() {
					if v := recover(); v != nil {
						log.Error("job: drain panicked", "job", j.Name, "panic", v, "stack", string(debug.Stack()))
					}
				}()
				j.Drain(ctx)
			}()
			select {
			case <-drained:
			case <-ctx.Done():
				log.Warn("job: drain still running at stop, left behind", "job", j.Name)
			}
		})
	}
	wg.Wait()
}

// runClosers runs the closers once, last added first, in one window of closeWait. A closer that panics
// is logged and the rest still run. When the window ends with a closer still running, it is logged and
// left behind with the ones after it.
func (s *Server) runClosers() {
	closers := s.Parts.Closers
	if len(closers) == 0 {
		return
	}
	log := s.Parts.Log
	ctx, cancel := context.WithTimeout(context.Background(), closeWait)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := len(closers) - 1; i >= 0; i-- {
			func() {
				defer func() {
					if v := recover(); v != nil {
						log.Error("closer panicked", "closer", i+1, "panic", v, "stack", string(debug.Stack()))
					}
				}()
				closers[i](ctx)
			}()
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
		log.Warn("closers still running at stop, left behind")
	}
}
