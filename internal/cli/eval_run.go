// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr eval run starts a run, waits until it is no longer running and prints it. It reads the file a
// settings:<file> or file:<file>#<op> candidate names and sends its text, so it is a local command.
func init() {
	registerLocal(localCommand{
		path: []string{"eval", "run"},
		usage: "eval run --suite <s> --candidate <c>... [--baseline B] [--split S] [--repeat N] [--cap USD] " +
			"[--sample N] [--seed N] [--precision P] [--fresh] [--json]",
		summary: "Start an eval run, wait until it ends and print it; a candidate's settings or prompt file is read and sent",
		run:     runEvalRun,
	})
}

// evalPoll is how long bobr eval run waits between two reads of the run. Tests set it shorter.
var evalPoll = time.Second

// evalListFlag is a repeatable flag: each value, in the order given, never split on commas.
type evalListFlag []string

func (f *evalListFlag) String() string { return strings.Join(*f, " ") }

func (f *evalListFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

func runEvalRun(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"eval", "run"})
	fs := flag.NewFlagSet("bobr eval run", flag.ContinueOnError)
	var cands evalListFlag
	for _, a := range catalog.EvalStartArgs {
		switch a.Kind {
		case catalog.ArgList:
			fs.Var(&cands, a.Name, a.Help+"; settings:<file> and file:<file>#<op> read the file")
		case catalog.ArgBool:
			fs.Bool(a.Name, false, a.Help)
		case catalog.ArgInt:
			fs.Int(a.Name, 0, a.Help)
		case catalog.ArgFloat:
			fs.Float64(a.Name, 0, a.Help)
		default:
			fs.String(a.Name, "", a.Help)
		}
	}
	jsonOut := fs.Bool("json", false, "print the run as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return localUsageError(env, c, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	}
	// The flags read as the catalog's eval start reads them, so both send the same StartRun.
	v := catalog.Values{}
	given := localGiven(fs)
	for _, a := range catalog.EvalStartArgs {
		if !given[a.Name] {
			continue
		}
		if a.Kind == catalog.ArgList {
			v[a.Name] = []string(cands)
		} else {
			v[a.Name] = fs.Lookup(a.Name).Value.(flag.Getter).Get()
		}
	}
	for _, a := range catalog.EvalStartArgs {
		if a.Required && !v.Has(a.Name) {
			return localUsageError(env, c, fs, fmt.Sprintf("--%s is required", a.Name))
		}
	}
	in := catalog.EvalStartRequest(v)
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

	conn, err := connection(env.Getenv)
	if err != nil {
		return fail(env, *jsonOut, ExitConfig, CodeConfig, err.Error(), "")
	}
	if p := urlProblem(conn.url); p != "" {
		return fail(env, *jsonOut, ExitConfig, CodeConfig, p, "")
	}
	status, body, err := send(ctx, conn, catalog.Request{Method: "POST", Path: "/admin/v1/eval/runs", Body: in})
	if err != nil {
		return fail(env, *jsonOut, ExitNetwork, CodeUnreachable, fmt.Sprintf("cannot reach bobr at %s: %v", conn.url, err), "")
	}
	if status >= 400 {
		return localFail(env, *jsonOut, status, body)
	}
	var run core.EvalRun
	if err := json.Unmarshal(body, &run); err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
	}
	gone := func() int {
		fmt.Fprintf(env.Stderr, "the run goes on in the server: bobr eval stop %s\n", run.ID)
		return ExitError
	}
	for run.Status == core.RunRunning {
		select {
		case <-ctx.Done():
			return gone()
		case <-time.After(evalPoll):
		}
		status, body, err = send(ctx, conn, catalog.Request{Method: "GET", Path: "/admin/v1/eval/runs/" + url.PathEscape(run.ID)})
		switch {
		case err != nil && ctx.Err() != nil:
			return gone()
		case err != nil:
			return fail(env, *jsonOut, ExitNetwork, CodeUnreachable, fmt.Sprintf("cannot reach bobr at %s: %v", conn.url, err), "")
		case status >= 400:
			return localFail(env, *jsonOut, status, body)
		}
		if err := json.Unmarshal(body, &run); err != nil {
			return fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
		}
	}

	if *jsonOut {
		localPrintJSON(env.Stdout, body)
	} else {
		if err := catalog.PrintEvalRun(env.Stdout, body); err != nil {
			return fail(env, false, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
		}
		fmt.Fprintf(env.Stdout, "next: bobr eval results %s\n", run.ID)
	}
	if run.Status == core.RunFailed {
		fmt.Fprintf(env.Stderr, "run %s failed: %s\n", run.ID, run.StopReason)
		return ExitError
	}
	return ExitOK
}

// evalCandidateFile answers the file a candidate names, settings:<file> (not JSON) or file:<file>#<op>;
// "" for any other candidate. A candidate that does not parse is left to the server to refuse.
func evalCandidateFile(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	c, err := core.ParseCandidate(raw)
	if err != nil || (c.Kind != core.CandidateSettings && c.Kind != core.CandidateFile) {
		return ""
	}
	return c.File
}
