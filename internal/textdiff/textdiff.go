// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package textdiff writes unified diffs. It wraps github.com/aymanbagabas/go-udiff (BSD-3-Clause), the
// diff gopls uses.
package textdiff

import udiff "github.com/aymanbagabas/go-udiff"

// contextLines is how many unchanged lines a hunk shows around each change.
const contextLines = 3

// Unified returns a unified diff of a and b with 3 lines of context, labelled fromName and toName; ""
// when a equals b.
func Unified(fromName, toName, a, b string) string {
	if a == b {
		return ""
	}
	// ToUnified, not udiff.Unified: the latter ends the process on an internal error.
	out, err := udiff.ToUnified(fromName, toName, a, udiff.Lines(a, b), contextLines)
	if err != nil {
		return ""
	}
	return out
}
