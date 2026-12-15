// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestRulesAreTheDefaultsNewFills(t *testing.T) {
	got := New(nil, nil, Options{}).Rules()
	want := core.BreakerRules{Failures: 5, CoolDown: 30 * time.Second, VendorCoolDown: 5 * time.Minute, MaxOpen: time.Hour, SlowTimeout: 5 * time.Second}
	if got != want {
		t.Fatalf("Rules() = %+v, want %+v", got, want)
	}
	if got := New(nil, nil, Options{Threshold: 3, CoolDown: time.Second}).Rules(); got.Failures != 3 || got.CoolDown != time.Second {
		t.Fatalf("set options: %+v", got)
	}
}
