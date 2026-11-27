// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// batchLimits is the vendor's effective batch block, as the scheduler passes it.
var batchLimits = core.VendorBatch{API: "openai", MaxRows: 50000, MaxBytes: 200 << 20, WindowHours: 24}

// batchVendor starts a fake vendor that demands a key, and the target that reaches it.
func batchVendor(t *testing.T) (*fakevendor.Vendor, core.Target) {
	t.Helper()
	v := fakevendor.Start(t)
	v.Key = "sk-fake-batch"
	return v, core.Target{BaseURL: v.URL + "/v1", APIKey: v.Key, VendorModel: "s1"}
}

// chatItem is a chat row with a system text, a tool and a JSON schema, so its body uses most of the codec.
func chatItem(id string) core.BatchItem {
	temp := 0.2
	return core.BatchItem{CustomID: id, Type: core.TypeChat, Request: &core.Request{
		System:   []core.ContentPart{{Type: core.PartText, Text: "Sort the ticket."}},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "the text of row " + id}}}},
		Tools: []core.Tool{{Name: "lookup_order", Description: "Find an order", Strict: true,
			Schema: json.RawMessage(`{"type":"object","properties":{"order_id":{"type":"string"}},"required":["order_id"]}`)}},
		ResponseFormat: &core.ResponseFormat{Type: "json_schema", Name: "triage", Strict: true,
			Schema: json.RawMessage(`{"type":"object","properties":{"label":{"type":"string"}},"required":["label"],"additionalProperties":false}`)},
		MaxTokens: 256, Temperature: &temp,
	}}
}

// chatItems is a chat row for each id.
func chatItems(ids ...string) []core.BatchItem {
	items := make([]core.BatchItem, len(ids))
	for i, id := range ids {
		items[i] = chatItem(id)
	}
	return items
}

// submitChat submits a chat row for each id as chunk, which must succeed.
func submitChat(t *testing.T, b *Batch, tg core.Target, chunk string, ids ...string) core.VendorBatchRef {
	t.Helper()
	ref, err := b.Submit(context.Background(), tg, batchLimits, chunk, chatItems(ids...))
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	return ref
}

// results is every result Results answers, which must succeed.
func results(t *testing.T, b *Batch, tg core.Target, ref core.VendorBatchRef) []core.BatchResult {
	t.Helper()
	var out []core.BatchResult
	if err := b.Results(context.Background(), tg, ref, func(r core.BatchResult) error { out = append(out, r); return nil }); err != nil {
		t.Fatalf("Results: %v", err)
	}
	return out
}

// byID is the results by custom id.
func byID(rs []core.BatchResult) map[string]core.BatchResult {
	out := map[string]core.BatchResult{}
	for _, r := range rs {
		out[r.CustomID] = r
	}
	return out
}

// vendorError is err as a *core.VendorError; the test fails when it is not one.
func vendorError(t *testing.T, err error) *core.VendorError {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		t.Fatalf("error %T %v is not a *core.VendorError", err, err)
	}
	return ve
}

// Only bobr's own ids reach the vendor: each line's custom_id is the item's, the batch's metadata holds the chunk
// id and nothing else, and no field of the caller's (its session, variables) is in any request. Each line's body
// is the sync codec's, byte for byte. A security rule.
func TestBatchSubmitSendsBobrIDsOnly(t *testing.T) {
	v, tg := batchVendor(t)
	items := chatItems("r0-1", "r1-1", "r2-1")
	for _, it := range items {
		it.Request.SessionID = "caller-session-7"
		it.Request.Variables = map[string]string{"tenant": "tenant-acme", "entity": "entity-42"}
	}
	ref, err := NewBatch(http.DefaultClient).Submit(context.Background(), tg, batchLimits, "chunk-7", items)
	if err != nil {
		t.Fatal(err)
	}
	recs := v.Batches()
	if len(recs) != 1 {
		t.Fatalf("the fake holds %d batches", len(recs))
	}
	rec := recs[0]
	if ref.ID != rec.ID || len(ref.Files) != 1 || !strings.HasPrefix(ref.Files[0], "file-") {
		t.Fatalf("ref = %+v, record id %s", ref, rec.ID)
	}
	if !slices.Equal(rec.CustomIDs, []string{"r0-1", "r1-1", "r2-1"}) || rec.Endpoint != "/v1/chat/completions" || rec.Window != "24h" ||
		len(rec.Metadata) != 1 || rec.Metadata["bobr_chunk"] != "chunk-7" {
		t.Fatalf("record = %+v", rec)
	}
	for i, it := range items {
		want, err := EncodeRequest(it.Request, tg)
		if err != nil {
			t.Fatal(err)
		}
		if rec.URLs[i] != "/v1/chat/completions" || !bytes.Equal(rec.Bodies[i], want) {
			t.Fatalf("line %d: url %s body\n%s\nwant\n%s", i, rec.URLs[i], rec.Bodies[i], want)
		}
	}
	reqs := v.Requests()
	if len(reqs) != 2 || reqs[0].Path != "/v1/files" || reqs[1].Path != "/v1/batches" {
		t.Fatalf("requests %d, first %s", len(reqs), reqs[0].Path)
	}
	upload := string(reqs[0].Body)
	if !strings.Contains(upload, `filename="bobr-chunk-7.jsonl"`) || !strings.Contains(upload, "Content-Type: application/jsonl") ||
		!strings.Contains(reqs[0].Header.Get("Content-Type"), "multipart/form-data") {
		t.Fatalf("upload headers %v body %.300s", reqs[0].Header, upload)
	}
	var create map[string]any
	if err := json.Unmarshal(reqs[1].Body, &create); err != nil || len(create) != 4 || create["input_file_id"] != ref.Files[0] {
		t.Fatalf("create body %s", reqs[1].Body)
	}
	for _, r := range reqs {
		for _, secret := range []string{"caller-session-7", "tenant-acme", "entity-42"} {
			if bytes.Contains(r.Body, []byte(secret)) || strings.Contains(r.Query, secret) {
				t.Fatalf("%s %s holds the caller's %q", r.Method, r.Path, secret)
			}
		}
	}

	// A zero window is 24 hours; another is sent as it is.
	vb := batchLimits
	for window, want := range map[int]string{0: "24h", 48: "48h"} {
		vb.WindowHours = window
		if _, err := NewBatch(http.DefaultClient).Submit(context.Background(), tg, vb, "chunk-w", chatItems("r9-1")); err != nil {
			t.Fatal(err)
		}
		if recs := v.Batches(); recs[len(recs)-1].Window != want {
			t.Fatalf("window %d sent as %q, want %q", window, recs[len(recs)-1].Window, want)
		}
	}
}

// Every request carries the key as the live adapter sends it: Authorization: Bearer <key>, or the bare key in
// KeyHeader, and t.Headers.
func TestBatchKeyHeader(t *testing.T) {
	v, tg := batchVendor(t)
	tg.Headers = map[string]string{"X-Team": "blue"}
	b := NewBatch(http.DefaultClient)
	check := func(header, value string, absent string) {
		t.Helper()
		ref := submitChat(t, b, tg, "chunk-k", "r0-1")
		if _, err := b.Status(context.Background(), tg, ref); err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, r := range v.Requests() {
			paths = append(paths, r.Method+" "+r.Path)
			if r.Header.Get(header) != value || r.Header.Get("X-Team") != "blue" || r.Header.Get("Accept") != "application/json" ||
				absent != "" && r.Header.Get(absent) != "" {
				t.Fatalf("%s %s headers %v", r.Method, r.Path, r.Header)
			}
		}
		if want := []string{"POST /v1/files", "POST /v1/batches", "GET /v1/batches/" + ref.ID}; !slices.Equal(paths, want) {
			t.Fatalf("requests %v, want %v", paths, want)
		}
	}
	check("Authorization", "Bearer sk-fake-batch", "")
	v.Reset()
	tg.KeyHeader = "api-key"
	check("api-key", "sk-fake-batch", "Authorization")
}

// A batch with no script ends with every row answered: Status reads ended with its counts, and Results answers
// one succeeded result per row with the fake's text and usage.
func TestBatchStatusAndResults(t *testing.T) {
	_, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	ref := submitChat(t, b, tg, "chunk-s", "r0-1", "r1-1", "r2-1")
	st, err := b.Status(context.Background(), tg, ref)
	if err != nil {
		t.Fatal(err)
	}
	if st != (core.VendorBatchStatus{State: "ended", Total: 3, Done: 3}) {
		t.Fatalf("status = %+v", st)
	}
	rs := results(t, b, tg, ref)
	if len(rs) != 3 {
		t.Fatalf("%d results", len(rs))
	}
	for i, r := range rs {
		if r.CustomID != fmt.Sprintf("r%d-1", i) || r.Status != "succeeded" || r.Err != nil || r.Response == nil ||
			r.Response.Content[0].Text != "Hello from the fake vendor." || r.Usage.InputTokens <= 0 || r.Usage.OutputTokens <= 0 ||
			r.Response.Usage.InputTokens != r.Usage.InputTokens || r.Response.Format != "openai" {
			t.Fatalf("result %d = %+v", i, r)
		}
	}
}

// A row the vendor batch never answered is expired, with kind expired and no usage; the others succeed.
func TestBatchExpiredRows(t *testing.T) {
	v, tg := batchVendor(t)
	v.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	b := NewBatch(http.DefaultClient)
	ref := submitChat(t, b, tg, "chunk-e", "r0-1", "r1-1", "r2-1")
	if st, err := b.Status(context.Background(), tg, ref); err != nil || st.State != "expired" || st.Total != 3 || st.Done != 2 || st.Failed != 1 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	got := byID(results(t, b, tg, ref))
	for _, id := range []string{"r0-1", "r1-1"} {
		if r := got[id]; r.Status != "succeeded" || r.Response == nil || r.Usage.InputTokens <= 0 {
			t.Fatalf("%s = %+v", id, r)
		}
	}
	if r := got["r2-1"]; r.Status != "expired" || r.Err == nil || r.Err.Kind != core.ErrExpired || r.Response != nil ||
		r.Usage.InputTokens != 0 || r.Usage.OutputTokens != 0 || r.Err.Message == "" {
		t.Fatalf("r2-1 = %+v", r)
	}
	if len(got) != 3 {
		t.Fatalf("results %v", got)
	}
}

// Cancel asks the vendor once; the rows the vendor finished first are answered (billed) and the rest canceled.
func TestBatchCancel(t *testing.T) {
	v, tg := batchVendor(t)
	v.ScriptBatch(fakevendor.BatchScript{Hang: true, FinishOnCancel: 1})
	b := NewBatch(http.DefaultClient)
	ref := submitChat(t, b, tg, "chunk-c", "r0-1", "r1-1", "r2-1")
	if st, err := b.Status(context.Background(), tg, ref); err != nil || st.State != "running" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if err := b.Results(context.Background(), tg, ref, func(core.BatchResult) error { return nil }); err == nil ||
		vendorError(t, err).Kind != core.ErrServer {
		t.Fatalf("Results of a running batch: %v", err)
	}
	if err := b.Cancel(context.Background(), tg, ref); err != nil {
		t.Fatal(err)
	}
	if c := v.Batches()[0].Cancels; c != 1 {
		t.Fatalf("the fake counted %d cancels", c)
	}
	if st, err := b.Status(context.Background(), tg, ref); err != nil || st.State != "canceled" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	got := byID(results(t, b, tg, ref))
	if r := got["r0-1"]; r.Status != "succeeded" || r.Usage.InputTokens <= 0 || r.Response == nil {
		t.Fatalf("r0-1 = %+v", r)
	}
	for _, id := range []string{"r1-1", "r2-1"} {
		if r := got[id]; r.Status != "canceled" || r.Err == nil || r.Err.Kind != core.ErrCanceled || r.Usage.InputTokens != 0 {
			t.Fatalf("%s = %+v", id, r)
		}
	}
}

// A create that fails answers a *core.VendorError of kind server_error and deletes the file it uploaded.
func TestBatchCreateFails(t *testing.T) {
	v, tg := batchVendor(t)
	v.ScriptBatch(fakevendor.BatchScript{Fail: "create_500"})
	_, err := NewBatch(http.DefaultClient).Submit(context.Background(), tg, batchLimits, "chunk-f", chatItems("r0-1"))
	if ve := vendorError(t, err); ve.Kind != core.ErrServer || ve.HTTPStatus != 500 {
		t.Fatalf("error = %+v", ve)
	}
	var deleted string
	for _, r := range v.Requests() {
		if r.Method == http.MethodDelete {
			deleted = strings.TrimPrefix(r.Path, "/v1/files/")
		}
	}
	if !strings.HasPrefix(deleted, "file-") {
		t.Fatalf("no file was deleted: %v", v.Requests())
	}
	req, _ := http.NewRequest(http.MethodGet, tg.BaseURL+"/files/"+deleted, nil)
	req.Header.Set("Authorization", "Bearer "+tg.APIKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || len(v.Batches()) != 0 {
		t.Fatalf("GET the uploaded file answered %d; batches %v", resp.StatusCode, v.Batches())
	}
}

// A vendor batch that failed reads failed, with the vendor's message, and has no results.
func TestBatchFailedBatch(t *testing.T) {
	v, tg := batchVendor(t)
	v.ScriptBatch(fakevendor.BatchScript{Fail: "failed"})
	b := NewBatch(http.DefaultClient)
	ref := submitChat(t, b, tg, "chunk-x", "r0-1", "r1-1")
	st, err := b.Status(context.Background(), tg, ref)
	if err != nil || st.State != "failed" || st.Message != "the fake batch failed" || st.Total != 2 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if rs := results(t, b, tg, ref); len(rs) != 0 {
		t.Fatalf("a failed batch answered results %v", rs)
	}
}

// A completed batch's error file is read too: a vendor shaped like OpenAI (Together) reports failed rows there
// with the batch completed. Every row of a model the vendor does not know comes back errored with the live 404's
// kind, and no usage.
func TestBatchCompletedErrorFile(t *testing.T) {
	v, tg := batchVendor(t)
	v.SetMissing("s1")
	b := NewBatch(http.DefaultClient)
	ref := submitChat(t, b, tg, "chunk-m", "r0-1", "r1-1", "r2-1")
	if st, err := b.Status(context.Background(), tg, ref); err != nil || st != (core.VendorBatchStatus{State: "ended", Total: 3, Failed: 3}) {
		t.Fatalf("status = %+v, %v", st, err)
	}
	got := byID(results(t, b, tg, ref))
	if len(got) != 3 {
		t.Fatalf("results %v", got)
	}
	for id, r := range got {
		if r.Status != "errored" || r.Err == nil || r.Err.Kind != core.ErrUnavailable || r.Err.HTTPStatus != http.StatusNotFound ||
			r.Response != nil || r.Usage.InputTokens != 0 || r.Usage.OutputTokens != 0 {
			t.Fatalf("%s = %+v, err %+v", id, r, r.Err)
		}
	}
}

// An error from each stops the read and is answered as it is: the rest of the output file and the error file
// are not read.
func TestBatchResultsStopsOnCallbackError(t *testing.T) {
	v, tg := batchVendor(t)
	v.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	b := NewBatch(http.DefaultClient)
	ref := submitChat(t, b, tg, "chunk-s", "r0-1", "r1-1", "r2-1")
	stop := errors.New("stop here")
	calls := 0
	err := b.Results(context.Background(), tg, ref, func(core.BatchResult) error { calls++; return stop })
	if err != stop || calls != 1 {
		t.Fatalf("Results = %v after %d calls, want the callback's error after 1", err, calls)
	}
}

// readLine reads a line of up to limit bytes and its newline, across the reader's buffer, and answers bad_output
// for a longer one.
func TestReadLineLimit(t *testing.T) {
	long := strings.Repeat("x", 39)
	br := bufio.NewReaderSize(strings.NewReader("12345678\n"+long+"\n123456789\n"), 16)
	if line, err := readLine(br, 8); err != nil || string(line) != "12345678\n" {
		t.Fatalf("a line of the limit = %q, %v", line, err)
	}
	if line, err := readLine(br, 40); err != nil || string(line) != long+"\n" {
		t.Fatalf("a line longer than the buffer = %q, %v", line, err)
	}
	_, err := readLine(br, 8)
	if ve := vendorError(t, err); ve.Kind != core.ErrBadOutput {
		t.Fatalf("a line over the limit: %+v", ve)
	}
}

// Find never matches an empty chunk id, which a batch with no bobr_chunk would match, and reads past a batch with
// no created_at instead of stopping at it.
func TestBatchFindEdges(t *testing.T) {
	now := time.Now().Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/batches" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":[{"id":"batch_theirs","created_at":%d,"metadata":null},{"id":"batch_blank","created_at":%d,"metadata":{"bobr_chunk":""}},`+
			`{"id":"batch_nodate","input_file_id":"file-in","metadata":{"bobr_chunk":"chunk-a"}}],"has_more":false}`, now, now)
	}))
	t.Cleanup(srv.Close)
	tg := core.Target{BaseURL: srv.URL + "/v1", APIKey: "sk-fake-batch", VendorModel: "s1"}
	b := NewBatch(http.DefaultClient)
	since := time.Now().Add(-time.Hour)
	if got, err := b.Find(context.Background(), tg, "", since, 1); err != nil || got != nil {
		t.Fatalf("Find of an empty chunk id = %+v, %v", got, err)
	}
	got, err := b.Find(context.Background(), tg, "chunk-a", since, 1)
	if err != nil || got == nil || got.ID != "batch_nodate" || !slices.Equal(got.Files, []string{"file-in"}) {
		t.Fatalf("Find past a batch with no created_at = %+v, %v", got, err)
	}
}

// Status maps every OpenAI status, cuts the vendor's message to 500 characters, and reads an unknown status as
// ending, which the next poll reads again.
func TestBatchStatusMapping(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	long := strings.Repeat("é", 600)
	for vendor, want := range map[string]string{
		"validating": "validating", "in_progress": "running", "finalizing": "ending", "completed": "ended", "failed": "failed",
		"cancelling": "canceling", "cancelled": "canceled", "expired": "expired", "paused": "ending",
	} {
		body := fmt.Sprintf(`{"id":"batch_9","object":"batch","status":%q,"request_counts":{"total":5,"completed":3,"failed":1},
			"errors":{"object":"list","data":[{"code":"x","message":%q}]}}`, vendor, long)
		v.Script(fakevendor.Reply{Path: "/v1/batches/batch_9", Body: body})
		st, err := b.Status(context.Background(), tg, core.VendorBatchRef{ID: "batch_9"})
		if err != nil || st.State != want || st.Total != 5 || st.Done != 3 || st.Failed != 1 || st.Message != strings.Repeat("é", 500) {
			t.Fatalf("%s: status = %+v, %v", vendor, st, err)
		}
	}
	// An errors field of another shape than OpenAI's list object is ignored: the batch is still read.
	for _, errs := range []string{`[]`, `null`, `"oops"`, `{"data":"oops"}`, `{"data":[{"message":5}]}`} {
		body := `{"id":"batch_9","object":"batch","status":"in_progress","request_counts":{"total":5,"completed":3,"failed":1},"errors":` + errs + `}`
		v.Script(fakevendor.Reply{Path: "/v1/batches/batch_9", Body: body})
		st, err := b.Status(context.Background(), tg, core.VendorBatchRef{ID: "batch_9"})
		if err != nil || st != (core.VendorBatchStatus{State: "running", Total: 5, Done: 3, Failed: 1}) {
			t.Fatalf("errors %s: status = %+v, %v", errs, st, err)
		}
	}
	v.Script(fakevendor.Reply{Path: "/v1/batches/batch_9", Body: `not json`})
	if _, err := b.Status(context.Background(), tg, core.VendorBatchRef{ID: "batch_9"}); vendorError(t, err).Kind != core.ErrBadOutput {
		t.Fatalf("an unreadable answer: %v", err)
	}
	v.Script(fakevendor.Reply{Path: "/v1/batches/batch_9", Status: 503})
	if _, err := b.Status(context.Background(), tg, core.VendorBatchRef{ID: "batch_9"}); vendorError(t, err).Kind != core.ErrServer {
		t.Fatalf("a 503: %v", err)
	}
}

// resultLine reads each kind of line: a 200 answer through the codec, a non-200 answer classified as a live
// answer is, the batch's own row errors, and a line it cannot read as bad_output.
func TestResultLine(t *testing.T) {
	codec := batchCodecs[core.TypeChat]
	chatBody := `{"id":"chatcmpl-1","object":"chat.completion","model":"s1","choices":[{"index":0,"finish_reason":"stop",
		"message":{"role":"assistant","content":"sorted"}}],"usage":{"prompt_tokens":30,"completion_tokens":4,"total_tokens":34}}`
	emptyBody := `{"id":"chatcmpl-2","model":"s1","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":""}}],
		"usage":{"prompt_tokens":30,"completion_tokens":0,"total_tokens":30}}`
	answer := func(status int, body string) string {
		return fmt.Sprintf(`{"id":"batch_req_1","custom_id":"r5-2","response":{"status_code":%d,"request_id":"req_1","body":%s},"error":null}`, status, body)
	}
	rowError := func(code string) string {
		return fmt.Sprintf(`{"id":"batch_req_1","custom_id":"r5-2","response":null,"error":{"code":%q,"message":"%s"}}`, code, strings.Repeat("m", 700))
	}
	badRequest := `{"error":{"message":"max_tokens is too large","type":"invalid_request_error","code":null}}`
	limited := `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`
	quota := `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`
	cases := []struct {
		name, line string
		status     string
		kind       core.ErrorKind
		classified bool // the error is what classify answers for the line's status and body
		billed     bool
	}{
		{"200", answer(200, chatBody), "succeeded", "", false, true},
		{"200 empty", answer(200, emptyBody), "errored", core.ErrEmptyOutput, false, true},
		{"400", answer(400, badRequest), "errored", core.ErrBadRequest, true, false},
		{"429", answer(429, limited), "errored", core.ErrRateLimit, true, false},
		{"429 quota", answer(429, quota), "errored", core.ErrBilling, true, false},
		{"500", answer(500, `{"error":{"message":"oops"}}`), "errored", core.ErrServer, true, false},
		{"expired", rowError("batch_expired"), "expired", core.ErrExpired, false, false},
		{"cancelled", rowError("batch_cancelled"), "canceled", core.ErrCanceled, false, false},
		{"other error", rowError("server_error"), "errored", core.ErrServer, false, false},
	}
	for _, c := range cases {
		r, err := resultLine(codec, core.TypeChat, []byte(c.line))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if r.CustomID != "r5-2" || r.Status != c.status {
			t.Fatalf("%s: result %+v", c.name, r)
		}
		if c.status == "succeeded" {
			if r.Err != nil || r.Response == nil || r.Response.Content[0].Text != "sorted" || r.Usage.InputTokens != 30 || r.Usage.OutputTokens != 4 {
				t.Fatalf("%s: result %+v", c.name, r)
			}
			continue
		}
		if r.Err == nil || r.Err.Kind != c.kind || r.Response != nil || (r.Usage.InputTokens > 0) != c.billed {
			t.Fatalf("%s: result %+v err %+v", c.name, r, r.Err)
		}
		if c.classified {
			var resp struct {
				Response struct {
					StatusCode int             `json:"status_code"`
					Body       json.RawMessage `json:"body"`
				} `json:"response"`
			}
			_ = json.Unmarshal([]byte(c.line), &resp)
			if live := classify(resp.Response.StatusCode, nil, resp.Response.Body); *live != *r.Err {
				t.Fatalf("%s: error %+v, a live answer is %+v", c.name, r.Err, live)
			}
		}
		if len([]rune(r.Err.Message)) > 500 {
			t.Fatalf("%s: message of %d characters", c.name, len([]rune(r.Err.Message)))
		}
	}
	for _, bad := range []string{`not json`, `{"custom_id":"r1-1"}`, `{"response":{"status_code":200,"body":{}}}`} {
		_, err := resultLine(codec, core.TypeChat, []byte(bad))
		if ve := vendorError(t, err); ve.Kind != core.ErrBadOutput {
			t.Fatalf("%s: error %+v", bad, ve)
		}
	}
}

// Find answers the vendor batch of a chunk, newest first across pages, and nil for an unknown chunk or one
// created before since.
func TestBatchFind(t *testing.T) {
	_, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	since := time.Now().Add(-time.Minute)
	first := submitChat(t, b, tg, "chunk-a", "r0-1")
	second := submitChat(t, b, tg, "chunk-b", "r1-1")
	got, err := b.Find(context.Background(), tg, "chunk-b", since, 1)
	if err != nil || got == nil || got.ID != second.ID || !slices.Equal(got.Files, second.Files) {
		t.Fatalf("Find chunk-b = %+v, %v; want %+v", got, err, second)
	}
	if got, err := b.Find(context.Background(), tg, "chunk-z", since, 1); err != nil || got != nil {
		t.Fatalf("Find of an unknown chunk = %+v, %v", got, err)
	}
	if got, err := b.Find(context.Background(), tg, "chunk-b", time.Now().Add(time.Hour), 1); err != nil || got != nil {
		t.Fatalf("Find with since after both = %+v, %v", got, err)
	}
	// 100 newer batches push chunk-a to the second page.
	for i := range 100 {
		submitChat(t, b, tg, fmt.Sprintf("chunk-n%d", i), "r0-1")
	}
	if got, err := b.Find(context.Background(), tg, "chunk-a", since, 1); err != nil || got == nil || got.ID != first.ID {
		t.Fatalf("Find chunk-a on page 2 = %+v, %v; want %+v", got, err, first)
	}
}

// When 10 pages of batches all newer than since do not reach it, Find answers an error, not nil: the chunk's batch
// may be further back, and a nil would send the chunk again and pay for it twice.
func TestBatchFindPagesRunOut(t *testing.T) {
	var pages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/batches" {
			http.NotFound(w, r)
			return
		}
		page := pages.Add(1)
		data := make([]map[string]any, 100)
		for i := range data {
			data[i] = map[string]any{"id": fmt.Sprintf("batch_%d_%d", page, i), "object": "batch", "created_at": time.Now().Unix(),
				"metadata": map[string]any{"bobr_chunk": "chunk-other"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "has_more": true, "last_id": data[99]["id"]})
	}))
	t.Cleanup(srv.Close)
	tg := core.Target{BaseURL: srv.URL + "/v1", APIKey: "sk-fake-batch", VendorModel: "s1"}
	got, err := NewBatch(http.DefaultClient).Find(context.Background(), tg, "chunk-a", time.Now().Add(-time.Hour), 1)
	if err == nil || got != nil || pages.Load() != findPages {
		t.Fatalf("Find over %d pages = %+v, %v; want an error after %d", pages.Load(), got, err, findPages)
	}
	if strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), tg.APIKey) {
		t.Fatalf("the error names the address or the key: %v", err)
	}
}

// Delete deletes the batch's input, output and error files; a file already gone is fine.
func TestBatchDelete(t *testing.T) {
	v, tg := batchVendor(t)
	v.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	b := NewBatch(http.DefaultClient)
	ref := submitChat(t, b, tg, "chunk-d", "r0-1", "r1-1", "r2-1")
	if rs := results(t, b, tg, ref); len(rs) != 3 {
		t.Fatalf("%d results", len(rs))
	}
	if err := b.Delete(context.Background(), tg, ref); err != nil {
		t.Fatal(err)
	}
	rec := v.Batches()[0]
	if len(rec.DeletedFiles) != 3 || !slices.Contains(rec.DeletedFiles, ref.Files[0]) {
		t.Fatalf("deleted files %v, input %v", rec.DeletedFiles, ref.Files)
	}
	if err := b.Delete(context.Background(), tg, ref); err != nil {
		t.Fatalf("a second Delete: %v", err)
	}
	// A batch the vendor no longer knows still has its input file deleted.
	if err := b.Delete(context.Background(), tg, core.VendorBatchRef{ID: "batch_gone", Files: []string{"file-gone"}}); err != nil {
		t.Fatalf("Delete of an unknown batch: %v", err)
	}
}

// Delete tries every file after an error, and answers the first error: a file the vendor fails to delete, or a
// batch it fails to read.
func TestBatchDeleteTriesEveryFile(t *testing.T) {
	var mu sync.Mutex
	var deletes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/batches/batch_1":
			_, _ = w.Write([]byte(`{"id":"batch_1","input_file_id":"file-in","output_file_id":"file-out","error_file_id":"file-err"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/files/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/files/")
			mu.Lock()
			deletes = append(deletes, id)
			mu.Unlock()
			if id == "file-in" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"message":"try later"}}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"id":%q,"deleted":true}`, id)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"down"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	tg := core.Target{BaseURL: srv.URL + "/v1", APIKey: "sk-fake-batch", VendorModel: "s1"}
	b := NewBatch(http.DefaultClient)
	err := b.Delete(context.Background(), tg, core.VendorBatchRef{ID: "batch_1", Files: []string{"file-in"}})
	if ve := vendorError(t, err); ve.Kind != core.ErrServer || ve.HTTPStatus != http.StatusInternalServerError {
		t.Fatalf("Delete = %+v", ve)
	}
	if !slices.Equal(deletes, []string{"file-in", "file-out", "file-err"}) {
		t.Fatalf("deleted %v, want every file", deletes)
	}
	// A batch the vendor fails to read still has the ref's files deleted.
	deletes = nil
	err = b.Delete(context.Background(), tg, core.VendorBatchRef{ID: "batch_2", Files: []string{"file-a", "file-b"}})
	if ve := vendorError(t, err); ve.Kind != core.ErrServer {
		t.Fatalf("Delete of a batch the vendor fails to read = %+v", ve)
	}
	if !slices.Equal(deletes, []string{"file-a", "file-b"}) {
		t.Fatalf("deleted %v, want the ref's files", deletes)
	}
}

// A vendor batch holds one operation type, and only a type the encoder table holds.
func TestBatchOneTypeAndTypes(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	want := []core.OperationType{core.TypeChat}
	_, embedEntry := batchCodecs[core.TypeEmbedding]
	if embedEntry {
		want = append(want, core.TypeEmbedding)
	}
	if got := b.Types(); !slices.Equal(got, want) {
		t.Fatalf("Types = %v, want %v", got, want)
	}
	embed := core.BatchItem{CustomID: "r1-1", Type: core.TypeEmbedding, Embed: &core.EmbedRequest{Input: []string{"a"}}}
	_, err := b.Submit(context.Background(), tg, batchLimits, "chunk-t", []core.BatchItem{chatItem("r0-1"), embed})
	if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest || !strings.Contains(ve.Message, "one operation type") {
		t.Fatalf("mixed types: %+v", ve)
	}
	if !embedEntry {
		_, err = b.Submit(context.Background(), tg, batchLimits, "chunk-t", []core.BatchItem{embed})
		if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest || ve.Message != "bobr: this batch API takes no embedding rows" {
			t.Fatalf("embedding rows: %+v", ve)
		}
	}
	if n := len(v.Requests()); n != 0 {
		t.Fatalf("a refused submit sent %d requests", n)
	}
	if d := b.Defaults(); d != (core.VendorBatch{API: "openai", MaxRows: 50_000, MaxBytes: 200 << 20, WindowHours: 24}) || b.Name() != "openai" {
		t.Fatalf("Defaults = %+v, Name %s", d, b.Name())
	}
}

// Submit refuses, before any request, a batch over its row or byte limit, an empty one, and a row the codec
// cannot encode, naming the row by its custom id only.
func TestBatchSubmitRefuses(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	vb := batchLimits
	vb.MaxRows = 2
	if _, err := b.Submit(context.Background(), tg, vb, "chunk-l", chatItems("r0-1", "r1-1", "r2-1")); vendorError(t, err).Kind != core.ErrBadRequest ||
		!strings.Contains(err.Error(), "over its row or byte limit") {
		t.Fatalf("over MaxRows: %v", err)
	}
	vb = batchLimits
	vb.MaxBytes = 600
	if _, err := b.Submit(context.Background(), tg, vb, "chunk-l", chatItems("r0-1", "r1-1", "r2-1")); vendorError(t, err).Kind != core.ErrBadRequest ||
		!strings.Contains(err.Error(), "over its row or byte limit") {
		t.Fatalf("over MaxBytes: %v", err)
	}
	if _, err := b.Submit(context.Background(), tg, batchLimits, "chunk-l", nil); vendorError(t, err).Kind != core.ErrBadRequest {
		t.Fatalf("no rows: %v", err)
	}
	bad := chatItem("r1-1")
	bad.Request.Messages[0].Content = append(bad.Request.Messages[0].Content, core.ContentPart{Type: core.PartImage})
	_, err := b.Submit(context.Background(), tg, batchLimits, "chunk-l", []core.BatchItem{chatItem("r0-1"), bad})
	if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest || ve.Message != "bobr: row r1-1 could not be encoded" {
		t.Fatalf("a row that does not encode: %+v", ve)
	}
	if n := len(v.Requests()); n != 0 {
		t.Fatalf("a refused submit sent %d requests", n)
	}
}

// No error holds the key, the vendor's address or a row's text: a vendor that refuses the key, and one that
// cannot be reached. A security rule.
func TestBatchErrorsHoldNoSecrets(t *testing.T) {
	v := fakevendor.Start(t)
	v.Key = "sk-vendor-real"
	tg := core.Target{BaseURL: v.URL + "/v1", APIKey: "sk-wrong-key", VendorModel: "s1"}
	b := NewBatch(http.DefaultClient)
	ctx := context.Background()
	ref := core.VendorBatchRef{ID: "batch_1", Files: []string{"file-1"}}
	check := func(what string, err error, kind core.ErrorKind) {
		t.Helper()
		ve := vendorError(t, err)
		if ve.Kind != kind {
			t.Fatalf("%s: kind %s, want %s", what, ve.Kind, kind)
		}
		for _, secret := range []string{"sk-vendor-real", "sk-wrong-key", v.URL, "127.0.0.1", "the text of row"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("%s: error %q holds %q", what, err, secret)
			}
		}
	}
	_, err := b.Submit(ctx, tg, batchLimits, "chunk-s", chatItems("r0-1", "r1-1"))
	check("Submit", err, core.ErrAuth)
	_, err = b.Status(ctx, tg, ref)
	check("Status", err, core.ErrAuth)
	check("Results", b.Results(ctx, tg, ref, func(core.BatchResult) error { return nil }), core.ErrAuth)
	check("Cancel", b.Cancel(ctx, tg, ref), core.ErrAuth)
	_, err = b.Find(ctx, tg, "chunk-s", time.Time{}, 1)
	check("Find", err, core.ErrAuth)
	check("Delete", b.Delete(ctx, tg, ref), core.ErrAuth)

	v.Close()
	_, err = b.Submit(ctx, tg, batchLimits, "chunk-s", chatItems("r0-1"))
	check("Submit to a closed vendor", err, core.ErrServer)
}
