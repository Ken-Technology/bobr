// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// onKey returns tg running on the tenant key id; "" is the operator's key.
func onKey(tg core.Target, id string) core.Target {
	tg.Route.Credential = id
	return tg
}

// TestCircuitPerCredential: a tenant's dead key opens the circuit for that key only. The operator's key and
// another tenant's key keep working on the same project, model and vendor.
func TestCircuitPerCredential(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")

	// auth opens the circuit for the key at once.
	if r := try(t, g, onKey(a, "tk_1"), fail(core.ErrAuth)); r != nil {
		t.Fatalf("the first try on tk_1 was refused: %v", r)
	}
	r := try(t, g, onKey(a, "tk_1"), nil)
	if r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("tk_1 after auth: %+v, want circuit_open", r)
	}
	if !strings.Contains(r.Message, "fake-a") || !strings.Contains(r.Message, "on tenant key tk_1") {
		t.Fatalf("the refusal does not name the vendor and the key: %q", r.Message)
	}
	for _, id := range []string{"", "tk_2"} {
		if r := try(t, g, onKey(a, id), nil); r != nil {
			t.Fatalf("credential %q was refused after tk_1's auth failure: %v", id, r)
		}
	}

	// The route circuit too: five counted failures on tk_1 open it for tk_1 only.
	b := target("fake-b")
	open(t, g, onKey(b, "tk_1"))
	if r := try(t, g, onKey(b, "tk_1"), nil); r == nil || r.Kind != core.ErrCircuitOpen || r.RetryAfter != 30*time.Second {
		t.Fatalf("tk_1 on fake-b after five failures: %+v, want circuit_open with 30s", r)
	} else if !strings.Contains(r.Message, "on tenant key tk_1") {
		t.Fatalf("the route refusal does not name the key: %q", r.Message)
	}
	for _, id := range []string{"", "tk_2"} {
		if r := try(t, g, onKey(b, id), nil); r != nil {
			t.Fatalf("credential %q on fake-b was refused: %v", id, r)
		}
	}
}

// TestAccountCircuitPerCredential: a billing failure on a tenant key skips every model of the vendor for that
// key, and for no one else.
func TestAccountCircuitPerCredential(t *testing.T) {
	c := newClock()
	g := newGate(c)
	small, big := target("fake-a"), target("fake-a")
	big.Model = "big-1"

	if r := try(t, g, onKey(small, "tk_1"), fail(core.ErrBilling)); r != nil {
		t.Fatalf("the billing try was refused: %v", r)
	}
	r := try(t, g, onKey(big, "tk_1"), nil)
	if r == nil || r.Kind != core.ErrCircuitOpen || r.RetryAfter != 5*time.Minute {
		t.Fatalf("tk_1 on another model of the vendor: %+v, want circuit_open with 5m", r)
	}
	if want := "bobr: circuit open for every model of fake-a on tenant key tk_1"; r.Message != want {
		t.Fatalf("message = %q, want %q", r.Message, want)
	}
	for _, tg := range []core.Target{small, big, onKey(small, "tk_2"), onKey(big, "tk_2")} {
		if r := try(t, g, tg, nil); r != nil {
			t.Fatalf("%s with credential %q was refused: %v", tg.Model, tg.Route.Credential, r)
		}
	}
	c.Add(5 * time.Minute)
	if r := try(t, g, onKey(big, "tk_1"), nil); r != nil {
		t.Fatalf("tk_1 after the cool-down: %v", r)
	}
}

// TestLimitsPerCredential: a route's concurrency, rpm and tpm are counted per key.
func TestLimitsPerCredential(t *testing.T) {
	c := newClock()
	g := newGate(c)
	tg := limited(target("fake-a"), core.Limits{Concurrency: 1})

	done := allow(t, g, onKey(tg, "tk_1"))
	if _, r := g.Allow(onKey(tg, "tk_1")); r == nil || r.Kind != core.ErrLimited {
		t.Fatalf("a second try on tk_1: %+v, want limited", r)
	}
	opDone := allow(t, g, tg) // the operator's key has its own slot
	tk2Done := allow(t, g, onKey(tg, "tk_2"))
	done(core.Usage{}, nil)
	opDone(core.Usage{}, nil)
	tk2Done(core.Usage{}, nil)

	rpm := limited(target("fake-b"), core.Limits{RPM: 1})
	allow(t, g, onKey(rpm, "tk_1"))(core.Usage{}, nil)
	if _, r := g.Allow(onKey(rpm, "tk_1")); r == nil || r.Kind != core.ErrLimited {
		t.Fatalf("a second request a minute on tk_1: %+v, want limited", r)
	}
	allow(t, g, rpm)(core.Usage{}, nil)
}
