// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Labels come only from people: a signed-in user of role change or above, or an admin key when the
// server has no sign-in provider.
func TestIsPerson(t *testing.T) {
	for _, c := range []struct {
		name   string
		p      core.Principal
		signIn bool
		want   bool
	}{
		{"a user with change", core.Principal{Name: "ana@example.com", Kind: "user", Role: core.RoleChange}, true, true},
		{"a user with admin", core.Principal{Name: "ana@example.com", Kind: "user", Role: core.RoleAdmin}, true, true},
		{"a user with read, which the route refuses anyway", core.Principal{Name: "ana@example.com", Kind: "user", Role: core.RoleRead}, true, false},
		{"an admin key without sign-in", core.Principal{Name: "admin", Kind: "key", Role: core.RoleAdmin}, false, true},
		{"an admin key with sign-in", core.Principal{Name: "admin", Kind: "key", Role: core.RoleAdmin}, true, false},
		{"a change key", core.Principal{Name: "agent", Kind: "key", Role: core.RoleChange}, false, false},
		{"a change key with sign-in", core.Principal{Name: "agent", Kind: "key", Role: core.RoleChange}, true, false},
		{"no principal", core.Principal{}, false, false},
	} {
		if got := isPerson(c.p, c.signIn); got != c.want {
			t.Errorf("%s: isPerson %v, want %v", c.name, got, c.want)
		}
	}
}
