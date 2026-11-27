// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// callsExport is `bobr calls export`: it pages through GET /admin/v1/calls and writes each row as one line
// of NDJSON, the format bobr ledger import reads. It is a local command, never an MCP tool.
var callsExport localCommand

func init() {
	callsExport = localCommand{path: []string{"calls", "export"}, usage: "calls export [--since T] [--until T] [--where Q]",
		summary: "Write call rows as NDJSON for bobr ledger import; with no --since, every row", run: runCallsExport}
	registerLocal(callsExport)
}

// exportPageRows is the rows asked per page: the most GET /admin/v1/calls answers.
const exportPageRows = 500

func runCallsExport(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr calls export", flag.ContinueOnError)
	since := fs.String("since", "", "only rows started at or after this time: an RFC 3339 time or a duration back from now like 1h or 7d (default: every row)")
	until := fs.String("until", "", "only rows started before this time: an RFC 3339 time or a duration back from now like 1h or 7d")
	where := fs.String("where", "", "only rows that match this filter, in the filter grammar: vendor:fake-a -status:ok")
	fs.Bool("json", false, "not taken: the rows are already JSON, one per line")
	pos, code, ok := localParse(env, callsExport, fs, args)
	if !ok {
		return code // a flag it cannot read is a usage error, in JSON under --json, as for every local command
	}
	// From here standard output holds only the rows, so no error is printed there as JSON, whatever the
	// command line holds: localUsageError and localUnreachable read --json from env.Args, and a value like
	// --where -json reads as one.
	env.Args = nil
	if localGiven(fs)["json"] {
		return localUsageError(env, callsExport, fs, "takes no --json; its output is already JSON, one row per line")
	}
	if len(pos) > 0 {
		return localUsageError(env, callsExport, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	}
	q := url.Values{"limit": {strconv.Itoa(exportPageRows)}}
	now := time.Now()
	for _, f := range []struct{ name, value string }{{"since", *since}, {"until", *until}} {
		if f.value == "" {
			continue
		}
		t, err := exportTime(f.name, f.value, now)
		if err != nil {
			return localUsageError(env, callsExport, fs, err.Error())
		}
		q.Set(f.name, t)
	}
	if *where != "" {
		q.Set("q", *where)
	}

	// Standard output holds only the rows. Rows written before an error stay written; the error says how many.
	out := bufio.NewWriter(env.Stdout)
	var n int64
	local := func(msg string) int {
		if err := out.Flush(); err != nil {
			msg = fmt.Sprintf("write standard output: %v", err)
		}
		return fail(env, false, ExitError, CodeLocal, fmt.Sprintf("%s (after %d rows)", msg, n), "")
	}
	for {
		status, body, err := localSend(ctx, env, localRequest{Method: http.MethodGet, Path: "/admin/v1/calls", Query: q})
		if err != nil {
			_ = out.Flush()
			return localUnreachable(env, fmt.Errorf("%w (after %d rows)", err, n))
		}
		if status != http.StatusOK {
			_ = out.Flush()
			return localFail(env, false, status, exportFailBody(status, body, n))
		}
		var page struct {
			Calls      []core.CallRow `json:"calls"`
			NextCursor string         `json:"next_cursor"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return local(fmt.Sprintf("cannot read the answer from bobr: %v", err))
		}
		for _, row := range page.Calls {
			if row.ExternalID == "" {
				// bobr ledger import requires an external_id, and a second import of the file skips the row by it.
				row.ExternalID = "bobr:" + row.ID
			}
			line, err := json.Marshal(row)
			if err != nil {
				return local(fmt.Sprintf("row %s: %v", row.ID, err))
			}
			line = append(line, '\n')
			if _, err := out.Write(line); err != nil {
				return local(fmt.Sprintf("write standard output: %v", err))
			}
			n++
		}
		if page.NextCursor == "" {
			break
		}
		q.Set("cursor", page.NextCursor)
	}
	if err := out.Flush(); err != nil {
		return local(fmt.Sprintf("write standard output: %v", err))
	}
	fmt.Fprintf(env.Stderr, "exported %d rows\n", n)
	return ExitOK
}

// exportFailBody is an error answer with " (after N rows)" added to its message, so localFail says how many rows
// were written before it. An answer that is not bobr's JSON error becomes one of code http.
func exportFailBody(status int, body []byte, n int64) []byte {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error.Code == "" {
		e.Error.Code, e.Error.Message = CodeHTTP, httpAnswerText(status, body)
	}
	e.Error.Message += fmt.Sprintf(" (after %d rows)", n)
	out, _ := json.Marshal(e)
	return out
}

// exportTime turns a --since or --until value into RFC 3339, by the rule of the catalog's query command: an
// RFC 3339 time is kept as given; a whole number followed by m, h or d (a day is 24 hours) is that long before
// now, in UTC; anything else is an error.
func exportTime(name, value string, now time.Time) (string, error) {
	if _, err := time.Parse(time.RFC3339, value); err == nil {
		return value, nil
	}
	bad := fmt.Errorf("--%s takes an RFC 3339 time or a duration like 1h or 7d", name)
	if len(value) < 2 {
		return "", bad
	}
	var unit time.Duration
	switch value[len(value)-1] {
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	default:
		return "", bad
	}
	digits := value[:len(value)-1]
	if strings.Trim(digits, "0123456789") != "" {
		return "", bad // a sign, a fraction or a space is not a whole number
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n > math.MaxInt64/int64(unit) {
		return "", bad
	}
	return now.Add(-time.Duration(n) * unit).UTC().Format(time.RFC3339), nil
}
