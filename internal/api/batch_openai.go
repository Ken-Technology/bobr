// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The OpenAI-compatible batch routes. Each hands its request to Parts.Batch.Files, which checks and acts for the
// caller; a nil part answers not built. Errors are in OpenAI's format.

// maxBatchCreateBody is the largest body POST /v1/batches takes.
const maxBatchCreateBody = 64 << 10

// maxBatchList is the largest page GET /v1/batches answers.
const maxBatchList = 100

func (a *API) createBatch(w http.ResponseWriter, r *http.Request) {
	files := a.Parts().Batch.Files
	if files == nil {
		a.notBuilt(w, r)
		return
	}
	in, err := readBatchCreate(w, r)
	if err != nil {
		a.writeBatchError(w, FormatOpenAI, err)
		return
	}
	operation := strings.TrimSpace(r.Header.Get(core.HeaderOperation))
	b, err := files.CreateBatch(r.Context(), principal(r), in, operation)
	if err != nil {
		a.writeBatchError(w, FormatOpenAI, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

// readBatchCreate reads the body of POST /v1/batches: a JSON object of at most 64 KiB, its unknown keys ignored, as
// OpenAI ignores them.
func readBatchCreate(w http.ResponseWriter, r *http.Request) (core.OpenAIBatchCreate, error) {
	var in core.OpenAIBatchCreate
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBatchCreateBody))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return in, core.Errorf(core.ErrTooLarge, "the body is larger than %d bytes", maxBatchCreateBody)
	case err != nil:
		return in, core.Errorf(core.ErrInvalid, "the body could not be read")
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return in, core.Errorf(core.ErrInvalid, "the body must be a JSON object")
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, core.Errorf(core.ErrInvalid, "the body is not the JSON this route takes: %v", err)
	}
	return in, nil
}

func (a *API) listBatches(w http.ResponseWriter, r *http.Request) {
	files := a.Parts().Batch.Files
	if files == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	limit, ok := queryLimit(q.Get("limit"), maxBatchList)
	if !ok {
		writeError(w, FormatOpenAI, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 100")
		return
	}
	list, err := files.ListBatches(r.Context(), principal(r), q.Get("after"), limit)
	if err != nil {
		a.writeBatchError(w, FormatOpenAI, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) getBatch(w http.ResponseWriter, r *http.Request) {
	a.batchAct(w, r, func(files core.BatchFiles, p core.Principal, id string) (*core.OpenAIBatch, error) {
		return files.GetBatch(r.Context(), p, id)
	})
}

func (a *API) cancelBatch(w http.ResponseWriter, r *http.Request) {
	a.batchAct(w, r, func(files core.BatchFiles, p core.Principal, id string) (*core.OpenAIBatch, error) {
		return files.CancelBatch(r.Context(), p, id)
	})
}

// batchAct runs one act on the batch of the path for the caller and answers 200 with the batch.
func (a *API) batchAct(w http.ResponseWriter, r *http.Request,
	act func(files core.BatchFiles, p core.Principal, id string) (*core.OpenAIBatch, error)) {
	files := a.Parts().Batch.Files
	if files == nil {
		a.notBuilt(w, r)
		return
	}
	b, err := act(files, principal(r), r.PathValue("id"))
	if err != nil {
		a.writeBatchError(w, FormatOpenAI, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}
