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
// ends. Call it before the server starts. A test that calls it must not run in parallel.
func SetSweepTimes(t testing.TB, every, budget, wait time.Duration) {
	t.Helper()
	pe, pb, pw := sweepEvery, sweepBudget, sweepDeleteWait
	sweepEvery, sweepBudget, sweepDeleteWait = every, budget, wait
	t.Cleanup(func() { sweepEvery, sweepBudget, sweepDeleteWait = pe, pb, pw })
}

// envOf is the Env of the server whose batch parts p are.
func envOf(p api.BatchParts) *Env { return p.Jobs.(*jobs).e }

// NodeOf is the node name of the server whose batch parts p are.
func NodeOf(p api.BatchParts) string { return envOf(p).Node }

// SecondProcess is the batch.scheduler job of another process over the same database: the server's Env (its
// store, box, adapters and steps) under a node name of its own.
func SecondProcess(p api.BatchParts) api.Job {
	e := envOf(p)
	other := &Env{Deps: e.Deps, Box: e.Box, Steps: e.Steps, Node: nodeName(), adapters: e.adapters}
	other.api.Store(e.API())
	return (&Batch{env: other}).Job()
}
