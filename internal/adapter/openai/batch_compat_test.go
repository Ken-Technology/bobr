// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// compatChat is a chat completion as a results line carries it.
const compatChat = `{"id":"c1","object":"chat.completion","model":"s1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}`

// Vendors shaped like OpenAI's Batch API write statuses in capitals, created_at as an RFC 3339 time, and a batch
// error as a bare errors list or one error string. Each still reads.
func TestBatchCompatibleStatus(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	for _, c := range []struct{ body, state, msg string }{
		{`{"id":"batch_9","status":"IN_PROGRESS","created_at":"2026-12-01T10:00:00Z"}`, "running", ""},
		{`{"id":"batch_9","status":"Completed","created_at":1764583200}`, "ended", ""},
		{`{"id":"batch_9","status":"failed","errors":[{"code":"balance","message":"top up the account"}]}`, "failed", "top up the account"},
		{`{"id":"batch_9","status":"FAILED","error":"the input file is not valid"}`, "failed", "the input file is not valid"},
		{`{"id":"batch_9","status":"failed","errors":{"object":"list","data":[{"message":"first"}]},"error":"second"}`, "failed", "first"},
		{`{"id":"batch_9","status":"failed","created_at":"yesterday","error":{"message":"an object"}}`, "failed", ""},
	} {
		v.Script(fakevendor.Reply{Path: "/v1/batches/batch_9", Body: c.body})
		st, err := b.Status(context.Background(), tg, core.VendorBatchRef{ID: "batch_9"})
		if err != nil || st.State != c.state || st.Message != c.msg {
			t.Fatalf("%s: status = %+v, %v", c.body, st, err)
		}
	}
}

// A batch that ended in capitals has results, and a line with status_code 0 is read by its body.
func TestBatchCompatibleResults(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	v.Script(
		fakevendor.Reply{Path: "/v1/batches/batch_9", Body: `{"id":"batch_9","status":"COMPLETED","endpoint":"/v1/chat/completions","output_file_id":"file-out","created_at":"2026-12-01T10:00:00Z"}`},
		fakevendor.Reply{Path: "/v1/files/file-out/content", Body: `{"custom_id":"r0-1","response":{"status_code":0,"body":` + compatChat + `}}` + "\n" +
			`{"custom_id":"r1-1","response":{"status_code":0,"body":{"error":{"message":"bad"}}}}` + "\n"},
	)
	got := byID(results(t, b, tg, core.VendorBatchRef{ID: "batch_9"}))
	if r := got["r0-1"]; r.Status != "succeeded" || r.Response == nil || r.Usage.InputTokens != 12 {
		t.Fatalf("r0-1 = %+v", r)
	}
	if r := got["r1-1"]; r.Status != "errored" || r.Err == nil {
		t.Fatalf("r1-1 = %+v", r)
	}
}

// A batch list answered as a bare list is one page, and created_at as a time still stops the search.
func TestBatchFindBareList(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	v.Script(fakevendor.Reply{Path: "/v1/batches", Body: `[{"id":"batch_a","created_at":"2026-12-01T10:00:00Z","metadata":{"bobr_chunk":"other"}},` +
		`{"id":"batch_b","input_file_id":"file-in","created_at":"2026-12-01T10:00:00Z","metadata":{"bobr_chunk":"chunk-7"}}]`})
	ref, err := b.Find(context.Background(), tg, "chunk-7", since, 0)
	if err != nil || ref == nil || ref.ID != "batch_b" || len(ref.Files) != 1 || ref.Files[0] != "file-in" {
		t.Fatalf("Find = %+v, %v", ref, err)
	}
	v.Script(fakevendor.Reply{Path: "/v1/batches", Body: `[{"id":"batch_old","created_at":"2026-11-01T10:00:00Z","metadata":{"bobr_chunk":"chunk-7"}}]`})
	if ref, err := b.Find(context.Background(), tg, "chunk-7", since, 0); err != nil || ref != nil {
		t.Fatalf("a batch made before since: %+v, %v", ref, err)
	}
}

// A bare list has no order bobr can rely on: an older batch first does not end the search before the chunk's own.
func TestBatchFindBareListOldestFirst(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	v.Script(fakevendor.Reply{Path: "/v1/batches", Body: `[{"id":"batch_old","created_at":"2026-11-01T10:00:00Z","metadata":{"bobr_chunk":"other"}},` +
		`{"id":"batch_b","created_at":"2026-12-01T10:00:00Z","metadata":{"bobr_chunk":"chunk-7"}}]`})
	ref, err := b.Find(context.Background(), tg, "chunk-7", since, 0)
	if err != nil || ref == nil || ref.ID != "batch_b" {
		t.Fatalf("Find on an oldest-first bare list = %+v, %v", ref, err)
	}
}

// A bare list as long as the limit asked for may be cut there, so a chunk not in it is an error, not nil: a nil
// would send the chunk again and pay for it twice.
func TestBatchFindBareListFull(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, n := range []int{100, 101} {
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"id":"batch_%d","created_at":"2026-12-02T10:00:00Z","metadata":{"bobr_chunk":"other-%d"}}`, i, i)
		}
		v.Script(fakevendor.Reply{Path: "/v1/batches", Body: "[" + strings.Join(items, ",") + "]"})
		if ref, err := b.Find(context.Background(), tg, "chunk-7", since, 0); !errors.Is(err, errFindIncomplete) || ref != nil {
			t.Fatalf("Find on a bare list of %d = %+v, %v; want errFindIncomplete", n, ref, err)
		}
	}
	items := make([]string, 99)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"batch_%d","created_at":"2026-12-02T10:00:00Z","metadata":{"bobr_chunk":"other-%d"}}`, i, i)
	}
	v.Script(fakevendor.Reply{Path: "/v1/batches", Body: "[" + strings.Join(items, ",") + "]"})
	if ref, err := b.Find(context.Background(), tg, "chunk-7", since, 0); err != nil || ref != nil {
		t.Fatalf("Find on a bare list of 99 = %+v, %v; want nil", ref, err)
	}
}

// A vendor block's upload settings change the upload's path, its purpose and an extra file-name field, and a create
// answer wrapped in job names the batch.
func TestBatchSubmitUploadSettings(t *testing.T) {
	v, tg := batchVendor(t)
	vb := batchLimits
	vb.UploadPath, vb.FilePurpose, vb.FileNameField = "/files/upload", "batch-api", "file_name"
	v.Script(
		fakevendor.Reply{Path: "/v1/files/upload", Body: `{"id":"file-up-1","object":"file"}`},
		fakevendor.Reply{Path: "/v1/batches", Body: `{"job":{"id":"batch_t1","status":"VALIDATING","input_file_id":"file-up-1"},"warning":"a note"}`},
	)
	ref, err := NewBatch(http.DefaultClient).Submit(context.Background(), tg, vb, "chunk-t", chatItems("r0-1"))
	if err != nil || ref.ID != "batch_t1" || len(ref.Files) != 1 || ref.Files[0] != "file-up-1" {
		t.Fatalf("Submit = %+v, %v", ref, err)
	}
	reqs := v.Requests()
	if len(reqs) != 2 || reqs[0].Path != "/v1/files/upload" || reqs[1].Path != "/v1/batches" {
		t.Fatalf("%d requests: %+v", len(reqs), reqs)
	}
	upload := string(reqs[0].Body)
	for _, want := range []string{"name=\"purpose\"\r\n\r\nbatch-api\r\n", "name=\"file_name\"\r\n\r\nbobr-chunk-t.jsonl\r\n", `filename="bobr-chunk-t.jsonl"`} {
		if !strings.Contains(upload, want) {
			t.Fatalf("the upload has no %q:\n%s", want, upload)
		}
	}
	if strings.Contains(upload, "\r\n\r\nbatch\r\n") {
		t.Fatalf("the default purpose was sent too:\n%s", upload)
	}
}
