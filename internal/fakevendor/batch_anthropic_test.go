// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// msgVendor is a fake vendor that wants key sk-fake-b.
func msgVendor(t *testing.T) *Vendor {
	t.Helper()
	v := Start(t)
	v.Key = "sk-fake-b"
	return v
}

// msgCall sends one request with the key in x-api-key and anthropic-version set.
func msgCall(t *testing.T, v *Vendor, method, path, body string) (int, http.Header, []byte) {
	t.Helper()
	return fakeCall(t, v, method, path, body, "x-api-key", "sk-fake-b", "anthropic-version", "2023-06-01", "Content-Type", "application/json")
}

// msgRequests is a create body: one request per id, each for model "m-<id>".
func msgRequests(ids ...string) string {
	reqs := make([]string, len(ids))
	for i, id := range ids {
		reqs[i] = fmt.Sprintf(`{"custom_id":%q,"params":{"model":"m-%s","max_tokens":64,"messages":[{"role":"user","content":"row %s"}]}}`, id, id, id)
	}
	return `{"requests":[` + strings.Join(reqs, ",") + `]}`
}

// msgCreate creates a message batch of ids, which must answer 200, and answers its object.
func msgCreate(t *testing.T, v *Vendor, ids ...string) map[string]any {
	t.Helper()
	status, _, b := msgCall(t, v, "POST", "/v1/messages/batches", msgRequests(ids...))
	if status != 200 {
		t.Fatalf("create: %d %s", status, b)
	}
	return fakeJSON(t, b)
}

// msgGet is GET /v1/messages/batches/{id}, which must answer 200.
func msgGet(t *testing.T, v *Vendor, id any) map[string]any {
	t.Helper()
	status, _, b := msgCall(t, v, "GET", fmt.Sprintf("/v1/messages/batches/%s", id), "")
	if status != 200 {
		t.Fatalf("get %s: %d %s", id, status, b)
	}
	return fakeJSON(t, b)
}

// msgCounts is a batch object's request_counts.
func msgCounts(obj map[string]any) map[string]int {
	out := map[string]int{}
	c, _ := obj["request_counts"].(map[string]any)
	for k, n := range c {
		f, _ := n.(float64)
		out[k] = int(f)
	}
	return out
}

// msgResults is GET /v1/messages/batches/{id}/results, which must answer 200 JSONL, each line decoded.
func msgResults(t *testing.T, v *Vendor, id any) []map[string]any {
	t.Helper()
	status, h, b := msgCall(t, v, "GET", fmt.Sprintf("/v1/messages/batches/%s/results", id), "")
	if status != 200 || h.Get("Content-Type") != "application/x-jsonl" {
		t.Fatalf("results of %s: %d %s %s", id, status, h.Get("Content-Type"), b)
	}
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if line != "" {
			out = append(out, fakeJSON(t, []byte(line)))
		}
	}
	return out
}

// msgTypes is each line's result type.
func msgTypes(lines []map[string]any) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		r, _ := l["result"].(map[string]any)
		out[i], _ = r["type"].(string)
	}
	return out
}

// msgErrorType is an Anthropic error answer's error.type.
func msgErrorType(t *testing.T, b []byte) string {
	t.Helper()
	var e struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &e); err != nil || e.Type != "error" {
		t.Fatalf("not an Anthropic error: %s", b)
	}
	return e.Error.Type
}

// A message batch is created in_progress, ends at its first read when no script is queued, answers its results
// in reverse request order with each row's own model, and GET /_fake/batch lists it in request order.
func TestMessageBatchLifecycle(t *testing.T) {
	v := msgVendor(t)
	created := msgCreate(t, v, "r0-1", "r1-1", "r2-1")
	id, _ := created["id"].(string)
	if !strings.HasPrefix(id, "msgbatch_") || created["type"] != "message_batch" || created["processing_status"] != "in_progress" ||
		msgCounts(created)["processing"] != 3 || created["ended_at"] != nil || created["results_url"] != nil || created["cancel_initiated_at"] != nil {
		t.Fatalf("create answered %v", created)
	}
	at, err := time.Parse(time.RFC3339, created["created_at"].(string))
	if err != nil || time.Since(at) > time.Minute {
		t.Fatalf("created_at %v: %v", created["created_at"], err)
	}

	got := msgGet(t, v, id)
	if c := msgCounts(got); got["processing_status"] != "ended" || c["succeeded"] != 3 || c["processing"] != 0 || got["ended_at"] == nil ||
		got["results_url"] != v.URL+"/v1/messages/batches/"+id+"/results" || got["cancel_initiated_at"] != nil {
		t.Fatalf("after the default delay: %v", got)
	}

	lines := msgResults(t, v, id)
	if ids := customIDsOf(lines); !slices.Equal(ids, []string{"r2-1", "r1-1", "r0-1"}) {
		t.Fatalf("results in order %v, want the reverse of the request order", ids)
	}
	for _, l := range lines {
		r := l["result"].(map[string]any)
		msg, _ := r["message"].(map[string]any)
		content, _ := msg["content"].([]any)
		if r["type"] != "succeeded" || msg["model"] != "m-"+l["custom_id"].(string) || msg["type"] != "message" || len(content) != 1 ||
			content[0].(map[string]any)["text"] != "Hello from the fake vendor." || msg["stop_reason"] != "end_turn" {
			t.Errorf("line %v", l)
		}
		if u, _ := msg["usage"].(map[string]any); u["input_tokens"] != 12.0 || u["output_tokens"] != 5.0 {
			t.Errorf("usage %v", msg["usage"])
		}
	}

	recs := listBatches(t, v)
	if len(recs) != 1 || recs[0].ID != id || recs[0].Format != "anthropic" || recs[0].Rows != 3 ||
		!slices.Equal(recs[0].CustomIDs, []string{"r0-1", "r1-1", "r2-1"}) || recs[0].Status != phaseEnded || len(recs[0].Bodies) != 3 ||
		!strings.Contains(string(recs[0].Bodies[1]), `"m-r1-1"`) {
		t.Fatalf("GET /_fake/batch: %+v", recs)
	}
}

// customIDsOf is each line's custom_id.
func customIDsOf(lines []map[string]any) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i], _ = l["custom_id"].(string)
	}
	return out
}

// A create with a custom id Anthropic refuses, an id twice, no requests or a body that is not a create answers 400
// invalid_request_error; one without the key answers 401. None makes a batch.
func TestMessageBatchRefusesBadRequests(t *testing.T) {
	v := msgVendor(t)
	for name, body := range map[string]string{
		"space in id":   msgRequests("r 1"),
		"65 characters": msgRequests(strings.Repeat("a", 65)),
		"id twice":      msgRequests("r0-1", "r1-1", "r0-1"),
		"no requests":   `{"requests":[]}`,
		"no params":     `{"requests":[{"custom_id":"r0-1"}]}`,
		"not json":      `{"requests":`,
	} {
		status, _, b := msgCall(t, v, "POST", "/v1/messages/batches", body)
		if status != 400 || msgErrorType(t, b) != "invalid_request_error" {
			t.Errorf("%s: %d %s", name, status, b)
		}
	}
	status, _, b := fakeCall(t, v, "POST", "/v1/messages/batches", msgRequests("r0-1"), "anthropic-version", "2023-06-01")
	if status != 401 || msgErrorType(t, b) != "authentication_error" {
		t.Errorf("no key: %d %s", status, b)
	}
	if recs := v.Batches(); len(recs) != 0 {
		t.Fatalf("refused creates made batches: %+v", recs)
	}
	// A 64-character id is fine.
	msgCreate(t, v, strings.Repeat("a", 64))
}

// The script fields mean for a message batch what they mean for an OpenAI batch: expire, create_500, failed,
// and hang with a cancel that takes cancel_delay_s and finishes finish_on_cancel rows.
func TestMessageBatchScript(t *testing.T) {
	v := msgVendor(t)

	v.ScriptBatch(BatchScript{Expire: 1})
	id := msgCreate(t, v, "r0-1", "r1-1", "r2-1")["id"]
	got := msgGet(t, v, id)
	if c := msgCounts(got); got["processing_status"] != "ended" || c["expired"] != 1 || c["succeeded"] != 2 {
		t.Fatalf("expire 1: %v", got)
	}
	lines := msgResults(t, v, id)
	if types := msgTypes(lines); !slices.Equal(types, []string{"expired", "succeeded", "succeeded"}) || lines[0]["custom_id"] != "r2-1" {
		t.Fatalf("expire 1 results %v (the last row in request order expires)", lines)
	}

	v.ScriptBatch(BatchScript{Fail: "create_500"})
	status, _, b := msgCall(t, v, "POST", "/v1/messages/batches", msgRequests("r0-1"))
	if status != 500 || msgErrorType(t, b) != "api_error" {
		t.Fatalf("create_500: %d %s", status, b)
	}
	if n := len(v.Batches()); n != 1 {
		t.Fatalf("create_500 made a batch: %d batches", n)
	}

	v.ScriptBatch(BatchScript{Fail: "failed"})
	id = msgCreate(t, v, "r0-1", "r1-1")["id"]
	if got := msgGet(t, v, id); got["processing_status"] != "ended" || msgCounts(got)["errored"] != 2 {
		t.Fatalf("failed: %v", got)
	}
	for _, l := range msgResults(t, v, id) {
		r := l["result"].(map[string]any)
		e, _ := r["error"].(map[string]any)
		inner, _ := e["error"].(map[string]any)
		if r["type"] != "errored" || e["type"] != "error" || inner["type"] != "api_error" || inner["message"] != "fake failure" {
			t.Errorf("failed line %v", l)
		}
	}

	v.ScriptBatch(BatchScript{Hang: true, CancelDelayS: 1, FinishOnCancel: 1})
	id = msgCreate(t, v, "r0-1", "r1-1", "r2-1")["id"]
	time.Sleep(50 * time.Millisecond)
	if got := msgGet(t, v, id); got["processing_status"] != "in_progress" || msgCounts(got)["processing"] != 3 {
		t.Fatalf("hang: %v", got)
	}
	status, _, b = msgCall(t, v, "POST", fmt.Sprintf("/v1/messages/batches/%s/cancel", id), "")
	canceled := fakeJSON(t, b)
	if status != 200 || canceled["processing_status"] != "canceling" || canceled["cancel_initiated_at"] == nil {
		t.Fatalf("cancel: %d %s", status, b)
	}
	if status, _, b := msgCall(t, v, "GET", fmt.Sprintf("/v1/messages/batches/%s/results", id), ""); status != 400 {
		t.Fatalf("results while canceling: %d %s", status, b)
	}
	time.Sleep(1100 * time.Millisecond)
	got = msgGet(t, v, id)
	if c := msgCounts(got); got["processing_status"] != "ended" || got["cancel_initiated_at"] == nil || c["succeeded"] != 1 || c["canceled"] != 2 {
		t.Fatalf("after the cancel: %v", got)
	}
	lines = msgResults(t, v, id)
	if types := msgTypes(lines); !slices.Equal(types, []string{"canceled", "canceled", "succeeded"}) || lines[2]["custom_id"] != "r0-1" {
		t.Fatalf("results after the cancel %v", lines)
	}
	recs := v.Batches()
	if last := recs[len(recs)-1]; last.ID != id || last.Cancels != 1 || last.Status != phaseCanceled {
		t.Fatalf("record %+v", last)
	}

	// A cancel of a batch that ended only counts.
	again := fakeJSON(t, func() []byte { _, _, b := msgCall(t, v, "POST", fmt.Sprintf("/v1/messages/batches/%s/cancel", id), ""); return b }())
	if again["processing_status"] != "ended" || again["cancel_initiated_at"] != canceled["cancel_initiated_at"] || v.Batches()[len(recs)-1].Cancels != 2 {
		t.Fatalf("cancel after the end: %v", again)
	}
}

// Results and delete answer 400 until the batch has ended; then a delete answers message_batch_deleted, the
// record shows it, and the batch is gone from the vendor's API.
func TestMessageBatchResultsAndDeleteWaitForEnd(t *testing.T) {
	v := msgVendor(t)
	v.ScriptBatch(BatchScript{DelayS: 1})
	id := msgCreate(t, v, "r0-1", "r1-1")["id"].(string)
	for _, call := range [][2]string{{"GET", "/results"}, {"DELETE", ""}} {
		status, _, b := msgCall(t, v, call[0], "/v1/messages/batches/"+id+call[1], "")
		if status != 400 || msgErrorType(t, b) != "invalid_request_error" {
			t.Errorf("%s %s before the end: %d %s", call[0], call[1], status, b)
		}
	}
	time.Sleep(1100 * time.Millisecond)
	if lines := msgResults(t, v, id); len(lines) != 2 {
		t.Fatalf("%d result lines", len(lines))
	}
	status, _, b := msgCall(t, v, "DELETE", "/v1/messages/batches/"+id, "")
	if got := fakeJSON(t, b); status != 200 || got["id"] != id || got["type"] != "message_batch_deleted" {
		t.Fatalf("delete: %d %s", status, b)
	}
	if recs := v.Batches(); len(recs) != 1 || !slices.Equal(recs[0].DeletedFiles, []string{id}) {
		t.Fatalf("record after the delete: %+v", recs)
	}
	for _, method := range []string{"GET", "DELETE"} {
		if status, _, b := msgCall(t, v, method, "/v1/messages/batches/"+id, ""); status != 404 || msgErrorType(t, b) != "not_found_error" {
			t.Errorf("%s after the delete: %d %s", method, status, b)
		}
	}
	if status, _, b := msgCall(t, v, "GET", "/v1/messages/batches/msgbatch_none", ""); status != 404 || msgErrorType(t, b) != "not_found_error" {
		t.Errorf("unknown id: %d %s", status, b)
	}
}

// The list is newest first, limit at a time, and after_id pages to older batches.
func TestMessageBatchListPages(t *testing.T) {
	v := msgVendor(t)
	var ids []string
	for range 3 {
		ids = append(ids, msgCreate(t, v, "r0-1")["id"].(string))
	}
	list := func(query string) (data []string, more bool, first, last any) {
		t.Helper()
		status, _, b := msgCall(t, v, "GET", "/v1/messages/batches"+query, "")
		if status != 200 {
			t.Fatalf("list %s: %d %s", query, status, b)
		}
		page := fakeJSON(t, b)
		for _, o := range page["data"].([]any) {
			data = append(data, o.(map[string]any)["id"].(string))
		}
		return data, page["has_more"] == true, page["first_id"], page["last_id"]
	}
	data, more, first, last := list("?limit=2")
	if !slices.Equal(data, []string{ids[2], ids[1]}) || !more || first != ids[2] || last != ids[1] {
		t.Fatalf("page 1: %v more %v first %v last %v", data, more, first, last)
	}
	data, more, _, _ = list("?limit=2&after_id=" + last.(string))
	if !slices.Equal(data, []string{ids[0]}) || more {
		t.Fatalf("page 2: %v more %v", data, more)
	}
	if data, _, _, _ = list(""); len(data) != 3 {
		t.Fatalf("default limit: %v", data)
	}
	if status, _, _ := msgCall(t, v, "GET", "/v1/messages/batches?limit=101", ""); status != 400 {
		t.Fatalf("limit 101 answered %d", status)
	}
}

// POST /_fake/reset empties the message batches.
func TestMessageBatchReset(t *testing.T) {
	v := msgVendor(t)
	msgCreate(t, v, "r0-1")
	if status, _, b := fakeCall(t, v, "POST", "/_fake/reset", ""); status != 200 {
		t.Fatalf("reset: %d %s", status, b)
	}
	if recs := listBatches(t, v); len(recs) != 0 {
		t.Fatalf("GET /_fake/batch after the reset: %+v", recs)
	}
	status, _, b := msgCall(t, v, "GET", "/v1/messages/batches", "")
	if page := fakeJSON(t, b); status != 200 || len(page["data"].([]any)) != 0 || page["has_more"] != false {
		t.Fatalf("list after the reset: %d %s", status, b)
	}
}
