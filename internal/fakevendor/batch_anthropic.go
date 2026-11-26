// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
)

// Anthropic's Message Batches API, on the batch state of batch_state.go. Each row is answered as /v1/messages
// answers it alone. A message batch has no files: its delete is recorded as its own id in the record's
// deleted_files, and a deleted batch is unknown to these endpoints.

func init() {
	for pattern, answer := range map[string]func(w http.ResponseWriter, req Request, r Reply){
		"POST /v1/messages/batches":             messageBatchCreate,
		"GET /v1/messages/batches":              messageBatchList,
		"GET /v1/messages/batches/{id}":         messageBatchGet,
		"POST /v1/messages/batches/{id}/cancel": messageBatchCancel,
		"GET /v1/messages/batches/{id}/results": messageBatchResults,
		"DELETE /v1/messages/batches/{id}":      messageBatchDelete,
	} {
		addFormat(pattern, format{answer: answer, fail: anthropicFail})
	}
}

// messageBatchSeq numbers the message batches, for their ids.
var messageBatchSeq atomic.Int64

// messageBatchMaxRequests is the most requests one message batch holds.
const messageBatchMaxRequests = 100_000

// messageCustomID is the custom ids Anthropic takes.
var messageCustomID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// messageError writes an Anthropic error answer with errType and msg.
func messageError(w http.ResponseWriter, status int, errType, msg string) {
	writeJSON(w, status, map[string]any{"type": "error", "error": map[string]any{"type": errType, "message": msg}})
}

// messageBatchCreate is POST /v1/messages/batches: {"requests": [{"custom_id", "params"}]}. It makes a batch of
// the requests, in order, with the next script and answers its object, in_progress.
func messageBatchCreate(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Requests []struct {
			CustomID string          `json:"custom_id"`
			Params   json.RawMessage `json:"params"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(req.Body, &in); err != nil {
		messageError(w, http.StatusBadRequest, "invalid_request_error", "the body must be {\"requests\": [...]}")
		return
	}
	if len(in.Requests) == 0 || len(in.Requests) > messageBatchMaxRequests {
		messageError(w, http.StatusBadRequest, "invalid_request_error", "requests: must hold 1 to 100000 requests")
		return
	}
	lines := make([]batchLine, 0, len(in.Requests))
	seen := map[string]bool{}
	for i, r := range in.Requests {
		switch {
		case !messageCustomID.MatchString(r.CustomID):
			messageError(w, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("requests.%d.custom_id: must be 1 to 64 of a-z, A-Z, 0-9, _ and -", i))
			return
		case seen[r.CustomID]:
			messageError(w, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("requests.%d.custom_id: %s is used twice", i, r.CustomID))
			return
		case !bytes.HasPrefix(bytes.TrimSpace(r.Params), []byte("{")):
			messageError(w, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("requests.%d.params: must be a Messages API body", i))
			return
		}
		seen[r.CustomID] = true
		lines = append(lines, batchLine{CustomID: r.CustomID, URL: "/v1/messages", Body: r.Params})
	}
	s := stateOf(req.v)
	b, err := s.create("anthropic", BatchRecord{ID: "msgbatch_fake_" + strconv.FormatInt(messageBatchSeq.Add(1), 10)}, lines)
	if err != nil {
		anthropicFail(w, http.StatusInternalServerError)
		return
	}
	s.mu.Lock()
	obj := s.messageBatch(req.v, b, time.Time{})
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, obj)
}

// messageBatchList is GET /v1/messages/batches: limit (1 to 100, default 20) message batches, newest first,
// older than the batch after_id names.
func messageBatchList(w http.ResponseWriter, req Request, _ Reply) {
	q := req.in.URL.Query()
	limit := 20
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 100 {
			messageError(w, http.StatusBadRequest, "invalid_request_error", "limit: must be from 1 to 100")
			return
		}
		limit = n
	}
	s, now := stateOf(req.v), time.Now()
	s.mu.Lock()
	var all []*fakeBatch // newest first
	for i := len(s.batches) - 1; i >= 0; i-- {
		if b := s.batches[i]; messageBatchLive(b) {
			all = append(all, b)
		}
	}
	start := 0
	if after := q.Get("after_id"); after != "" {
		start = len(all) // an unknown batch lists nothing
		for i, b := range all {
			if b.rec.ID == after {
				start = i + 1
				break
			}
		}
	}
	data := []any{}
	for i := start; i < len(all) && len(data) < limit; i++ {
		data = append(data, s.messageBatch(req.v, all[i], now))
	}
	more := start+len(data) < len(all)
	s.mu.Unlock()
	var first, last any
	if len(data) > 0 {
		first, last = data[0].(map[string]any)["id"], data[len(data)-1].(map[string]any)["id"]
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data, "has_more": more, "first_id": first, "last_id": last})
}

// messageBatchGet is GET /v1/messages/batches/{id}: the batch object.
func messageBatchGet(w http.ResponseWriter, req Request, _ Reply) {
	messageBatchAnswer(w, req, func(s *batchState, b *fakeBatch, now time.Time) {
		writeJSON(w, http.StatusOK, s.messageBatch(req.v, b, now))
	})
}

// messageBatchCancel is POST /v1/messages/batches/{id}/cancel: it counts the cancel, starts it when the batch
// runs, and answers the batch object. A batch that ended is answered unchanged.
func messageBatchCancel(w http.ResponseWriter, req Request, _ Reply) {
	messageBatchAnswer(w, req, func(s *batchState, b *fakeBatch, now time.Time) {
		b.cancel(now)
		writeJSON(w, http.StatusOK, s.messageBatch(req.v, b, now))
	})
}

// messageBatchResults is GET /v1/messages/batches/{id}/results: once the batch has ended, one JSONL line per
// row, in reverse request order, so a reader that assumes request order fails.
func messageBatchResults(w http.ResponseWriter, req Request, _ Reply) {
	messageBatchAnswer(w, req, func(s *batchState, b *fakeBatch, now time.Time) {
		results, ok := s.messageResults(req.v, b, now)
		if !ok {
			messageError(w, http.StatusBadRequest, "invalid_request_error", "the batch is still processing")
			return
		}
		var buf bytes.Buffer
		for i := len(results) - 1; i >= 0; i-- {
			line, _ := json.Marshal(map[string]any{"custom_id": b.rec.CustomIDs[i], "result": results[i]})
			buf.Write(line)
			buf.WriteByte('\n')
		}
		w.Header().Set("Content-Type", "application/x-jsonl")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
	})
}

// messageBatchDelete is DELETE /v1/messages/batches/{id}: once the batch has ended, it records the delete.
func messageBatchDelete(w http.ResponseWriter, req Request, _ Reply) {
	messageBatchAnswer(w, req, func(s *batchState, b *fakeBatch, now time.Time) {
		if messagePhase(b.phase(now)) != "ended" {
			messageError(w, http.StatusBadRequest, "invalid_request_error", "a batch can be deleted only once it has ended")
			return
		}
		b.rec.DeletedFiles = append(b.rec.DeletedFiles, b.rec.ID)
		writeJSON(w, http.StatusOK, map[string]any{"id": b.rec.ID, "type": "message_batch_deleted"})
	})
}

// messageBatchAnswer runs answer, holding the state's lock, on the message batch the path names; an unknown
// or deleted one answers 404.
func messageBatchAnswer(w http.ResponseWriter, req Request, answer func(s *batchState, b *fakeBatch, now time.Time)) {
	s, id := stateOf(req.v), req.in.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.batch(id)
	if b == nil || !messageBatchLive(b) {
		messageError(w, http.StatusNotFound, "not_found_error", "no message batch "+id)
		return
	}
	answer(s, b, time.Now())
}

// messageBatchLive reports whether b is a message batch that was not deleted.
func messageBatchLive(b *fakeBatch) bool {
	return b.rec.Format == "anthropic" && !slices.Contains(b.rec.DeletedFiles, b.rec.ID)
}

// messagePhase is Anthropic's processing_status for a phase: a batch that expired, failed or was canceled has
// ended too.
func messagePhase(phase string) string {
	switch phase {
	case phaseRunning:
		return "in_progress"
	case phaseCanceling:
		return "canceling"
	}
	return "ended"
}

// messageTime is t in RFC 3339.
func messageTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// messageBatch is a batch's object at now; a zero now is the answer to its create, in_progress. The caller
// holds s.mu.
func (s *batchState) messageBatch(v *Vendor, b *fakeBatch, now time.Time) map[string]any {
	counts := map[string]int{"processing": 0, "succeeded": 0, "errored": 0, "canceled": 0, "expired": 0}
	status := "in_progress"
	if !now.IsZero() {
		status = messagePhase(b.phase(now))
	}
	results, ended := s.messageResults(v, b, now)
	if !ended || status != "ended" {
		counts["processing"] = b.rec.Rows
	}
	for _, r := range results {
		counts[r["type"].(string)]++
	}
	obj := map[string]any{
		"id": b.rec.ID, "type": "message_batch", "processing_status": status, "request_counts": counts,
		"created_at": messageTime(b.created), "expires_at": messageTime(b.created.Add(24 * time.Hour)),
		"ended_at": nil, "cancel_initiated_at": nil, "archived_at": nil, "results_url": nil,
	}
	if !b.canceledAt.IsZero() {
		obj["cancel_initiated_at"] = messageTime(b.canceledAt)
	}
	if status == "ended" {
		end := b.created.Add(seconds(b.script.DelayS))
		switch {
		case b.script.Fail == "failed":
			end = b.created
		case !b.canceledAt.IsZero():
			end = b.canceledAt.Add(seconds(b.script.CancelDelayS))
		}
		obj["ended_at"] = messageTime(end)
		obj["results_url"] = v.URL + "/v1/messages/batches/" + b.rec.ID + "/results"
	}
	return obj
}

// messageResults is each row's result, in request order, once the batch has ended at now: succeeded with the
// row's message, errored with its error answer, expired or canceled. A batch whose script says failed has every
// row errored. A zero now, or a batch that has not ended, has none. The caller holds s.mu.
func (s *batchState) messageResults(v *Vendor, b *fakeBatch, now time.Time) ([]map[string]any, bool) {
	if now.IsZero() {
		return nil, false
	}
	out := make([]map[string]any, b.rec.Rows)
	if b.phase(now) == phaseFailed {
		for i := range out {
			out[i] = map[string]any{"type": "errored", "error": map[string]any{"type": "error",
				"error": map[string]any{"type": "api_error", "message": "fake failure"}}}
		}
		return out, true
	}
	if !s.settle(v, b, now) {
		return nil, false
	}
	for i, a := range b.answers {
		switch {
		case a.outcome == rowExpired:
			out[i] = map[string]any{"type": "expired"}
		case a.outcome == rowCanceled:
			out[i] = map[string]any{"type": "canceled"}
		case a.status == http.StatusOK && json.Valid(a.body):
			out[i] = map[string]any{"type": "succeeded", "message": json.RawMessage(a.body)}
		case json.Valid(a.body):
			out[i] = map[string]any{"type": "errored", "error": json.RawMessage(a.body)}
		default:
			out[i] = map[string]any{"type": "errored", "error": map[string]any{"type": "error",
				"error": map[string]any{"type": "api_error", "message": "the fake's answer is not JSON"}}}
		}
	}
	return out, true
}
