// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"

	"github.com/Ken-Technology/bobr/internal/core"
)

// promptArchiveImport is `bobr prompt archive import`: it sends an NDJSON file of prompt versions to
// POST /admin/v1/prompts/archive/import in batches of at most 5,000 lines and sums the answers.
var promptArchiveImport localCommand

func init() {
	promptArchiveImport = localCommand{path: []string{"prompt", "archive", "import"},
		usage:   "prompt archive import <file|-> [--dry-run] [--json]",
		summary: "Import archived prompt versions from an NDJSON file, oldest first per prompt, safe to run again",
		run:     runPromptArchiveImport}
	registerLocal(promptArchiveImport)
}

const promptArchiveBatchLines = 5000 // lines per request

const promptArchiveRerun = "earlier batches were imported; running the import again is safe: versions are matched by external_id"

// promptArchiveTotals is what --json prints: the summed answers, the lines read, and on an error the error.
type promptArchiveTotals struct {
	Error *ledgerImportError `json:"error,omitempty"`
	core.PromptArchiveResult
	Lines int64 `json:"lines"`
}

func runPromptArchiveImport(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr prompt archive import", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "check every line and count what would change; write nothing")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	pos, code, ok := localParse(env, promptArchiveImport, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, promptArchiveImport, fs, "give one file, or - for standard input")
	}
	res := promptArchiveTotals{PromptArchiveResult: core.PromptArchiveResult{DryRun: *dryRun}}
	sent := false // whether a batch was imported
	// fail prints e and returns exit: under --json the totals with e on stdout, otherwise on stderr e, with its code
	// when the server answered it, and, when earlier batches were written, that running the import again is safe.
	fail := func(e ledgerImportError, answered bool, exit int) int {
		if *jsonOut {
			res.Error = &e
			localWriteJSON(env.Stdout, res)
			return exit
		}
		if answered {
			fmt.Fprintf(env.Stderr, "error: %s: %s\n", e.Code, e.Message)
		} else {
			fmt.Fprintf(env.Stderr, "error: %s\n", e.Message)
		}
		if sent && !*dryRun {
			fmt.Fprintln(env.Stderr, promptArchiveRerun)
		}
		return exit
	}
	local := func(msg string) int { return fail(ledgerImportError{Code: "local", Message: msg}, false, ExitError) }

	in, name := env.Stdin, "standard input"
	if pos[0] != "-" {
		f, err := os.Open(pos[0])
		if err != nil {
			return local(err.Error())
		}
		defer f.Close()
		in, name = f, pos[0]
	}
	var query url.Values
	if *dryRun {
		query = url.Values{"dry_run": {"true"}}
	}
	var body bytes.Buffer
	var lines []int64 // the file's number of each line in body, in order
	// send posts the batch in body. It returns false, with the exit code, when the import must stop.
	send := func() (int, bool) {
		status, answer, err := localSend(ctx, env, localRequest{Method: "POST", Path: "/admin/v1/prompts/archive/import",
			Query: query, ContentType: "application/x-ndjson", Body: body.Bytes()})
		if err != nil { // through fail, so the totals and the rerun hint survive a batch after the first
			exit, code := localSendExit(err)
			return fail(ledgerImportError{Code: code, Message: err.Error()}, false, exit), false
		}
		if status != 200 {
			return fail(promptArchiveAnswerError(status, answer, lines), true, exitFor(status)), false
		}
		var got core.PromptArchiveResult
		if err := json.Unmarshal(answer, &got); err != nil {
			return local(fmt.Sprintf("cannot read the answer from bobr: %v", err)), false
		}
		sent = true
		res.Inserted += got.Inserted
		res.Skipped += got.Skipped
		res.OutOfOrder += got.OutOfOrder
		if !*jsonOut { // under --json stderr stays empty
			fmt.Fprintf(env.Stderr, "lines %d-%d: %s\n", lines[0], lines[len(lines)-1], promptArchiveCounts(got))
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
			return local(fmt.Sprintf("line %d: longer than 1 MiB", res.Lines))
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(lines) > 0 && body.Len()+len(line)+1 > ledgerMaxBatch {
			if code, ok := send(); !ok {
				return code
			}
		}
		body.Write(line)
		body.WriteByte('\n')
		lines = append(lines, res.Lines)
		if len(lines) == promptArchiveBatchLines {
			if code, ok := send(); !ok {
				return code
			}
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return local(fmt.Sprintf("line %d: longer than 1 MiB", res.Lines+1))
		}
		return local(fmt.Sprintf("read %s: %v", name, err))
	}
	if len(lines) > 0 {
		if code, ok := send(); !ok {
			return code
		}
	}
	if *jsonOut {
		localWriteJSON(env.Stdout, res)
		return ExitOK
	}
	suffix := ""
	if *dryRun {
		suffix = " (dry run: nothing written)"
	}
	fmt.Fprintf(env.Stdout, "%d lines: %s%s\n", res.Lines, promptArchiveCounts(res.PromptArchiveResult), suffix)
	return ExitOK
}

// promptArchiveAnswerError is the error of an answer to one batch, with the server's "line k:" turned into the
// line's number in the file.
func promptArchiveAnswerError(status int, answer []byte, lines []int64) ledgerImportError {
	var e struct {
		Error ledgerImportError `json:"error"`
	}
	if json.Unmarshal(answer, &e) == nil && e.Error.Code != "" {
		e.Error.Message = ledgerRenumber(e.Error.Message, lines)
		return e.Error
	}
	return ledgerImportError{Code: "unexpected_answer", Message: httpAnswerText(status, answer)}
}

// promptArchiveCounts is one answer's counts as text.
func promptArchiveCounts(r core.PromptArchiveResult) string {
	return fmt.Sprintf("%d inserted, %d skipped, %d out of order", r.Inserted, r.Skipped, r.OutOfOrder)
}
