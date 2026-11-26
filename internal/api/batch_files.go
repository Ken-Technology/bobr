// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The OpenAI-compatible file routes. Each hands its request to Parts.Batch.Files, which checks and acts for the
// caller; a nil part answers not built. Errors are in OpenAI's format.

// maxUploadBytes is the most bytes the file part of an upload may hold: 200 MiB. A variable so a test can lower it.
var maxUploadBytes = func() *atomic.Int64 {
	var n atomic.Int64
	n.Store(200 << 20)
	return &n
}()

// uploadFormBytes is what the body of an upload may hold beside the file: the form's other fields and boundaries.
const uploadFormBytes = 1 << 20

// maxPurposeBytes is the most bytes of the purpose field read.
const maxPurposeBytes = 64

// msgUploadOperation is the answer to an upload with no X-Bobr-Operation.
const msgUploadOperation = "name the operation in the X-Bobr-Operation header: a batch job runs one registered operation"

func (a *API) uploadFile(w http.ResponseWriter, r *http.Request) {
	parts := a.Parts().Batch.Files
	if parts == nil {
		a.notBuilt(w, r)
		return
	}
	bad := func(msg string) { writeError(w, FormatOpenAI, http.StatusBadRequest, "invalid", msg) }
	op := strings.TrimSpace(r.Header.Get(core.HeaderOperation))
	if op == "" {
		bad(msgUploadOperation)
		return
	}
	limit := maxUploadBytes.Load()
	r.Body = http.MaxBytesReader(w, idleBody{ReadCloser: r.Body, rc: http.NewResponseController(w)}, limit+uploadFormBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		bad("the body must be multipart/form-data with the fields purpose and file")
		return
	}
	purpose := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			bad("the body has no file part")
			return
		}
		if err != nil {
			a.writeBatchError(w, FormatOpenAI, bodyError(err))
			return
		}
		switch part.FormName() {
		case "purpose":
			v, err := io.ReadAll(io.LimitReader(part, maxPurposeBytes+1))
			if err != nil {
				a.writeBatchError(w, FormatOpenAI, bodyError(err))
				return
			}
			if len(v) > maxPurposeBytes || strings.TrimSpace(string(v)) != "batch" {
				bad("purpose must be batch")
				return
			}
			purpose = true
		case "file":
			if !purpose {
				bad("send the purpose field before the file")
				return
			}
			body := &countingReader{r: part, limit: limit}
			file, err := parts.UploadFile(r.Context(), principal(r),
				core.FileUpload{Purpose: "batch", Filename: part.FileName(), Operation: op, Body: body})
			var tooLarge *http.MaxBytesError
			switch {
			case err == nil:
				writeJSON(w, http.StatusOK, file)
				return
			case body.over: // both size limits answer 413, whatever the part made of the read's error
				err = body.err()
			case errors.As(err, &tooLarge), errors.Is(err, os.ErrDeadlineExceeded):
				err = bodyError(err)
			}
			a.writeBatchError(w, FormatOpenAI, err)
			return
		}
		// Another field is skipped: the next NextPart reads past it.
	}
}

// bodyError is a fault reading an upload's body: past the whole body's limit 413 invalid, anything else 400
// invalid.
func bodyError(err error) error {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return core.Errorf(core.ErrTooLarge, "the body is larger than %s", sizeText(tooLarge.Limit))
	case errors.Is(err, os.ErrDeadlineExceeded): // the read error names the connection's addresses: not in the answer
		return core.Errorf(core.ErrInvalid, "the upload stalled: no bytes arrived for 60 seconds")
	}
	return core.Errorf(core.ErrInvalid, "the body is not valid multipart/form-data: %v", err)
}

// idleBody is an upload's body that moves the connection's read deadline bodyTimeout on before each read: a client
// that sends nothing for that long is cut off, and one that keeps sending takes as long as its file needs. The
// deadline is cleared once the body has ended, so the server's own read after it cannot cancel the upload.
type idleBody struct {
	io.ReadCloser
	rc *http.ResponseController
}

func (b idleBody) Read(p []byte) (int, error) {
	_ = b.rc.SetReadDeadline(time.Now().Add(bodyTimeout))
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}

// countingReader reads the file part of an upload and fails once it has passed limit bytes, marking the
// request as too large.
type countingReader struct {
	r     io.Reader
	limit int64
	n     int64
	over  bool
}

func (c *countingReader) Read(p []byte) (int, error) {
	if c.over {
		return 0, c.err()
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.limit {
		c.over = true
		return n, c.err()
	}
	return n, err
}

// err is the error of a file past its limit.
func (c *countingReader) err() error {
	return core.Errorf(core.ErrTooLarge, "the file is larger than %s", sizeText(c.limit))
}

func (a *API) getFile(w http.ResponseWriter, r *http.Request) {
	parts := a.Parts().Batch.Files
	if parts == nil {
		a.notBuilt(w, r)
		return
	}
	file, err := parts.GetFile(r.Context(), principal(r), r.PathValue("id"))
	if err != nil {
		a.writeBatchError(w, FormatOpenAI, err)
		return
	}
	writeJSON(w, http.StatusOK, file)
}

func (a *API) getFileContent(w http.ResponseWriter, r *http.Request) {
	parts := a.Parts().Batch.Files
	if parts == nil {
		a.notBuilt(w, r)
		return
	}
	out := &contentWriter{w: w}
	err := parts.FileContent(r.Context(), principal(r), r.PathValue("id"), out)
	switch {
	case err != nil && !out.started:
		a.writeBatchError(w, FormatOpenAI, err)
	case err != nil:
		// The answer has begun, so it cannot become an error: the server log says why, and the connection is cut, so
		// the client sees a broken transfer, not a short file that looks whole. wrap passes this panic on to net/http.
		a.p.Log.Warn("a file's content ended early", "file", r.PathValue("id"), "err", err)
		panic(http.ErrAbortHandler)
	case !out.started:
		out.start()
	}
}

// contentWriter sends the 200 and the content type with a file's first byte, so an error before it can still be
// answered as an error.
type contentWriter struct {
	w       http.ResponseWriter
	started bool
}

func (c *contentWriter) start() {
	c.started = true
	c.w.Header().Set("Content-Type", "application/jsonl")
	c.w.WriteHeader(http.StatusOK)
}

func (c *contentWriter) Write(p []byte) (int, error) {
	if !c.started {
		c.start()
	}
	return c.w.Write(p)
}

func (a *API) deleteFile(w http.ResponseWriter, r *http.Request) {
	parts := a.Parts().Batch.Files
	if parts == nil {
		a.notBuilt(w, r)
		return
	}
	id := r.PathValue("id")
	if err := parts.DeleteFile(r.Context(), principal(r), id); err != nil {
		a.writeBatchError(w, FormatOpenAI, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Deleted bool   `json:"deleted"`
	}{id, "file", true})
}
