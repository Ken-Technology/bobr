// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The package's registries, for the tests in package batch_test, which import the server and so cannot be
// in package batch.
var (
	RegisterPart    = registerPart
	RegisterAdapter = registerAdapter
)

// EmptyRegistries empties the part and adapter registries until the test ends, then puts back what the
// package's init() funcs registered. A test that calls it must not run in parallel.
func EmptyRegistries(t testing.TB) {
	t.Helper()
	parts, adapters := partBuilders, adapterBuilders
	partBuilders, adapterBuilders = nil, map[string]func(*http.Client) core.BatchAdapter{}
	t.Cleanup(func() { partBuilders, adapterBuilders = parts, adapters })
}
