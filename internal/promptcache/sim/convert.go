// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sim

import (
	"math/bits"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// FromPrefixCall is the Call of a recorded call: Start is its last attempt's start, Latency and
// FirstByte its latency and time to first token, Vendor its vendor, and the fingerprint's fields.
func FromPrefixCall(pc core.PrefixCall, tokensPerByte float64) Call {
	return Call{
		ID:            pc.CallID,
		Vendor:        pc.Vendor,
		Start:         pc.AttemptAt,
		Latency:       time.Duration(pc.LatencyMS) * time.Millisecond,
		FirstByte:     time.Duration(pc.TTFTMS) * time.Millisecond,
		PromptBytes:   pc.PromptBytes,
		TokensPerByte: tokensPerByte,
		Marks:         pc.Marks,
		Breakpoints:   pc.Breakpoints,
		Signature:     pc.Signature,
		Affinity:      pc.Affinity,
		// ToolBlocks stays 0: a fingerprint does not record which part ends end tool parts.
	}
}

// SyntheticMarks builds the marks of a made-up prompt for tests in any package: shared bytes that
// every prompt with the same sharedID has, then unique bytes. Marks every 256 bytes and a part end
// at the end of each portion (a portion of 0 bytes has none).
func SyntheticMarks(shared, unique int, sharedID, uniqueID uint64) []core.Mark {
	shared, unique = max(shared, 0), max(unique, 0)
	m := make([]core.Mark, 0, (shared+unique)/256+2)
	for o := 256; o < shared; o += 256 {
		m = append(m, core.Mark{Offset: o, Hash: mix(sharedID, o)})
	}
	if shared > 0 {
		m = append(m, core.Mark{Offset: shared, Hash: mix(sharedID, shared), PartEnd: true})
	}
	u := sharedID ^ bits.RotateLeft64(uniqueID, 32)
	end := shared + unique
	for o := (shared/256 + 1) * 256; o < end; o += 256 {
		m = append(m, core.Mark{Offset: o, Hash: mix(u, o)})
	}
	if unique > 0 {
		m = append(m, core.Mark{Offset: end, Hash: mix(u, end), PartEnd: true})
	}
	return m
}

// mix is the hash of a synthetic prompt's mark: splitmix64 of the id's own splitmix64 plus the offset,
// so two prompts share hashes exactly over their shared bytes and different ids do not meet.
func mix(id uint64, offset int) uint64 {
	return splitmix64(splitmix64(id) + uint64(offset))
}

// splitmix64 is the finalizer of the SplitMix64 generator.
func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}
