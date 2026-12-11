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
	"io"
	"net/url"
	"os"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr batch submit turns a file of any size into one job: a create with no rows, the rows in pages, a
// start. That is several requests, so it is a local command.
func init() {
	registerLocal(localCommand{
		path: []string{"batch", "submit"},
		usage: "batch submit <file> --op <operation> [--within D | --deadline T] [--lanes L] [--escalate never|auto] " +
			"[--max-cost USD] [--confidence Q] [--format native|openai] [--wait] [--json]",
		summary: "Submit a file of rows as a batch job: create, add the rows in pages, start, and with --wait wait for the end",
		run:     runBatchSubmit,
	})
}

// submitPollEvery is how often batch submit --wait reads the job.
var submitPollEvery = 2 * time.Second

// One add of batch submit sends at most submitPageRows rows (the add route's cap) and submitPageBytes of
// JSON, under the route's 32 MiB body cap. A line or row longer than submitPageBytes fits no add. The
// tests shrink submitPageBytes.
const submitPageRows = core.BatchMaxAddRows

var submitPageBytes = 30 << 20

// badRowLine is a line of a row file that does not parse; its text is "<file>:<line>: <why>".
type badRowLine struct{ msg string }

func (e *badRowLine) Error() string { return e.msg }

// submitSpecFlags are the flags of batch submit that batch create takes too, under the same names.
var submitSpecFlags = []string{"op", "within", "deadline", "lanes", "escalate", "max-cost", "confidence"}

func runBatchSubmit(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"batch", "submit"})
	fs := flag.NewFlagSet("bobr batch submit", flag.ContinueOnError)
	op := fs.String("op", "", "the operation every row runs, like support.summarize (required)")
	fs.String("within", "", "the deadline, counted from the start: a duration from 5m to 168h, like 4h (default 24h); not with --deadline")
	fs.String("deadline", "", "the deadline as an RFC 3339 time, 5 minutes to 168 hours ahead; not with --within")
	fs.String("lanes", "", "the lanes rows may run on, comma-separated: batch,flex,sync (default all three)")
	fs.String("escalate", "", "never or auto: auto moves the rows of a late vendor batch to a faster lane, within --max-cost (default never)")
	fs.Float64("max-cost", 0, "the most the job may spend, in USD; --escalate auto needs it")
	fs.Float64("confidence", 0, "the quantile a vendor's turnaround is read at, 0.5 to 0.999 (default 0.95)")
	format := fs.String("format", "native", "the file's lines: native (one row per line, as bobr batch add takes) or openai (OpenAI batch lines)")
	wait := fs.Bool("wait", false, "read the job every 2 seconds until it is completed or canceled, then print it")
	jsonOut := fs.Bool("json", false, "print the answer as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, c, fs, "want one file: bobr "+c.usage)
	}
	path := pos[0]
	if path == "-" {
		return localUsageError(env, c, fs, "batch submit reads the file twice, so it takes a file, not standard input")
	}
	if *op == "" {
		return localUsageError(env, c, fs, "--op is required")
	}
	if *format != "native" && *format != "openai" {
		return localUsageError(env, c, fs, fmt.Sprintf("--format must be native or openai, got %q", *format))
	}
	// The create is batch create's, built from the same flags, with no rows.
	given := localGiven(fs)
	v := catalog.Values{}
	for _, name := range submitSpecFlags {
		if given[name] {
			v[name] = fs.Lookup(name).Value.(flag.Getter).Get()
		}
	}
	create, _, _ := catalog.Find([]string{"batch", "create"})
	req, err := create.Prepare(v)
	if err != nil {
		return localUsageError(env, c, fs, err.Error())
	}

	// 1. The whole file parses before anything is sent.
	rows := 0
	err = readRowFile(path, *format, func(json.RawMessage) error { rows++; return nil })
	var bad *badRowLine
	switch {
	case errors.As(err, &bad):
		return localUsageError(env, c, fs, bad.msg)
	case err != nil:
		return fail(env, *jsonOut, ExitError, CodeLocal, err.Error(), "")
	case rows == 0:
		return localUsageError(env, c, fs, path+" holds no rows")
	case rows > core.BatchMaxJobRows:
		return localUsageError(env, c, fs, fmt.Sprintf("%s holds %d rows; a job takes at most %d", path, rows, core.BatchMaxJobRows))
	}

	// send sends one request and answers its body; on a failure it prints it and keeps the exit code.
	exit := ExitOK
	send := func(r localRequest) ([]byte, bool) {
		status, body, err := localSend(ctx, env, r)
		switch {
		case ctx.Err() != nil: // Ctrl-C: a local stop, not bobr out of reach
			exit = fail(env, *jsonOut, ExitError, CodeLocal, "interrupted", "")
		case err != nil:
			exit = localUnreachable(env, err)
		case status >= 400:
			exit = localFail(env, *jsonOut, status, body)
		default:
			return body, true
		}
		return nil, false
	}
	// readJob decodes a job answer into job; one it cannot read leaves job as it was.
	var job core.BatchJob
	readJob := func(body []byte) bool {
		var read core.BatchJob
		if err := json.Unmarshal(body, &read); err != nil || read.ID == "" {
			exit = fail(env, *jsonOut, ExitError, CodeLocal, fmt.Sprintf("cannot read the job in bobr's answer: %s", httpAnswerText(200, body)), "")
			return false
		}
		job = read
		return true
	}

	// 2. Create the job.
	createBody, err := json.Marshal(req.Body)
	if err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, err.Error(), "")
	}
	body, ok := send(localRequest{Method: req.Method, Path: req.Path, Header: req.Header, Body: createBody})
	if !ok {
		return exit
	}
	if !readJob(body) {
		return exit
	}
	jobPath := "/v1/batch/jobs/" + url.PathEscape(job.ID)
	left := func(code int) int {
		fmt.Fprintf(env.Stderr, "job %s is left as it is; cancel it with: bobr batch cancel %s\n", job.ID, job.ID)
		return code
	}

	// 3. Add the rows in pages. The server skips a row whose custom_id the job already holds or the page repeats.
	errStop := errors.New("stop")
	var page bytes.Buffer
	inPage, skipped := 0, 0
	flush := func() error {
		if inPage == 0 {
			return nil
		}
		page.WriteString("]}")
		body, ok := send(localRequest{Method: "POST", Path: jobPath + "/rows", Body: page.Bytes()})
		if !ok {
			return errStop
		}
		var added core.BatchRowsAdded
		if json.Unmarshal(body, &added) == nil {
			skipped += added.Skipped
		}
		page.Reset()
		inPage = 0
		return nil
	}
	err = readRowFile(path, *format, func(row json.RawMessage) error {
		if inPage > 0 && (inPage == submitPageRows || page.Len()+1+len(row)+len("]}") > submitPageBytes) {
			if err := flush(); err != nil {
				return err
			}
		}
		if inPage == 0 {
			page.WriteString(`{"rows":[`)
		} else {
			page.WriteByte(',')
		}
		page.Write(row)
		inPage++
		return nil
	})
	if err == nil {
		err = flush()
	}
	switch {
	case errors.Is(err, errStop):
		return left(exit)
	case err != nil: // the file changed since the first read
		return left(fail(env, *jsonOut, ExitError, CodeLocal, err.Error(), ""))
	}
	if skipped > 0 && !*jsonOut {
		fmt.Fprintf(env.Stderr, "%d of %d rows skipped: custom_id already in the job or repeated in the file\n", skipped, rows)
	}

	// 4. Start it.
	if body, ok = send(localRequest{Method: "POST", Path: jobPath + "/start"}); !ok {
		return left(exit)
	}
	if !readJob(body) {
		return left(exit)
	}

	// 5. With --wait, read it until it ends. An interrupt (Ctrl-C) stops the wait, not the job.
	stopped := func() int {
		return left(fail(env, *jsonOut, ExitError, CodeLocal, "stopped waiting for job "+job.ID+"; it runs on", ""))
	}
	for *wait && job.State != core.JobCompleted && job.State != core.JobCanceled {
		select {
		case <-ctx.Done():
			return stopped()
		case <-time.After(submitPollEvery):
		}
		status, read, err := localSend(ctx, env, localRequest{Method: "GET", Path: jobPath})
		switch {
		case ctx.Err() != nil:
			return stopped()
		case err != nil:
			return left(localUnreachable(env, err))
		case status >= 400:
			return left(localFail(env, *jsonOut, status, read))
		}
		body = read
		if !readJob(body) {
			return left(exit)
		}
		if !*jsonOut {
			submitProgress(env.Stderr, job)
		}
	}
	localPrintJSON(env.Stdout, body)
	return ExitOK
}

// submitProgress prints one line about a job: "job <id>: running, 120 of 25000 rows done (100 succeeded, 20 failed, 0 canceled)".
func submitProgress(w io.Writer, job core.BatchJob) {
	n := job.Counts
	fmt.Fprintf(w, "job %s: %s, %d of %d rows done (%d succeeded, %d failed, %d canceled)\n",
		job.ID, job.State, n.Succeeded+n.Failed+n.Canceled, n.Total, n.Succeeded, n.Failed, n.Canceled)
}

// readRowFile reads a row file in format "native" or "openai" and calls each with every row, in order.
// It stops at the first bad line and answers "<file>:<line>: <why>".
//
// A bad line's error is a *badRowLine; an error from each is answered as it is; a file that cannot be
// read answers that error. Each row is a native row as JSON on one line.
func readRowFile(path, format string, each func(row json.RawMessage) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	parse := nativeRowLine
	if format == "openai" {
		parse = openAIRow
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), submitPageBytes)
	n := 0
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		row, err := parse(line)
		if err != nil {
			return &badRowLine{fmt.Sprintf("%s:%d: %v", path, n, err)}
		}
		if len(row) > submitPageBytes { // an OpenAI line can grow when it is turned into a row
			return &badRowLine{fmt.Sprintf("%s:%d: the row is larger than 30 MiB, the most one add takes", path, n)}
		}
		if err := each(row); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return &badRowLine{fmt.Sprintf("%s:%d: the line is longer than 30 MiB, the most one add takes", path, n+1)}
		}
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

// strictJSON decodes one JSON object, and nothing after it, into v, refusing keys v does not have.
func strictJSON(line []byte, v any) error {
	if line[0] != '{' {
		return errors.New("not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("data after the JSON object")
	}
	return nil
}

// nativeRowLine checks one native line, a core.BatchRowIn with a custom_id, one of request and embed, and a
// privacy a call could carry, and answers a copy of it.
func nativeRowLine(line []byte) (json.RawMessage, error) {
	var r core.BatchRowIn
	if err := strictJSON(line, &r); err != nil {
		return nil, fmt.Errorf("not a row: %v", err)
	}
	if r.CustomID == "" {
		return nil, errors.New("custom_id is required")
	}
	if (r.Request == nil) == (r.Embed == nil) {
		return nil, errors.New("a row needs one of request and embed")
	}
	if err := core.ValidatePrivacyNeed(r.Privacy); err != nil {
		return nil, err
	}
	return bytes.Clone(line), nil
}

// openAIRow turns one OpenAI batch line into a native row.
func openAIRow(line []byte) (json.RawMessage, error) {
	var in struct {
		CustomID string          `json:"custom_id"`
		Method   string          `json:"method"`
		URL      string          `json:"url"`
		Privacy  json.RawMessage `json:"privacy"` // optional: the row's own requirement, as a call's privacy; null is refused
		Body     json.RawMessage `json:"body"`
	}
	if err := strictJSON(line, &in); err != nil {
		return nil, fmt.Errorf("not an OpenAI batch line: %v", err)
	}
	if in.CustomID == "" {
		return nil, errors.New("custom_id is required")
	}
	if in.Method != "POST" {
		return nil, fmt.Errorf("method must be POST, got %q", in.Method)
	}
	var privacy *core.PrivacyNeed
	if in.Privacy != nil { // a RawMessage keeps a null, so a null privacy is refused here too
		var ok bool
		if privacy, ok = core.DecodePrivacyObject(in.Privacy); !ok {
			return nil, errors.New(core.MsgPrivacyObject)
		}
	}
	if err := core.ValidatePrivacyNeed(privacy); err != nil {
		return nil, err
	}
	row := core.BatchRowIn{CustomID: in.CustomID, Privacy: privacy}
	switch in.URL {
	case "/v1/chat/completions":
		req, _, err := openai.DecodeRequest(in.Body)
		if err != nil {
			return nil, fmt.Errorf("body: %v", err)
		}
		row.Request = req
	case "/v1/embeddings":
		var body struct {
			Input      json.RawMessage `json:"input"`
			Dimensions int             `json:"dimensions"`
		}
		if err := json.Unmarshal(in.Body, &body); err != nil {
			return nil, errors.New("body must be a JSON object with input")
		}
		var one string
		var list []string
		switch {
		case json.Unmarshal(body.Input, &one) == nil && one != "": // null decodes as ""
			list = []string{one}
		case json.Unmarshal(body.Input, &list) == nil && len(list) > 0 && !slices.Contains(list, ""):
		default:
			return nil, errors.New("body.input must be a non-empty string or a list of one or more non-empty strings")
		}
		row.Embed = &core.EmbedRequest{Input: list, Dimensions: body.Dimensions}
	default:
		return nil, fmt.Errorf("url must be /v1/chat/completions or /v1/embeddings, got %q", in.URL)
	}
	return json.Marshal(row)
}
