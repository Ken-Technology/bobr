// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// bobr eval gate runs a suite's gate on a candidate and exits by its answer: 0 for pass, 7 for regression,
// 8 for undecided, whatever the operation's eval_gate, since a CI job that runs it has chosen to gate. It
// waits for the run, so it is a local command. Its output never names a case, so a CI log shows no
// held-out one.
func init() {
	registerLocal(localCommand{
		path:    []string{"eval", "gate"},
		usage:   "eval gate --suite <s> --candidate <c> [--baseline B] [--format markdown] [--sample N] [--seed N] [--json]",
		summary: "Run a suite's gate on a candidate against a baseline; exit 0 for pass, 7 for regression, 8 for undecided",
		run:     runEvalGate,
	})
}

// evalGatePoll is how long bobr eval gate waits between two reads of the run.
var evalGatePoll = 2 * time.Second

// gateSide is one side of the gate in --json: its candidate and the score the gate read, with its interval.
type gateSide struct {
	Name  string   `json:"name"`
	Score *float64 `json:"score"`
	Low   *float64 `json:"low"`
	High  *float64 `json:"high"`
}

// gateReport is what bobr eval gate prints.
type gateReport struct {
	RunID     string   `json:"run_id"`
	Answer    string   `json:"answer"`
	Reasons   []string `json:"reasons"`
	NeedMore  int      `json:"need_more"`
	Split     string   `json:"split"`
	N         int      `json:"n"`
	Candidate gateSide `json:"candidate"`
	Baseline  gateSide `json:"baseline"`
	Diff      struct {
		Value *float64 `json:"value"`
		Low   *float64 `json:"low"`
		High  *float64 `json:"high"`
	} `json:"diff"`

	suite string
	code  bool // the code score was read
}

func runEvalGate(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"eval", "gate"})
	fs := flag.NewFlagSet("bobr eval gate", flag.ContinueOnError)
	suite := fs.String("suite", "", "the suite whose gate runs, from bobr get suite")
	candidate := fs.String("candidate", "", "the candidate the gate decides: variant:<name>, stable, model:<model>, settings:<json or file>")
	baseline := fs.String("baseline", "", "the candidate it is compared with (default stable: the operation as production serves it)")
	format := fs.String("format", "", "markdown writes the answer as Markdown, for $GITHUB_STEP_SUMMARY")
	sample := fs.Int("sample", 0, "run only this many cases of the split, picked by the seed; 0 runs them all (default the suite's)")
	seed := fs.Int64("seed", 0, "the seed of the sample (default the suite's)")
	jsonOut := fs.Bool("json", false, "print the answer as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	switch {
	case !ok:
		return code
	case len(pos) > 0:
		return localUsageError(env, c, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	case *suite == "":
		return localUsageError(env, c, fs, "--suite is required")
	case *candidate == "":
		return localUsageError(env, c, fs, "--candidate is required")
	case *format != "" && *format != "markdown":
		return localUsageError(env, c, fs, "--format must be markdown")
	}

	// The suite's gate split, sample and seed; the flags override the last two.
	status, body, err := localSend(ctx, env, localRequest{Method: "GET", Path: "/admin/v1/objects/suite/" + url.PathEscape(*suite)})
	if err != nil {
		return localUnreachable(env, err)
	}
	if status >= 400 {
		return localFail(env, *jsonOut, status, body)
	}
	var obj struct {
		Spec core.SuiteSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &obj); err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
	}
	gate := obj.Spec.Gate
	given := localGiven(fs)
	if given["sample"] {
		gate.Sample = *sample
	}
	if given["seed"] {
		gate.Seed = *seed
	}

	// The run, started as bobr eval run starts one; a candidate's file is read here and its text sent.
	in := catalog.EvalStartRequest(catalog.Values{
		"suite": *suite, "candidate": []string{*candidate}, "baseline": cmp.Or(*baseline, core.CandidateStable),
		"split": cmp.Or(gate.Split, core.SplitHoldout), "sample": gate.Sample, "seed": int(gate.Seed),
	})
	for _, raw := range append([]string{in.Baseline}, in.Candidates...) {
		path := evalCandidateFile(raw)
		if path == "" {
			continue
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("read %s: %v", path, err), "")
		}
		if in.Files == nil {
			in.Files = map[string]string{}
		}
		in.Files[path] = string(text)
	}
	start, err := json.Marshal(in)
	if err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, err.Error(), "")
	}
	status, body, err = localSend(ctx, env, localRequest{Method: "POST", Path: "/admin/v1/eval/runs", Body: start})
	if err != nil {
		return localUnreachable(env, err)
	}
	if status >= 400 {
		return localFail(env, *jsonOut, status, body)
	}
	var run core.EvalRun
	if err := json.Unmarshal(body, &run); err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
	}
	runPath := "/admin/v1/eval/runs/" + url.PathEscape(run.ID)
	gone := func() int {
		fmt.Fprintf(env.Stderr, "the run goes on in the server: bobr eval stop %s\n", run.ID)
		return ExitError
	}
	for run.Status == core.RunRunning {
		select {
		case <-ctx.Done():
			return gone()
		case <-time.After(evalGatePoll):
		}
		status, body, err = localSend(ctx, env, localRequest{Method: "GET", Path: runPath})
		switch {
		case err != nil && ctx.Err() != nil:
			return gone()
		case err != nil:
			return localUnreachable(env, err)
		case status >= 400:
			return localFail(env, *jsonOut, status, body)
		}
		if err := json.Unmarshal(body, &run); err != nil {
			return fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
		}
	}

	status, body, err = localSend(ctx, env, localRequest{Method: "GET", Path: runPath + "/gate"})
	if err != nil {
		return localUnreachable(env, err)
	}
	if status >= 400 {
		return localFail(env, *jsonOut, status, body)
	}
	var d core.GateDecision
	if err := json.Unmarshal(body, &d); err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
	}
	rep := newGateReport(*suite, &run, d)
	switch {
	case *jsonOut:
		localWriteJSON(env.Stdout, rep)
	case *format == "markdown":
		rep.markdown(env.Stdout)
	default:
		rep.text(env.Stdout)
	}
	switch d.Answer {
	case core.GatePass:
		return ExitOK
	case core.GateRegression:
		return ExitCheckFailed
	case core.GateUndecided:
		return ExitUndecided
	}
	fmt.Fprintf(env.Stderr, "unknown gate answer %q\n", d.Answer)
	return ExitError
}

// newGateReport reads the run's summary as the gate did: the first candidate that is not the baseline
// against the baseline, on the code score when the gate's first reason says so.
func newGateReport(suite string, run *core.EvalRun, d core.GateDecision) gateReport {
	rep := gateReport{RunID: run.ID, Answer: d.Answer, Reasons: d.Reasons, NeedMore: d.NeedMore, Split: run.Split, suite: suite,
		code: len(d.Reasons) > 0 && d.Reasons[0] == evalgate.CodeChecks}
	if rep.Reasons == nil {
		rep.Reasons = []string{}
	}
	if len(run.Candidates) > 0 {
		rep.Baseline.Name = cmp.Or(run.Baseline, run.Candidates[0].Raw)
	}
	for _, c := range run.Candidates {
		if c.Raw != rep.Baseline.Name {
			rep.Candidate.Name = c.Raw
			break
		}
	}
	sum := run.Summary
	if sum == nil {
		return rep
	}
	for _, cs := range sum.Candidates {
		side := &rep.Candidate
		switch cs.Candidate {
		case rep.Baseline.Name:
			side = &rep.Baseline
		case rep.Candidate.Name:
		default:
			continue
		}
		side.Score, side.Low, side.High = cs.Score, cs.Low, cs.High
		if rep.code {
			side.Score, side.Low, side.High = cs.CodeScore, cs.CodeLow, cs.CodeHigh
		}
	}
	diffs := sum.Diffs
	if rep.code {
		diffs = sum.CodeDiffs
	}
	for _, pd := range diffs {
		if pd.Candidate == rep.Candidate.Name && pd.Baseline == rep.Baseline.Name {
			rep.N, rep.Diff.Value, rep.Diff.Low, rep.Diff.High = pd.N, pd.Diff, pd.Low, pd.High
		}
	}
	return rep
}

// scoreLabel is "code score" when the code score was read, else "score".
func (r gateReport) scoreLabel() string {
	if r.code {
		return "code score"
	}
	return "score"
}

// text writes the human form.
func (r gateReport) text(w io.Writer) {
	fmt.Fprintf(w, "%s  suite %s  split %s  n %d\n", r.Answer, r.suite, r.Split, r.N)
	for _, s := range []struct {
		side string
		v    gateSide
	}{{"baseline", r.Baseline}, {"candidate", r.Candidate}} {
		fmt.Fprintf(w, "  %-9s  %s  %s %s %s\n", s.side, s.v.Name, r.scoreLabel(), gateNum(s.v.Score), gateInterval(s.v.Low, s.v.High))
	}
	fmt.Fprintf(w, "  diff %s %s\n", gateNum(r.Diff.Value), gateInterval(r.Diff.Low, r.Diff.High))
	for _, reason := range r.Reasons {
		fmt.Fprintf(w, "  - %s\n", reason)
	}
	if r.NeedMore > 0 {
		fmt.Fprintf(w, "about %d more cases would settle it\n", r.NeedMore)
	}
	fmt.Fprintf(w, "run %s\nnext: bobr eval diff %s\n", r.RunID, r.RunID)
}

// markdown writes the Markdown form, for $GITHUB_STEP_SUMMARY.
func (r gateReport) markdown(w io.Writer) {
	fmt.Fprintf(w, "## bobr eval gate: %s\n\n", r.Answer)
	fmt.Fprintf(w, "Suite `%s`, split %s, %d cases scored by both sides.\n\n", r.suite, r.Split, r.N)
	fmt.Fprintf(w, "| side | candidate | %s | 95%% interval |\n| --- | --- | --- | --- |\n", r.scoreLabel())
	fmt.Fprintf(w, "| baseline | %s | %s | %s |\n", gateCell(r.Baseline.Name), gateNum(r.Baseline.Score), gateInterval(r.Baseline.Low, r.Baseline.High))
	fmt.Fprintf(w, "| candidate | %s | %s | %s |\n\n", gateCell(r.Candidate.Name), gateNum(r.Candidate.Score), gateInterval(r.Candidate.Low, r.Candidate.High))
	fmt.Fprintf(w, "Diff %s %s\n\n", gateNum(r.Diff.Value), gateInterval(r.Diff.Low, r.Diff.High))
	for _, reason := range r.Reasons {
		fmt.Fprintf(w, "- %s\n", reason)
	}
	if len(r.Reasons) > 0 {
		fmt.Fprintln(w)
	}
	if r.NeedMore > 0 {
		fmt.Fprintf(w, "About %d more cases would settle it.\n\n", r.NeedMore)
	}
	fmt.Fprintf(w, "Run `%s`\n", r.RunID)
}

// gateNum writes a number with 3 decimals, or - for none.
func gateNum(v *float64) string {
	if v == nil {
		return "-"
	}
	s := strconv.FormatFloat(*v, 'f', 3, 64)
	if s == "-0.000" {
		return "0.000"
	}
	return s
}

// gateInterval writes [low, high], or - for none.
func gateInterval(lo, hi *float64) string {
	if lo == nil || hi == nil {
		return "-"
	}
	return "[" + gateNum(lo) + ", " + gateNum(hi) + "]"
}

// gateCell escapes a table cell's pipes and line breaks.
func gateCell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ", "\r", " ").Replace(s)
}
