// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Alerter holds the alerts Fire queued until the alerts job takes them.
type Alerter interface {
	Queue(a core.BudgetAlert) // never blocks
	Take() []core.BudgetAlert // everything queued since the last Take
}

// maxQueued is how many alerts the queue holds; past it the oldest is dropped.
const maxQueued = 10000

// queue is NewAlerter's Alerter: alerts in memory, in the order queued.
type queue struct {
	mu      sync.Mutex
	items   []core.BudgetAlert
	dropped int // alerts dropped since the last takeDropped
}

// NewAlerter keeps what Fire queues until the alerts job takes it.
func NewAlerter() Alerter { return &queue{} }

// Queue appends a; past maxQueued it drops the oldest alert and counts the drop.
func (q *queue) Queue(a core.BudgetAlert) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= maxQueued {
		q.items[0] = core.BudgetAlert{}
		q.items = q.items[1:]
		q.dropped++
	}
	q.items = append(q.items, a)
}

// Take returns everything queued since the last Take.
func (q *queue) Take() []core.BudgetAlert {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.items
	q.items = nil
	return out
}

// takeDropped returns how many alerts were dropped since the last call, and starts the count again.
func (q *queue) takeDropped() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := q.dropped
	q.dropped = 0
	return n
}
