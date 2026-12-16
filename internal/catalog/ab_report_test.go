// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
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

// TestPrintReportLeadsWithResult: bobr ab report prints the result, then what each arm sent, then the numbers.
func TestPrintReportLeadsWithResult(t *testing.T) {
	body := `{"experiment":"draft-concise","phase":1,"phases":1,"state":"running","control":"default",
		"split_check":{"status":"ok"},"verdict":{"status":"better","winner":"concise","decided":true},
		"result":{"status":"better","winner":"concise","control":"default","arm":"concise","metric":"cost_per_call",
			"sentence":"concise is better than control default on cost_per_call: -8.0% (95% interval -12.1% to -3.9%)."},
		"arms":[
			{"variant":"default","calls":1205,"sent":[{"model":"small-1","thinking":"low","prompt":"support-reply","prompt_version":4,"calls":1204},
				{"model":"large-1","calls":1}]},
			{"variant":"concise","calls":12},
			{"variant":"spare","calls":0}],
		"metrics":[]}`
	var out bytes.Buffer
	if err := printReport(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "result: concise is better than control default on cost_per_call: -8.0% (95% interval -12.1% to -3.9%).\n" +
		"default sent: small-1 thinking low, prompt support-reply v4 - 1,204 calls; large-1 - 1 call\n" +
		"concise sent: not recorded\n" +
		"spare sent: no calls\n" +
		"draft-concise phase 1 of 1, running: split ok, verdict better, winner concise\n"
	if out.String() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want)
	}

	// A report with no result (an older server) starts with what each arm sent.
	out.Reset()
	if err := printReport(&out, []byte(`{"experiment":"x","phase":1,"phases":1,"state":"running","split_check":{"status":"ok"},`+
		`"verdict":{"status":"undecided"},"arms":[{"variant":"a","calls":0}],"metrics":[]}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "a sent: no calls\nx phase 1 of 1") {
		t.Errorf("printed %q, want the sent line first", out.String())
	}
}

func TestCallCount(t *testing.T) {
	for n, want := range map[int64]string{1: "1 call", 0: "0 calls", 1204: "1,204 calls", 1234567: "1,234,567 calls"} {
		if got := callCount(n); got != want {
			t.Errorf("callCount(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestPrintSentDraft: a prompt with version 0 is a draft, and so is one with no version, as an older server's stored
// report writes a draft; a call with no model says so, and a thinking level shows only when one was sent.
func TestPrintSentDraft(t *testing.T) {
	seven, draft := int64(7), int64(0)
	var out bytes.Buffer
	arms := []core.ArmSummary{{Variant: "default", Calls: 3, Sent: []core.ArmSent{
		{Model: "small-1", Prompt: "support-reply", Calls: 2}, {Prompt: "support-reply", PromptVersion: &seven, Calls: 1},
		{Model: "large-1", Prompt: "support-reply", PromptVersion: &draft, Calls: 1}}}}
	if err := printSent(&out, arms); err != nil {
		t.Fatal(err)
	}
	if want := "default sent: small-1, prompt support-reply draft - 2 calls; no model, prompt support-reply v7 - 1 call; " +
		"large-1, prompt support-reply draft - 1 call\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
}
