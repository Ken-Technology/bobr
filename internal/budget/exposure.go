// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"math"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Money in flight: what this process knows about spend that the last state refresh did not read. An
// admitted attempt holds its expected cost on each bucket it adds to until the count hook reports its
// row; a counted row adds to its buckets until a refresh has read it.

// exposure is this process's money in flight and its rows counted since the last refresh, behind one
// mutex. sums keeps both per bucket, so a read costs one map lookup.
type exposure struct {
	mu      sync.Mutex
	seq     uint64                  // count-hook calls seen
	flights map[flightKey][]*flight // oldest first
	own     []ownEntry              // rows this process counted since the last refresh of their project, in seq order
	sums    map[sumKey]*bucketSum   // the flights' parts and the own entries, per bucket
	next    time.Time               // the earliest until of the flights held; zero for none
}

type flightKey struct{ callID, vendor string }

// flight is one admitted attempt's money in flight.
type flight struct {
	project string
	until   time.Time
	parts   []flightPart
	held    bool // still in flights; settle then moves the sums too
}

type flightPart struct {
	key    bucketKey // budget, def hash, window start, bucket
	metric core.BudgetMetric
	amount float64
}

// ownEntry is what one counted row added to one bucket.
type ownEntry struct {
	project string
	key     bucketKey
	amount  float64
	seq     uint64
}

type bucketKey struct {
	budget, hash, bucket string
	window               time.Time
}

type sumKey struct {
	project string
	key     bucketKey
}

// bucketSum is one bucket's own and in-flight amounts, with how many entries make each up, so a sum
// that loses its last entry is exactly 0 again.
type bucketSum struct {
	own, inFlight float64
	nOwn, nFlight int
}

func newExposure() *exposure {
	return &exposure{flights: map[flightKey][]*flight{}, sums: map[sumKey]*bucketSum{}}
}

// holdFor is how long an attempt's money stays in flight without its row: 10 minutes for 0 or less,
// at most 25 hours.
func holdFor(d time.Duration) time.Duration {
	switch {
	case d <= 0:
		return 10 * time.Minute
	case d > 25*time.Hour:
		return 25 * time.Hour
	}
	return d
}

func (e *exposure) sum(project string, k bucketKey) *bucketSum {
	sk := sumKey{project, k}
	s := e.sums[sk]
	if s == nil {
		s = &bucketSum{}
		e.sums[sk] = s
	}
	return s
}

// tidy deletes a sum with no entry left.
func (e *exposure) tidy(project string, k bucketKey, s *bucketSum) {
	if s.nFlight == 0 {
		s.inFlight = 0
	}
	if s.nOwn == 0 {
		s.own = 0
	}
	if s.nFlight == 0 && s.nOwn == 0 {
		delete(e.sums, sumKey{project, k})
	}
}

// add records an admitted attempt's flight under k, after the ones already there.
func (e *exposure) add(project string, k flightKey, f *flight) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f.project, f.held = project, true
	e.flights[k] = append(e.flights[k], f)
	for _, p := range f.parts {
		s := e.sum(project, p.key)
		s.inFlight += p.amount
		s.nFlight++
	}
	if e.next.IsZero() || f.until.Before(e.next) {
		e.next = f.until
	}
}

// settle sets every usd part of f to the attempt's priced cost; tokens and calls parts keep their hold.
func (e *exposure) settle(f *flight, costUSD float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range f.parts {
		p := &f.parts[i]
		if p.metric != core.BudgetUSD {
			continue
		}
		if f.held {
			e.sum(f.project, p.key).inFlight += costUSD - p.amount
		}
		p.amount = costUSD
	}
}

// drop takes f out of the sums. The caller takes it out of flights.
func (e *exposure) drop(f *flight) {
	f.held = false
	for _, p := range f.parts {
		s := e.sum(f.project, p.key)
		s.inFlight -= p.amount
		s.nFlight--
		e.tidy(f.project, p.key, s)
	}
}

// counted takes the rows of one count-hook call: each trusted row ends the oldest flight under its call
// id and vendor, and adds to each bucket it counts toward, by the store's rules, until a refresh reads it.
// An untrusted row ends no flight: any call key may post one with a live call's id.
func (e *exposure) counted(rows []core.CallRow, budgets func(project string) map[string]core.BudgetSpec) {
	// The store counts the call in its seq before it calls the hook, so take the number first: a panic
	// in the budget lookup below must not leave the two counters apart.
	e.mu.Lock()
	e.seq++
	seq := e.seq
	e.mu.Unlock()

	type budget struct {
		name, hash string
		spec       core.BudgetSpec
	}
	byProject := map[string][]budget{}
	for _, r := range rows {
		if _, ok := byProject[r.Project]; ok || !r.Trusted {
			continue
		}
		var bs []budget
		for name, spec := range budgets(r.Project) {
			bs = append(bs, budget{name, spec.CountHash(), spec})
		}
		byProject[r.Project] = bs
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range rows {
		k := flightKey{r.CallID, r.Vendor}
		if fs := e.flights[k]; r.Trusted && len(fs) > 0 {
			e.drop(fs[0])
			if len(fs) == 1 {
				delete(e.flights, k)
			} else {
				e.flights[k] = fs[1:]
			}
		}
		for _, b := range byProject[r.Project] {
			if !b.spec.MatchesRow(r) || !b.spec.InWindow(r.StartedAt) {
				continue
			}
			bucket, ok := b.spec.BucketOfRow(r)
			amount := b.spec.RowAmount(r)
			if !ok || !(amount > 0) {
				continue
			}
			start, _ := b.spec.WindowAt(r.StartedAt)
			bk := bucketKey{budget: b.name, hash: b.hash, bucket: bucket, window: start}
			e.own = append(e.own, ownEntry{project: r.Project, key: bk, amount: amount, seq: seq})
			s := e.sum(r.Project, bk)
			s.own += amount
			s.nOwn++
		}
	}
}

// refreshed drops the project's own entries of hook calls up to seq: the refresh that read at seq
// holds their rows.
func (e *exposure) refreshed(project string, seq uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	kept := e.own[:0]
	for _, o := range e.own {
		if o.project != project || o.seq > seq {
			kept = append(kept, o)
			continue
		}
		s := e.sum(o.project, o.key)
		s.own -= o.amount
		s.nOwn--
		e.tidy(o.project, o.key, s)
	}
	clear(e.own[len(kept):])
	e.own = kept
}

// forget drops the project's own entries, for a project with no budgets left or no longer listed: no
// refresh of it will read their rows.
func (e *exposure) forget(project string) { e.refreshed(project, math.MaxUint64) }

// amount answers one bucket's own and in-flight amounts. It first drops the flights whose until passed.
func (e *exposure) amount(project string, k bucketKey, now time.Time) (own, inFlight float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expire(now)
	if s := e.sums[sumKey{project, k}]; s != nil {
		return s.own, s.inFlight
	}
	return 0, 0
}

// ownOf answers the own amounts of every bucket of one budget in one window.
func (e *exposure) ownOf(project, budget, hash string, window time.Time) map[string]float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]float64{}
	for k, s := range e.sums {
		if k.project == project && k.key.budget == budget && k.key.hash == hash && k.key.window.Equal(window) && s.nOwn > 0 {
			out[k.key.bucket] = s.own
		}
	}
	return out
}

// expire drops the flights whose until is at or before now. It scans only when one is due.
func (e *exposure) expire(now time.Time) {
	if e.next.IsZero() || now.Before(e.next) {
		return
	}
	e.next = time.Time{}
	for k, fs := range e.flights {
		kept := fs[:0]
		for _, f := range fs {
			if !now.Before(f.until) {
				e.drop(f)
				continue
			}
			kept = append(kept, f)
			if e.next.IsZero() || f.until.Before(e.next) {
				e.next = f.until
			}
		}
		if len(kept) == 0 {
			delete(e.flights, k)
		} else {
			e.flights[k] = kept
		}
	}
}
