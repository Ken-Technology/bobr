// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Batch speaks Anthropic's Message Batches API. Each request is built by EncodeRequest and each answer read
// by DecodeResponse, so a batch row means what a live call means.
type Batch struct{ hc *http.Client }

var _ core.BatchAdapter = (*Batch)(nil)

// NewBatch takes the shared outbound client (outbound.NewClient: no redirects, the outbound address rule).
func NewBatch(hc *http.Client) *Batch {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Batch{hc: hc}
}

// The limits of the Message Batches API and of what the adapter reads.
const (
	batchMaxRows   = 100_000
	batchMaxBytes  = 256_000_000
	batchWindow    = 24      // hours, fixed by the API
	batchMaxJSON   = 4 << 20 // a create, get, list or cancel answer
	batchMaxError  = 64 << 10
	batchFindPages = 10 // pages of 100 batches Find reads at most
)

// batchCodecs is the encoder table: the params of one row, by operation type. Anthropic serves chat only.
var batchCodecs = map[core.OperationType]func(core.BatchItem, core.Target) (json.RawMessage, error){
	core.TypeChat: func(it core.BatchItem, t core.Target) (json.RawMessage, error) {
		if it.Request == nil {
			return nil, badRequest("bobr: a chat row has no request")
		}
		return EncodeRequest(it.Request, t)
	},
}

// Name is "anthropic".
func (b *Batch) Name() string { return "anthropic" }

// Defaults are Anthropic's own limits: 100,000 rows and 256 MB a batch, a fixed 24 hour window.
func (b *Batch) Defaults() core.VendorBatch {
	return core.VendorBatch{API: "anthropic", MaxRows: batchMaxRows, MaxBytes: batchMaxBytes, WindowHours: batchWindow}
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

// Submit posts the items as one message batch: {"requests": [{"custom_id", "params"}]}, each custom_id the item's
// CustomID (bobr's own) and each params what EncodeRequest builds. A chunk over its row or byte limit (vb's when
// above 0, else Defaults'), an item of a type the table does not hold and an item that does not encode are
// refused before anything is sent. The chunk id and nothing else of the caller's is sent.
func (b *Batch) Submit(ctx context.Context, t core.Target, vb core.VendorBatch, chunkID string, items []core.BatchItem) (core.VendorBatchRef, error) {
	maxRows, maxBytes := int64(batchMaxRows), int64(batchMaxBytes)
	if vb.MaxRows > 0 {
		maxRows = int64(vb.MaxRows)
	}
	if vb.MaxBytes > 0 {
		maxBytes = vb.MaxBytes
	}
	switch {
	case len(items) == 0:
		return core.VendorBatchRef{}, badRequest("bobr: a vendor batch needs at least one row")
	case int64(len(items)) > maxRows:
		return core.VendorBatchRef{}, badRequest("bobr: the vendor batch is over its row limit")
	}
	var body bytes.Buffer
	body.WriteString(`{"requests":[`)
	for i, it := range items {
		encode, ok := batchCodecs[it.Type]
		if !ok {
			return core.VendorBatchRef{}, badRequest("bobr: the anthropic batch API takes no " + wireCut(string(it.Type), 40) + " rows")
		}
		params, err := encode(it, t)
		if err != nil || !json.Valid(params) {
			return core.VendorBatchRef{}, badRequest("bobr: row " + wireCut(it.CustomID, 64) + " could not be encoded")
		}
		id, _ := json.Marshal(it.CustomID)
		if i > 0 {
			body.WriteByte(',')
		}
		body.WriteString(`{"custom_id":`)
		body.Write(id)
		body.WriteString(`,"params":`)
		body.Write(params)
		body.WriteByte('}')
		if int64(body.Len()) > maxBytes {
			return core.VendorBatchRef{}, badRequest("bobr: the vendor batch is over its byte limit")
		}
	}
	body.WriteString("]}")
	if int64(body.Len()) > maxBytes {
		return core.VendorBatchRef{}, badRequest("bobr: the vendor batch is over its byte limit")
	}
	var created batchObject
	if err := b.call(ctx, t, http.MethodPost, "/v1/messages/batches", body.Bytes(), &created); err != nil {
		return core.VendorBatchRef{}, err
	}
	if created.ID == "" {
		return core.VendorBatchRef{}, unreadableAnswer()
	}
	return core.VendorBatchRef{ID: created.ID}, nil
}

// batchObject is the part of a message batch object the adapter reads. A time the vendor has not set is "".
type batchObject struct {
	ID               string `json:"id"`
	Type             string `json:"type"`
	ProcessingStatus string `json:"processing_status"`
	RequestCounts    struct {
		Processing int `json:"processing"`
		Succeeded  int `json:"succeeded"`
		Errored    int `json:"errored"`
		Canceled   int `json:"canceled"`
		Expired    int `json:"expired"`
	} `json:"request_counts"`
	CreatedAt         string `json:"created_at"`
	ExpiresAt         string `json:"expires_at"`
	EndedAt           string `json:"ended_at"`
	CancelInitiatedAt string `json:"cancel_initiated_at"`
	ArchivedAt        string `json:"archived_at"`
	ResultsURL        string `json:"results_url"` // never called: Results builds its own address
}

// total is the batch's request count.
func (o batchObject) total() int {
	c := o.RequestCounts
	return c.Processing + c.Succeeded + c.Errored + c.Canceled + c.Expired
}

// batchStatusOf maps a batch object onto bobr's state: in_progress is running, canceling canceling, ended
// ended, or canceled once a cancel was initiated. A status bobr does not know reads ending: the next poll reads
// it again. Done counts the rows that succeeded (the scheduler reads it so, as the OpenAI adapter's completed
// rows), Failed those that errored, were canceled or expired.
func batchStatusOf(o batchObject) core.VendorBatchStatus {
	c := o.RequestCounts
	st := core.VendorBatchStatus{Total: o.total(), Done: c.Succeeded, Failed: c.Errored + c.Canceled + c.Expired}
	switch o.ProcessingStatus {
	case "in_progress":
		st.State = "running"
	case "canceling":
		st.State = "canceling"
	case "ended":
		st.State = "ended"
		if o.CancelInitiatedAt != "" {
			st.State = "canceled"
		}
	default:
		st.State = "ending"
	}
	return st
}

// Status reads GET /v1/messages/batches/{id}.
func (b *Batch) Status(ctx context.Context, t core.Target, ref core.VendorBatchRef) (core.VendorBatchStatus, error) {
	path, err := batchPath(ref.ID, "")
	if err != nil {
		return core.VendorBatchStatus{}, err
	}
	var obj batchObject
	if err := b.call(ctx, t, http.MethodGet, path, nil, &obj); err != nil {
		return core.VendorBatchStatus{}, err
	}
	return batchStatusOf(obj), nil
}

// Results streams GET /v1/messages/batches/{id}/results, an address bobr builds under the vendor's base URL
// (never the results_url the vendor names), and calls each once per line, in the order the lines arrive. A
// blank line is skipped. A line it cannot read stops the read with bad_output naming the line; an error from
// each stops it and is answered as it is.
func (b *Batch) Results(ctx context.Context, t core.Target, ref core.VendorBatchRef, each func(core.BatchResult) error) error {
	path, err := batchPath(ref.ID, "/results")
	if err != nil {
		return err
	}
	resp, err := b.do(ctx, t, http.MethodGet, path, acceptResults, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return answerError(resp)
	}
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	for n := 1; ; n++ {
		line, readErr := batchLine(br)
		switch {
		case errors.Is(readErr, errLineTooLong):
			return unreadableLine(n)
		case readErr != nil && !errors.Is(readErr, io.EOF):
			ve := wireTransportError(ctx, readErr, true)
			ve.HTTPStatus = resp.StatusCode
			return ve
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			r, err := batchResultOf(line)
			if err != nil {
				return unreadableLine(n)
			}
			if err := each(r); err != nil {
				return err
			}
		}
		if readErr != nil {
			return nil
		}
	}
}

// acceptResults is the Accept header of the results request, whose answer is JSONL, not JSON: what Anthropic's
// own SDKs send there.
const acceptResults = "application/binary"

// errLineTooLong is batchLine's error for a line over wireMaxAnswer.
var errLineTooLong = errors.New("the line is too long")

// batchLine reads one line of at most wireMaxAnswer bytes and its newline.
func batchLine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(line)+len(chunk) > wireMaxAnswer+1 {
			return nil, errLineTooLong
		}
		line = append(line, chunk...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// unreadableLine is the error of a results line bobr cannot read.
func unreadableLine(n int) *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadOutput, Message: "bobr: line " + strconv.Itoa(n) + " of the vendor's batch results cannot be read"}
}

// errorStatus is the HTTP status each of Anthropic's error types stands for; any other is 500.
var errorStatus = map[string]int{
	"invalid_request_error": 400, "authentication_error": 401, "billing_error": 402, "permission_error": 403,
	"not_found_error": 404, "request_too_large": 413, "rate_limit_error": 429, "timeout_error": 504, "overloaded_error": 529,
}

// batchResultOf reads one results line: {"custom_id", "result": {"type", ...}}. A succeeded row is read by
// DecodeResponse, and an answer it refuses keeps its usage (the vendor billed it); an errored row is classified
// by its error type and message as a live answer would be, with no HTTP status of its own. A line that is not
// an object with a custom_id and a result answers an error.
func batchResultOf(line []byte) (core.BatchResult, error) {
	var l struct {
		CustomID string `json:"custom_id"`
		Result   *struct {
			Type    string          `json:"type"`
			Message json.RawMessage `json:"message"`
			Error   json.RawMessage `json:"error"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &l); err != nil || l.CustomID == "" || l.Result == nil {
		return core.BatchResult{}, errors.New("not a batch result")
	}
	r := core.BatchResult{CustomID: l.CustomID}
	switch l.Result.Type {
	case "succeeded":
		resp, err := DecodeResponse(l.Result.Message)
		if resp != nil {
			r.Response, r.Usage = resp, resp.Usage
		}
		if err != nil {
			r.Status, r.Err = "errored", asVendorError(err)
			return r, nil
		}
		r.Status = "succeeded"
	case "errored":
		r.Status, r.Err = "errored", rowError(l.Result.Error)
	case "canceled":
		r.Status, r.Err = "canceled", &core.VendorError{Kind: core.ErrCanceled, Message: "the vendor batch was cancelled before this row ran"}
	case "expired":
		r.Status, r.Err = "expired", &core.VendorError{Kind: core.ErrExpired, Message: "the vendor batch ended before this row ran"}
	default:
		r.Status, r.Err = "errored", &core.VendorError{Kind: core.ErrBadOutput, Message: "bobr: unknown batch result type " + wireCut(l.Result.Type, 40)}
	}
	return r, nil
}

// rowError classifies an errored row's error object: {"type": "error", "error": {"type", "message"}}, or the
// inner object alone. Its type gives the status wireClassify reads it with; the row had no HTTP answer of its
// own, so HTTPStatus is 0.
func rowError(raw json.RawMessage) *core.VendorError {
	var e struct {
		Type  string `json:"type"`
		Error *struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil {
		raw = json.RawMessage("{}")
	}
	errType, body := e.Type, []byte(raw)
	if e.Error != nil {
		errType = e.Error.Type
	} else {
		body, _ = json.Marshal(map[string]json.RawMessage{"error": raw})
	}
	status, ok := errorStatus[errType]
	if !ok {
		status = http.StatusInternalServerError
	}
	ve := wireClassify(status, nil, body)
	ve.HTTPStatus = 0
	return ve
}

// asVendorError is err as a *core.VendorError; any other error is bad_output.
func asVendorError(err error) *core.VendorError {
	var ve *core.VendorError
	if errors.As(err, &ve) {
		return ve
	}
	return &core.VendorError{Kind: core.ErrBadOutput, Message: "the vendor's answer is not an Anthropic message"}
}

// Cancel posts /v1/messages/batches/{id}/cancel. The vendor answers the batch object; a 200 answer that is not
// one is bad_output, as for every other call: something other than the vendor's API may have answered, so the
// cancel is not taken and the scheduler asks again next round.
func (b *Batch) Cancel(ctx context.Context, t core.Target, ref core.VendorBatchRef) error {
	path, err := batchPath(ref.ID, "/cancel")
	if err != nil {
		return err
	}
	var obj batchObject
	return b.call(ctx, t, http.MethodPost, path, nil, &obj)
}

// Delete deletes the batch: DELETE /v1/messages/batches/{id}. A batch the vendor does not know (404) is done.
func (b *Batch) Delete(ctx context.Context, t core.Target, ref core.VendorBatchRef) error {
	path, err := batchPath(ref.ID, "")
	if err != nil {
		return err
	}
	err = b.call(ctx, t, http.MethodDelete, path, nil, nil)
	var ve *core.VendorError
	if errors.As(err, &ve) && ve.HTTPStatus == http.StatusNotFound {
		return nil
	}
	return err
}

// Find recovers a vendor batch a crash left unrecorded. A message batch carries no metadata, so it is matched
// by its request count: Find lists the vendor's batches newest first, at most 10 pages of 100, stops after the
// first page that reaches a batch created before since, and answers the one batch created at or after since
// with rows requests. With none, with more than one, or when 10 pages did not reach since, it answers nil: the
// scheduler submits again, which costs at most one batch, where adopting the wrong one would join another
// chunk's results to these rows. chunkID is not sent.
func (b *Batch) Find(ctx context.Context, t core.Target, chunkID string, since time.Time, rows int) (*core.VendorBatchRef, error) {
	if rows <= 0 {
		return nil, nil
	}
	var found *core.VendorBatchRef
	after := ""
	for range batchFindPages {
		path := "/v1/messages/batches?limit=100"
		if after != "" {
			path += "&after_id=" + url.QueryEscape(after)
		}
		var page struct {
			Data    []batchObject `json:"data"`
			HasMore bool          `json:"has_more"`
			LastID  string        `json:"last_id"`
		}
		if err := b.call(ctx, t, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		reached := false
		for _, o := range page.Data {
			created, err := time.Parse(time.RFC3339Nano, o.CreatedAt)
			switch {
			case err != nil || o.ID == "": // a batch bobr cannot place is never adopted
				continue
			case created.Before(since):
				reached = true
				continue
			case o.total() != rows:
				continue
			case found != nil:
				return nil, nil
			}
			found = &core.VendorBatchRef{ID: o.ID}
		}
		if reached || !page.HasMore {
			return found, nil
		}
		after = page.LastID
		if after == "" && len(page.Data) > 0 {
			after = page.Data[len(page.Data)-1].ID
		}
		if after == "" {
			return found, nil
		}
	}
	return nil, nil
}

// batchPath is /v1/messages/batches/{id} + suffix. An empty id is refused: its path would be the list.
func batchPath(id, suffix string) (string, error) {
	if id == "" {
		return "", badRequest("bobr: the vendor batch has no id")
	}
	return "/v1/messages/batches/" + url.PathEscape(id) + suffix, nil
}

// do sends one request to t.BaseURL (trailing "/" trimmed) + path with wirePost's headers, in its order:
// Content-Type, Accept (accept), anthropic-version, the key, then t.Headers. A vendor with a platform is refused:
// the Message Batches API is Anthropic's own. Its error is a *core.VendorError.
func (b *Batch) do(ctx context.Context, t core.Target, method, path, accept string, body []byte) (*http.Response, error) {
	if t.VendorSpec.Platform != "" {
		return nil, badRequest("bobr: the anthropic batch API is not served on platform " + wireCut(t.VendorSpec.Platform, 40))
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	hr, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(t.BaseURL, "/")+path, rd)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", accept)
	hr.Header.Set("anthropic-version", Version)
	if t.APIKey != "" {
		if t.KeyHeader != "" {
			hr.Header.Set(t.KeyHeader, t.APIKey)
		} else {
			hr.Header.Set("x-api-key", t.APIKey)
		}
	}
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	resp, err := b.hc.Do(hr)
	if err != nil {
		return nil, wireTransportError(ctx, err, false)
	}
	return resp, nil
}

// call makes one request and reads its 200 JSON answer, at most 4 MiB, into out when out is set. Any other
// answer is wireClassify's error.
func (b *Batch) call(ctx context.Context, t core.Target, method, path string, body []byte, out any) error {
	resp, err := b.do(ctx, t, method, path, "application/json", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return answerError(resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, batchMaxJSON+1))
	if err != nil {
		ve := wireTransportError(ctx, err, true)
		ve.HTTPStatus = resp.StatusCode
		return ve
	}
	if len(raw) > batchMaxJSON || out != nil && json.Unmarshal(raw, out) != nil {
		return unreadableAnswer()
	}
	return nil
}

// answerError is a non-200 answer as wireClassify reads it, from at most 64 KiB of its body. A body cut short
// is classified by its status.
func answerError(resp *http.Response) *core.VendorError {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, batchMaxError))
	return wireClassify(resp.StatusCode, resp.Header, raw)
}

// unreadableAnswer is the error of a JSON answer bobr cannot read.
func unreadableAnswer() *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "bobr: the vendor's batch answer cannot be read"}
}
