// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"strings"
	"testing"
	"time"
)

// TestClocks: the gate's clock keeps the monotonic reading (Go prints it as "m=..."), and the clock that
// stamps rows is in UTC.
func TestClocks(t *testing.T) {
	if s := (monoClock{}).Now().String(); !strings.Contains(s, "m=") {
		t.Fatalf("monoClock reads %s, with no monotonic reading", s)
	}
	if loc := (systemClock{}).Now().Location(); loc != time.UTC {
		t.Fatalf("systemClock is in %v, want UTC", loc)
	}
}
