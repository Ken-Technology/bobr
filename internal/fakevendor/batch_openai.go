// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// OpenAI's Batch API: the file endpoints a batch's input, output and error files go through, and the batch
// endpoints. Each answers like OpenAI's, on the batch state of batch_state.go. docs/fake-vendor.md describes them.

func init() {
	for pattern, answer := range map[string]func(w http.ResponseWriter, req Request, r Reply){
		"POST /v1/files":               openAIFileUpload,
		"GET /v1/files/{id}":           openAIFileGet,
		"GET /v1/files/{id}/content":   openAIFileContent,
		"DELETE /v1/files/{id}":        openAIFileDelete,
		"POST /v1/batches":             openAIBatchCreate,
		"GET /v1/batches":              openAIBatchList,
		"GET /v1/batches/{id}":         openAIBatchGet,
		"POST /v1/batches/{id}/cancel": openAIBatchCancel,
	} {
		addFormat(pattern, format{answer: answer, fail: openAIFail, openAI: true})
	}
}

// openAIStatus is OpenAI's name for each phase of a batch.
var openAIStatus = map[string]string{
	phaseRunning: "in_progress", phaseCanceling: "cancelling", phaseEnded: "completed",
	phaseCanceled: "cancelled", phaseExpired: "expired", phaseFailed: "failed",
}

// openAIWindow is a completion window: a number of hours such as 24h.
var openAIWindow = regexp.MustCompile(`^[1-9][0-9]{0,3}h$`)

// openAIError writes an OpenAI error answer with msg.
func openAIError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"message": msg, "type": "invalid_request_error", "param": nil, "code": nil,
	}})
}

// openAIFileUpload is POST /v1/files: a multipart body with purpose (batch) and file. It stores the file and
// answers the file object.
func openAIFileUpload(w http.ResponseWriter, req Request, _ Reply) {
	mediaType, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		openAIError(w, http.StatusBadRequest, "the upload must be multipart/form-data")
		return
	}
	mr := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	var purpose, filename string
	var content []byte
	hasFile := false
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			openAIError(w, http.StatusBadRequest, "the multipart body cannot be read")
			return
		}
		data, err := io.ReadAll(p)
		if err != nil {
			openAIError(w, http.StatusBadRequest, "the multipart body cannot be read")
			return
		}
		switch p.FormName() {
		case "purpose":
			purpose = string(data)
		case "file":
			filename, content, hasFile = p.FileName(), data, true
		}
	}
	switch {
	case purpose != "batch":
		openAIError(w, http.StatusBadRequest, "purpose must be batch")
		return
	case !hasFile:
		openAIError(w, http.StatusBadRequest, "file is required")
		return
	}
	s := stateOf(req.v)
	s.mu.Lock()
	obj := s.openAIFile(s.addFile(filename, purpose, content))
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, obj)
}

// openAIFileGet is GET /v1/files/{id}: the file object.
func openAIFileGet(w http.ResponseWriter, req Request, _ Reply) {
	s, id := stateOf(req.v), req.in.PathValue("id")
	s.mu.Lock()
	f, ok := s.files[id]
	var obj map[string]any
	if ok {
		obj = s.openAIFile(f)
	}
	s.mu.Unlock()
	if !ok {
		openAIError(w, http.StatusNotFound, "No such File object: "+id)
		return
	}
	writeJSON(w, http.StatusOK, obj)
}

// openAIFileContent is GET /v1/files/{id}/content: the file's bytes. An output or error file is built from its
// batch's answers.
func openAIFileContent(w http.ResponseWriter, req Request, _ Reply) {
	s, id := stateOf(req.v), req.in.PathValue("id")
	s.mu.Lock()
	f, ok := s.files[id]
	var data []byte
	if ok {
		data = s.openAIContent(f)
	}
	s.mu.Unlock()
	if !ok {
		openAIError(w, http.StatusNotFound, "No such File object: "+id)
		return
	}
	w.Header().Set("Content-Type", "application/jsonl")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// openAIFileDelete is DELETE /v1/files/{id}: it removes the file and adds its id to its batch's DeletedFiles.
func openAIFileDelete(w http.ResponseWriter, req Request, _ Reply) {
	s, id := stateOf(req.v), req.in.PathValue("id")
	s.mu.Lock()
	f, ok := s.files[id]
	if ok {
		delete(s.files, id)
		if f.Batch != nil {
			f.Batch.rec.DeletedFiles = append(f.Batch.rec.DeletedFiles, id)
		}
	}
	s.mu.Unlock()
	if !ok {
		openAIError(w, http.StatusNotFound, "No such File object: "+id)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "object": "file", "deleted": true})
}

// openAIBatchCreate is POST /v1/batches: it reads every line of the input file, makes a batch of them with the
// next script, and answers the batch object, validating.
func openAIBatchCreate(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		InputFileID      string            `json:"input_file_id"`
		Endpoint         string            `json:"endpoint"`
		CompletionWindow string            `json:"completion_window"`
		Metadata         map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(req.Body, &in); err != nil {
		openAIError(w, http.StatusBadRequest, "the body must be a JSON object with string metadata")
		return
	}
	if !strings.HasPrefix(in.Endpoint, "/v1/") {
		openAIError(w, http.StatusBadRequest, "endpoint must be a /v1/ path")
		return
	}
	if !openAIWindow.MatchString(in.CompletionWindow) {
		openAIError(w, http.StatusBadRequest, "completion_window must be a number of hours, such as 24h")
		return
	}
	s := stateOf(req.v)
	s.mu.Lock()
	f, ok := s.files[in.InputFileID]
	var content []byte
	if ok {
		content = f.Content
	}
	s.mu.Unlock()
	if !ok || f.Purpose != "batch" {
		openAIError(w, http.StatusBadRequest, "input_file_id must name an uploaded batch file")
		return
	}
	lines, err := openAIInputLines(content, in.Endpoint)
	if err != nil {
		openAIError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, err := s.create("openai", BatchRecord{Endpoint: in.Endpoint, Window: in.CompletionWindow, Metadata: in.Metadata}, lines)
	if err != nil {
		openAIFail(w, http.StatusInternalServerError)
		return
	}
	s.mu.Lock()
	b.inputFile, f.Batch = f.ID, b
	obj := s.openAIBatch(req.v, b, time.Time{})
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, obj)
}

// openAIInputLines reads an input file: one request a line, each with a custom_id of its own, method POST, a
// body, and url equal to endpoint.
func openAIInputLines(content []byte, endpoint string) ([]batchLine, error) {
	var lines []batchLine
	seen := map[string]bool{}
	for n, raw := range bytes.Split(content, []byte("\n")) {
		if raw = bytes.TrimSpace(raw); len(raw) == 0 {
			continue
		}
		var l struct {
			CustomID string          `json:"custom_id"`
			Method   string          `json:"method"`
			URL      string          `json:"url"`
			Body     json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(raw, &l); err != nil {
			return nil, fmt.Errorf("line %d of the input file is not a JSON request", n+1)
		}
		switch {
		case l.CustomID == "":
			return nil, fmt.Errorf("line %d of the input file has no custom_id", n+1)
		case seen[l.CustomID]:
			return nil, fmt.Errorf("line %d of the input file repeats a custom_id", n+1)
		case l.Method != http.MethodPost:
			return nil, fmt.Errorf("line %d of the input file: method must be POST", n+1)
		case l.URL != endpoint:
			return nil, fmt.Errorf("line %d of the input file: url must be the batch's endpoint %s", n+1, endpoint)
		case len(l.Body) == 0 || string(l.Body) == "null":
			return nil, fmt.Errorf("line %d of the input file has no body", n+1)
		}
		seen[l.CustomID] = true
		lines = append(lines, batchLine{CustomID: l.CustomID, URL: l.URL, Body: l.Body})
	}
	if len(lines) == 0 {
		return nil, errors.New("the input file holds no request")
	}
	return lines, nil
}

// openAIBatchList is GET /v1/batches: limit (1 to 100, default 20) batches, newest first, after the batch the
// after query names.
func openAIBatchList(w http.ResponseWriter, req Request, _ Reply) {
	q := req.in.URL.Query()
	limit := 20
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 100 {
			openAIError(w, http.StatusBadRequest, "limit must be from 1 to 100")
			return
		}
		limit = n
	}
	s, now := stateOf(req.v), time.Now()
	s.mu.Lock()
	start := 0
	if after := q.Get("after"); after != "" {
		start = len(s.batches) // an unknown batch lists nothing
		for i := range s.batches {
			if s.batches[len(s.batches)-1-i].rec.ID == after {
				start = i + 1
				break
			}
		}
	}
	data := []any{}
	for i := start; i < len(s.batches) && len(data) < limit; i++ {
		data = append(data, s.openAIBatch(req.v, s.batches[len(s.batches)-1-i], now))
	}
	more := start+len(data) < len(s.batches)
	s.mu.Unlock()
	var first, last any
	if len(data) > 0 {
		first, last = data[0].(map[string]any)["id"], data[len(data)-1].(map[string]any)["id"]
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "first_id": first, "last_id": last, "has_more": more})
}

// openAIBatchGet is GET /v1/batches/{id}: the batch object.
func openAIBatchGet(w http.ResponseWriter, req Request, _ Reply) {
	openAIBatchAnswer(w, req, false)
}

// openAIBatchCancel is POST /v1/batches/{id}/cancel: it counts the cancel and answers the batch object.
func openAIBatchCancel(w http.ResponseWriter, req Request, _ Reply) {
	openAIBatchAnswer(w, req, true)
}

// openAIBatchAnswer answers the batch object of the batch the path names, cancelled first when cancel is set.
func openAIBatchAnswer(w http.ResponseWriter, req Request, cancel bool) {
	s, id, now := stateOf(req.v), req.in.PathValue("id"), time.Now()
	s.mu.Lock()
	b := s.batch(id)
	var obj map[string]any
	if b != nil {
		if cancel {
			b.cancel(now)
		}
		obj = s.openAIBatch(req.v, b, now)
	}
	s.mu.Unlock()
	if b == nil {
		openAIError(w, http.StatusNotFound, "No batch found with id "+id)
		return
	}
	writeJSON(w, http.StatusOK, obj)
}

// openAIFile is a file's object. The caller holds s.mu.
func (s *batchState) openAIFile(f *fakeFile) map[string]any {
	return map[string]any{"id": f.ID, "object": "file", "bytes": len(s.openAIContent(f)), "created_at": f.CreatedAt.Unix(),
		"filename": f.Filename, "purpose": f.Purpose}
}

// openAIBatch is a batch's object at now; a zero now is the answer to its create, validating. A batch that has
// ended with results gets its output file (when any row has a 200 answer) and its error file (when any row
// expired, was canceled or has another answer). The caller holds s.mu.
func (s *batchState) openAIBatch(v *Vendor, b *fakeBatch, now time.Time) map[string]any {
	status := "validating"
	if !now.IsZero() {
		status = openAIStatus[b.phase(now)]
		if s.settle(v, b, now) {
			s.openAIFiles(b)
		}
	}
	completed, failed := 0, 0
	for _, a := range b.answers {
		if a.outcome == rowAnswered && a.status == http.StatusOK {
			completed++
		} else {
			failed++
		}
	}
	obj := map[string]any{
		"id": b.rec.ID, "object": "batch", "endpoint": b.rec.Endpoint, "errors": nil, "input_file_id": b.inputFile,
		"completion_window": b.rec.Window, "status": status, "output_file_id": nil, "error_file_id": nil,
		"created_at": b.created.Unix(), "metadata": b.rec.Metadata,
		"request_counts": map[string]int{"total": b.rec.Rows, "completed": completed, "failed": failed},
	}
	if b.outputFile != "" {
		obj["output_file_id"] = b.outputFile
	}
	if b.errorFile != "" {
		obj["error_file_id"] = b.errorFile
	}
	if status == "failed" {
		obj["errors"] = map[string]any{"object": "list", "data": []any{map[string]any{
			"code": "server_error", "message": "the fake batch failed", "param": nil, "line": nil,
		}}}
	}
	return obj
}

// openAIFiles makes a settled batch's output and error files, once. The caller holds s.mu.
func (s *batchState) openAIFiles(b *fakeBatch) {
	if b.filed {
		return
	}
	b.filed = true
	output, errs := false, false
	for _, a := range b.answers {
		if a.outcome == rowAnswered && a.status == http.StatusOK {
			output = true
		} else {
			errs = true
		}
	}
	if output {
		f := s.addFile(b.rec.ID+"_output.jsonl", "batch_output", nil)
		f.Batch, b.outputFile = b, f.ID
	}
	if errs {
		f := s.addFile(b.rec.ID+"_error.jsonl", "batch_output", nil)
		f.Batch, b.errorFile = b, f.ID
	}
}

// openAIContent is a file's bytes: an input file's own, or the lines of a batch's output file (rows answered
// 200) or error file (the rest). An output line holds the row's answer as its response; an error line the
// answer, or an error batch_expired or batch_cancelled. The caller holds s.mu.
func (s *batchState) openAIContent(f *fakeFile) []byte {
	b := f.Batch
	if b == nil || f.ID != b.outputFile && f.ID != b.errorFile {
		return f.Content
	}
	var buf bytes.Buffer
	for i, a := range b.answers {
		if ok := a.outcome == rowAnswered && a.status == http.StatusOK; ok != (f.ID == b.outputFile) {
			continue
		}
		line := map[string]any{"id": "batch_req_" + strconv.Itoa(a.n), "custom_id": b.rec.CustomIDs[i], "response": nil, "error": nil}
		switch a.outcome {
		case rowAnswered:
			var body any = json.RawMessage(a.body)
			if !json.Valid(a.body) {
				body = string(a.body)
			}
			line["response"] = map[string]any{"status_code": a.status, "request_id": "req_fake_" + strconv.Itoa(a.n), "body": body}
		case rowExpired:
			line["error"] = map[string]string{"code": "batch_expired", "message": "This request could not be executed before the completion window expired."}
		case rowCanceled:
			line["error"] = map[string]string{"code": "batch_cancelled", "message": "This request was cancelled before it ran."}
		}
		data, _ := json.Marshal(line)
		buf.Write(data)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}
