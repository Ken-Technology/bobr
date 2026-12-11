// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Batch speaks OpenAI's Batch API and the APIs shaped like it. Each line's body is built by a codec of
// the encoder table, and each answer read by it, so a batch row means what a live call means.
type Batch struct{ hc *http.Client }

var _ core.BatchAdapter = (*Batch)(nil)

// NewBatch uses hc, the shared outbound client, for every request.
func NewBatch(hc *http.Client) *Batch {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Batch{hc: hc}
}

// batchCodec is one operation type's entry in the encoder table.
//
// At results time the adapter does not hold the items: Decode gets a BatchItem with only CustomID and Type
// set (the type from the batch's endpoint), unless the entry has an Item, which reads from each line of the
// batch's input file how many inputs the row holds: Decode is then given an embedding item of that many inputs,
// their text not kept. A Response it answers has no SchemaMode, which the live adapter takes from the request;
// the caller, which holds the row's request, sets it.
type batchCodec struct {
	URL     string                                                    // the line's url and the batch's endpoint
	Encode  func(it core.BatchItem, t core.Target) ([]byte, error)    // the line's body
	Decode  func(it core.BatchItem, body []byte, r *core.BatchResult) // a 200 body into r.Response or r.Embed, r.Usage, r.Status and r.Err
	Item    func(body []byte) (int, error)                            // optional: how many inputs a line's body holds, for the item Decode is given
	Error   func(status int, ve *core.VendorError)                    // optional: the type's own rule over classify's error of a line that is not 200
	MaxLine int                                                       // optional: the longest line of an output or error file the type reads; 0 is maxAnswer
}

// batchCodecs is the encoder table, by operation type. Entries are added from init().
var batchCodecs = map[core.OperationType]batchCodec{}

// addBatchCodec adds the entry of one operation type. Adding a type twice panics.
func addBatchCodec(typ core.OperationType, c batchCodec) {
	if _, dup := batchCodecs[typ]; dup {
		panic("openai: the batch codec of " + string(typ) + " is added twice")
	}
	batchCodecs[typ] = c
}

func init() {
	addBatchCodec(core.TypeChat, batchCodec{URL: "/v1/chat/completions", Encode: encodeChatLine, Decode: decodeChatLine})
}

// encodeChatLine is the chat body of a row, as the live adapter sends it.
func encodeChatLine(it core.BatchItem, t core.Target) ([]byte, error) {
	if it.Request == nil {
		return nil, errors.New("a chat row has no request")
	}
	return EncodeRequest(it.Request, t)
}

// decodeChatLine reads a 200 chat answer. An answer the live adapter refuses (no text, a refusal) is errored
// with its error, and keeps its usage: the vendor billed it.
func decodeChatLine(_ core.BatchItem, body []byte, r *core.BatchResult) {
	resp, err := DecodeResponse(body)
	if resp != nil {
		r.Usage = resp.Usage
	}
	if err != nil {
		r.Status, r.Err = "errored", asVendorError(err)
		return
	}
	r.Status, r.Response = "succeeded", resp
}

// asVendorError is err as a *core.VendorError; any other error becomes bad_output.
func asVendorError(err error) *core.VendorError {
	var ve *core.VendorError
	if errors.As(err, &ve) {
		return ve
	}
	return badAnswer(core.ErrBadOutput, "the vendor's answer cannot be read")
}

// Name is "openai".
func (b *Batch) Name() string { return "openai" }

// Defaults are OpenAI's own limits: 50,000 rows and 200 MB a batch, a 24 hour window.
func (b *Batch) Defaults() core.VendorBatch {
	return core.VendorBatch{API: "openai", MaxRows: 50_000, MaxBytes: 200 << 20, WindowHours: 24}
}

// Types are the encoder table's operation types, sorted.
func (b *Batch) Types() []core.OperationType {
	types := make([]core.OperationType, 0, len(batchCodecs))
	for typ := range batchCodecs {
		types = append(types, typ)
	}
	slices.Sort(types)
	return types
}

// refuse is the error of a batch bobr does not send: no request reached the vendor.
func refuse(msg string) *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadRequest, Message: msg}
}

// Submit uploads the items as a JSONL file to {base}/files (or the block's upload_path, with its file_purpose and
// file_name_field) and creates a batch of it at {base}/batches, with the chunk id in its metadata. Each line's
// custom_id is the item's CustomID, bobr's own; nothing else of the caller's is sent. A create the vendor refuses
// deletes the uploaded file.
func (b *Batch) Submit(ctx context.Context, t core.Target, vb core.VendorBatch, chunkID string, items []core.BatchItem) (core.VendorBatchRef, error) {
	if len(items) == 0 {
		return core.VendorBatchRef{}, refuse("bobr: a vendor batch needs at least one row")
	}
	typ := items[0].Type
	for _, it := range items {
		if it.Type != typ {
			return core.VendorBatchRef{}, refuse("bobr: a vendor batch holds one operation type")
		}
	}
	codec, ok := batchCodecs[typ]
	if !ok {
		return core.VendorBatchRef{}, refuse("bobr: this batch API takes no " + cut(string(typ), 40) + " rows")
	}
	overLimit := refuse("bobr: the vendor batch is over its row or byte limit")
	if vb.MaxRows > 0 && len(items) > vb.MaxRows {
		return core.VendorBatchRef{}, overLimit
	}

	// The multipart body is built in one buffer: the purpose, then the file's lines written into it as they
	// are encoded. A chunk is at most vb.MaxBytes, which the planner keeps.
	name := "bobr-" + chunkID + ".jsonl"
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("purpose", cmp.Or(vb.FilePurpose, "batch")); err != nil {
		return core.VendorBatchRef{}, refuse("bobr: the batch file could not be built")
	}
	if vb.FileNameField != "" { // a vendor that wants the file's name as a field of its own
		if err := mw.WriteField(vb.FileNameField, name); err != nil {
			return core.VendorBatchRef{}, refuse("bobr: the batch file could not be built")
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+quoteEscaper.Replace(name)+`"`)
	h.Set("Content-Type", "application/jsonl")
	file, err := mw.CreatePart(h)
	if err != nil {
		return core.VendorBatchRef{}, refuse("bobr: the batch file could not be built")
	}
	start := body.Len()
	lineURL, _ := json.Marshal(codec.URL)
	for _, it := range items {
		line, err := codec.Encode(it, t)
		if err != nil || !json.Valid(line) {
			return core.VendorBatchRef{}, refuse("bobr: row " + cut(it.CustomID, 64) + " could not be encoded")
		}
		id, _ := json.Marshal(it.CustomID)
		for _, part := range [][]byte{[]byte(`{"custom_id":`), id, []byte(`,"method":"POST","url":`), lineURL, []byte(`,"body":`), line, []byte("}\n")} {
			_, _ = file.Write(part)
		}
		if vb.MaxBytes > 0 && int64(body.Len()-start) > vb.MaxBytes {
			return core.VendorBatchRef{}, overLimit
		}
	}
	if err := mw.Close(); err != nil {
		return core.VendorBatchRef{}, refuse("bobr: the batch file could not be built")
	}

	var uploaded struct {
		ID string `json:"id"`
	}
	if _, err := b.send(ctx, t, http.MethodPost, cmp.Or(vb.UploadPath, "/files"), mw.FormDataContentType(), &body, &uploaded); err != nil {
		return core.VendorBatchRef{}, err
	}
	if uploaded.ID == "" {
		return core.VendorBatchRef{}, badAnswer(core.ErrBadOutput, "the vendor's answer to the upload names no file")
	}

	window := vb.WindowHours
	if window == 0 {
		window = 24
	}
	create, err := json.Marshal(map[string]any{
		"input_file_id": uploaded.ID, "endpoint": codec.URL, "completion_window": strconv.Itoa(window) + "h",
		"metadata": map[string]string{"bobr_chunk": chunkID},
	})
	if err != nil {
		return core.VendorBatchRef{}, refuse("bobr: the batch could not be built")
	}
	var created struct {
		ID  string          `json:"id"`
		Job json.RawMessage `json:"job"` // a vendor that wraps the new batch: {"job": {...}, "warning": "..."}
	}
	status, err := b.send(ctx, t, http.MethodPost, "/batches", "application/json", bytes.NewReader(create), &created)
	switch {
	case err != nil && status != 0 && (status < 200 || status > 299):
		// The vendor refused the create: no batch holds the file. A request that got no answer keeps it, since
		// the batch may exist; Find recovers it by its chunk id.
		_, _ = b.send(ctx, t, http.MethodDelete, "/files/"+url.PathEscape(uploaded.ID), "", nil, nil)
		return core.VendorBatchRef{}, err
	case err != nil:
		return core.VendorBatchRef{}, err
	}
	if created.ID == "" {
		var job struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(created.Job, &job) == nil {
			created.ID = job.ID
		}
	}
	if created.ID == "" {
		return core.VendorBatchRef{}, badAnswer(core.ErrBadOutput, "the vendor's answer to the create names no batch")
	}
	return core.VendorBatchRef{ID: created.ID, Files: []string{uploaded.ID}}, nil
}

// quoteEscaper escapes a multipart file name, as mime/multipart does.
var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"")

// batchObject is the part of OpenAI's batch object the adapter reads.
type batchObject struct {
	ID            string          `json:"id"`
	Status        string          `json:"status"`
	Endpoint      string          `json:"endpoint"`
	InputFileID   string          `json:"input_file_id"`
	OutputFileID  string          `json:"output_file_id"`
	ErrorFileID   string          `json:"error_file_id"`
	CreatedAt     json.RawMessage `json:"created_at"` // Unix seconds, or an RFC 3339 time on some vendors; read by created
	Metadata      map[string]any  `json:"metadata"`
	RequestCounts struct {
		Total     int `json:"total"`
		Completed int `json:"completed"`
		Failed    int `json:"failed"`
	} `json:"request_counts"`
	Errors json.RawMessage `json:"errors"` // read by message: OpenAI's list object, or a bare list
	Error  json.RawMessage `json:"error"`  // read by message when errors has no message: one error string
}

// message is the batch's first error message: errors.data's first (OpenAI's list object), else a bare errors list's
// first, else an error string; "" when there is none or the vendor sent another shape, which must not fail a poll.
func (o batchObject) message() string {
	type entry struct {
		Message string `json:"message"`
	}
	var list struct {
		Data []entry `json:"data"`
	}
	var bare []entry
	var one string
	switch {
	case json.Unmarshal(o.Errors, &list) == nil && len(list.Data) > 0:
		return list.Data[0].Message
	case json.Unmarshal(o.Errors, &bare) == nil && len(bare) > 0:
		return bare[0].Message
	case json.Unmarshal(o.Error, &one) == nil:
		return one
	}
	return ""
}

// created is when the batch was made, in Unix seconds: created_at as a number or as an RFC 3339 time; 0 when it is
// neither.
func (o batchObject) created() float64 {
	var secs float64
	if json.Unmarshal(o.CreatedAt, &secs) == nil {
		return secs
	}
	var s string
	if json.Unmarshal(o.CreatedAt, &s) == nil {
		if at, err := time.Parse(time.RFC3339, s); err == nil {
			return float64(at.Unix())
		}
	}
	return 0
}

// batchStates maps OpenAI's batch statuses onto bobr's.
var batchStates = map[string]string{
	"validating": "validating", "in_progress": "running", "finalizing": "ending", "completed": "ended",
	"failed": "failed", "cancelling": "canceling", "cancelled": "canceled", "expired": "expired",
}

// Status reads {base}/batches/{id}. A status bobr does not know reads ending: the next poll reads it again.
// Done counts the rows answered, Failed those that were not, as the vendor's request_counts say.
func (b *Batch) Status(ctx context.Context, t core.Target, ref core.VendorBatchRef) (core.VendorBatchStatus, error) {
	obj, err := b.batch(ctx, t, ref.ID)
	if err != nil {
		return core.VendorBatchStatus{}, err
	}
	state, ok := batchStates[obj.Status]
	if !ok {
		state = "ending"
	}
	st := core.VendorBatchStatus{State: state, Total: obj.RequestCounts.Total, Done: obj.RequestCounts.Completed, Failed: obj.RequestCounts.Failed}
	if msg := obj.message(); msg != "" {
		st.Message = cut(msg, 500)
	}
	return st, nil
}

// batch reads the batch object of id, its status in lower case: some vendors write it in capitals.
func (b *Batch) batch(ctx context.Context, t core.Target, id string) (batchObject, error) {
	var obj batchObject
	_, err := b.send(ctx, t, http.MethodGet, "/batches/"+url.PathEscape(id), "", nil, &obj)
	obj.Status = strings.ToLower(obj.Status)
	return obj, err
}

// Results reads an ended batch's output file and then its error file, always both when set (some vendors
// shaped like OpenAI put errors in the error file of a completed batch), line by line, and calls each with
// every row's result. An error from each stops the read and is answered. For a type whose entry has an Item
// (embeddings, whose answer is checked against the row's input count) it reads the batch's input file first,
// when there is an output file: only a 200 line, which is in it, is checked.
func (b *Batch) Results(ctx context.Context, t core.Target, ref core.VendorBatchRef, each func(core.BatchResult) error) error {
	obj, err := b.batch(ctx, t, ref.ID)
	if err != nil {
		return err
	}
	switch obj.Status {
	case "completed", "expired", "cancelled", "failed":
	default:
		return badAnswer(core.ErrServer, "bobr: the vendor batch has not ended")
	}
	var typ core.OperationType
	var codec batchCodec
	found := false
	for ty, c := range batchCodecs {
		if c.URL == obj.Endpoint {
			typ, codec, found = ty, c, true
		}
	}
	if !found {
		return badAnswer(core.ErrBadOutput, "bobr: the vendor batch's endpoint is not one this adapter reads")
	}
	if codec.Item != nil && obj.OutputFileID != "" {
		input := obj.InputFileID
		if input == "" && len(ref.Files) > 0 {
			input = ref.Files[0]
		}
		counts, err := b.readItems(ctx, t, input, codec.Item)
		if err != nil {
			return err
		}
		decode := codec.Decode
		codec.Decode = func(it core.BatchItem, body []byte, r *core.BatchResult) {
			if n, ok := counts[it.CustomID]; ok {
				it.Embed = &core.EmbedRequest{Input: make([]string, n)}
			}
			decode(it, body, r)
		}
	}
	limit := cmp.Or(codec.MaxLine, maxAnswer)
	for _, id := range []string{obj.OutputFileID, obj.ErrorFileID} {
		if id == "" {
			continue
		}
		if err := b.readResults(ctx, t, id, limit, codec, typ, each); err != nil {
			return err
		}
	}
	return nil
}

// readResults streams one output or error file, lines of at most limit bytes, through resultLine and each.
func (b *Batch) readResults(ctx context.Context, t core.Target, fileID string, limit int, codec batchCodec, typ core.OperationType, each func(core.BatchResult) error) error {
	return b.eachLine(ctx, t, fileID, limit, func(line []byte) error {
		r, err := resultLine(codec, typ, line)
		if err != nil {
			return err
		}
		return each(r)
	})
}

// readItems reads the batch's input file into how many inputs each line holds, by custom_id, as count reads it
// from the line's body. Only the counts are kept. The file is bobr's own, so its lines are within maxAnswer.
func (b *Batch) readItems(ctx context.Context, t core.Target, fileID string, count func(body []byte) (int, error)) (map[string]int, error) {
	if fileID == "" {
		return nil, badAnswer(core.ErrBadOutput, "bobr: the vendor batch names no input file")
	}
	counts := map[string]int{}
	err := b.eachLine(ctx, t, fileID, maxAnswer, func(line []byte) error {
		var l struct {
			CustomID string          `json:"custom_id"`
			Body     json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(line, &l); err != nil || l.CustomID == "" {
			return badAnswer(core.ErrBadOutput, "a line of the vendor batch's input file is not a batch request")
		}
		n, err := count(l.Body)
		if err != nil {
			return badAnswer(core.ErrBadOutput, "a line of the vendor batch's input file is not a batch request")
		}
		counts[l.CustomID] = n
		return nil
	})
	return counts, err
}

// eachLine streams one vendor file and calls fn with each line that is not blank; a line over limit bytes fails
// the read. An error from fn stops the read and is answered.
func (b *Batch) eachLine(ctx context.Context, t core.Target, fileID string, limit int, fn func(line []byte) error) error {
	resp, err := b.do(ctx, t, http.MethodGet, "/files/"+url.PathEscape(fileID)+"/content", "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, err := readAll(resp, maxAnswer)
		if err != nil {
			return err
		}
		return classify(resp.StatusCode, resp.Header, raw)
	}
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, readErr := readLine(br, limit)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			var ve *core.VendorError
			if errors.As(readErr, &ve) {
				return ve
			}
			return transportError(ctx, readErr, true)
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if err := fn(line); err != nil {
				return err
			}
		}
		if readErr != nil {
			return nil
		}
	}
}

// readLine reads one line of at most limit bytes; a longer line answers bad_output.
func readLine(br *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(line)+len(chunk) > limit+1 {
			return nil, badAnswer(core.ErrBadOutput, fmt.Sprintf("a line of the vendor's results file is larger than %d MiB", limit>>20))
		}
		line = append(line, chunk...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// resultLine reads one line of an output or error file. A line it cannot read answers an error of kind
// bad_output (the scheduler retries the whole read).
func resultLine(codec batchCodec, typ core.OperationType, line []byte) (core.BatchResult, error) {
	var l struct {
		CustomID string `json:"custom_id"`
		Response *struct {
			StatusCode int             `json:"status_code"`
			Body       json.RawMessage `json:"body"`
		} `json:"response"`
		Error *struct {
			Code    any    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &l); err != nil || l.CustomID == "" || l.Response == nil && l.Error == nil {
		return core.BatchResult{}, badAnswer(core.ErrBadOutput, "a line of the vendor's results file is not a batch result")
	}
	r := core.BatchResult{CustomID: l.CustomID}
	switch {
	case l.Error != nil:
		msg := cut(l.Error.Message, 500)
		switch code, _ := l.Error.Code.(string); code {
		case "batch_expired":
			r.Status, r.Err = "expired", &core.VendorError{Kind: core.ErrExpired, Message: msg}
		case "batch_cancelled":
			r.Status, r.Err = "canceled", &core.VendorError{Kind: core.ErrCanceled, Message: msg}
		default:
			r.Status, r.Err = "errored", &core.VendorError{Kind: core.ErrServer, Message: msg}
		}
	// A status of 0 is no HTTP status: some vendors write it on a line that succeeded. The body decides, as for a
	// 200: a body that is not an answer is errored by the codec.
	case l.Response.StatusCode == http.StatusOK || l.Response.StatusCode == 0:
		codec.Decode(core.BatchItem{CustomID: l.CustomID, Type: typ}, l.Response.Body, &r)
	default:
		r.Status, r.Err = "errored", classify(l.Response.StatusCode, nil, l.Response.Body)
		if codec.Error != nil {
			codec.Error(l.Response.StatusCode, r.Err)
		}
	}
	return r, nil
}

// Cancel asks the vendor to cancel the batch: POST {base}/batches/{id}/cancel.
func (b *Batch) Cancel(ctx context.Context, t core.Target, ref core.VendorBatchRef) error {
	_, err := b.send(ctx, t, http.MethodPost, "/batches/"+url.PathEscape(ref.ID)+"/cancel", "", nil, nil)
	return err
}

// findPages is the most pages of findLimit batches Find reads.
const findPages = 10

// findLimit is the limit Find asks each page of the vendor's batch list for.
const findLimit = 100

// Find lists the vendor's batches newest first, stops at the first created before since (to the second, as the
// vendor stamps them), and answers the one whose metadata.bobr_chunk is chunkID, or nil. A batch with no
// created_at is read past, not stopped at. When findPages pages do not reach since, it answers an error, not
// nil: the batch may be further back, and a nil would send the chunk again and pay for it twice. A vendor that
// answers a bare list instead of a list object gives no order and no next page: Find reads all of it, skipping
// the batches created before since without stopping there, and when the chunk is not in a list of findLimit or
// more batches it answers the same error, as the list may be cut at the limit. An empty chunkID answers nil at
// once: it would match a batch that is not bobr's. rows is not used by this API.
func (b *Batch) Find(ctx context.Context, t core.Target, chunkID string, since time.Time, rows int) (*core.VendorBatchRef, error) {
	if chunkID == "" {
		return nil, nil
	}
	after := ""
	for range findPages {
		path := "/batches?limit=" + strconv.Itoa(findLimit)
		if after != "" {
			path += "&after=" + url.QueryEscape(after)
		}
		var page struct {
			Data    []batchObject `json:"data"`
			HasMore bool          `json:"has_more"`
			LastID  string        `json:"last_id"`
		}
		var raw json.RawMessage
		if _, err := b.send(ctx, t, http.MethodGet, path, "", nil, &raw); err != nil {
			return nil, err
		}
		// OpenAI answers a list object; some vendors shaped like it answer a bare list, which is all one page.
		bare := false
		if json.Unmarshal(raw, &page) != nil {
			if json.Unmarshal(raw, &page.Data) != nil {
				return nil, badAnswer(core.ErrBadOutput, "the vendor's answer is not the JSON object of its batch API")
			}
			bare = true
		}
		for _, obj := range page.Data {
			if at := obj.created(); !since.IsZero() && at > 0 && at < float64(since.Unix()) {
				if bare {
					continue
				}
				return nil, nil
			}
			if chunk, _ := obj.Metadata["bobr_chunk"].(string); chunk == chunkID && obj.ID != "" {
				ref := &core.VendorBatchRef{ID: obj.ID}
				if obj.InputFileID != "" {
					ref.Files = []string{obj.InputFileID}
				}
				return ref, nil
			}
		}
		if bare && len(page.Data) >= findLimit {
			return nil, errFindIncomplete
		}
		if bare || !page.HasMore {
			return nil, nil
		}
		after = page.LastID
		if after == "" && len(page.Data) > 0 {
			after = page.Data[len(page.Data)-1].ID
		}
		if after == "" {
			return nil, errFindIncomplete
		}
	}
	return nil, errFindIncomplete
}

// errFindIncomplete is Find's answer when the vendor's batch list was not read back to since: findPages pages did
// not reach it, or a bare list was as long as the limit asked for.
var errFindIncomplete = errors.New("the vendor's batch list was not read back to the chunk's creation: bobr reads at most " +
	strconv.Itoa(findPages) + " pages of " + strconv.Itoa(findLimit) + " batches, and a bare list of " + strconv.Itoa(findLimit) + " may be cut")

// Delete deletes the batch's files: those of ref (its input file) and the output and error files the vendor
// names for it. A file or batch already gone is fine. Every file is tried; the first other error is answered.
func (b *Batch) Delete(ctx context.Context, t core.Target, ref core.VendorBatchRef) error {
	files := slices.Clone(ref.Files)
	var first error
	obj, err := b.batch(ctx, t, ref.ID)
	switch {
	case err == nil:
		files = append(files, obj.InputFileID, obj.OutputFileID, obj.ErrorFileID)
	case !gone(err):
		first = err
	}
	var done []string
	for _, id := range files {
		if id == "" || slices.Contains(done, id) {
			continue
		}
		done = append(done, id)
		if _, err := b.send(ctx, t, http.MethodDelete, "/files/"+url.PathEscape(id), "", nil, nil); err != nil && !gone(err) && first == nil {
			first = err
		}
	}
	return first
}

// gone reports whether err is the vendor's 404.
func gone(err error) bool {
	var ve *core.VendorError
	return errors.As(err, &ve) && ve.HTTPStatus == http.StatusNotFound
}

// do sends one request to t.BaseURL (trailing "/" trimmed) + path, with the headers in newRequest's order:
// Content-Type when given, Accept, the vendor key and t.Headers. Its error is a *core.VendorError.
func (b *Batch) do(ctx context.Context, t core.Target, method, path, contentType string, body io.Reader) (*http.Response, error) {
	hr, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(t.BaseURL, "/")+path, body)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	if contentType != "" {
		hr.Header.Set("Content-Type", contentType)
	}
	hr.Header.Set("Accept", "application/json")
	setVendorHeaders(hr.Header, t)
	resp, err := b.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	return resp, nil
}

// readAll reads resp's body, at most limit bytes, and closes it. Its error is a *core.VendorError.
func readAll(resp *http.Response, limit int) ([]byte, error) {
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, transportError(resp.Request.Context(), err, true)
	}
	if len(raw) > limit {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 32 MiB"}
	}
	return raw, nil
}

// send makes one request and reads its answer into out (when out is set). It answers the vendor's status (0
// when none came) and, for an answer that is not 2xx, the error classify makes of it.
func (b *Batch) send(ctx context.Context, t core.Target, method, path, contentType string, body io.Reader, out any) (int, error) {
	resp, err := b.do(ctx, t, method, path, contentType, body)
	if err != nil {
		return 0, err
	}
	raw, err := readAll(resp, maxAnswer)
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, classify(resp.StatusCode, resp.Header, raw)
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return resp.StatusCode, badAnswer(core.ErrBadOutput, "the vendor's answer is not the JSON object of its batch API")
	}
	return resp.StatusCode, nil
}
