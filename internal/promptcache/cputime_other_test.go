// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package promptcache

import (
	"testing"
	"time"
)

// cpuTime is the wall-clock time f takes: only Linux has a per-thread CPU clock in the syscall package.
func cpuTime(_ testing.TB, f func()) time.Duration {
	start := time.Now()
	f()
	return time.Since(start)
}
