// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base

// TokensFromBytes is bobr's estimate of the tokens in n bytes of text, for a vendor that reports none:
// one token per 4 bytes, rounded up, so a non-empty text counts at least 1 and an empty one 0.
func TokensFromBytes(n int) int64 {
	if n <= 0 {
		return 0
	}
	return int64((n + 3) / 4)
}
