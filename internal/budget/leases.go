// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Leases for hard budgets: each process draws the holds of its tries from a lease per hard bucket. The
// store grants a lease in one short transaction against the bucket's counter and the other processes'
// leases, so the processes together never hold more than the bucket has left. A grant lives 30
// seconds; every 10 seconds the leases job renews every lease drawn from in the last 30 seconds or
// with tries not yet counted. While a grant runs on a lease, nothing draws from it: the grant replaces
// the stored row, which must cover every try the process holds. An attempt that may not wait (its call
// already waited once) and finds a grant running, a renewal included, is unreadable state for that
// moment, even when the lease would cover it after the grant: a few milliseconds per lease every 10
// seconds.
//
// A call waits on grants once, for at most 5 seconds in all (grantWait). Within that wait it may run
// more than one grant: when other calls draw what its grant got before it draws, and the bucket did not
// cut the grant short, it grants again until it draws or the wait runs out.

func init() {
	register("leases", 10*time.Second, true, func(ctx context.Context, s *Service, a *api.API) error { return s.adm.round(ctx) })
}

const (
	leaseLife        = 30 * time.Second // how long a grant lives, as the store writes expires_at
	renewWithin      = 30 * time.Second // the job renews a lease drawn from this recently
	forgetAfter      = 60 * time.Second // the job forgets a lease not drawn from this long
	waitedFor        = 2 * time.Minute  // how long a call id that waited on a grant is kept
	unavailableRetry = 5 * time.Second  // RetryAfter of a refusal for unreadable state
)

// grantWait is the most one attempt waits on lease grants, for all its short buckets together, and the
// most a grant runs that warms a lease for the attempts after one that could not wait. A grant waits for
// the project's budgets lock while a recount holds it, as a new budget's first recount does just when its
// first calls come, so on a busy database or over a long window a store that works can take a second or
// more: the attempt waits that out instead of refusing as unreadable state. A store that has not answered
// in 5 seconds counts as down, and the attempt is refused with a retry after unavailableRetry, also 5
// seconds; a store that answers with an error, such as a refused connection, refuses it at once. Each
// admitter keeps it in wait, which a test may lower.
const grantWait = 5 * time.Second

// renewWait is the most one renewal waits on the store. Nothing draws from a lease while its renewal runs,
// so a renewal waits only briefly: one that runs out leaves the lease as its last grant set it, until it
// expires, and an attempt the lease cannot cover grants it again within grantWait. Each admitter keeps it
// in renew, which a test may raise.
const renewWait = 200 * time.Millisecond

// errGrantPanic is the error of a grant that panicked.
var errGrantPanic = errors.New("lease grant panicked")

// leaseTable is this process's leases on hard buckets, behind one mutex.
type leaseTable struct {
	mu      sync.Mutex
	m       map[leaseKey]*lease
	waited  map[string]time.Time // call ids that already waited on a grant, kept 2 minutes
	live    int                  // live processes, from the leases job; 1 when unknown
	buckets map[budgetWindow]int // buckets with counted spend per budget and window, from the leases job
}

type leaseKey struct {
	project string
	key     bucketKey
}

type budgetWindow struct {
	project, budget, hash string
	window                time.Time
}

// lease is this process's share of one hard bucket. Every field is read and written under leaseTable.mu.
type lease struct {
	unused   float64   // what this process may still draw
	inFlight int       // tries admitted and not settled
	expires  time.Time // from the grant; past it, unused counts as 0
	used     time.Time // last draw; zero for none
	limit    float64
	spec     core.BudgetSpec

	spent, others float64       // the last grant's counted spend and the other processes' leases, for a refusal's mark
	drawn         float64       // every draw added and every give-back taken off, so a grant knows what was drawn while it ran
	granting      chan struct{} // closed when the grant running now ends; nil when none runs
	grantHold     float64       // the hold the running grant asks for
	grantErr      error         // the error of the last grant that ended, for the attempts that waited on it
	cut           bool          // the last grant took all the room the bucket had for this process: once drawn, the bucket, not this process's draws, left it short
	joiners       int           // attempts waiting on the running grant; a test reads it
}

func newLeaseTable() *leaseTable {
	return &leaseTable{m: map[leaseKey]*lease{}, waited: map[string]time.Time{}, live: 1, buckets: map[budgetWindow]int{}}
}

// slice is what a grant asks for beyond the hold: a quarter of what is left per live process, at least
// two holds, and at most 5% of the limit unless two holds are more.
func slice(remaining, hold, limit float64, live int) float64 {
	x := remaining / (4 * float64(max(1, live)))
	low := 2 * hold
	high := max(2*hold, 0.05*limit)
	return min(max(x, low), high)
}

// get answers the lease of k, made when there is none, with its spec and limit set from the snapshot.
// The caller holds mu.
func (t *leaseTable) get(project string, k bucketKey, spec core.BudgetSpec) *lease {
	lk := leaseKey{project, k}
	l := t.m[lk]
	if l == nil {
		l = &lease{}
		t.m[lk] = l
	}
	l.spec, l.limit = spec, spec.LimitFor(k.bucket)
	return l
}

// covers reports whether l can draw hold now: no grant runs on it, it has not expired and holds at
// least hold, and something when hold is 0. The caller holds mu.
func (l *lease) covers(hold float64, now time.Time) bool {
	return l.granting == nil && now.Before(l.expires) && l.unused >= hold && l.unused > 0
}

// why answers why l cannot cover a hold now: nil when it holds a live grant the bucket cut short, which
// is then spent; the bucket cap's error when its last grant hit the cap; else errUnreadable, as it was
// never granted, has expired, failed its last grant, is being granted now, or holds a live grant that
// other calls drew down while the bucket may have more. The caller holds mu.
func (l *lease) why(now time.Time) error {
	switch {
	case errors.Is(l.grantErr, core.ErrConflict):
		return l.grantErr
	case l.granting != nil || l.grantErr != nil || !now.Before(l.expires) || !l.cut:
		return errUnreadable
	}
	return nil
}

// drained reports whether another grant may still cover a hold l cannot: a grant runs on it now, or it
// holds a live grant, with no error, that the bucket did not cut short. The caller holds mu.
func (l *lease) drained(now time.Time) bool {
	return l.granting != nil || (now.Before(l.expires) && l.grantErr == nil && !l.cut)
}

// grant asks the store for this process's lease on k: the hold plus one slice of what is left. When a
// grant for the lease is already running, it waits for that one instead and answers its error, and
// grants again only when that one asked for a smaller hold (a renewal asks for none) and left the lease
// short of this one. An attempt whose draw then loses to other calls grants again from admitHard.
// Nothing draws from the lease while the grant runs (covers), so what it grants is what the process
// may still draw; the drawn correction below only guards that rule. A panic answers errGrantPanic.
func (a *admitter) grant(ctx context.Context, project string, k bucketKey, l *lease, hold float64) (err error) {
	s, lt := a.s, a.leases
	mine := make(chan struct{})
	for {
		lt.mu.Lock()
		running, asked := l.granting, l.grantHold
		if running == nil {
			l.granting, l.grantHold = mine, hold
			lt.mu.Unlock()
			break
		}
		l.joiners++
		lt.mu.Unlock()
		select {
		case <-running:
		case <-ctx.Done():
			lt.mu.Lock()
			l.joiners--
			lt.mu.Unlock()
			return ctx.Err()
		}
		lt.mu.Lock()
		l.joiners--
		joined, covered := l.grantErr, l.covers(hold, s.clock.Now())
		lt.mu.Unlock()
		if joined != nil || covered || asked >= hold {
			return joined
		}
	}
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("budget: a lease grant panicked", "project", project, "budget", k.budget, "panic", fmt.Sprint(p))
			err = errGrantPanic
		}
		lt.mu.Lock()
		l.granting, l.grantErr = nil, err
		lt.mu.Unlock()
		close(mine)
	}()

	now := s.clock.Now()
	var drawn, pending, limit float64
	var inFlight, live int
	var spec core.BudgetSpec
	func() {
		lt.mu.Lock()
		defer lt.mu.Unlock()
		_, pending = s.exp.amount(project, k, now)
		drawn, inFlight, limit, spec, live = l.drawn, l.inFlight, l.limit, l.spec, lt.live
	}()

	v, err := s.viewOf(project, k.budget, spec.Defaults(), k.hash, k.bucket, now)
	if err != nil {
		return err
	}
	g, err := s.store.Lease(ctx, core.LeaseRequest{Project: project, Budget: k.budget, DefHash: k.hash, Bucket: k.bucket,
		WindowStart: k.window, Node: s.node, Limit: limit, Want: hold + slice(limit-v.Counted, hold, limit, live),
		Pending: pending, InFlight: inFlight})
	if err != nil {
		return err
	}
	lt.mu.Lock()
	defer lt.mu.Unlock()
	l.unused = max(0, g.Amount-(l.drawn-drawn))
	l.spent, l.others = g.Spent, g.Others
	// The store answers min(want, room), at least 0, with room computed as here: a grant that reached the
	// room took all the bucket had for this process, so another grant now would add nothing.
	l.cut = g.Amount >= limit-g.Spent-g.Others-pending
	// The database's clock sets expires_at; the earlier of it and this clock's 30 seconds keeps a lease
	// from outliving its row when the two clocks differ.
	l.expires = now.Add(leaseLife)
	if g.ExpiresAt.Before(l.expires) {
		l.expires = g.ExpiresAt
	}
	return nil
}

// granted is what the lease's last grant found taken in the bucket: its counted spend and the other
// processes' leases.
func (t *leaseTable) granted(l *lease) float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return l.spent + l.others
}

// grantFailed logs a failed grant at Warn, once a minute per budget, with its error class only.
func (a *admitter) grantFailed(project, budget string, err error, now time.Time) {
	if a.s.logs.ok("lease "+project+" "+budget, now) {
		a.s.log.Warn("budget "+budget+": lease grant failed: "+errClass(err), "project", project)
	}
}

// errClass names what kind of error a grant hit, for a log line: never its text, which may hold a bucket.
func errClass(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, errUnreadable):
		return "state is unavailable"
	case errors.Is(err, errGrantPanic):
		return "panic"
	case errors.Is(err, core.ErrConflict):
		return "too many buckets"
	}
	return "store error"
}

// round is one run of the budget.leases job: it reads how many processes are live, counts each budget
// window's buckets, renews every lease drawn from in the last 30 seconds or with tries not yet counted
// (in flight, or settled and waiting for their row), and forgets the other leases not drawn from in 60
// seconds, or never drawn from once their grant has expired, and the call ids that waited more than 2
// minutes ago. A renewal asks for no hold, so it sets the lease to one slice of what is left: leases
// shrink as a budget runs out. It answers the first renewal's error.
func (a *admitter) round(ctx context.Context) error {
	s, lt := a.s, a.leases
	live := 1
	if nodes, err := s.store.LiveNodes(ctx); err == nil {
		live = max(1, len(nodes))
	}
	now := s.clock.Now()
	counts := map[budgetWindow]int{}
	for _, p := range s.projects() {
		for _, v := range s.views(p, now) {
			counts[budgetWindow{p, v.Budget, v.DefHash, v.WindowStart}]++
		}
	}
	type renewal struct {
		lk leaseKey
		l  *lease
	}
	var renew []renewal
	lt.mu.Lock()
	lt.live, lt.buckets = live, counts
	for lk, l := range lt.m {
		idle := now.Sub(l.used)
		_, pending := s.exp.amount(lk.project, lk.key, now)
		switch {
		case l.inFlight > 0 || pending > 0 || (!l.used.IsZero() && idle < renewWithin):
			renew = append(renew, renewal{lk, l})
		case l.granting != nil:
		case l.used.IsZero() && !now.Before(l.expires), !l.used.IsZero() && idle >= forgetAfter:
			delete(lt.m, lk) // its row expires on its own
		}
	}
	for id, at := range lt.waited {
		if now.Sub(at) >= waitedFor {
			delete(lt.waited, id)
		}
	}
	lt.mu.Unlock()

	slices.SortFunc(renew, func(x, y renewal) int { return compareLeaseKeys(x.lk, y.lk) })
	var first error
	for _, r := range renew {
		gctx, cancel := context.WithTimeout(ctx, a.renew)
		err := a.grant(gctx, r.lk.project, r.lk.key, r.l, 0)
		cancel()
		if err != nil {
			a.grantFailed(r.lk.project, r.lk.key.budget, err, now)
			if first == nil {
				first = fmt.Errorf("renew the lease of budget %s: %s", r.lk.key.budget, errClass(err))
			}
		}
	}
	return first
}

// compareLeaseKeys orders leases by project, budget, def hash, window and bucket.
func compareLeaseKeys(x, y leaseKey) int {
	return cmp.Or(strings.Compare(x.project, y.project), strings.Compare(x.key.budget, y.key.budget),
		strings.Compare(x.key.hash, y.key.hash), x.key.window.Compare(y.key.window), strings.Compare(x.key.bucket, y.key.bucket))
}

// hasBucket reports whether bucket k exists for its budget: the last refresh read it, this process
// counted a row into it since, or this process holds a lease on it.
func (a *admitter) hasBucket(project string, k bucketKey, now time.Time) bool {
	s, lt := a.s, a.leases
	lt.mu.Lock()
	l := lt.m[leaseKey{project, k}]
	leased := l != nil && !l.expires.IsZero()
	lt.mu.Unlock()
	if leased {
		return true
	}
	s.cache.mu.RLock()
	b, ok := s.cache.projects[project].budget(k.budget)
	_, counted := b.buckets[k.bucket]
	s.cache.mu.RUnlock()
	if ok && counted && b.hash == k.hash && b.window.Equal(k.window) {
		return true
	}
	own, _ := s.exp.amount(project, k, now)
	return own > 0
}

// pastCap reports whether k is a bucket its budget has not counted yet while the budget already has
// core.MaxBudgetBuckets buckets in the window, by the leases job's last count.
func (a *admitter) pastCap(project string, k bucketKey, now time.Time) bool {
	lt := a.leases
	lt.mu.Lock()
	n := lt.buckets[budgetWindow{project, k.budget, k.hash, k.window}]
	lt.mu.Unlock()
	return n >= core.MaxBudgetBuckets && !a.hasBucket(project, k, now)
}
