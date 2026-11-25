// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"errors"
	"math"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of an analytics query. Each is a number of the spec, and each has a test that crosses it.
const (
	MaxRangeDays       = 400              // the longest window, in days
	MaxRangeDaysHourly = 31               // the longest window with interval hour
	MaxBy              = 2                // by dimensions
	MaxLimit           = 50               // top keys
	StatementTimeout   = 15 * time.Second // each statement of a query
	MaxConcurrent      = 4                // queries at once per project and process
)

// ErrBusy is what Query answers when a project already runs MaxConcurrent queries in this process.
var ErrBusy = errors.New("this project already runs 4 queries; retry in a second")

// checkLimits answers a core.ErrInvalid error for a range over 400 days (31 with interval hour), more than
// two by, or a limit outside 1 to 50 (0 means 10). q has its window filled.
func checkLimits(q core.QuerySpec) error {
	if len(q.By) > MaxBy {
		return core.Errorf(core.ErrInvalid, "by takes at most two dimensions")
	}
	if q.Limit != 0 && (q.Limit < 1 || q.Limit > MaxLimit) {
		return core.Errorf(core.ErrInvalid, "limit must be from 1 to 50, got %d", q.Limit)
	}
	maxDays := MaxRangeDays
	if q.Interval == "hour" {
		maxDays = MaxRangeDaysHourly
	}
	if span := q.Until.Sub(q.Since); span > time.Duration(maxDays)*24*time.Hour {
		days := int64(math.Ceil(span.Hours() / 24))
		return core.Errorf(core.ErrInvalid, "a query covers at most 400 days (31 with interval hour); this one covers %d days", days)
	}
	return nil
}

// Gate lets at most n queries run at once per key.
type Gate struct {
	mu      sync.Mutex
	n       int
	running map[string]int
}

// NewGate returns a Gate of n slots per key.
func NewGate(n int) *Gate {
	return &Gate{n: n, running: map[string]int{}}
}

// Enter takes a slot for key, or answers false when all n are taken. leave gives the slot back; a second call
// of the same leave does nothing.
func (g *Gate) Enter(key string) (leave func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running[key] >= g.n {
		return nil, false
	}
	g.running[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.running[key]--; g.running[key] <= 0 {
				delete(g.running, key)
			}
		})
	}, true
}
