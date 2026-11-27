// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"fmt"
	"strings"
	"testing"
)

// endingTB is a testing.TB whose failure, logs and cleanups the test holds. The rest is the real test's.
type endingTB struct {
	testing.TB
	failed   bool
	logs     []string
	cleanups []func()
}

func (e *endingTB) Failed() bool { return e.failed }
func (e *endingTB) Logf(format string, args ...any) {
	e.logs = append(e.logs, fmt.Sprintf(format, args...))
}
func (e *endingTB) Cleanup(f func()) { e.cleanups = append(e.cleanups, f) }

// end runs the cleanups, last added first, as a test's end does.
func (e *endingTB) end() {
	for i := len(e.cleanups) - 1; i >= 0; i-- {
		e.cleanups[i]()
	}
}

// A kept log prints its last LogTail lines when the test failed, and nothing when it passed.
func TestKeptLogPrintsItsTailOnFailure(t *testing.T) {
	t.Setenv("BOBR_TEST_LOG", "")
	for _, failed := range []bool{false, true} {
		e := &endingTB{TB: t, failed: failed}
		log := testLog(e, true)
		for i := range LogTail + 50 {
			log.Info("line", "n", i)
		}
		e.end()
		if !failed {
			if len(e.logs) != 0 {
				t.Fatalf("a passing test printed %q", e.logs)
			}
			continue
		}
		if len(e.logs) != 1 {
			t.Fatalf("a failed test printed %d times, want once: %q", len(e.logs), e.logs)
		}
		lines := strings.Split(e.logs[0], "\n")
		if len(lines) != LogTail+1 || lines[0] != "bobr's log, lines 51 to 250:" ||
			!strings.Contains(lines[1], `"msg":"line","n":50}`) || !strings.Contains(lines[LogTail], `"msg":"line","n":249}`) {
			t.Fatalf("printed %d lines: %q ... %q", len(lines), lines[:2], lines[len(lines)-1])
		}
	}

	// A log not kept goes nowhere, and prints nothing.
	e := &endingTB{TB: t, failed: true}
	testLog(e, false).Info("line")
	e.end()
	if len(e.logs) != 0 || len(e.cleanups) != 0 {
		t.Fatalf("a log not kept printed %q", e.logs)
	}
}
