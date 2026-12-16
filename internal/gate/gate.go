// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package gate decides whether a route vendor may be tried now: a circuit breaker and the route's limits,
// kept per project, model and vendor, and a circuit per project and vendor, in this process's memory. Each is
// also kept per credential: a tenant key's own (Route.Credential) apart from the operator's key (""), so one
// tenant's dead key never blocks the vendor for the operator or another tenant. A tenant key's entries go once no
// try has used them for two hours, so a revoked or rotated key's id does not stay for the life of the process.
//
// Two server processes each keep their own state, so a deployment with two copies sets each limit at half.
package gate

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Options tunes a gate. A zero field takes its default.
type Options struct {
	Threshold      int           // straight counted failures that open a circuit; 0 means 5
	CoolDown       time.Duration // how long an open circuit refuses before it lets one trial through; 0 means 30 seconds
	VendorCoolDown time.Duration // how long a billing or auth failure skips every model of its vendor; 0 means 5 minutes
}

// maxOpen is the longest any circuit stays open, whatever Retry-After said.
const maxOpen = time.Hour

// idleDrop is how long a tenant key's entries sit unused before the gate drops them. By then any circuit they
// opened has closed (maxOpen) and their buckets are full again (at most an hour of tpm debt), so the next try finds
// them as new; only a count of straight failures under the threshold, or a trial not yet taken, is forgotten.
const idleDrop = 2 * maxOpen

// slowTimeout is how long a try must have run for its timeout to count, unless the route vendor's
// timeout_ms, or its first_token_ms for a stream that bound cut before any output, is shorter: a shorter try that
// timed out met the caller's own deadline.
const slowTimeout = 5 * time.Second

// Gate implements core.Gate.
type Gate struct {
	clock core.Clock
	log   *slog.Logger
	o     Options

	mu      sync.Mutex
	states  map[key]*state
	vendors map[vendorKey]*circuit
	swept   time.Time // the last sweep
}

var _ core.Gate = (*Gate)(nil)

type key struct{ project, model, vendor, credential string }

type vendorKey struct{ project, vendor, credential string }

// circuit is one circuit breaker.
type circuit struct {
	failures  int       // straight counted failures in this generation
	openUntil time.Time // zero while the circuit is closed
	trial     bool      // the one trial after a cool-down is in flight
	gen       int       // bumped each time the circuit opens
	used      time.Time // the last Allow or done that touched it
}

// state is what the gate keeps for one project, model and vendor.
type state struct {
	circuit
	inFlight int // allowed tries not yet done
	rpm, tpm bucket
}

// bucket is a token bucket that refills perMinute tokens a minute, evenly, up to perMinute.
type bucket struct {
	tokens float64
	at     time.Time // when tokens was last brought up to date
	set    bool      // false until first use: a new bucket starts full
}

// New returns a gate that reads the time from clock and logs circuit changes to log.
func New(clock core.Clock, log *slog.Logger, o Options) *Gate {
	if o.Threshold <= 0 {
		o.Threshold = 5
	}
	if o.CoolDown <= 0 {
		o.CoolDown = 30 * time.Second
	}
	if o.VendorCoolDown <= 0 {
		o.VendorCoolDown = 5 * time.Minute
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Gate{clock: clock, log: log, o: o, states: map[key]*state{}, vendors: map[vendorKey]*circuit{}}
}

// Rules are the thresholds g runs with: its options after New filled their defaults, and the package's limits.
func (g *Gate) Rules() core.BreakerRules {
	return core.BreakerRules{Failures: g.o.Threshold, CoolDown: g.o.CoolDown, VendorCoolDown: g.o.VendorCoolDown,
		MaxOpen: maxOpen, SlowTimeout: slowTimeout}
}

// Counts reports whether a failure of kind k counts toward opening a circuit:
// rate_limit, server_error, timeout, empty_output, bad_output, auth, billing and unavailable do.
// A timeout counts only after 5 s, or after the route's timeout_ms when that is shorter, and an adapter's refusal
// made before anything was sent (VendorError.NotSent), a vendor's answer that it does not take a field the caller
// set (VendorError.Declined), a try the route's reserve_ms cut (VendorError.Reserve) or a stream its first_answer_ms
// cut while it streamed reasoning (VendorError.Thinking) never counts, whatever its kind.
func Counts(k core.ErrorKind) bool {
	switch k {
	case core.ErrRateLimit, core.ErrServer, core.ErrTimeout, core.ErrEmptyOutput, core.ErrBadOutput,
		core.ErrAuth, core.ErrBilling, core.ErrUnavailable:
		return true
	}
	return false
}

// Allow checks the vendor circuit, the route circuit, concurrency, rpm and tpm, in that order, and takes a
// trial slot, a concurrency slot and an rpm token only when every check passes. A try its rate limit at entry
// then refused (VendorError.EntryRate) sent nothing, and gives its rpm token back when it ends.
func (g *Gate) Allow(t core.Target) (done func(u core.Usage, err *core.VendorError), refused *core.VendorError) {
	_, done, refused = g.AllowScored(t)
	return done, refused
}

var _ core.ScoringGate = (*Gate)(nil)

// AllowScored is Allow, plus score, which settles the circuits before the try ends (core.ScoringGate).
func (g *Gate) AllowScored(t core.Target) (score func(err *core.VendorError), done func(u core.Usage, err *core.VendorError), refused *core.VendorError) {
	a, refused := g.allow(t)
	if refused != nil {
		return nil, nil, refused
	}
	var once sync.Once
	return func(err *core.VendorError) { g.score(a, err) }, func(u core.Usage, err *core.VendorError) {
		once.Do(func() { g.done(a, u, err) })
	}, nil
}

// allow is AllowScored's checks, under the gate's lock.
func (g *Gate) allow(t core.Target) (*admitted, *core.VendorError) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock.Now()
	lim := t.Route.Limits
	if now.Sub(g.swept) >= maxOpen {
		g.sweep(now)
	}

	vc := g.vendorCircuit(vendorKey{t.Project, t.Vendor, t.Route.Credential})
	vc.used = now
	if now.Before(vc.openUntil) {
		return nil, &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: vc.openUntil.Sub(now), Account: true,
			Message: "bobr: circuit open for every model of " + t.Vendor + onKey(t)}
	}

	k := key{t.Project, t.Model, t.Vendor, t.Route.Credential}
	st := g.states[k]
	if st == nil {
		st = &state{}
		g.states[k] = st
	}
	st.used = now
	isTrial := false
	if !st.openUntil.IsZero() {
		switch {
		case now.Before(st.openUntil):
			return nil, refusal(core.ErrCircuitOpen, st.openUntil.Sub(now), "circuit open", t)
		case st.trial:
			return nil, refusal(core.ErrCircuitOpen, time.Second, "circuit open", t)
		}
		isTrial = true
	}
	if lim.Concurrency > 0 && st.inFlight >= lim.Concurrency {
		return nil, refusal(core.ErrLimited, time.Second, "concurrency limit", t)
	}
	if lim.RPM > 0 {
		st.rpm.fill(now, lim.RPM)
		if st.rpm.tokens < 1 {
			return nil, refusal(core.ErrLimited, st.rpm.wait(lim.RPM), "rpm limit", t)
		}
	}
	if lim.TPM > 0 {
		st.tpm.fill(now, lim.TPM)
		if st.tpm.tokens < 1 {
			return nil, refusal(core.ErrLimited, st.tpm.wait(lim.TPM), "tpm limit", t)
		}
	}

	if isTrial {
		st.trial = true
	}
	st.inFlight++
	if lim.RPM > 0 {
		st.rpm.tokens--
	}
	return &admitted{t: t, st: st, lim: lim, start: now, gen: st.gen, isTrial: isTrial}, nil
}

// refusal is a refusal of kind k for t, with what refused it in the message.
func refusal(k core.ErrorKind, after time.Duration, what string, t core.Target) *core.VendorError {
	return &core.VendorError{Kind: k, RetryAfter: after, Message: "bobr: " + what + " for " + t.Vendor + " on " + t.Model + onKey(t)}
}

// onKey is " on tenant key <id>" for a target on a tenant's key, and "" on the operator's. A key id is not a secret.
func onKey(t core.Target) string {
	if id := t.Route.Credential; id != "" {
		return " on tenant key " + id
	}
	return ""
}

// logArgs is args, then the tenant key id for a target on a tenant's key.
func logArgs(t core.Target, args ...any) []any {
	if id := t.Route.Credential; id != "" {
		return append(args, "key_id", id)
	}
	return args
}

// admitted is what Allow hands to its done.
type admitted struct {
	t       core.Target
	st      *state
	lim     core.Limits // the limits as Allow read them
	start   time.Time
	gen     int // the route circuit's generation when Allow let the try through
	isTrial bool
	scored  bool // the circuits were settled, by score or done; under the gate's lock
}

// line is one log line about a circuit. The gate writes it after releasing its lock: a log handler that blocks
// (a full stderr pipe) must not hold up every call through the gateway.
type line struct {
	level slog.Level
	msg   string
	args  []any
}

// done ends one allowed try: it gives back the concurrency slot, charges the tokens, and updates the circuits
// unless score did already.
func (g *Gate) done(a *admitted, u core.Usage, err *core.VendorError) {
	g.logLines(g.settle(a, u, err))
}

// score settles a's circuits with err now, unless score or done did already.
func (g *Gate) score(a *admitted, err *core.VendorError) {
	g.mu.Lock()
	var lines []line
	if !a.scored {
		a.scored = true
		lines = g.circuits(a, g.clock.Now(), err)
	}
	g.mu.Unlock()
	g.logLines(lines)
}

func (g *Gate) logLines(lines []line) {
	for _, l := range lines {
		g.log.Log(context.Background(), l.level, l.msg, l.args...)
	}
}

// settle is done's work under the gate's lock. It returns the lines to log once the lock is released.
func (g *Gate) settle(a *admitted, u core.Usage, err *core.VendorError) []line {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock.Now()
	st := a.st

	st.inFlight--
	st.used = now
	if a.lim.RPM > 0 && err != nil && err.EntryRate {
		// Nothing went to the vendor, so the try spent none of its requests a minute.
		st.rpm.fill(now, a.lim.RPM)
		st.rpm.tokens = min(st.rpm.tokens+1, float64(a.lim.RPM))
	}
	if a.lim.TPM > 0 {
		st.tpm.fill(now, a.lim.TPM)
		st.tpm.tokens -= float64(u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens +
			u.ReasoningTokens + u.OutputTokens)
	}
	if a.scored {
		return nil // score settled the circuits: how the try ended counts toward none
	}
	a.scored = true
	return g.circuits(a, now, err)
}

// circuits updates the vendor circuit and the route circuit for a try that ended, or was scored, with err at
// now, under the gate's lock. It returns the lines to log once the lock is released.
func (g *Gate) circuits(a *admitted, now time.Time, err *core.VendorError) (lines []line) {
	t, st := a.t, a.st

	// The account failed: skip every model of the vendor, whatever the generation. Only the failure that
	// opens the circuit logs: others in flight together only push its end a little later.
	if err != nil && (err.Kind == core.ErrBilling || err.Kind == core.ErrAuth) {
		d := min(max(g.o.VendorCoolDown, err.RetryAfter), maxOpen)
		vc := g.vendorCircuit(vendorKey{t.Project, t.Vendor, t.Route.Credential}) // a sweep may have dropped it
		wasOpen := now.Before(vc.openUntil)
		if until := now.Add(d); until.After(vc.openUntil) {
			vc.openUntil, vc.used = until, now
			if !wasOpen {
				lines = append(lines, line{slog.LevelWarn, "vendor circuit open", logArgs(t, "project", t.Project, "vendor", t.Vendor,
					"kind", string(err.Kind), "cool_down", d.String())})
			}
		}
	}

	if a.gen != st.gen {
		return lines // the circuit opened while this try ran
	}
	switch {
	case err == nil:
		st.failures = 0
		if !st.openUntil.IsZero() {
			st.openUntil = time.Time{}
			lines = append(lines, line{slog.LevelInfo, "circuit closed", logArgs(t, "project", t.Project, "model", t.Model, "vendor", t.Vendor)})
		}
		st.trial = false
	case g.counts(err, now.Sub(a.start), t.Route):
		d := g.o.CoolDown
		trip := err.Kind == core.ErrRateLimit && err.RetryAfter > 0
		if trip {
			d = err.RetryAfter
		}
		if !a.isTrial && !trip {
			st.failures++
			if st.failures < g.o.Threshold {
				return lines
			}
		}
		d = st.open(now, d)
		lines = append(lines, line{slog.LevelWarn, "circuit open", logArgs(t, "project", t.Project, "model", t.Model, "vendor", t.Vendor,
			"kind", string(err.Kind), "cool_down", d.String())})
	default:
		st.trial = false // a neutral end: the next try is the trial
	}
	return lines
}

// vendorCircuit is the vendor circuit of k, made when there is none.
func (g *Gate) vendorCircuit(k vendorKey) *circuit {
	vc := g.vendors[k]
	if vc == nil {
		vc = &circuit{}
		g.vendors[k] = vc
	}
	return vc
}

// sweep drops each tenant key's route state with no try in flight, and each tenant key's vendor circuit, that no
// try has touched for idleDrop. A revoked or rotated key's id is never tried again. The operator's entries stay:
// the registry bounds them.
func (g *Gate) sweep(now time.Time) {
	g.swept = now
	for k, st := range g.states {
		if k.credential != "" && st.inFlight == 0 && now.Sub(st.used) >= idleDrop {
			delete(g.states, k)
		}
	}
	for k, vc := range g.vendors {
		if k.credential != "" && now.Sub(vc.used) >= idleDrop {
			delete(g.vendors, k)
		}
	}
}

// counts reports whether err counts toward opening a circuit, for a try that ran for ran on route vendor rv. An
// adapter's refusal made before anything was sent (NotSent) never counts: the caller's request chose it, and the
// vendor did nothing. Nor does a vendor's answer that it does not take a field the caller set (Declined): the
// caller's request chose that too. Nor does a try the route's reserve_ms cut (Reserve): the caller's deadline ended
// it, however long it ran. Nor does a stream its first_answer_ms cut while the vendor streamed reasoning (Thinking):
// the vendor is working. A timeout counts once the try ran for slowTimeout, or for the entry's own bound when that
// is shorter: its first_token_ms for a stream that bound cut before the vendor sent any output (FirstToken), else
// its timeout_ms. A first_answer_ms cut with no reasoning (FirstAnswer) counts as that plain timeout, never at its
// own bound: a vendor whose model reasons without streaming it sends nothing until its answer, so a cut there says
// the vendor is slow to answer, not down. first_token_ms, set lower, is what finds a vendor that sends nothing fast.
func (g *Gate) counts(err *core.VendorError, ran time.Duration, rv core.RouteVendor) bool {
	if err.NotSent || err.Declined != "" || err.Reserve || err.Thinking || !Counts(err.Kind) {
		return false
	}
	if err.Kind != core.ErrTimeout {
		return true
	}
	bound := rv.TimeoutMS
	if err.FirstToken {
		bound = rv.FirstTokenMS
	}
	// Compare in milliseconds: a huge bound times time.Millisecond would wrap to a tiny duration.
	if bound > 0 && int64(bound) < slowTimeout.Milliseconds() {
		return ran >= time.Duration(bound)*time.Millisecond
	}
	return ran >= slowTimeout
}

// open opens c at now for d, at most maxOpen, starts a new generation, and returns the time it opened for.
func (c *circuit) open(now time.Time, d time.Duration) time.Duration {
	d = min(d, maxOpen)
	c.openUntil = now.Add(d)
	c.gen++
	c.failures = 0
	c.trial = false
	return d
}

// fill brings b up to date at now for a limit of perMinute: a new bucket starts full,
// and a changed limit keeps the tokens the bucket holds, at most the new size.
//
// It keeps at most one hour of debt at the current limit, as a circuit opens for at most one hour: a vendor
// that reports absurd usage, or a limit lowered after a try ran up debt at the old one, must not block the
// route for years, nor overflow the wait Retry-After reads.
func (b *bucket) fill(now time.Time, perMinute int) {
	full := float64(perMinute)
	if !b.set {
		b.tokens, b.at, b.set = full, now, true
		return
	}
	if now.After(b.at) {
		b.tokens = min(full, b.tokens+now.Sub(b.at).Seconds()*full/60)
		b.at = now
	}
	b.tokens = min(max(b.tokens, -60*full), full) // the debt floor; and a lowered limit
}

// wait is how long until b holds one token at perMinute.
func (b *bucket) wait(perMinute int) time.Duration {
	if b.tokens >= 1 {
		return 0
	}
	// Multiply before dividing, so one token at 1 a minute is exactly 60 s and Retry-After reads 60, not 61.
	return time.Duration((1 - b.tokens) * 60 * float64(time.Second) / float64(perMinute))
}

// CloseVendor ends the vendor circuit of one project's vendor on one credential ("" for the operator's key)
// at once. Releasing a billing hold calls it: an admin says the account is paid, so the next call may try
// the vendor now instead of after VendorCoolDown. The route circuits stay as they are.
func (g *Gate) CloseVendor(project, vendor, credential string) {
	g.mu.Lock()
	vc := g.vendors[vendorKey{project, vendor, credential}]
	closed := vc != nil && !vc.openUntil.IsZero()
	if closed {
		vc.openUntil = time.Time{}
	}
	g.mu.Unlock()
	if !closed {
		return
	}
	t := core.Target{Project: project, Vendor: vendor, Route: core.RouteVendor{Credential: credential}}
	g.log.Info("vendor circuit closed", logArgs(t, "project", project, "vendor", vendor)...)
}

// Open lists project's open circuits on the operator's key: each route circuit from the moment it opens until a try
// closes it, with Trial once its cool-down is over, and each vendor circuit still in its wait, with no model. A tenant
// key's circuits are left out. Sorted by vendor, then model, so a vendor's own circuit comes first. Never nil.
func (g *Gate) Open(project string) []core.OpenCircuit {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock.Now()
	out := []core.OpenCircuit{}
	for k, st := range g.states {
		if k.project == project && k.credential == "" && !st.openUntil.IsZero() {
			out = append(out, core.OpenCircuit{Model: k.model, Vendor: k.vendor, Until: st.openUntil, Trial: !now.Before(st.openUntil)})
		}
	}
	for k, vc := range g.vendors {
		if k.project == project && k.credential == "" && now.Before(vc.openUntil) {
			out = append(out, core.OpenCircuit{Vendor: k.vendor, Until: vc.openUntil})
		}
	}
	slices.SortFunc(out, func(a, b core.OpenCircuit) int {
		return cmp.Or(cmp.Compare(a.Vendor, b.Vendor), cmp.Compare(a.Model, b.Model))
	})
	return out
}
