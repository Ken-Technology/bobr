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
	"os"
	"strconv"
	"strings"
)

// ledgerImport is `bobr ledger import`: it sends an NDJSON file of call rows to
// POST /admin/v1/ledger/import in batches.
var ledgerImport localCommand

func init() {
	ledgerImport = localCommand{path: []string{"ledger", "import"}, usage: "ledger import <file|-> [--batch N] [--json]",
		summary: "Import call rows from an NDJSON file, safe to run again", run: runLedgerImport}
	registerLocal(ledgerImport)
}

const (
	ledgerMaxLine  = 1 << 20  // the server's limit for one line
	ledgerMaxBatch = 32 << 20 // a batch ends before its body passes this
)

// ledgerImportResult is what --json prints: the counts, and on an error the error too.
type ledgerImportResult struct {
	Error    *ledgerImportError `json:"error,omitempty"`
	Inserted int64              `json:"inserted"`
	Skipped  int64              `json:"skipped"`
	Lines    int64              `json:"lines"`
}

type ledgerImportError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

const ledgerRerun = "rows were inserted before the error; running the import again is safe: rows already stored are skipped by external_id"

func runLedgerImport(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr ledger import", flag.ContinueOnError)
	batchSize := fs.Int("batch", 5000, "rows per request, 1 to 20000")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	pos, code, ok := localParse(env, ledgerImport, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, ledgerImport, fs, "give one file, or - for standard input")
	}
	if *batchSize < 1 || *batchSize > 20000 {
		return localUsageError(env, ledgerImport, fs, "--batch must be from 1 to 20000")
	}

	var res ledgerImportResult
	sent := false // whether a batch reached the server
	// fail reports an error the server did not answer and returns exit: under --json the totals with e on stdout,
	// otherwise e on stderr and, when earlier batches reached the server, that running the import again is safe.
	fail := func(e ledgerImportError, exit int) int {
		if *jsonOut {
			res.Error = &e
			localWriteJSON(env.Stdout, res)
			return exit
		}
		fmt.Fprintf(env.Stderr, "error: %s\n", e.Message)
		if sent {
			fmt.Fprintf(env.Stderr, "%d %s\n", res.Inserted, ledgerRerun)
		}
		return exit
	}
	// local reports a problem on this side: the file cannot be read, or a line is too long.
	local := func(msg string) int { return fail(ledgerImportError{Code: "local", Message: msg}, ExitError) }

	in, name := env.Stdin, "standard input"
	if pos[0] != "-" {
		f, err := os.Open(pos[0])
		if err != nil {
			return local(err.Error())
		}
		defer f.Close()
		in, name = f, pos[0]
	}

	var body bytes.Buffer
	var lines []int64 // the file's number of each line in body, in order
	// send posts the batch in body. It returns false, with the exit code, when the import must stop.
	send := func() (int, bool) {
		status, answer, err := localSend(ctx, env, localRequest{Method: "POST", Path: "/admin/v1/ledger/import",
			ContentType: "application/x-ndjson", Body: body.Bytes()})
		if err != nil { // through fail, so the totals and the rerun hint survive a batch after the first
			exit, code := localSendExit(err)
			return fail(ledgerImportError{Code: code, Message: err.Error()}, exit), false
		}
		sent = true
		if status != 200 {
			return ledgerFail(env, *jsonOut, status, answer, lines, res), false
		}
		var got struct {
			Inserted int64 `json:"inserted"`
			Skipped  int64 `json:"skipped"`
		}
		if err := json.Unmarshal(answer, &got); err != nil {
			return local(fmt.Sprintf("cannot read the answer from bobr: %v", err)), false
		}
		res.Inserted += got.Inserted
		res.Skipped += got.Skipped
		if !*jsonOut { // under --json stderr stays empty
			fmt.Fprintf(env.Stderr, "lines %d-%d: %d inserted, %d skipped\n", lines[0], lines[len(lines)-1], got.Inserted, got.Skipped)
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
		if len(lines) == *batchSize {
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
	} else {
		fmt.Fprintf(env.Stdout, "%d lines: %d inserted, %d skipped\n", res.Lines, res.Inserted, res.Skipped)
	}
	return ExitOK
}

// ledgerFail prints an error answer to one batch, with the server's "line k:" turned into the
// line's number in the file, and returns localFail's exit code.
func ledgerFail(env Env, jsonOut bool, status int, answer []byte, lines []int64, res ledgerImportResult) int {
	var e struct {
		Error ledgerImportError `json:"error"`
	}
	parsed := json.Unmarshal(answer, &e) == nil && e.Error.Code != ""
	if parsed {
		e.Error.Message = ledgerRenumber(e.Error.Message, lines)
		answer, _ = json.Marshal(e)
	}
	if jsonOut {
		if !parsed {
			text := strings.TrimSpace(string(answer))
			if len(text) > 200 {
				text = text[:200] + "..."
			}
			e.Error = ledgerImportError{Code: "unexpected_answer", Message: fmt.Sprintf("HTTP %d: %s", status, text)}
		}
		res.Error = &e.Error
		out, _ := json.Marshal(res)
		return localFail(env, true, status, out)
	}
	code := localFail(env, false, status, answer)
	fmt.Fprintf(env.Stderr, "%d %s\n", res.Inserted, ledgerRerun)
	return code
}

// ledgerRenumber turns a leading "line k:" of the server, k counting the lines of one batch
// from 1, into the number of that line in the file.
func ledgerRenumber(msg string, lines []int64) string {
	rest, ok := strings.CutPrefix(msg, "line ")
	if !ok {
		return msg
	}
	num, tail, ok := strings.Cut(rest, ":")
	k, err := strconv.Atoi(num)
	if !ok || err != nil || k < 1 || k > len(lines) {
		return msg
	}
	return fmt.Sprintf("line %d:%s", lines[k-1], tail)
}
