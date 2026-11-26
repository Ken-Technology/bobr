// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import "testing"

// SwapReuser makes r the reuser until the test ends. Call it before the test starts a server; a test
// that uses it does not call t.Parallel, since the reuser is one variable.
func SwapReuser(t testing.TB, r Reuser) {
	t.Helper()
	old := reuser
	reuser = r
	t.Cleanup(func() { reuser = old })
}
