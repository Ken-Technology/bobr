// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The package's registries, for the tests in package batch_test, which import the server and so cannot be
// in package batch.
var (
	RegisterPart    = registerPart
	RegisterAdapter = registerAdapter
)

// EmptyRegistries empties the part, adapter and step registries until the test ends, then puts back what the
// package's init() funcs registered. A test that calls it must not run in parallel.
func EmptyRegistries(t testing.TB) {
	t.Helper()
	parts, adapters, steps := partBuilders, adapterBuilders, stepFuncs
	partBuilders, adapterBuilders, stepFuncs = nil, map[string]func(*http.Client) core.BatchAdapter{}, nil
	t.Cleanup(func() { partBuilders, adapterBuilders, stepFuncs = parts, adapters, steps })
}

// SwapAdapter replaces the builder registered for api (or adds one when none is) with one answering a, until
// restore runs: a server built after it uses a. A test that calls it must not run in parallel.
func SwapAdapter(api string, a core.BatchAdapter) (restore func()) {
	prev, had := adapterBuilders[api]
	adapterBuilders[api] = func(*http.Client) core.BatchAdapter { return a }
	return func() {
		if had {
			adapterBuilders[api] = prev
		} else {
			delete(adapterBuilders, api)
		}
	}
}

// SetStep registers a step func until the test ends: a server built after it has the step. A test that calls it
// must not run in parallel.
func SetStep(t testing.TB, set func(s *Steps, d Deps)) {
	t.Helper()
	prev := stepFuncs
	stepFuncs = append(slices.Clip(stepFuncs), set)
	t.Cleanup(func() { stepFuncs = prev })
}

// SetSweepTimes sets the retention pass's interval, its budget and the wait of one vendor delete until the test
// ends. Call it before the server starts, or between two rounds a test runs itself while the server runs no
// batch.scheduler job (newSweepServer). A test that calls it must not run in parallel.
func SetSweepTimes(t testing.TB, every, budget, wait time.Duration) {
	t.Helper()
	pe, pb, pw := sweepEvery, sweepBudget, sweepDeleteWait
	sweepEvery, sweepBudget, sweepDeleteWait = every, budget, wait
	t.Cleanup(func() { sweepEvery, sweepBudget, sweepDeleteWait = pe, pb, pw })
}

// AdapterOf is the batch adapter of api ("openai", "anthropic") that New built for b.
func AdapterOf(b *Batch, api string) core.BatchAdapter { return b.env.Adapter(api) }

// envOf is the Env of the server whose batch parts p are.
func envOf(p api.BatchParts) *Env { return p.Jobs.(*jobs).e }

// FilesOver is the Files part of the server whose batch parts p are, reading and starting jobs through j instead
// of p.Jobs: a test wraps the jobs part to order two requests.
func FilesOver(p api.BatchParts, j core.Jobs) core.BatchFiles {
	return &files{e: p.Files.(*files).e, parts: &api.BatchParts{Jobs: j}}
}

// NodeOf is the node name of the server whose batch parts p are.
func NodeOf(p api.BatchParts) string { return envOf(p).Node }

// SecondProcess is the batch.scheduler job of another process over the same database: the server's Env (its
// store, box, adapters and steps) under a node name of its own.
func SecondProcess(p api.BatchParts) api.Job { return SecondProcessAs(p, nodeName()) }

// SecondProcessAs is SecondProcess under the node name node.
func SecondProcessAs(p api.BatchParts, node string) api.Job {
	e := envOf(p)
	other := &Env{Deps: e.Deps, Box: e.Box, Steps: e.Steps, Node: node, adapters: e.adapters}
	other.api.Store(e.API())
	return (&Batch{env: other}).Job()
}

// NoExecutor is the default Executor step, which fails each row of a sync or flex chunk; a test that checks the
// round without running calls sets it back with SetStep.
var NoExecutor Executor = noExecutor{}

// NewExecutor is the sync and flex executor with workers slots in the process.
func NewExecutor(workers int) Executor { return newExecutor(workers) }

// ExecutorOf is the Executor step of the server whose batch parts p are.
func ExecutorOf(p api.BatchParts) Executor { return envOf(p).Steps.Executor }

// ExecHeld reports whether the server's executor holds route entry (vendor/vendor_model@lane) at now: a spell a
// busy or limited answer started is still on.
func ExecHeld(p api.BatchParts, entry string, now time.Time) bool {
	x := envOf(p).Steps.Executor.(*executor)
	x.mu.Lock()
	defer x.mu.Unlock()
	b := x.busy[entry]
	return b != nil && now.Before(b.until)
}

// ExecHoldTenant gives tenant a spell at route entry (vendor/vendor_model@lane) in the server's executor, as a refusal
// by the tenant's own full rate limit at entry would: its rows start there from until on, one every every.
func ExecHoldTenant(p api.BatchParts, entry, tenant string, until time.Time, every time.Duration) {
	x := envOf(p).Steps.Executor.(*executor)
	x.mu.Lock()
	defer x.mu.Unlock()
	x.tenants[tenantKey(entry, tenant)] = &tenantSpell{until: until, every: every}
}

// ExecHeldTouch is how often the executor stamps the rows a tenant's spell holds in a chunk.
const ExecHeldTouch = heldTouch

// ExecCap is the cap the server's executor puts now on route entry (vendor/vendor_model@lane) with limit.
func ExecCap(p api.BatchParts, entry string, limit int, now time.Time) int {
	x := envOf(p).Steps.Executor.(*executor)
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.capOf(entry, limit, now)
}
