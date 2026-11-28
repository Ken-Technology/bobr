// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"runtime"
	"syscall"
	"testing"
	"time"
)

// cpuTime runs f on one locked OS thread and answers the CPU time that thread spent in it: the time f ran, not
// the time it waited while a busy machine ran something else.
func cpuTime(t testing.TB, f func()) time.Duration {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	start := threadCPU(t)
	f()
	return threadCPU(t) - start
}

// threadCPU is the calling thread's CPU time, user and system.
func threadCPU(t testing.TB) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &ru); err != nil {
		t.Fatalf("getrusage: %v", err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
