// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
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
