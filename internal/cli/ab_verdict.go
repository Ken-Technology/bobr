// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// `bobr ab verdict` reads an experiment's report and exits by its verdict, so a script or an agent can branch on
// the exit code alone. It is CLI-only and never an MCP tool: over MCP, ab_report carries the same verdict.
func init() {
	registerLocal(localCommand{
		path:    []string{"ab", "verdict"},
		usage:   "ab verdict <name> [--phase N] [--json]",
		summary: "Print an experiment's verdict; exit 0 with a winner, 7 decided with no winner, 8 not decided",
		run:     runABVerdict,
	})
}

// abVerdictOut is what bobr ab verdict prints. The verdict is the report's, as the server wrote it.
type abVerdictOut struct {
	Experiment string          `json:"experiment"`
	Phase      int             `json:"phase"`
	Verdict    json.RawMessage `json:"verdict"`
}

// runABVerdict prints {"experiment", "phase", "verdict"} as JSON, with or without --json, and exits ExitOK when
// the verdict has a winner; ExitCheckFailed when it is decided with no winner (worse, guardrail, or equivalent
// and not cheaper); ExitUndecided otherwise (undecided, untrustworthy, no_control). An error answer prints its
// JSON error object and exits 3 to 6, never a verdict.
func runABVerdict(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"ab", "verdict"})
	fs := flag.NewFlagSet("bobr ab verdict", flag.ContinueOnError)
	phase := fs.Int("phase", 0, "the phase; 0 means the current one")
	fs.Bool("json", false, "accepted; the output is JSON either way")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 || pos[0] == "" {
		return localUsageError(env, c, fs, "want one experiment name: bobr ab verdict <name> [--phase N]")
	}
	if *phase < 0 {
		return localUsageError(env, c, fs, fmt.Sprintf("--phase must be 0 or more, got %d", *phase))
	}
	name := pos[0]

	req := localRequest{Method: "GET", Path: "/admin/v1/experiments/" + url.PathEscape(name) + "/report"}
	if *phase > 0 {
		req.Query = url.Values{"phase": {strconv.Itoa(*phase)}}
	}
	status, body, err := localSend(ctx, env, req)
	if err != nil {
		return localUnreachable(env, err)
	}
	if status != http.StatusOK {
		return localFail(env, true, status, body)
	}

	var r abVerdictOut
	var v struct {
		Status  string `json:"status"`
		Winner  string `json:"winner"`
		Decided bool   `json:"decided"`
	}
	if err := json.Unmarshal(body, &r); err != nil || len(r.Verdict) == 0 || json.Unmarshal(r.Verdict, &v) != nil || v.Status == "" {
		return fail(env, true, ExitError, CodeLocal, fmt.Sprintf("cannot read the verdict of experiment %s from the report", name), "")
	}
	localWriteJSON(env.Stdout, r)
	switch {
	case v.Winner != "":
		return ExitOK
	case v.Decided:
		return ExitCheckFailed
	}
	return ExitUndecided
}
