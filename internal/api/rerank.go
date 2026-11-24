// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxRerankDocuments is the most documents one rerank call may hold, as at Cohere.
const maxRerankDocuments = 1000

// rerank is POST /v1/rerank: a query and documents in, the results most relevant first out.
func (a *API) rerank(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBody(w, r, FormatAdmin, core.TypeRerank)
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeRerank // first, so a refused body leaves a rerank row
	req, model, err := rerankRequest(body)
	if err != nil {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var out *core.RerankResponse
	in.Model = model
	in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		resp, err := ad.Rerank(ctx, t, req)
		if errors.Is(err, core.ErrUnsupported) {
			return core.Usage{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve rerank"}
		}
		if resp == nil {
			if err == nil {
				err = errors.New("the adapter returned no answer") // the pipeline makes it server_error "bobr: ..."
			}
			return core.Usage{}, err
		}
		if err == nil {
			out = resp
		}
		return resp.Usage, err
	}
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatAdmin, res)
		return
	}
	results := out.Results
	if req.TopN > 0 && len(results) > req.TopN {
		results = results[:req.TopN]
	}
	if results == nil {
		results = []core.RerankResult{}
	}
	usage := out.Usage
	usage.Raw = nil // the vendor's own object stays on the row
	writeJSON(w, http.StatusOK, core.RerankResponse{Results: results, Usage: usage})
}

// rerankRequest reads a rerank body: the request and the model it names. Its error names the field and never
// quotes the body.
func rerankRequest(body []byte) (*core.RerankRequest, string, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, "", errors.New("the body must be a JSON object")
	}
	req := &core.RerankRequest{}
	if raw, ok := embedField(top, "query"); !ok || json.Unmarshal(raw, &req.Query) != nil || req.Query == "" {
		return nil, "", errors.New("query must be a non-empty string")
	}
	var docs []*string // a null item stays nil, so it is refused
	raw, ok := embedField(top, "documents")
	if !ok || json.Unmarshal(raw, &docs) != nil || len(docs) == 0 {
		return nil, "", errors.New("documents must be a non-empty array of strings")
	}
	if len(docs) > maxRerankDocuments {
		return nil, "", errors.New("documents must hold at most 1000 items")
	}
	req.Documents = make([]string, len(docs))
	for i, d := range docs {
		if d == nil {
			return nil, "", errors.New("documents must be a non-empty array of strings")
		}
		req.Documents[i] = *d
	}
	if raw, ok := embedField(top, "top_n"); ok && (json.Unmarshal(raw, &req.TopN) != nil || req.TopN < 0) {
		return nil, "", errors.New("top_n must be an integer of at least 0")
	}
	var model string
	if raw, ok := embedField(top, "model"); ok && json.Unmarshal(raw, &model) != nil {
		return nil, "", errors.New("model must be a string")
	}
	return req, model, nil
}
