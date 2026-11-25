// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "crypto/sha256"

// CaseSplit is a case's side: SplitHoldout when sha256(id), read as one big-endian integer, is 0 mod 5,
// else SplitDev. A case keeps its side for as long as it keeps its id.
func CaseSplit(id string) string {
	sum := sha256.Sum256([]byte(id))
	r := 0
	for _, b := range sum {
		r = (r*256 + int(b)) % 5
	}
	if r == 0 {
		return SplitHoldout
	}
	return SplitDev
}

// LabelSplit is a labelled example's side: SplitHoldout when sha256("bobr:label-split:v1" 0x00 source)
// is even (its last byte is even), else SplitDev. source is the case id or call id the output answered,
// so every example of one source lands on the same side.
func LabelSplit(source string) string {
	sum := sha256.Sum256([]byte("bobr:label-split:v1\x00" + source))
	if sum[len(sum)-1]%2 == 0 {
		return SplitHoldout
	}
	return SplitDev
}
