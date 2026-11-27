// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// getCall calls GetCall through the interface, as the executor's parts call the store.
//
//go:noinline
func getCall(st core.Store) { _, _ = st.GetCall(context.Background(), "demo", core.NewID()) }

// TestPanicError: only a call of a store method the client store does not have fails a client run as
// server-only; any other panic is the executor's own.
func TestPanicError(t *testing.T) {
	recovered := func(f func()) (err error) {
		defer func() {
			if v := recover(); v != nil {
				err = panicError(v)
			}
		}()
		f()
		return nil
	}
	if err := recovered(func() { getCall(&clientStore{}) }); !errors.Is(err, errServerOnly) {
		t.Errorf("a server-only store method: %v, want %v", err, errServerOnly)
	}
	var none []int
	if err := recovered(func() { none[len(none)]++ }); err == nil || errors.Is(err, errServerOnly) {
		t.Errorf("an index out of range: %v, want the executor's own panic", err)
	}
	var run *core.EvalRun
	if err := recovered(func() { run.ID = "x" }); err == nil || errors.Is(err, errServerOnly) {
		t.Errorf("a nil run: %v, want the executor's own panic", err)
	}
}

// TestFirstRunes: a client's stop reason is cut at its 500th rune in place, with no copy of the whole
// reason, which may be as long as the request body.
func TestFirstRunes(t *testing.T) {
	for _, c := range []struct {
		s    string
		n    int
		want string
	}{
		{"", 3, ""},
		{"abc", 3, "abc"},
		{"abcd", 3, "abc"},
		{"héllo", 2, "hé"},
		{"日本語です", 4, "日本語で"},
		{"abc", 0, ""},
	} {
		if got := firstRunes(c.s, c.n); got != c.want {
			t.Errorf("firstRunes(%q, %d) = %q, want %q", c.s, c.n, got, c.want)
		}
	}
	long := strings.Repeat("é", 1<<20)
	if got := firstRunes(long, maxStopReason); got != strings.Repeat("é", maxStopReason) {
		t.Fatalf("a long reason cut to %d bytes, want %d runes", len(got), maxStopReason)
	}
	if allocs := testing.AllocsPerRun(10, func() { _ = firstRunes(long, maxStopReason) }); allocs != 0 {
		t.Fatalf("cutting a 1 Mi rune reason allocated %v times, want none", allocs)
	}
}
