// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// The no-op notifier has no channels: each one answers not found, by name.
func TestNotifierHasNoChannels(t *testing.T) {
	var n core.Notifier = simple.Notifier{}
	err := n.Notify(context.Background(), "demo", "ops-alerts", core.Notification{
		Kind: "test", Title: "a test", Text: "nothing happened", Severity: "info", At: time.Now()})
	if !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("Notify = %v, want an error wrapping core.ErrNotFound", err)
	}
	if !strings.Contains(err.Error(), "channel ops-alerts does not exist") {
		t.Fatalf("Notify = %q, want it to name the channel", err)
	}
}

// heard counts the calls an observer hears.
type heard struct{ ids []string }

func (h *heard) CallEnded(e core.CallEnd) { h.ids = append(h.ids, e.CallID) }

// Observers tells each observer once about each call, and an empty list hears nothing.
func TestObserversEachHearACall(t *testing.T) {
	a, b := &heard{}, &heard{}
	simple.Observers{a, b}.CallEnded(core.CallEnd{CallID: "call-1"})
	for i, h := range []*heard{a, b} {
		if len(h.ids) != 1 || h.ids[0] != "call-1" {
			t.Fatalf("observer %d heard %v, want [call-1]", i+1, h.ids)
		}
	}
	simple.Observers{}.CallEnded(core.CallEnd{CallID: "call-2"})
}
