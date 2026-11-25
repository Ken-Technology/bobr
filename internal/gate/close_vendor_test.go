// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestCloseVendor: closing a vendor circuit lets the vendor's next try through at once, on that credential
// and project only.
func TestCloseVendor(t *testing.T) {
	g := newGate(newClock())
	op, tenant, other := target("fake-a"), target("fake-a"), target("fake-a")
	tenant.Route.Credential = "k1"
	other.Project = "other"
	for _, tg := range []core.Target{op, tenant, other} {
		if r := try(t, g, tg, fail(core.ErrBilling)); r != nil {
			t.Fatal(r)
		}
	}
	g.CloseVendor("demo", "fake-a", "")
	if r := try(t, g, op, nil); r != nil {
		t.Fatalf("after CloseVendor, the operator's key was refused: %v", r)
	}
	for _, tg := range []core.Target{tenant, other} {
		if r := try(t, g, tg, nil); r == nil || r.Kind != core.ErrCircuitOpen {
			t.Errorf("%s on key %q: %v, want its vendor circuit still open", tg.Project, tg.Route.Credential, r)
		}
	}
	g.CloseVendor("demo", "fake-b", "") // nothing open: nothing changes
}
