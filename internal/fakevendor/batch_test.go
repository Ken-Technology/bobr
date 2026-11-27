// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// chatLine is one line of an OpenAI batch input file: a chat request for custom id id.
func chatLine(id string) string {
	return fmt.Sprintf(`{"custom_id":%q,"method":"POST","url":"/v1/chat/completions","body":%s}`, id, chatFor("m-1", "row "+id))
}

// uploadFile posts content to POST /v1/files as multipart with purpose, and answers the status and the answer.
func uploadFile(t *testing.T, v *Vendor, purpose, content string) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("purpose", purpose); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile("file", "rows.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	status, _, b := fakeCall(t, v, "POST", "/v1/files", body.String(), "Content-Type", mw.FormDataContentType())
	return status, fakeJSON(t, b)
}

// createBatch uploads a chat line for each id and creates an OpenAI batch of them for chunk; it answers the
// create's status and answer.
func createBatch(t *testing.T, v *Vendor, chunk string, lines ...string) (int, map[string]any) {
	t.Helper()
	status, file := uploadFile(t, v, "batch", strings.Join(lines, "\n")+"\n")
	if status != 200 {
		t.Fatalf("upload: %d %v", status, file)
	}
	endpoint := "/v1/chat/completions"
	if len(lines) > 0 {
		var l struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal([]byte(lines[0]), &l)
		endpoint = l.URL
	}
	body := fmt.Sprintf(`{"input_file_id":%q,"endpoint":%q,"completion_window":"24h","metadata":{"bobr_chunk":%q}}`,
		file["id"], endpoint, chunk)
	status, _, b := fakeCall(t, v, "POST", "/v1/batches", body)
	return status, fakeJSON(t, b)
}

// chatBatch is createBatch of a chat line for each id, which must answer 200.
func chatBatch(t *testing.T, v *Vendor, ids ...string) map[string]any {
	t.Helper()
	lines := make([]string, len(ids))
	for i, id := range ids {
		lines[i] = chatLine(id)
	}
	status, obj := createBatch(t, v, "c-1", lines...)
	if status != 200 {
		t.Fatalf("create: %d %v", status, obj)
	}
	return obj
}

// getBatch is GET /v1/batches/{id}, which must answer 200.
func getBatch(t *testing.T, v *Vendor, id any) map[string]any {
	t.Helper()
	status, _, b := fakeCall(t, v, "GET", fmt.Sprintf("/v1/batches/%s", id), "")
	if status != 200 {
		t.Fatalf("get batch %s: %d %s", id, status, b)
	}
	return fakeJSON(t, b)
}

// cancelBatch is POST /v1/batches/{id}/cancel, which must answer 200.
func cancelBatch(t *testing.T, v *Vendor, id any) map[string]any {
	t.Helper()
	status, _, b := fakeCall(t, v, "POST", fmt.Sprintf("/v1/batches/%s/cancel", id), "")
	if status != 200 {
		t.Fatalf("cancel batch %s: %d %s", id, status, b)
	}
	return fakeJSON(t, b)
}

// fileLines is each line of a file's content, decoded; a nil id is no file.
func fileLines(t *testing.T, v *Vendor, id any) []map[string]any {
	t.Helper()
	if id == nil {
		return nil
	}
	status, h, b := fakeCall(t, v, "GET", fmt.Sprintf("/v1/files/%s/content", id), "")
	if status != 200 || h.Get("Content-Type") != "application/jsonl" {
		t.Fatalf("content of %s: %d %s %s", id, status, h.Get("Content-Type"), b)
	}
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if line != "" {
			out = append(out, fakeJSON(t, []byte(line)))
		}
	}
	return out
}

// customIDs is the custom_id of each line.
func customIDs(lines []map[string]any) []string {
	ids := make([]string, len(lines))
	for i, l := range lines {
		ids[i], _ = l["custom_id"].(string)
	}
	return ids
}

// errorCodes is the error code of each line, "" for a line with none.
func errorCodes(lines []map[string]any) []string {
	codes := make([]string, len(lines))
	for i, l := range lines {
		if e, ok := l["error"].(map[string]any); ok {
			codes[i], _ = e["code"].(string)
		}
	}
	return codes
}

// listBatches is GET /_fake/batch.
func listBatches(t *testing.T, v *Vendor) []BatchRecord {
	t.Helper()
	status, _, b := fakeCall(t, v, "GET", "/_fake/batch", "")
	var out struct {
		Batches []BatchRecord `json:"batches"`
	}
	if status != 200 || json.Unmarshal(b, &out) != nil || out.Batches == nil {
		t.Fatalf("GET /_fake/batch: %d %s", status, b)
	}
	return out.Batches
}

// POST /_fake/batch queues scripts that created batches take in order; GET lists the batches; POST /_fake/reset
// empties both; ScriptBatch and Batches do the same in Go.
func TestFakeBatchControl(t *testing.T) {
	v := Start(t)
	for i, script := range []string{`{"hang": true}`, `{"fail": "failed"}`} {
		status, _, b := fakeCall(t, v, "POST", "/_fake/batch", script)
		if want := fmt.Sprintf(`{"queued":%d}`, i+1); status != 200 || string(b) != want {
			t.Fatalf("script %d: %d %s, want %s", i, status, b, want)
		}
	}
	obj := chatBatch(t, v, "r0-1", "r1-1", "r2-1")
	if obj["status"] != "validating" || obj["object"] != "batch" || !strings.HasPrefix(obj["id"].(string), "batch_") {
		t.Fatalf("create answered %v", obj)
	}
	if got := getBatch(t, v, obj["id"]); got["status"] != "in_progress" {
		t.Fatalf("the first batch did not take the first script (hang): %v", got)
	}

	list := listBatches(t, v)
	if len(list) != 1 {
		t.Fatalf("GET /_fake/batch listed %d batches, want 1", len(list))
	}
	rec := list[0]
	if rec.ID != obj["id"] || rec.Format != "openai" || rec.Endpoint != "/v1/chat/completions" || rec.Window != "24h" ||
		rec.Rows != 3 || rec.Status != "running" || rec.Cancels != 0 || len(rec.DeletedFiles) != 0 ||
		!slices.Equal(rec.CustomIDs, []string{"r0-1", "r1-1", "r2-1"}) || rec.Metadata["bobr_chunk"] != "c-1" {
		t.Fatalf("record = %+v", rec)
	}
	if len(rec.URLs) != 3 || rec.URLs[2] != "/v1/chat/completions" || len(rec.Bodies) != 3 || string(rec.Bodies[1]) != chatFor("m-1", "row r1-1") {
		t.Fatalf("record urls %v, bodies %s", rec.URLs, rec.Bodies)
	}

	if status, _, b := fakeCall(t, v, "POST", "/_fake/reset", ""); status != 200 {
		t.Fatalf("reset: %d %s", status, b)
	}
	if list := listBatches(t, v); len(list) != 0 {
		t.Fatalf("after reset GET /_fake/batch listed %v", list)
	}
	// The second script (fail) went with the reset: a batch with none ends, all answered.
	if got := getBatch(t, v, chatBatch(t, v, "r0-1")["id"]); got["status"] != "completed" {
		t.Fatalf("after reset a batch took a script: %v", got)
	}

	// The same in Go.
	v.Reset()
	v.ScriptBatch(BatchScript{Hang: true})
	id := chatBatch(t, v, "r0-1", "r1-1")["id"]
	recs := v.Batches()
	if len(recs) != 1 || recs[0].ID != id || recs[0].Status != "running" || !slices.Equal(recs[0].CustomIDs, []string{"r0-1", "r1-1"}) {
		t.Fatalf("Batches = %+v", recs)
	}
	v.Reset()
	if recs := v.Batches(); recs == nil || len(recs) != 0 {
		t.Fatalf("after Reset Batches = %#v, want empty", recs)
	}

	// Bad scripts and methods.
	for _, bad := range []string{`{"fail": "sometimes"}`, `{"delay_s": -1}`, `{"expire": -2}`, `{"nope": 1}`, `{"cancel_delay_s": 1e9}`} {
		if status, _, b := fakeCall(t, v, "POST", "/_fake/batch", bad); status != 400 || !strings.Contains(string(b), "error") {
			t.Errorf("script %s: %d %s, want 400", bad, status, b)
		}
	}
	if status, h, _ := fakeCall(t, v, "PUT", "/_fake/batch", `{}`); status != 405 || h.Get("Allow") != "GET, POST" {
		t.Errorf("PUT /_fake/batch: %d %v, want 405", status, h)
	}
}

// A batch runs on the wall clock: delay_s ends it, a cancel ends it after cancel_delay_s, finish_on_cancel and
// expire split its rows between the output and the error file, and create_500 makes no batch.
func TestFakeBatchClock(t *testing.T) {
	t.Run("delay", func(t *testing.T) {
		v := Start(t)
		v.ScriptBatch(BatchScript{DelayS: 0.2})
		start := time.Now()
		id := chatBatch(t, v, "r0-1", "r1-1", "r2-1")["id"]
		// The read must come before the delay ends; a runner too slow for that skips the check.
		if got := getBatch(t, v, id); time.Since(start) < 150*time.Millisecond && (got["status"] != "in_progress" || got["output_file_id"] != nil) {
			t.Fatalf("before the delay: %v", got)
		}
		time.Sleep(300 * time.Millisecond)
		got := getBatch(t, v, id)
		counts, _ := got["request_counts"].(map[string]any)
		if got["status"] != "completed" || got["error_file_id"] != nil || counts["total"] != 3.0 || counts["completed"] != 3.0 || counts["failed"] != 0.0 {
			t.Fatalf("after the delay: %v", got)
		}
		if out := fileLines(t, v, got["output_file_id"]); !slices.Equal(customIDs(out), []string{"r0-1", "r1-1", "r2-1"}) {
			t.Fatalf("output lines %v", out)
		}
		if v.Batches()[0].Status != "ended" {
			t.Fatalf("record status %q, want ended", v.Batches()[0].Status)
		}
	})
	t.Run("cancel delay", func(t *testing.T) {
		v := Start(t)
		fakeCall(t, v, "POST", "/_fake/batch", `{"hang": true, "cancel_delay_s": 0.2}`)
		id := chatBatch(t, v, "r0-1", "r1-1")["id"]
		time.Sleep(50 * time.Millisecond)
		if got := getBatch(t, v, id); got["status"] != "in_progress" {
			t.Fatalf("a hanging batch is %v", got["status"])
		}
		start := time.Now()
		if got := cancelBatch(t, v, id); got["status"] != "cancelling" {
			t.Fatalf("the cancel answered %v", got["status"])
		}
		// The record must be read before the cancel delay ends; a runner too slow for that skips the status.
		if rec := v.Batches()[0]; rec.Cancels != 1 || time.Since(start) < 150*time.Millisecond && rec.Status != "canceling" {
			t.Fatalf("record %+v", rec)
		}
		time.Sleep(300 * time.Millisecond)
		got := getBatch(t, v, id)
		if got["status"] != "cancelled" || got["output_file_id"] != nil {
			t.Fatalf("after the cancel delay: %v", got)
		}
		if codes := errorCodes(fileLines(t, v, got["error_file_id"])); !slices.Equal(codes, []string{"batch_cancelled", "batch_cancelled"}) {
			t.Fatalf("error codes %v", codes)
		}
	})
	t.Run("finish on cancel", func(t *testing.T) {
		v := Start(t)
		v.ScriptBatch(BatchScript{Hang: true, FinishOnCancel: 1})
		id := chatBatch(t, v, "r0-1", "r1-1", "r2-1")["id"]
		if got := cancelBatch(t, v, id); got["status"] != "cancelled" {
			t.Fatalf("with no cancel delay the cancel answered %v", got["status"])
		}
		got := getBatch(t, v, id)
		out, errs := fileLines(t, v, got["output_file_id"]), fileLines(t, v, got["error_file_id"])
		if len(out) != 1 || out[0]["custom_id"] != "r0-1" || out[0]["error"] != nil {
			t.Fatalf("output lines %v", out)
		}
		if resp, _ := out[0]["response"].(map[string]any); resp["status_code"] != 200.0 || !strings.HasPrefix(out[0]["id"].(string), "batch_req_") {
			t.Fatalf("output line %v", out[0])
		}
		if !slices.Equal(customIDs(errs), []string{"r1-1", "r2-1"}) || !slices.Equal(errorCodes(errs), []string{"batch_cancelled", "batch_cancelled"}) || errs[0]["response"] != nil {
			t.Fatalf("error lines %v", errs)
		}
		// A cancel after the batch ended changes nothing but the count.
		cancelBatch(t, v, id)
		if rec := v.Batches()[0]; rec.Status != "canceled" || rec.Cancels != 2 {
			t.Fatalf("record %+v", rec)
		}
	})
	t.Run("expire", func(t *testing.T) {
		v := Start(t)
		fakeCall(t, v, "POST", "/_fake/batch", `{"expire": 1}`)
		id := chatBatch(t, v, "r0-1", "r1-1", "r2-1")["id"]
		got := getBatch(t, v, id)
		counts, _ := got["request_counts"].(map[string]any)
		if got["status"] != "expired" || counts["completed"] != 2.0 || counts["failed"] != 1.0 {
			t.Fatalf("expired batch: %v", got)
		}
		if out := fileLines(t, v, got["output_file_id"]); !slices.Equal(customIDs(out), []string{"r0-1", "r1-1"}) {
			t.Fatalf("output lines %v", out)
		}
		errs := fileLines(t, v, got["error_file_id"])
		if !slices.Equal(customIDs(errs), []string{"r2-1"}) || !slices.Equal(errorCodes(errs), []string{"batch_expired"}) {
			t.Fatalf("error lines %v", errs)
		}
		// A cancel after the batch ended changes nothing but the count.
		if got := cancelBatch(t, v, id); got["status"] != "expired" {
			t.Fatalf("a cancel changed an expired batch: %v", got["status"])
		}
	})
	t.Run("failed", func(t *testing.T) {
		v := Start(t)
		v.ScriptBatch(BatchScript{Fail: "failed"})
		got := getBatch(t, v, chatBatch(t, v, "r0-1")["id"])
		errs, _ := got["errors"].(map[string]any)
		data, _ := errs["data"].([]any)
		if got["status"] != "failed" || len(data) != 1 || data[0].(map[string]any)["message"] != "the fake batch failed" ||
			got["output_file_id"] != nil || got["error_file_id"] != nil {
			t.Fatalf("failed batch: %v", got)
		}
	})
	t.Run("create 500", func(t *testing.T) {
		v := Start(t)
		fakeCall(t, v, "POST", "/_fake/batch", `{"fail": "create_500"}`)
		if status, obj := createBatch(t, v, "c-1", chatLine("r0-1")); status != 500 || obj["error"] == nil {
			t.Fatalf("create: %d %v, want 500", status, obj)
		}
		if list := listBatches(t, v); len(list) != 0 {
			t.Fatalf("a failed create listed %v", list)
		}
		// The script was taken: the next create makes a batch.
		if status, _ := createBatch(t, v, "c-1", chatLine("r0-1")); status != 200 {
			t.Fatalf("the next create answered %d", status)
		}
	})
}

// Each output line's body is the fake's own answer for the line's url and body: a chat line gets what
// POST /v1/chat/completions answers, an embeddings line what POST /v1/embeddings answers, and a model
// PUT /_fake/missing names gets its 404 in the error file.
func TestFakeBatchLineAnswers(t *testing.T) {
	v := Start(t)
	v.UsageFor = func(Request) *Usage { return &Usage{Prompt: 40, Completion: 9} }
	status, _, live := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "row r0-1"))
	if status != 200 {
		t.Fatalf("live chat: %d %s", status, live)
	}
	out := fileLines(t, v, getBatch(t, v, chatBatch(t, v, "r0-1")["id"])["output_file_id"])
	if len(out) != 1 {
		t.Fatalf("output lines %v", out)
	}
	resp, _ := out[0]["response"].(map[string]any)
	body, _ := json.Marshal(resp["body"])
	if resp["status_code"] != 200.0 || chatText(t, body) != chatText(t, live) || chatText(t, body) != defaultText {
		t.Fatalf("line body %s, live %s", body, live)
	}
	if got, want := chatUsage(t, body), chatUsage(t, live); fmt.Sprint(got) != fmt.Sprint(want) || got["prompt_tokens"] != 40.0 {
		t.Fatalf("line usage %v, live usage %v", got, want)
	}

	embedLine := `{"custom_id":"r1-1","method":"POST","url":"/v1/embeddings","body":{"model":"e-1","input":["a","b"]}}`
	status, obj := createBatch(t, v, "c-2", embedLine)
	if status != 200 {
		t.Fatalf("embeddings batch: %d %v", status, obj)
	}
	out = fileLines(t, v, getBatch(t, v, obj["id"])["output_file_id"])
	resp, _ = out[0]["response"].(map[string]any)
	eb, _ := resp["body"].(map[string]any)
	if data, _ := eb["data"].([]any); len(data) != 2 || eb["object"] != "list" {
		t.Fatalf("embeddings line %v", out[0])
	}

	v.SetMissing("gone-1")
	gone := `{"custom_id":"r2-1","method":"POST","url":"/v1/chat/completions","body":{"model":"gone-1","messages":[{"role":"user","content":"x"}]}}`
	status, obj = createBatch(t, v, "c-3", chatLine("r3-1"), gone)
	if status != 200 {
		t.Fatalf("batch: %d %v", status, obj)
	}
	got := getBatch(t, v, obj["id"])
	errs := fileLines(t, v, got["error_file_id"])
	if len(errs) != 1 || errs[0]["custom_id"] != "r2-1" || errs[0]["error"] != nil {
		t.Fatalf("error lines %v", errs)
	}
	if resp, _ := errs[0]["response"].(map[string]any); resp["status_code"] != 404.0 {
		t.Fatalf("missing model line %v", errs[0])
	}
	if out := fileLines(t, v, got["output_file_id"]); !slices.Equal(customIDs(out), []string{"r3-1"}) {
		t.Fatalf("output lines %v", out)
	}
}

// A row whose usage from UsageFor the routes would refuse answers 500, as a live call does.
func TestFakeBatchLineBadUsage(t *testing.T) {
	v := Start(t)
	v.UsageFor = func(req Request) *Usage {
		if req.Path != "/v1/chat/completions" {
			return nil // the file and batch endpoints
		}
		return &Usage{Prompt: 2, Cached: 3}
	}
	errs := fileLines(t, v, getBatch(t, v, chatBatch(t, v, "r0-1")["id"])["error_file_id"])
	if len(errs) != 1 {
		t.Fatalf("error lines %v", errs)
	}
	if resp, _ := errs[0]["response"].(map[string]any); resp["status_code"] != 500.0 {
		t.Fatalf("row %v, want status 500", errs[0])
	}
}

// The file endpoints: an upload needs purpose batch, a file reads back and deletes once, and a create refuses
// an input whose lines are not the batch's endpoint.
func TestFakeBatchFiles(t *testing.T) {
	v := Start(t)
	v.Key = "sk-fake"
	auth := []string{"Authorization", "Bearer sk-fake"}
	if status, _, _ := fakeCall(t, v, "GET", "/v1/batches", ""); status != 401 {
		t.Fatalf("a request with no key answered %d", status)
	}
	v.Key = ""

	if status, obj := uploadFile(t, v, "fine-tune", chatLine("r0-1")); status != 400 || obj["error"] == nil {
		t.Fatalf("purpose fine-tune: %d %v", status, obj)
	}
	status, file := uploadFile(t, v, "batch", chatLine("r0-1")+"\n")
	if status != 200 || file["object"] != "file" || file["purpose"] != "batch" || file["filename"] != "rows.jsonl" ||
		file["bytes"] != float64(len(chatLine("r0-1"))+1) || !strings.HasPrefix(file["id"].(string), "file-") {
		t.Fatalf("upload: %d %v", status, file)
	}
	id := file["id"].(string)
	if status, _, b := fakeCall(t, v, "GET", "/v1/files/"+id, "", auth...); status != 200 || fakeJSON(t, b)["id"] != id {
		t.Fatalf("get file: %d %s", status, b)
	}
	if lines := fileLines(t, v, id); len(lines) != 1 || lines[0]["custom_id"] != "r0-1" {
		t.Fatalf("content %v", lines)
	}

	wrong := strings.Replace(chatLine("r0-1"), "/v1/chat/completions", "/v1/embeddings", 1)
	if status, obj := createBatch(t, v, "c-1", chatLine("r0-1"), wrong); status != 400 || obj["error"] == nil {
		t.Fatalf("a line with another url: %d %v", status, obj)
	}
	if status, obj := createBatch(t, v, "c-1", chatLine("r0-1"), chatLine("r0-1")); status != 400 {
		t.Fatalf("a repeated custom id: %d %v", status, obj)
	}
	if status, _, b := fakeCall(t, v, "POST", "/v1/batches", `{"input_file_id":"file-none","endpoint":"/v1/chat/completions","completion_window":"24h"}`); status != 400 {
		t.Fatalf("an unknown input file: %d %s", status, b)
	}

	if status, _, b := fakeCall(t, v, "DELETE", "/v1/files/"+id, ""); status != 200 || fakeJSON(t, b)["deleted"] != true {
		t.Fatalf("delete: %d %s", status, b)
	}
	for _, method := range []string{"GET", "DELETE"} {
		if status, _, _ := fakeCall(t, v, method, "/v1/files/"+id, ""); status != http.StatusNotFound {
			t.Fatalf("%s a deleted file: %d", method, status)
		}
	}
	if status, _, _ := fakeCall(t, v, "GET", "/v1/batches/batch_none", ""); status != http.StatusNotFound {
		t.Fatalf("an unknown batch: %d", status)
	}
}

// GET /v1/batches lists newest first, limit at a time, and after pages on.
func TestFakeBatchList(t *testing.T) {
	v := Start(t)
	var ids []any
	for i := range 3 {
		ids = append(ids, chatBatch(t, v, fmt.Sprintf("r%d-1", i))["id"])
	}
	status, _, b := fakeCall(t, v, "GET", "/v1/batches?limit=2", "")
	page := fakeJSON(t, b)
	data, _ := page["data"].([]any)
	if status != 200 || page["object"] != "list" || len(data) != 2 || page["has_more"] != true ||
		page["first_id"] != ids[2] || page["last_id"] != ids[1] || data[0].(map[string]any)["id"] != ids[2] {
		t.Fatalf("first page: %d %s", status, b)
	}
	_, _, b = fakeCall(t, v, "GET", fmt.Sprintf("/v1/batches?limit=2&after=%s", ids[1]), "")
	page = fakeJSON(t, b)
	data, _ = page["data"].([]any)
	if len(data) != 1 || page["has_more"] != false || data[0].(map[string]any)["id"] != ids[0] {
		t.Fatalf("second page: %s", b)
	}
	if status, _, _ := fakeCall(t, v, "GET", "/v1/batches?limit=0", ""); status != 400 {
		t.Fatalf("limit 0 answered %d", status)
	}
}
