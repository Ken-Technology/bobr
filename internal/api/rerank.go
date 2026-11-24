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

// rerank is POST /v1/rerank: bobr's own answer, the results most relevant first.
func (a *API) rerank(w http.ResponseWriter, r *http.Request) {
	if _, results, usage, ok := a.runRerank(w, r); ok {
		writeJSON(w, http.StatusOK, core.RerankResponse{Results: results, Usage: usage})
	}
}

// cohereRerank is POST /v2/rerank: Cohere's v2 answer, for apps written for Cohere's API.
func (a *API) cohereRerank(w http.ResponseWriter, r *http.Request) {
	res, results, usage, ok := a.runRerank(w, r)
	if !ok {
		return
	}
	out := cohereRerankResponse{ID: res.CallID, Results: make([]cohereRerankResult, len(results))}
	for i, x := range results {
		out.Results[i] = cohereRerankResult{Index: x.Index, RelevanceScore: x.Score}
	}
	if usage.Units > 0 {
		out.Meta.BilledUnits = &cohereBilledUnits{SearchUnits: usage.Units}
	}
	writeJSON(w, http.StatusOK, out)
}

// cohereRerankResponse is the 200 body of POST /v2/rerank (CohereRerankResponse in api/openapi.yaml).
type cohereRerankResponse struct {
	ID      string               `json:"id"`
	Results []cohereRerankResult `json:"results"`
	Meta    cohereRerankMeta     `json:"meta"`
}

type cohereRerankResult struct {
	Index          int     `json:"index"`
	RelevanceScore float64 `json:"relevance_score"`
}

type cohereRerankMeta struct {
	BilledUnits *cohereBilledUnits `json:"billed_units,omitempty"`
}

type cohereBilledUnits struct {
	SearchUnits float64 `json:"search_units"`
}

// runRerank runs a rerank call for both rerank routes: it reads the body, calls, and writes the headers. When
// the call fails it writes the admin-format error and returns ok false. On success it returns the results cut
// to top_n, never nil, and the usage without raw.
func (a *API) runRerank(w http.ResponseWriter, r *http.Request) (res *CallResult, results []core.RerankResult, usage core.Usage, ok bool) {
	body, ok := a.readCallBody(w, r, FormatAdmin, core.TypeRerank)
	if !ok {
		return nil, nil, core.Usage{}, false
	}
	in := callInputFrom(r)
	in.Type = core.TypeRerank // first, so a refused body leaves a rerank row
	req, model, err := rerankRequest(body)
	if err != nil {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", err.Error())
		return nil, nil, core.Usage{}, false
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
	res = a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatAdmin, res)
		return res, nil, core.Usage{}, false
	}
	results = out.Results
	if req.TopN > 0 && len(results) > req.TopN {
		results = results[:req.TopN]
	}
	if results == nil {
		results = []core.RerankResult{}
	}
	usage = out.Usage
	usage.Raw = nil // the vendor's own object stays on the row
	return res, results, usage, true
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
