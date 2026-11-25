// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// sampleEnd is a call in group/operation with its trace id, the caller's sampled flag and one ok row.
func sampleEnd(group, operation, traceID string, sampled bool) core.CallEnd {
	end := okEnd()
	end.Trace = core.TraceContext{TraceID: traceID, Sampled: sampled}
	end.Rows[0].Group, end.Rows[0].Operation = group, operation
	return end
}

func failed(end core.CallEnd) core.CallEnd {
	end.Rows[len(end.Rows)-1].Status = "error"
	return end
}

func TestKeepFilters(t *testing.T) {
	cases := []struct {
		name   string
		spec   core.ExporterSpec
		end    core.CallEnd
		wanted bool
	}{
		{"group out", core.ExporterSpec{Groups: []string{"support"}}, sampleEnd("search", "search.find", testTrace, true), false},
		{"group out, failed", core.ExporterSpec{Groups: []string{"support"}}, failed(sampleEnd("search", "search.find", testTrace, true)), false},
		{"group in", core.ExporterSpec{Groups: []string{"support"}}, sampleEnd("support", "support.reply", testTrace, true), true},
		{"operation out", core.ExporterSpec{Operations: []string{"support.reply"}}, sampleEnd("support", "support.other", testTrace, true), false},
		{"operation out, failed", core.ExporterSpec{Operations: []string{"support.reply"}}, failed(sampleEnd("support", "support.other", testTrace, true)), false},
		{"operation in", core.ExporterSpec{Operations: []string{"support.reply"}}, sampleEnd("support", "support.reply", testTrace, true), true},
		{"both in", core.ExporterSpec{Groups: []string{"support"}, Operations: []string{"support.reply"}}, sampleEnd("support", "support.reply", testTrace, true), true},
		{"group in, operation out", core.ExporterSpec{Groups: []string{"support"}, Operations: []string{"support.reply"}}, sampleEnd("support", "support.other", testTrace, true), false},
		{"operation in, group out", core.ExporterSpec{Groups: []string{"search"}, Operations: []string{"support.reply"}}, sampleEnd("support", "support.reply", testTrace, true), false},
		{"no filter", core.ExporterSpec{}, sampleEnd("search", "search.find", testTrace, true), true},
	}
	for _, c := range cases {
		if got := keep(c.spec, c.end); got != c.wanted {
			t.Errorf("%s: keep %v, want %v", c.name, got, c.wanted)
		}
	}
	// The last row decides: a call that fell back into another group is in that group.
	end := sampleEnd("search", "search.find", testTrace, true)
	second := okRow("0195f0a8-7c3e-7000-8000-000000000002", 2)
	second.Group, second.Operation, second.FellBack = "support", "support.reply", true
	end.Rows = append(end.Rows, second)
	if !keep(core.ExporterSpec{Groups: []string{"support"}}, end) {
		t.Error("the last row's group was not the call's")
	}
	if keep(core.ExporterSpec{}, core.CallEnd{Trace: core.TraceContext{TraceID: testTrace, Sampled: true}}) {
		t.Error("a call with no rows was kept")
	}
}

// lowTrace finds a trace id whose sampleValue is at least min, so a small sample drops it.
func lowTrace(t *testing.T, min float64) string {
	t.Helper()
	for i := 0; i < 1000; i++ {
		id := randomTrace()
		if sampleValue(id) >= min {
			return id
		}
	}
	t.Fatal("no trace id found")
	return ""
}

func randomTrace() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func TestKeepFailuresAndFallbacks(t *testing.T) {
	spec := core.ExporterSpec{Sample: 0.0001}
	trace := lowTrace(t, 0.0001)

	if !keep(spec, failed(sampleEnd("support", "support.reply", trace, false))) {
		t.Error("a call whose last row failed was dropped")
	}
	refused := sampleEnd("support", "support.reply", trace, false)
	refused.Rows[0].Status = "refused"
	if !keep(spec, refused) {
		t.Error("a refused call was dropped")
	}
	fellBack := sampleEnd("support", "support.reply", trace, false)
	first := okRow("0195f0a8-7c3e-7000-8000-000000000003", 1)
	first.Status = "error"
	fellBack.Rows[0].Attempt, fellBack.Rows[0].FellBack = 2, true
	fellBack.Rows = append([]core.CallRow{first}, fellBack.Rows...)
	if !keep(spec, fellBack) {
		t.Error("a call that fell back was dropped")
	}
	if keep(spec, sampleEnd("support", "support.reply", trace, false)) {
		t.Error("a clean call with sampled=0 was kept")
	}
	if keep(spec, sampleEnd("support", "support.reply", trace, true)) {
		t.Errorf("a clean call with sample value %v was kept at sample 0.0001", sampleValue(trace))
	}
}

func TestKeepSampledFlag(t *testing.T) {
	for _, sample := range []float64{0, 1} {
		spec := core.ExporterSpec{Sample: sample}
		if keep(spec, sampleEnd("support", "support.reply", testTrace, false)) {
			t.Errorf("sample %v: a clean call with sampled=0 was kept", sample)
		}
		if !keep(spec, sampleEnd("support", "support.reply", testTrace, true)) {
			t.Errorf("sample %v: a clean sampled call was dropped", sample)
		}
	}
}

func TestSampleValueDeterministic(t *testing.T) {
	// From the definition: the first 8 bytes of SHA-256 of the hex id, big-endian, its top 53 bits over 2^53.
	sum := sha256.Sum256([]byte(testTrace))
	top := new(big.Int).Rsh(new(big.Int).SetBytes(sum[:8]), 11)
	want, _ := new(big.Float).Quo(new(big.Float).SetInt(top), new(big.Float).SetInt(new(big.Int).Lsh(big.NewInt(1), 53))).Float64()
	if got := sampleValue(testTrace); got != want || got < 0 || got >= 1 {
		t.Fatalf("sampleValue(%s) = %v, want %v", testTrace, got, want)
	}
	if binary.BigEndian.Uint64(sum[:8])>>11 != top.Uint64() {
		t.Fatal("the test's own arithmetic is off")
	}

	spec := core.ExporterSpec{Sample: 0.25}
	kept := 0
	const n = 10000
	for i := 0; i < n; i++ {
		id := randomTrace()
		end := sampleEnd("support", "support.reply", id, true)
		first := keep(spec, end)
		for j := 0; j < 3; j++ {
			if keep(spec, end) != first {
				t.Fatalf("trace %s: keep changed between runs", id)
			}
		}
		if first {
			kept++
		}
	}
	if share := float64(kept) / n; share < 0.23 || share > 0.27 {
		t.Errorf("sample 0.25 kept %.4f of %d calls", share, n)
	}
}
