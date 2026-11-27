// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"math"
	"testing"
)

func TestReportEvidence(t *testing.T) {
	for bf, want := range map[float64]string{
		0.2395:          "0.24",
		1919.5:          "1920",
		1e6:             "1000000",
		2.5e7:           "2.5e+07",
		math.MaxFloat64: "1.798e+308", // a split far off: the largest float64 the evidence is capped at
	} {
		if got := reportEvidence(bf); got != want {
			t.Errorf("reportEvidence(%v) = %s, want %s", bf, got, want)
		}
	}
}

// ab report stores the report it computes (with --fresh, or on a first read of a phase), and that report moves the
// report job's clock: it Mutates, so its MCP tool is not read-only, and it is not a Write.
func TestABReportMutates(t *testing.T) {
	if c := mustFind(t, "ab", "report"); !c.Mutates || c.Write || c.CLIOnly {
		t.Fatalf("ab report: mutates %v, write %v, CLI only %v; want mutates on MCP, and no write", c.Mutates, c.Write, c.CLIOnly)
	}
}
