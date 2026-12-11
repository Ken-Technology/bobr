// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// abArchiveImport is `bobr ab archive import`: it sends an NDJSON file to POST /admin/v1/ab/archive/import in
// batches of at most 10,000 lines and sums the answers.
var abArchiveImport localCommand

func init() {
	abArchiveImport = localCommand{path: []string{"ab", "archive", "import"}, usage: "ab archive import <file|-> [--dry-run] [--json]",
		summary: "Import archived experiments, readouts and assignments from an NDJSON file, safe to run again",
		run:     runABArchiveImport}
	registerLocal(abArchiveImport)
}

const abArchiveBatchLines = 10000 // lines per request

const abArchiveRerun = "earlier batches were imported; running the import again is safe: rows are matched by external_id"

// abArchiveTotals is what --json prints: the summed answers, the lines read, and on an error the error.
type abArchiveTotals struct {
	Error *ledgerImportError `json:"error,omitempty"`
	core.ABArchiveResult
	Lines int64 `json:"lines"`
}

func runABArchiveImport(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr ab archive import", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "check every line and count what would change; write nothing")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	pos, code, ok := localParse(env, abArchiveImport, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, abArchiveImport, fs, "give one file, or - for standard input")
	}
	res := abArchiveTotals{ABArchiveResult: core.ABArchiveResult{DryRun: *dryRun}}
	sent := false // whether the server took a batch
	// fail reports a problem found on this side: the file cannot be read, a line is too long, a line breaks a rule
	// over the whole file, or a dry run names an experiment no line holds.
	fail := func(code string, msgs ...string) int {
		if *jsonOut {
			res.Error = &ledgerImportError{Code: code, Message: msgs[0]}
			localWriteJSON(env.Stdout, res)
			return ExitError
		}
		for _, msg := range msgs {
			fmt.Fprintf(env.Stderr, "error: %s\n", msg)
		}
		if sent && !*dryRun {
			fmt.Fprintln(env.Stderr, abArchiveRerun)
		}
		return ExitError
	}
	in, name := env.Stdin, "standard input"
	if pos[0] != "-" {
		f, err := os.Open(pos[0])
		if err != nil {
			return fail("local", err.Error())
		}
		defer f.Close()
		in, name = f, pos[0]
	}
	var query url.Values
	if *dryRun {
		query = url.Values{"dry_run": {"true"}}
	}
	// The server checks one batch. Over the whole file, the CLI refuses what it would refuse in one body: a dry run rolls
	// each batch back, so the server cannot see an earlier batch.
	seen := map[string]int64{}  // each experiment line's name, up to the end of the batch being built, to its line
	ids := map[string]int64{}   // each experiment line's external_id, to its line
	named := map[string]int64{} // each experiment a readout or an assignment names, to the first line naming it
	var unknown []string        // a dry run's experiments that no line up to the end of the batch naming them holds
	var body bytes.Buffer
	var lines []int64 // the file's number of each line in body, in order
	// send posts the batch in body. It returns false, with the exit code, when the import must stop.
	send := func() (int, bool) {
		status, answer, err := localSend(ctx, env, localRequest{Method: "POST", Path: "/admin/v1/ab/archive/import",
			Query: query, ContentType: "application/x-ndjson", Body: body.Bytes()})
		if err != nil {
			return localUnreachable(env, err), false
		}
		if status != 200 {
			var e struct {
				Error ledgerImportError `json:"error"`
			}
			if json.Unmarshal(answer, &e) == nil && e.Error.Code != "" {
				e.Error.Message = ledgerRenumber(e.Error.Message, lines)
				answer, _ = json.Marshal(e)
				if *jsonOut {
					res.Error = &e.Error
					answer, _ = json.Marshal(res)
				}
			}
			code := localFail(env, *jsonOut, status, answer)
			if sent && !*dryRun && !*jsonOut {
				fmt.Fprintln(env.Stderr, abArchiveRerun)
			}
			return code, false
		}
		sent = true
		var got core.ABArchiveResult
		if err := json.Unmarshal(answer, &got); err != nil {
			return fail("local", fmt.Sprintf("cannot read the answer from bobr: %v", err)), false
		}
		res.Experiments.Inserted += got.Experiments.Inserted
		res.Experiments.Updated += got.Experiments.Updated
		res.Experiments.Unchanged += got.Experiments.Unchanged
		res.Readouts.Inserted += got.Readouts.Inserted
		res.Readouts.Skipped += got.Readouts.Skipped
		res.Assignments.Inserted += got.Assignments.Inserted
		res.Assignments.Skipped += got.Assignments.Skipped
		if len(got.Renamed) > 0 && res.Renamed == nil {
			res.Renamed = map[string]string{}
		}
		maps.Copy(res.Renamed, got.Renamed)
		// A dry run rolls each batch back, so the server cannot see an experiment of an earlier batch: seen can.
		for _, e := range got.UnknownExperiments {
			if _, ok := seen[e]; !ok && !slices.Contains(unknown, e) {
				unknown = append(unknown, e)
			}
		}
		if !*jsonOut { // under --json stderr stays empty
			fmt.Fprintf(env.Stderr, "lines %d-%d: %s\n", lines[0], lines[len(lines)-1], abArchiveCounts(got))
		}
		body.Reset()
		lines = lines[:0]
		return 0, true
	}

	sc := bufio.NewScanner(in)
	// ScanLines drops the line end; the buffer holds the longest line allowed and its CRLF.
	sc.Buffer(make([]byte, 0, 64<<10), ledgerMaxLine+2)
	for sc.Scan() {
		res.Lines++
		line := sc.Bytes()
		if len(line) > ledgerMaxLine {
			return fail("local", fmt.Sprintf("line %d: longer than 1 MiB", res.Lines))
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(lines) > 0 && body.Len()+len(line)+1 > ledgerMaxBatch {
			if code, ok := send(); !ok {
				return code
			}
		}
		var head struct { // the names only; the server checks the line
			Type, Name, Experiment string
			ExternalID             string `json:"external_id"`
		}
		_ = json.Unmarshal(line, &head)
		ref := head.Experiment // the experiment the line names
		if head.Type == "experiment" {
			ref = head.Name
			if n, ok := seen[ref]; ok {
				return fail("invalid", fmt.Sprintf("line %d: experiment %s is on line %d too", res.Lines, ref, n))
			}
			if n, ok := ids[head.ExternalID]; ok {
				return fail("invalid", fmt.Sprintf("line %d: external_id %q is on line %d too", res.Lines, head.ExternalID, n))
			}
		}
		if to, ok := res.Renamed[ref]; ok { // an earlier batch renames ref; this batch's own renames the server checks
			return fail("invalid", fmt.Sprintf("line %d: line %d renames experiment %s to %s, but this line still names %s",
				res.Lines, seen[to], ref, to, ref))
		}
		switch {
		case head.Type == "experiment":
			if ref != "" {
				seen[ref] = res.Lines
			}
			if head.ExternalID != "" {
				ids[head.ExternalID] = res.Lines
			}
		case ref != "":
			if _, ok := named[ref]; !ok {
				named[ref] = res.Lines
			}
		}
		body.Write(line)
		body.WriteByte('\n')
		lines = append(lines, res.Lines)
		if len(lines) == abArchiveBatchLines {
			if code, ok := send(); !ok {
				return code
			}
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return fail("local", fmt.Sprintf("line %d: longer than 1 MiB", res.Lines+1))
		}
		return fail("local", fmt.Sprintf("read %s: %v", name, err))
	}
	if len(lines) > 0 {
		if code, ok := send(); !ok {
			return code
		}
	}
	if len(unknown) > 0 {
		slices.SortFunc(unknown, func(x, y string) int { return cmp.Compare(named[x], named[y]) })
		res.UnknownExperiments = unknown
		var msgs []string
		for _, e := range unknown {
			msgs = append(msgs, fmt.Sprintf("line %d: experiment %s is not archived, and no line up to the end of its batch has that name", named[e], e))
		}
		return fail("invalid", msgs...)
	}
	if *jsonOut {
		localWriteJSON(env.Stdout, res)
		return ExitOK
	}
	suffix := ""
	if *dryRun {
		suffix = " (dry run: nothing written)"
	}
	fmt.Fprintf(env.Stdout, "%d lines: %s%s\n", res.Lines, abArchiveCounts(res.ABArchiveResult), suffix)
	return ExitOK
}

// abArchiveCounts is one answer's counts as one line of text.
func abArchiveCounts(r core.ABArchiveResult) string {
	return fmt.Sprintf("experiments %d inserted, %d updated, %d unchanged; readouts %d inserted, %d skipped; assignments %d inserted, %d skipped",
		r.Experiments.Inserted, r.Experiments.Updated, r.Experiments.Unchanged, r.Readouts.Inserted, r.Readouts.Skipped,
		r.Assignments.Inserted, r.Assignments.Skipped)
}
