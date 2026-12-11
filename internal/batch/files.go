// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The Files part: OpenAI's Files API for batch input. An upload is read line by line into a new draft job of
// source openai; output and error files are built from the job's rows each time they are read, never stored.

func init() {
	registerPart(func(e *Env, p *api.BatchParts) error {
		p.Files = &files{e: e, parts: p}
		return nil
	})
}

// files is the BatchFiles part: OpenAI file uploads into draft jobs, file objects and contents. Its batch
// methods are in openai_batches.go.
type files struct {
	e     *Env
	parts *api.BatchParts // read Jobs at call time
}

var _ core.BatchFiles = (*files)(nil)

// The limits and names of the Files API.
const (
	maxFileBytes    = 200 << 20 // bytes per uploaded file
	maxLineBytes    = 1 << 20   // bytes per line, its newline not counted
	pageRowsMax     = 1_000     // rows handed to Jobs.AddRows at once
	pageBytesMax    = 16 << 20  // bytes of lines handed to Jobs.AddRows at once
	fileDays        = 30        // an input file object expires this many days after its upload
	maxFilename     = 255       // bytes of a file name kept
	defaultFilename = "upload.jsonl"
	purposeBatch    = "batch"
	purposeOutput   = "batch_output"
	urlChat         = "/v1/chat/completions"
	urlEmbeddings   = "/v1/embeddings"
	inputPrefix     = "file-"
	outputPrefix    = "file-out-"
	errorPrefix     = "file-err-"
	cleanupTimeout  = 30 * time.Second
)

// The fixed messages of the Files API.
const (
	msgNoOperation   = "name the operation in the X-Bobr-Operation header: a batch job runs one registered operation"
	msgInputDownload = "Not allowed to download files of purpose: batch."
	msgOutputDelete  = "output and error files are built from the job's results; they are deleted with them"
	msgTextDeleted   = "a sensitive job's answer is served once"
	msgExpired       = "This request could not be executed before the completion window expired."
	msgCancelled     = "This request was cancelled."
)

func (f *files) UploadFile(ctx context.Context, p core.Principal, in core.FileUpload) (*core.BatchFile, error) {
	if in.Purpose != purposeBatch {
		return nil, core.Errorf(core.ErrInvalid, "purpose must be batch")
	}
	opName := strings.TrimSpace(in.Operation)
	if opName == "" {
		return nil, core.Errorf(core.ErrInvalid, msgNoOperation)
	}
	jobs := f.parts.Jobs
	if jobs == nil {
		return nil, store.ErrNotBuilt
	}
	snap, err := f.e.Registry.Snapshot(p.Project)
	if err != nil {
		return nil, err
	}
	// The create checks the operation (registered, not no_batch, chat or embedding) before anything is stored;
	// its type here is only read to check each line's url.
	typ := opType(snap.Operations[opName])
	job, _, err := jobs.Create(ctx, p, core.BatchJobCreate{Spec: core.BatchJobSpec{Operation: opName}},
		core.CreateOptions{Source: core.JobSourceOpenAI})
	if err != nil {
		return nil, err
	}
	rows, size, err := f.readRows(ctx, p, jobs, job.ID, opName, typ, in.Body)
	if err == nil {
		err = unchangedDraft(ctx, p, jobs, job.ID, rows)
	}
	if err != nil {
		f.dropDraft(ctx, p.Project, job.ID)
		return nil, err
	}
	now := f.e.Clock.Now().UTC()
	row := core.BatchFileRow{ID: inputPrefix + core.NewID(), Project: p.Project, CreatedBy: p.Name, CreatedByKind: p.Kind,
		Purpose: purposeBatch, Filename: fileName(in.Filename), Bytes: size, JobID: job.ID, CreatedAt: now,
		ExpiresAt: now.AddDate(0, 0, fileDays)}
	if err := f.e.Store.PutBatchFile(ctx, row); err != nil {
		f.dropDraft(ctx, p.Project, job.ID)
		return nil, err
	}
	return inputObject(&row), nil
}

// unchangedDraft checks that an upload's draft is still a draft holding only the file's rows. Its key sees it while
// the file is read and may start, cancel or add to it meanwhile; it is then no longer the job the file holds.
func unchangedDraft(ctx context.Context, p core.Principal, jobs core.Jobs, jobID string, rows int64) error {
	job, err := jobs.Get(ctx, p, jobID)
	if err != nil {
		return err
	}
	if job.State != core.JobDraft || job.Counts.Total != rows {
		return core.Errorf(core.ErrConflict, "batch job %s was started, canceled or given other rows while the file was read", jobID)
	}
	return nil
}

// readRows reads body line by line into the draft job, a page of rows at a time, and answers the rows stored and the
// bytes read. Any refused line, a custom id seen twice, a file with no line, or a read fault is an error; the caller
// then deletes the draft.
func (f *files) readRows(ctx context.Context, p core.Principal, jobs core.Jobs, jobID, op string, typ core.OperationType,
	body io.Reader) (int64, int64, error) {
	lr := newLineReader(body, maxFileBytes)
	page := make([]core.BatchRowIn, 0, 64)
	seen := map[string]int{} // the page's custom ids, by line
	pageBytes, total := 0, int64(0)
	flush := func() error {
		if len(page) == 0 {
			return nil
		}
		added, err := jobs.AddRows(ctx, p, jobID, page)
		if err != nil {
			return err
		}
		if added.Skipped > 0 {
			return core.Errorf(core.ErrInvalid, "a custom_id appears more than once in the file")
		}
		total += int64(added.Added)
		page, pageBytes = page[:0], 0
		clear(seen)
		return nil
	}
	for {
		line, err := lr.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, 0, err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		row, err := decodeLine(lr.n, line, op, typ)
		if err != nil {
			return 0, 0, err
		}
		if first, ok := seen[row.CustomID]; ok {
			return 0, 0, core.Errorf(core.ErrInvalid, "line %d: custom_id %s appears more than once in the file (first on line %d)",
				lr.n, row.CustomID, first)
		}
		seen[row.CustomID] = lr.n
		page = append(page, row)
		pageBytes += len(line)
		if len(page) >= pageRowsMax || pageBytes >= pageBytesMax {
			if err := flush(); err != nil {
				return 0, 0, err
			}
		}
	}
	if err := flush(); err != nil {
		return 0, 0, err
	}
	if total == 0 {
		return 0, 0, core.Errorf(core.ErrInvalid, "the file has no lines: send one request per line")
	}
	return total, lr.bytes, nil
}

// dropDraft deletes the draft job of a refused upload, with its rows and events, under a context that outlives
// the request, so a client that hangs up leaves nothing behind.
func (f *files) dropDraft(ctx context.Context, project, jobID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if err := f.e.Store.DeleteDraftJob(ctx, project, jobID); err != nil && !errors.Is(err, core.ErrNotFound) {
		f.e.Log.Warn("batch: the draft of a refused upload was not deleted", "job", jobID, "err", err)
	}
}

func (f *files) GetFile(ctx context.Context, p core.Principal, fileID string) (*core.BatchFile, error) {
	if jobID, output, ok := outputID(fileID); ok {
		job, err := f.builtJob(ctx, p, fileID, jobID, output)
		if err != nil {
			return nil, err
		}
		return outputObject(job, fileID, output), nil
	}
	row, err := f.inputFile(ctx, p, fileID)
	if err != nil {
		return nil, err
	}
	return inputObject(row), nil
}

func (f *files) FileContent(ctx context.Context, p core.Principal, fileID string, w io.Writer) error {
	jobID, output, ok := outputID(fileID)
	if !ok {
		if _, err := f.inputFile(ctx, p, fileID); err != nil {
			return err
		}
		return core.Errorf(core.ErrInvalid, msgInputDownload)
	}
	job, err := f.builtJob(ctx, p, fileID, jobID, output)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	if output {
		err = f.writeOutput(ctx, p, job, bw)
	} else {
		err = f.writeErrors(ctx, p, job, bw)
	}
	if err != nil {
		return err
	}
	return bw.Flush()
}

// writeOutput writes one line per succeeded row of job, in sequence order, a page of results at a time. It reads
// through the jobs part, so a sensitive row's text goes with this read.
func (f *files) writeOutput(ctx context.Context, p core.Principal, job *core.BatchJob, w io.Writer) error {
	jobs := f.parts.Jobs
	if jobs == nil {
		return store.ErrNotBuilt
	}
	model := f.modelOf(job)
	created := endedAt(job).Unix()
	after := ""
	for {
		page, err := jobs.Results(ctx, p, job.ID, core.ResultFilter{State: core.RowSucceeded, After: after, Limit: core.BatchMaxResultsPage})
		if err != nil {
			return err
		}
		for _, r := range page.Results {
			if err := writeLine(w, job.ID, r, model, created); err != nil {
				return err
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		after = page.NextCursor
	}
}

// writeErrors writes one line per failed or canceled row of job, in sequence order: the two states are read a
// page at a time each and merged by sequence. An error line holds no row text, so no sealed field is opened, but
// the read still deletes a sensitive row's text, so a sensitive job's error file goes only to its creator.
func (f *files) writeErrors(ctx context.Context, p core.Principal, job *core.BatchJob, w io.Writer) error {
	if err := sensitiveRead(ctx, f.e.Store, p, job); err != nil {
		return err
	}
	failed := &rowStream{st: f.e.Store, project: p.Project, jobID: job.ID, state: core.RowFailed}
	canceled := &rowStream{st: f.e.Store, project: p.Project, jobID: job.ID, state: core.RowCanceled}
	for {
		a, err := failed.peek(ctx)
		if err != nil {
			return err
		}
		b, err := canceled.peek(ctx)
		if err != nil {
			return err
		}
		var r core.BatchRow
		switch {
		case a == nil && b == nil:
			return nil
		case b == nil || a != nil && a.Seq < b.Seq:
			r = failed.pop()
		default:
			r = canceled.pop()
		}
		res := core.BatchRowResult{CustomID: r.CustomID, State: r.State, Error: &core.BatchRowError{Kind: r.ErrorKind, Message: r.ErrorMessage}}
		if err := writeLine(w, job.ID, res, "", 0); err != nil {
			return err
		}
	}
}

// rowStream pages through a job's rows of one state in sequence order, one page held at a time.
type rowStream struct {
	st             core.Store
	project, jobID string
	state          core.RowState
	page           []core.BatchRow
	after          string
	done           bool
}

// peek answers the stream's next row, reading the next page when the one held is used up; nil at the end.
func (s *rowStream) peek(ctx context.Context) (*core.BatchRow, error) {
	for len(s.page) == 0 && !s.done {
		page, next, err := s.st.BatchResults(ctx, s.project, s.jobID, core.ResultFilter{State: s.state, After: s.after, Limit: core.BatchMaxResultsPage}, nil)
		if err != nil {
			return nil, err
		}
		s.page, s.after, s.done = page, next, next == ""
	}
	if len(s.page) == 0 {
		return nil, nil
	}
	return &s.page[0], nil
}

// pop takes the row peek answered.
func (s *rowStream) pop() core.BatchRow {
	r := s.page[0]
	s.page = s.page[1:]
	return r
}

func (f *files) DeleteFile(ctx context.Context, p core.Principal, fileID string) error {
	if jobID, _, ok := outputID(fileID); ok {
		jobs := f.parts.Jobs
		if jobs == nil {
			return store.ErrNotBuilt
		}
		if _, err := jobs.Get(ctx, p, jobID); err != nil {
			return asFileError(err, fileID)
		}
		return core.Errorf(core.ErrInvalid, msgOutputDelete)
	}
	row, err := f.inputFile(ctx, p, fileID)
	if err != nil {
		return err
	}
	if !(row.CreatedBy == p.Name && row.CreatedByKind == p.Kind) && !api.RoleAtLeast(p.Role, core.RoleChange) {
		return core.Errorf(core.ErrNotCreator, "deleting a file another key uploaded needs role change")
	}
	if row.JobID != "" {
		// A job still a draft goes with its file; a started job runs on, and only the file row goes.
		err := f.e.Store.DeleteDraftJob(ctx, p.Project, row.JobID)
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, core.ErrConflict) && !errors.Is(err, core.ErrNotFound):
			return err
		}
	}
	return f.e.Store.DeleteBatchFile(ctx, p.Project, fileID)
}

// inputFile reads an uploaded file p may see: its uploader's, or any of the project's for role read and above.
// One it may not see is not found, the same as one that does not exist, and so is an id that is not inputPrefix and
// a UUID: no upload has one, and Postgres would refuse some (a NUL byte) as an error, not as no row.
func (f *files) inputFile(ctx context.Context, p core.Principal, fileID string) (*core.BatchFileRow, error) {
	if id, ok := strings.CutPrefix(fileID, inputPrefix); !ok || !core.ValidID(id) {
		return nil, fileMissing(fileID)
	}
	row, err := f.e.Store.GetBatchFile(ctx, p.Project, fileID)
	if err != nil {
		return nil, err
	}
	if !api.RoleAtLeast(p.Role, core.RoleRead) && !(row.CreatedBy == p.Name && row.CreatedByKind == p.Kind) {
		return nil, fileMissing(fileID)
	}
	return row, nil
}

// builtJob reads the job of an output (output true) or error file p may see, and checks that the file exists.
func (f *files) builtJob(ctx context.Context, p core.Principal, fileID, jobID string, output bool) (*core.BatchJob, error) {
	jobs := f.parts.Jobs
	if jobs == nil {
		return nil, store.ErrNotBuilt
	}
	job, err := jobs.Get(ctx, p, jobID)
	if err != nil {
		return nil, asFileError(err, fileID)
	}
	out, errs := batchOutputFiles(*job)
	if output && out != fileID || !output && errs != fileID {
		return nil, fileMissing(fileID)
	}
	return job, nil
}

// modelOf is the model job's operation resolves to now, on the registry's snapshot, with the stable variant so
// two reads name the same model; "" when it does not resolve.
func (f *files) modelOf(job *core.BatchJob) string {
	snap, err := f.e.Registry.Snapshot(job.Project)
	if err != nil {
		return ""
	}
	res, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: job.Project, Operation: job.Operation,
		Type: opType(snap.Operations[job.Operation]), Fallback: true})
	if err != nil {
		return ""
	}
	return res.ModelName
}

func fileMissing(fileID string) error {
	return core.Errorf(core.ErrNotFound, "file %s does not exist", fileID)
}

// asFileError names the file in a job read's not found, and passes any other error.
func asFileError(err error, fileID string) error {
	if errors.Is(err, core.ErrNotFound) {
		return fileMissing(fileID)
	}
	return err
}

// outputID reads an output or error file id: the job id and whether it is the output file.
func outputID(fileID string) (jobID string, output, ok bool) {
	if id, found := strings.CutPrefix(fileID, outputPrefix); found {
		return id, true, true
	}
	if id, found := strings.CutPrefix(fileID, errorPrefix); found {
		return id, false, true
	}
	return "", false, false
}

// batchOutputFiles names a job's output and error files: "" for one that does not exist yet (the job is not
// terminal, or has no row of that kind). Task 15 uses it for output_file_id and error_file_id.
func batchOutputFiles(job core.BatchJob) (output, errors string) {
	if job.State != core.JobCompleted && job.State != core.JobCanceled {
		return "", ""
	}
	if job.Counts.Succeeded > 0 {
		output = outputPrefix + job.ID
	}
	if job.Counts.Failed+job.Counts.Canceled > 0 {
		errors = errorPrefix + job.ID
	}
	return output, errors
}

// inputObject is the file object of an uploaded file.
func inputObject(r *core.BatchFileRow) *core.BatchFile {
	out := &core.BatchFile{ID: r.ID, Object: "file", Bytes: r.Bytes, CreatedAt: r.CreatedAt.Unix(), Filename: r.Filename, Purpose: r.Purpose}
	if !r.ExpiresAt.IsZero() {
		exp := r.ExpiresAt.Unix()
		out.ExpiresAt = &exp
	}
	return out
}

// outputObject is the file object of a job's output (output true) or error file: no bytes (it is built on read),
// created at the job's end, expiring with its results.
func outputObject(job *core.BatchJob, fileID string, output bool) *core.BatchFile {
	kind := "error"
	if output {
		kind = "output"
	}
	out := &core.BatchFile{ID: fileID, Object: "file", CreatedAt: endedAt(job).Unix(),
		Filename: "batch_" + job.ID + "_" + kind + ".jsonl", Purpose: purposeOutput}
	if job.ResultsExpireAt != nil {
		exp := job.ResultsExpireAt.Unix()
		out.ExpiresAt = &exp
	}
	return out
}

// endedAt is when job ended, or its create while it has not.
func endedAt(job *core.BatchJob) time.Time {
	if job.EndedAt != nil {
		return *job.EndedAt
	}
	return job.CreatedAt
}

// fileName is the name an upload keeps: its text with invalid bytes and control characters dropped, cut to 255
// bytes at a character boundary; upload.jsonl when nothing is left.
func fileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	for len(name) > maxFilename {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	if strings.TrimSpace(name) == "" {
		return defaultFilename
	}
	return name
}

// lineReader reads an upload line by line, counting its bytes, and refuses a line or a file over its limit as soon
// as the byte past the limit is read.
type lineReader struct {
	r     *bufio.Reader
	buf   []byte
	n     int   // the number of the line next answered, from 1
	bytes int64 // bytes read so far
	max   int64 // the file's limit
}

func newLineReader(r io.Reader, max int64) *lineReader {
	return &lineReader{r: bufio.NewReaderSize(r, 64<<10), max: max}
}

// next answers the next line without its newline, or io.EOF after the last. The line is valid until the next call.
func (lr *lineReader) next() ([]byte, error) {
	lr.buf = lr.buf[:0]
	for {
		chunk, err := lr.r.ReadSlice('\n')
		lr.bytes += int64(len(chunk))
		if lr.bytes > lr.max {
			return nil, fmt.Errorf("the file is larger than 200 MiB: %w", core.ErrTooLarge)
		}
		lr.buf = append(lr.buf, chunk...)
		content := len(lr.buf)
		if content > 0 && lr.buf[content-1] == '\n' {
			content--
		}
		if content > maxLineBytes {
			return nil, core.Errorf(core.ErrInvalid, "line %d is longer than 1 MiB", lr.n+1)
		}
		switch {
		case err == nil:
			lr.n++
			return lr.buf[:content], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			if len(lr.buf) == 0 {
				return nil, io.EOF
			}
			lr.n++
			return lr.buf, nil
		case errors.Is(err, core.ErrTooLarge): // the reader's own size limit: its error says which
			return nil, err
		default:
			return nil, readFault{cause: err}
		}
	}
}

// readFault is a fault reading the upload: invalid, with its cause kept for errors.Is and errors.As (a size limit
// of the body the cause is, for one).
type readFault struct{ cause error }

func (e readFault) Error() string   { return "the file could not be read: " + e.cause.Error() }
func (e readFault) Unwrap() []error { return []error{core.ErrInvalid, e.cause} }

// lineKeys are the keys of a line, each required; optionalLineKeys may be there too.
var (
	lineKeys         = []string{"custom_id", "method", "url", "body"}
	optionalLineKeys = []string{"privacy"}
)

// decodeLine reads line n of an upload for a job of operation op of type typ: a JSON object with custom_id,
// method POST, url the operation type's batch url, and the body that url takes, and optionally privacy, the
// object a call's privacy is. The body's model is not kept: the operation picks the model. Each error names the
// line and what is wrong.
func decodeLine(n int, line []byte, op string, typ core.OperationType) (core.BatchRowIn, error) {
	bad := func(format string, args ...any) (core.BatchRowIn, error) {
		return core.BatchRowIn{}, core.Errorf(core.ErrInvalid, "line %d: "+format, append([]any{n}, args...)...)
	}
	if !utf8.Valid(line) { // json.Unmarshal would turn each bad byte into U+FFFD and keep a custom_id the caller never sent
		return bad("not valid UTF-8")
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(line, &top) != nil || top == nil {
		return bad("not a JSON object")
	}
	for k := range top {
		if !isLineKey(k) {
			return bad("unknown key %q: a line holds custom_id, method, url and body, and may hold privacy", cut(k, 64))
		}
	}
	var customID, method, url string
	for _, k := range lineKeys {
		if raw := top[k]; len(raw) == 0 || string(raw) == "null" {
			return bad("%s is required", k)
		}
	}
	if json.Unmarshal(top["custom_id"], &customID) != nil || customID == "" || !isText(customID, maxTextField) {
		return bad("custom_id must be 1 to 256 characters of text")
	}
	if json.Unmarshal(top["method"], &method) != nil || method != "POST" {
		return bad("method must be POST")
	}
	if json.Unmarshal(top["url"], &url) != nil || url != urlChat && url != urlEmbeddings {
		return bad("url must be %s or %s", urlChat, urlEmbeddings)
	}
	want := urlChat
	if typ == core.TypeEmbedding {
		want = urlEmbeddings
	}
	if url != want {
		return bad("url %s does not match operation %s, which is %s: its lines use %s", url, op, typ, want)
	}
	row := core.BatchRowIn{CustomID: customID}
	if raw, ok := top["privacy"]; ok {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&row.Privacy) != nil {
			return bad("privacy must be an object of zdr, no_training and regions, as a call's privacy")
		}
		// The page's row checks check it again; here a bad label names its line.
		if err := core.ValidatePrivacyNeed(row.Privacy); err != nil {
			return bad("%v", err)
		}
	}
	if typ == core.TypeEmbedding {
		req, err := decodeEmbedBody(top["body"])
		if err != nil {
			return bad("body: %v", err)
		}
		row.Embed = req
		return row, nil
	}
	req, _, err := openai.DecodeRequest(top["body"])
	if err != nil {
		return bad("body: %v", err)
	}
	if req.Stream {
		return bad("body: stream must not be true in a batch line")
	}
	row.Request = req
	return row, nil
}

func isLineKey(k string) bool {
	return slices.Contains(lineKeys, k) || slices.Contains(optionalLineKeys, k)
}

// The embeddings route's limits, copied: its decoder is unexported in package api.
const (
	maxEmbedInputs     = 2048
	maxEmbedDimensions = 65536
)

// decodeEmbedBody reads the body of an embeddings line by the embeddings route's rules: input a non-empty string
// or a non-empty array of at most 2048 non-empty strings, dimensions an integer from 1 to 65536, encoding_format
// float (the output file writes numbers, so base64 is refused here), other keys ignored. Its error text never
// quotes the body.
func decodeEmbedBody(body []byte) (*core.EmbedRequest, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, errors.New("the body must be a JSON object")
	}
	input, err := embedInput(top)
	if err != nil {
		return nil, err
	}
	req := &core.EmbedRequest{Input: input}
	if raw, ok := embedField(top, "dimensions"); ok &&
		(json.Unmarshal(raw, &req.Dimensions) != nil || req.Dimensions < 1 || req.Dimensions > maxEmbedDimensions) {
		return nil, errors.New("dimensions must be an integer from 1 to 65536")
	}
	var encoding string
	if raw, ok := embedField(top, "encoding_format"); ok && (json.Unmarshal(raw, &encoding) != nil || encoding != "float") {
		return nil, errors.New("encoding_format must be float in a batch line: the output file writes numbers")
	}
	return req, nil
}

// embedInput reads input: a non-empty string, or a non-empty array of at most 2048 non-empty strings. Token
// arrays (numbers, or arrays of them) are not taken.
func embedInput(top map[string]json.RawMessage) ([]string, error) {
	notText := errors.New("input must be a string or an array of strings")
	raw, ok := embedField(top, "input")
	if !ok {
		return nil, notText
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) != nil || s == "" {
			return nil, notText
		}
		return []string{s}, nil
	case '[':
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
			return nil, notText
		}
		if len(items) > maxEmbedInputs {
			return nil, errors.New("input must hold at most 2048 texts")
		}
		texts := make([]string, len(items))
		for i, item := range items {
			item = bytes.TrimSpace(item)
			switch {
			case len(item) > 0 && (item[0] == '[' || item[0] == '-' || item[0] >= '0' && item[0] <= '9'):
				return nil, errors.New("send input as text")
			case len(item) == 0 || item[0] != '"' || json.Unmarshal(item, &texts[i]) != nil || texts[i] == "":
				return nil, notText
			}
		}
		return texts, nil
	}
	return nil, notText
}

// embedField is top[key] with its spaces trimmed; false when the key is absent or null.
func embedField(top map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	raw := bytes.TrimSpace(top[key])
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, false
	}
	return raw, true
}

// lineID is the 24 hex digits of a row's output or error line: the first 12 bytes of the SHA-256 of
// "<job id>:<custom_id>", the same on every read.
func lineID(jobID, customID string) string {
	sum := sha256.Sum256([]byte(jobID + ":" + customID))
	return hex.EncodeToString(sum[:12])
}

// outputLine is one line of an output or error file, in OpenAI's batch output shape.
type outputLine struct {
	ID       string          `json:"id"`
	CustomID string          `json:"custom_id"`
	Response *outputResponse `json:"response"`
	Error    *outputError    `json:"error"`
}

type outputResponse struct {
	StatusCode int             `json:"status_code"`
	RequestID  string          `json:"request_id"`
	Body       json.RawMessage `json:"body"`
}

type outputError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// resultLine is the line of one row result of job jobID: an output line for a succeeded row (its answer, or the
// text_deleted error once an earlier read took a sensitive row's text), an error line for a failed or canceled
// row. A chat answer's body names model, or the response's vendor model when model is "", and created.
func resultLine(jobID string, r core.BatchRowResult, model string, created int64) ([]byte, error) {
	hexID := lineID(jobID, r.CustomID)
	line := outputLine{ID: "batch_req_" + hexID, CustomID: r.CustomID}
	switch {
	case r.State == core.RowSucceeded && !r.TextDeleted && r.Response != nil:
		name := model
		if name == "" {
			name = r.Response.VendorModel
		}
		body, err := openai.EncodeResponse(r.Response, name, created)
		if err != nil {
			return nil, fmt.Errorf("the answer of row %q does not encode", r.CustomID)
		}
		line.Response = &outputResponse{StatusCode: 200, RequestID: hexID, Body: body}
	case r.State == core.RowSucceeded && !r.TextDeleted && r.Embedding != nil:
		body, err := embeddingBody(r, model)
		if err != nil {
			return nil, fmt.Errorf("the answer of row %q does not encode", r.CustomID)
		}
		line.Response = &outputResponse{StatusCode: 200, RequestID: hexID, Body: body}
	case r.State == core.RowSucceeded:
		line.Error = &outputError{Code: "text_deleted", Message: msgTextDeleted}
	case r.State == core.RowCanceled:
		line.Error = &outputError{Code: "batch_cancelled", Message: msgCancelled}
	default:
		e := core.BatchRowError{}
		if r.Error != nil {
			e = *r.Error
		}
		if e.Kind == core.ErrExpired {
			line.Error = &outputError{Code: "batch_expired", Message: msgExpired}
		} else {
			line.Error = &outputError{Code: string(e.Kind), Message: e.Message}
		}
	}
	return json.Marshal(line)
}

// embeddingBody is an embedding answer as the embeddings route answers it, naming model, or the last attempt's
// vendor model when model is "".
func embeddingBody(r core.BatchRowResult, model string) ([]byte, error) {
	if model == "" && len(r.Attempts) > 0 {
		model = r.Attempts[len(r.Attempts)-1].VendorModel
	}
	type datum struct {
		Object    string    `json:"object"`
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	type usage struct {
		PromptTokens int64 `json:"prompt_tokens"`
		TotalTokens  int64 `json:"total_tokens"`
	}
	data := make([]datum, len(r.Embedding.Vectors))
	for i, v := range r.Embedding.Vectors {
		data[i] = datum{Object: "embedding", Index: i, Embedding: v}
	}
	in := r.Embedding.Usage.InputTokens
	return json.Marshal(struct {
		Object string  `json:"object"`
		Data   []datum `json:"data"`
		Model  string  `json:"model"`
		Usage  usage   `json:"usage"`
	}{"list", data, model, usage{in, in}})
}

// writeLine writes the line of one row result and its newline.
func writeLine(w io.Writer, jobID string, r core.BatchRowResult, model string, created int64) error {
	b, err := resultLine(jobID, r, model, created)
	if err != nil {
		return err
	}
	if _, err := w.Write(append(b, '\n')); err != nil {
		return err
	}
	return nil
}
