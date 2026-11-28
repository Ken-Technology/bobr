// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// WithQueueForTest is a copy of s that reads and writes through st, with the lease name owner and a run queue
// of its own, from which no executor takes: ExecuteTakenForTest executes its runs.
func WithQueueForTest(s *Service, st core.Store, owner string) *Service {
	c := &Service{store: st, registry: s.registry, ledger: s.ledger, pricer: s.pricer, keys: s.keys, clock: s.clock,
		log: s.log, owner: owner, exec: newRunQueue()}
	c.api.Store(s.api.Load())
	return c
}

// ExecuteTakenForTest executes a run of s as the executor does: it queues and takes the run, calls taken (the run is
// then this process's, before its execution reads it), executes it and ends the execution.
func ExecuteTakenForTest(ctx context.Context, s *Service, project, id string, taken func()) {
	s.exec.add(project, id)
	for _, r := range s.exec.take(ctx) {
		if taken != nil {
			taken()
		}
		s.executeSafely(r.ctx, r.project, r.id)
		s.exec.done(ctx, r.id)
	}
}
