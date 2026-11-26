// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// backfillBody prepares bobr eval backfill with v and answers its request body as a StartRun and as JSON.
func backfillBody(t *testing.T, c catalog.Command, v catalog.Values) (core.StartRun, string) {
	t.Helper()
	req, err := c.Prepare(v)
	if err != nil {
		t.Fatalf("eval backfill %v: %v", v, err)
	}
	if req.Method != "POST" || req.Path != "/admin/v1/eval/runs" {
		t.Fatalf("eval backfill sends %s %s, want POST /admin/v1/eval/runs", req.Method, req.Path)
	}
	raw, err := json.Marshal(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var in core.StartRun
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	return in, string(raw)
}

// near reports whether a is within a minute of b.
func near(a, b time.Time) bool { return a.Sub(b).Abs() < time.Minute }

func TestEvalBackfillCommand(t *testing.T) {
	c, _, ok := catalog.Find([]string{"eval", "backfill"})
	if !ok || catalog.ToolName(c) != "eval_backfill" || !c.Mutates || c.CLIOnly || c.Write {
		t.Fatalf("eval backfill: found %v, tool %q, mutates %v, CLI only %v, write %v", ok, catalog.ToolName(c), c.Mutates, c.CLIOnly, c.Write)
	}

	in, raw := backfillBody(t, c, catalog.Values{"suite": "s", "since": "7d", "sample": 0.1})
	if in.Kind != core.RunKindBackfill || in.Suite != "s" || len(in.Candidates) != 1 || in.Candidates[0] != core.CandidateRecorded || in.Calls == nil {
		t.Fatalf("--suite s --since 7d --sample 0.1 sends %s", raw)
	}
	if !near(in.Calls.Since, time.Now().AddDate(0, 0, -7)) || !in.Calls.Until.IsZero() || strings.Contains(raw, "until") || in.Calls.Share != 0.1 {
		t.Errorf("--since 7d --sample 0.1 sends calls %s, want since 7 days ago, no until and share 0.1", raw)
	}

	in, raw = backfillBody(t, c, catalog.Values{"suite": "s", "since": "2026-11-01T00:00:00Z", "until": "90m"})
	if !in.Calls.Since.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) || !near(in.Calls.Until, time.Now().Add(-90*time.Minute)) {
		t.Errorf("--since 2026-11-01T00:00:00Z --until 90m sends %s, want that since and until 90 minutes ago", raw)
	}
	if in.Calls.Share != 0 || strings.Contains(raw, "share") {
		t.Errorf("no --sample sends %s, want no share (meaning 1)", raw)
	}

	for name, v := range map[string]catalog.Values{
		"--since soon":  {"suite": "s", "since": "soon"},
		"--sample 0":    {"suite": "s", "since": "7d", "sample": 0.0},
		"--sample 1.5":  {"suite": "s", "since": "7d", "sample": 1.5},
		"--until later": {"suite": "s", "since": "7d", "until": "later"},
		"with no since": {"suite": "s"},
		"with no suite": {"since": "7d"},
	} {
		if _, err := c.Prepare(v); err == nil {
			t.Errorf("%s: no error, want a usage error", name)
		}
	}
	if _, err := c.Prepare(catalog.Values{"suite": "s", "since": "soon"}); err == nil || !strings.Contains(err.Error(), "--since") {
		t.Errorf("--since soon: %v, want an error naming --since", err)
	}
	if _, err := c.Prepare(catalog.Values{"suite": "s", "since": "7d", "sample": 1.5}); err == nil || !strings.Contains(err.Error(), "--sample") {
		t.Errorf("--sample 1.5: %v, want an error naming --sample", err)
	}
	// With both times bad, the error names --since every time: the flags are read in order.
	for range 20 {
		if _, err := c.Prepare(catalog.Values{"suite": "s", "since": "soon", "until": "later"}); err == nil || !strings.Contains(err.Error(), "--since") {
			t.Fatalf("--since soon --until later: %v, want an error naming --since", err)
		}
	}

	// It prints the run as bobr eval start does, then the next line.
	var out bytes.Buffer
	if err := c.Print(&out, []byte(`{"id":"r1","kind":"backfill","suite":"s","status":"running","cap_usd":1}`)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if !strings.HasPrefix(lines[0], "run r1  kind backfill  suite s  status running") || lines[len(lines)-1] != "next: bobr eval show r1" {
		t.Errorf("eval backfill printed %q", out.String())
	}
}

// The command starts a backfill the server runs: the CLI's request is one the server takes.
func TestEvalBackfillCLI(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply")
	e.Suite(t, "live", "gold", core.ScorerSpec{Name: "non-empty", Type: core.ScorerRegex, Pattern: `\S`})
	calls := e.Calls(t, 3, "support.reply")

	out := e.Srv.MustCLI(t, "eval", "backfill", "--suite", "live", "--since", "1h")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "next: bobr eval show ") {
		t.Fatalf("eval backfill printed %q, want it to end with the next line", out)
	}
	run := e.Wait(t, strings.TrimPrefix(last, "next: bobr eval show "))
	if run.Kind != core.RunKindBackfill || run.Status != core.RunDone || run.Summary == nil || run.Summary.Funnel == nil ||
		run.Summary.Funnel.Sampled != len(calls) {
		t.Fatalf("the backfill run: kind %s, status %s (%s), summary %+v; want a done backfill that sampled %d calls",
			run.Kind, run.Status, run.StopReason, run.Summary, len(calls))
	}

	var started core.EvalRun
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, "eval", "backfill", "--suite", "live", "--since", "1h", "--sample", "1", "--json")), &started); err != nil {
		t.Fatal(err)
	}
	if started.Kind != core.RunKindBackfill || started.CallFilter == nil || started.CallFilter.Share != 1 || started.CallFilter.Until.IsZero() {
		t.Fatalf("eval backfill --json answered %+v, want a backfill with share 1 and an until", started)
	}
	e.Wait(t, started.ID)
}
