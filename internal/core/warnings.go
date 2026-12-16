// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

type warningsKey struct{}

// CollectWarnings marks ctx as a write whose answer can carry warnings: a check that lets the write through but
// has something to say appends a CheckResult with Advisory set to *dst. A write runs in one request, so *dst is
// never written from two goroutines at once.
func CollectWarnings(ctx context.Context, dst *[]CheckResult) context.Context {
	return context.WithValue(ctx, warningsKey{}, dst)
}

// WarningsOf is the collector ctx carries; nil when it carries none.
func WarningsOf(ctx context.Context) *[]CheckResult {
	dst, _ := ctx.Value(warningsKey{}).(*[]CheckResult)
	return dst
}

// AddWarnings appends ws to the collector ctx carries; it does nothing when ctx carries none.
func AddWarnings(ctx context.Context, ws ...CheckResult) {
	if dst := WarningsOf(ctx); dst != nil && len(ws) > 0 {
		*dst = append(*dst, ws...)
	}
}
