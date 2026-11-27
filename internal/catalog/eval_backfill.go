// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"fmt"
	"io"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr eval backfill: score a suite's past production calls with the answers they already got.

func init() {
	register(Command{
		Path: []string{"eval", "backfill"},
		Summary: "Score a suite's past production calls with the answers they already got, calling no candidate; it runs in the server. " +
			"On a trace or session suite the server runs it as a trace_backfill run over the traces (or sessions) that ended in the range.",
		Args: []Arg{
			{Name: "suite", Kind: ArgString, Required: true, Help: "the suite whose operation's calls are scored, from bobr get suite"},
			{Name: "since", Kind: ArgString, Required: true, Help: "the first calls scored: a time ago like 7d or 24h, a date like 2026-10-01 or an RFC 3339 time"},
			{Name: "until", Kind: ArgString, Help: "score only calls before this time, written as --since is (default now)"},
			{Name: "sample", Kind: ArgFloat, Help: "the share of the calls scored, above 0 and at most 1 (default 1), at most 10,000 calls a run; the same window and share score the same calls"},
		},
		Mutates: true,
		Build:   func(v Values) (Request, error) { return evalBackfillRequest(v, time.Now()) },
		Print: func(w io.Writer, body []byte) error {
			return printEvalRunNext(w, body, "next: bobr eval show %s\n")
		},
	})
}

// evalBackfillRequest is bobr eval backfill's start request: a run of kind backfill with the candidate
// recorded and the calls of the window.
func evalBackfillRequest(v Values, now time.Time) (Request, error) {
	calls := &core.RunCalls{}
	for _, f := range []struct {
		flag string
		at   *time.Time
	}{{"since", &calls.Since}, {"until", &calls.Until}} {
		if v.String(f.flag) == "" {
			continue
		}
		s, err := agoTime(f.flag, v.String(f.flag), now)
		if err != nil {
			return Request{}, err
		}
		if *f.at, err = time.Parse(time.RFC3339, s); err != nil {
			return Request{}, fmt.Errorf("--%s: %v", f.flag, err)
		}
	}
	if v.Has("sample") {
		calls.Share = v.Float("sample")
		if !(calls.Share > 0 && calls.Share <= 1) {
			return Request{}, fmt.Errorf("--sample must be above 0 and at most 1, not %v", calls.Share)
		}
	}
	body := core.StartRun{Kind: core.RunKindBackfill, Suite: v.String("suite"), Candidates: []string{core.CandidateRecorded}, Calls: calls}
	return Request{Method: "POST", Path: evalRunsPath(), Body: body}, nil
}
