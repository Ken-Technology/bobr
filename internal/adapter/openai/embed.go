// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// maxEmbedAnswer is the most of an embeddings or rerank answer the adapter reads. Embeddings come back as JSON
// numbers, about 10 to 22 bytes each: 2048 texts of 3072 dimensions are about 140 MB in a vendor's indented
// form, and the rest leaves room for 4096-dimension models. An answer over the cap is billed by the vendor
// but cannot be read, so its usage is lost: the cap is set well above any batch bobr accepts.
const maxEmbedAnswer = 256 << 20

// Embed posts to t.BaseURL (trailing "/" trimmed) + "/embeddings". Every failure is a *core.VendorError.
// A 200 answer that does not hold exactly one vector per input comes back as the response, which carries the
// usage, together with the error.
func (a *Adapter) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	wire := struct {
		Model          string   `json:"model"`
		Input          []string `json:"input"`
		Dimensions     int      `json:"dimensions,omitempty"`
		EncodingFormat string   `json:"encoding_format"`
	}{t.VendorModel, req.Input, max(0, req.Dimensions), "float"}
	if wire.Input == nil {
		wire.Input = []string{}
	}
	body, err := json.Marshal(wire)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
	}
	if body, err = withClaim(body, t); err != nil {
		return nil, err
	}
	status, h, raw, err := embedPost(ctx, a.hc, t, "/embeddings", body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		ve := classify(status, h, raw)
		lower := strings.ToLower(ve.Message)
		// The route may hold a vendor with a longer window.
		if ve.Kind == core.ErrBadRequest &&
			(status == http.StatusRequestEntityTooLarge || strings.Contains(lower, "too long") || strings.Contains(lower, "maximum context length")) {
			ve.Kind = core.ErrContextLength
		}
		return nil, ve
	}

	var answer struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, badAnswer(core.ErrBadOutput, "the vendor's answer is not a JSON embeddings list")
	}
	out := &core.EmbedResponse{}
	var u usage
	if present(answer.Usage) && json.Unmarshal(answer.Usage, &u) == nil {
		out.Usage = core.Usage{InputTokens: max(0, u.PromptTokens), Raw: keepRaw(answer.Usage)}
	}
	if len(answer.Data) == 0 {
		return out, badAnswer(core.ErrEmptyOutput, "the vendor's answer holds no vector")
	}
	vectors := make([][]float32, len(req.Input))
	for _, d := range answer.Data {
		if d.Index < 0 || d.Index >= len(vectors) || vectors[d.Index] != nil || len(d.Embedding) == 0 {
			return out, badAnswer(core.ErrBadOutput, fmt.Sprintf("the vendor's answer does not hold one vector for each of the %d inputs", len(vectors)))
		}
		vectors[d.Index] = d.Embedding
	}
	if len(answer.Data) != len(vectors) {
		return out, badAnswer(core.ErrBadOutput, fmt.Sprintf("the vendor's answer does not hold one vector for each of the %d inputs", len(vectors)))
	}
	out.Vectors = vectors
	return out, nil
}

// Rerank posts to t.BaseURL (trailing "/" trimmed) + "/rerank", in the shape Cohere's v2, Jina's and Together's
// rerank endpoints share. Every failure is a *core.VendorError. A 200 answer with no result, or one that points
// outside the documents or at one document twice, comes back as the response, which carries the usage, together
// with the error.
func (a *Adapter) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	wire := struct {
		Model     string   `json:"model"`
		Query     string   `json:"query"`
		Documents []string `json:"documents"`
		TopN      int      `json:"top_n,omitempty"`
	}{t.VendorModel, req.Query, req.Documents, max(0, req.TopN)}
	if wire.Documents == nil {
		wire.Documents = []string{}
	}
	body, err := json.Marshal(wire)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
	}
	if body, err = withClaim(body, t); err != nil {
		return nil, err
	}
	status, h, raw, err := embedPost(ctx, a.hc, t, "/rerank", body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classify(status, h, raw)
	}

	type result struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	}
	var answer struct {
		Results []result        `json:"results"`
		Data    []result        `json:"data"`
		Usage   json.RawMessage `json:"usage"`
		Meta    json.RawMessage `json:"meta"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, badAnswer(core.ErrBadOutput, "the vendor's answer is not a JSON rerank answer")
	}
	// The usage is read apart from the results: an answer whose usage bobr cannot read still serves.
	var u struct {
		TotalTokens int64 `json:"total_tokens"`
	}
	var meta struct {
		BilledUnits struct {
			InputTokens int64   `json:"input_tokens"`
			SearchUnits float64 `json:"search_units"`
		} `json:"billed_units"`
		Tokens struct {
			InputTokens int64 `json:"input_tokens"`
		} `json:"tokens"`
	}
	out := &core.RerankResponse{}
	if present(answer.Usage) && json.Unmarshal(answer.Usage, &u) == nil {
		out.Usage.Raw = keepRaw(answer.Usage)
	}
	if present(answer.Meta) && json.Unmarshal(answer.Meta, &meta) == nil && out.Usage.Raw == nil {
		out.Usage.Raw = keepRaw(answer.Meta)
	}
	for _, n := range []int64{u.TotalTokens, meta.BilledUnits.InputTokens, meta.Tokens.InputTokens} {
		if n > 0 {
			out.Usage.InputTokens = n
			break
		}
	}
	out.Usage.Units = 1 // a vendor that reports no search units bills the call as one
	if meta.BilledUnits.SearchUnits > 0 {
		out.Usage.Units = meta.BilledUnits.SearchUnits
	}

	results := answer.Results
	if results == nil {
		results = answer.Data
	}
	if len(results) == 0 && len(req.Documents) > 0 {
		return out, badAnswer(core.ErrEmptyOutput, "the vendor's answer holds no result")
	}
	out.Results = make([]core.RerankResult, 0, len(results))
	seen := make([]bool, len(req.Documents))
	for _, r := range results {
		if r.Index < 0 || r.Index >= len(req.Documents) {
			out.Results = nil
			return out, badAnswer(core.ErrBadOutput, fmt.Sprintf("the vendor's answer points at document %d of %d", r.Index, len(req.Documents)))
		}
		if seen[r.Index] {
			out.Results = nil
			return out, badAnswer(core.ErrBadOutput, fmt.Sprintf("the vendor's answer lists document %d twice", r.Index))
		}
		seen[r.Index] = true
		out.Results = append(out.Results, core.RerankResult{Index: r.Index, Score: r.RelevanceScore})
	}
	return out, nil
}

// withClaim adds a privacy claim's request fields (t.ExtraBody) at body's top level with base.WithClaimBody
// (tenancy). body is a JSON object bobr built; with no fields it comes back as it is. A field body already holds,
// stream and service_tier included, must hold the claim's value: another fails closed with kind privacy and
// NotSent, so nothing is sent, the attempt's row is refused, and the route tries its next vendor.
func withClaim(body []byte, t core.Target) ([]byte, error) {
	out, err := base.WithClaimBody(body, t.ExtraBody)
	if err != nil {
		return nil, claimRefused(err.Error())
	}
	return out, nil
}

// withClaimDeep is withClaim for an image body, whose vendor options and a privacy claim's can share one nested
// object (providerOptions): base.WithClaimBodyDeep merges them; a different leaf still fails closed.
func withClaimDeep(body []byte, t core.Target) ([]byte, error) {
	out, err := base.WithClaimBodyDeep(body, t.ExtraBody)
	if err != nil {
		return nil, claimRefused(err.Error())
	}
	return out, nil
}

// claimRefused is the error of a privacy claim's field the request cannot carry, why following "the request ":
// kind privacy and NotSent, so nothing is sent.
func claimRefused(why string) *core.VendorError {
	return &core.VendorError{Kind: core.ErrPrivacy, NotSent: true, Message: "bobr: the request " + why + ": the call was not sent"}
}

// encodeError is the error of a request body that was not built: withClaim's refusal as it is, anything else
// bad_request.
func encodeError(err error) *core.VendorError {
	if ve, ok := errors.AsType[*core.VendorError](err); ok {
		return ve
	}
	return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: " + err.Error()}
}

// embedPost sends one JSON POST with the same headers as Chat and returns the status, headers and body (at most
// maxEmbedAnswer, 256 MiB). Its error is always a *core.VendorError.
func embedPost(ctx context.Context, hc *http.Client, t core.Target, path string, body []byte) (int, http.Header, []byte, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	setVendorHeaders(hr.Header, t)
	resp, err := hc.Do(hr)
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxEmbedAnswer+1))
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, true)
	}
	if len(raw) > maxEmbedAnswer {
		return 0, nil, nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 256 MiB"}
	}
	return resp.StatusCode, resp.Header, raw, nil
}

// badAnswer is the error of a 200 answer bobr cannot serve.
func badAnswer(kind core.ErrorKind, msg string) *core.VendorError {
	return &core.VendorError{Kind: kind, HTTPStatus: http.StatusOK, Message: msg}
}

// keepRaw returns a vendor's usage object for Usage.Raw, or nil when it is too large or holds \u0000, which
// Postgres cannot store in jsonb: a row must never fail on what a vendor sent.
func keepRaw(v json.RawMessage) json.RawMessage {
	if len(v) > maxUsageRaw || bytes.Contains(v, []byte(`\u0000`)) {
		return nil
	}
	return v
}
