// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"slices"
	"testing"
)

// RegisterForTest adds f as Register does, and takes it out again when t ends, so the tests after t never see
// it. A test that calls it must not run in parallel: the families are one list for the whole package.
func RegisterForTest(t testing.TB, f Family) {
	t.Helper()
	Register(f)
	t.Cleanup(func() {
		registered = slices.DeleteFunc(registered, func(g *Family) bool { return g.Name == f.Name })
	})
}
