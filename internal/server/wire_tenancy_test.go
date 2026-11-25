// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/tenancy"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestWireTenancy: the built parts carry the tenancy resolver wrapper, the tenant key box and the verifier stub.
// The adapters wrapper (media timeout defaults) and the budgets wrapper sit outside the tenancy one, so the test
// unwraps every outer wrapper first; a workstream that adds another gives it an Unwrap method.
func TestWireTenancy(t *testing.T) {
	st := testdb.Store(t)
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, st, slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	resolver := p.Resolver
	for { // budgets: the budget resolver step; adapters: media timeout defaults
		u, ok := resolver.(interface{ Unwrap() core.Resolver })
		if !ok {
			break
		}
		resolver = u.Unwrap()
	}
	if _, ok := resolver.(*tenancy.Resolver); !ok {
		t.Errorf("Parts.Resolver is %T, want *tenancy.Resolver", resolver)
	}
	if p.TenantKeyBox == nil {
		t.Error("Parts.TenantKeyBox is nil")
	}
	if _, ok := p.KeyVerifier.(tenancy.HTTPVerifier); !ok {
		t.Errorf("Parts.KeyVerifier is %T, want tenancy.HTTPVerifier", p.KeyVerifier)
	}

	// Every box takes the same master key, so a key secretbox.New refuses ends the build.
	if _, err := Wire(config.Config{MasterKey: make([]byte, 31)}, st, slog.New(slog.DiscardHandler), "test"); err == nil {
		t.Error("Wire with a 31-byte master key built, want an error")
	}
}
