// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keep reports whether the exporter sends this call, in this order:
//  1. groups set and the last row's group not in it, or operations set and the last row's operation not in it: drop;
//  2. the last row's status is not ok, or the call fell back (any row has FellBack): keep;
//  3. the caller sent sampled=0 (Trace.Sampled false): drop;
//  4. Sample 0 or at least 1: keep;
//  5. otherwise keep when sampleValue(Trace.TraceID) < Sample.
//
// A call with no rows is dropped. The choice depends only on the call, so every process and replay make the same one.
func keep(spec core.ExporterSpec, end core.CallEnd) bool {
	if len(end.Rows) == 0 {
		return false
	}
	last := end.Rows[len(end.Rows)-1]
	if len(spec.Groups) > 0 && !slices.Contains(spec.Groups, last.Group) ||
		len(spec.Operations) > 0 && !slices.Contains(spec.Operations, last.Operation) {
		return false
	}
	if last.Status != "ok" || slices.ContainsFunc(end.Rows, func(r core.CallRow) bool { return r.FellBack }) {
		return true
	}
	if !end.Trace.Sampled {
		return false
	}
	if spec.Sample <= 0 || spec.Sample >= 1 {
		return true
	}
	return sampleValue(end.Trace.TraceID) < spec.Sample
}

// sampleValue is the trace id's place in [0, 1): the first 8 bytes of SHA-256 of the 32-character lowercase hex
// trace id, as a big-endian uint64, shifted right by 11 (53 bits), divided by 2^53.
func sampleValue(traceID string) float64 {
	sum := sha256.Sum256([]byte(traceID))
	return float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)
}
