// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxEmbedInputs is the most texts one embeddings call may hold, as at OpenAI.
const maxEmbedInputs = 2048

// maxEmbedDimensions is the most dimensions an embeddings call may ask for. Far above any model's, and it
// keeps the value inside the ledger's integer column.
const maxEmbedDimensions = 65536

// embeddings is POST /v1/embeddings: OpenAI's format in and out.
func (a *API) embeddings(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBody(w, r, FormatOpenAI, core.TypeEmbedding)
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeEmbedding // first, so a refused body leaves an embedding row
	req, model, asBase64, err := embedRequest(body)
	if err != nil {
		a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var out *core.EmbedResponse
	in.Model, in.Dimensions = model, req.Dimensions
	in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		resp, err := ad.Embed(ctx, t, req)
		if errors.Is(err, core.ErrUnsupported) {
			return core.Usage{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve embedding"}
		}
		if resp == nil {
			if err == nil {
				err = errors.New("the adapter returned no answer") // the pipeline makes it server_error "bobr: ..."
			}
			return core.Usage{}, err
		}
		if err == nil {
			if msg := embedShape(resp.Vectors, req.Dimensions); msg != "" {
				return resp.Usage, &core.VendorError{Kind: core.ErrBadOutput, Message: "bobr: vendor " + t.Vendor + " " + msg}
			}
			out = resp
		}
		return resp.Usage, err
	}
	// adapters: the capture holds the inputs, which are text, and of the answer only the vectors' count and
	// dimension, never a number of a vector.
	in.Capture = func() (request, response []byte) {
		request, _ = json.Marshal(struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions,omitempty"`
		}{model, req.Input, req.Dimensions})
		var count, dimensions int
		if out != nil && len(out.Vectors) > 0 {
			count, dimensions = len(out.Vectors), len(out.Vectors[0])
		}
		response, _ = json.Marshal(struct {
			Count      int `json:"count"`
			Dimensions int `json:"dimensions"`
		}{count, dimensions})
		return request, response
	}
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatOpenAI, res)
		return
	}
	type datum struct {
		Object    string `json:"object"`
		Index     int    `json:"index"`
		Embedding any    `json:"embedding"` // the numbers, or their base64 string
	}
	data := make([]datum, len(out.Vectors))
	for i, v := range out.Vectors {
		data[i] = datum{Object: "embedding", Index: i, Embedding: v}
		if asBase64 {
			data[i].Embedding = embedBase64(v)
		}
	}
	type usage struct {
		PromptTokens int64 `json:"prompt_tokens"`
		TotalTokens  int64 `json:"total_tokens"`
	}
	writeJSON(w, http.StatusOK, struct {
		Object string  `json:"object"`
		Data   []datum `json:"data"`
		Model  string  `json:"model"`
		Usage  usage   `json:"usage"`
	}{"list", data, res.Resolved.ModelName, usage{out.Usage.InputTokens, out.Usage.InputTokens}})
}

// embedShape returns what is wrong with an embeddings answer's vectors, or "": "returned vectors of different
// lengths" when two differ, "returned vectors of <n> numbers, asked for <d>" when d is above 0 and the length is
// not d. A vendor that ignores dimensions would hand the caller vectors its index cannot hold.
func embedShape(vectors [][]float32, d int) string {
	if len(vectors) == 0 {
		return ""
	}
	n := len(vectors[0])
	for _, v := range vectors[1:] {
		if len(v) != n {
			return "returned vectors of different lengths"
		}
	}
	if d > 0 && n != d {
		return "returned vectors of " + strconv.Itoa(n) + " numbers, asked for " + strconv.Itoa(d)
	}
	return ""
}

// embedRequest reads an OpenAI embeddings body: the request, the model it names, and whether the caller asked
// for base64. Keys bobr does not use (user, and any other) are ignored. Its error text is bobr's own words,
// safe to answer with: it never quotes the body.
func embedRequest(body []byte) (*core.EmbedRequest, string, bool, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, "", false, errors.New("the body must be a JSON object")
	}
	input, err := embedInput(top)
	if err != nil {
		return nil, "", false, err
	}
	req := &core.EmbedRequest{Input: input}
	var model, encoding string
	if raw, ok := embedField(top, "model"); ok && json.Unmarshal(raw, &model) != nil {
		return nil, "", false, errors.New("model must be a string")
	}
	if raw, ok := embedField(top, "dimensions"); ok &&
		(json.Unmarshal(raw, &req.Dimensions) != nil || req.Dimensions < 1 || req.Dimensions > maxEmbedDimensions) {
		return nil, "", false, errors.New("dimensions must be an integer from 1 to 65536")
	}
	if raw, ok := embedField(top, "encoding_format"); ok &&
		(json.Unmarshal(raw, &encoding) != nil || encoding != "float" && encoding != "base64") {
		return nil, "", false, errors.New("encoding_format must be float or base64")
	}
	return req, model, encoding == "base64", nil
}

// embedInput reads input: a non-empty string, or a non-empty array of at most 2048 non-empty strings.
// Token arrays (numbers, or arrays of them) are not taken.
func embedInput(top map[string]json.RawMessage) ([]string, error) {
	notText := errors.New("input must be a string or an array of strings")
	raw, ok := embedField(top, "input")
	if !ok {
		return nil, notText
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) != nil || s == "" {
			return nil, notText
		}
		return []string{s}, nil
	case '[':
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
			return nil, notText
		}
		if len(items) > maxEmbedInputs {
			return nil, errors.New("input must hold at most 2048 texts")
		}
		texts := make([]string, len(items))
		for i, item := range items {
			item = bytes.TrimSpace(item)
			switch {
			case len(item) > 0 && (item[0] == '[' || item[0] == '-' || item[0] >= '0' && item[0] <= '9'):
				return nil, errors.New("send input as text")
			case len(item) == 0 || item[0] != '"' || json.Unmarshal(item, &texts[i]) != nil || texts[i] == "":
				return nil, notText
			}
		}
		return texts, nil
	}
	return nil, notText
}

// embedField returns top[key] with its spaces trimmed; false when the key is absent or null.
func embedField(top map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	raw := bytes.TrimSpace(top[key])
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, false
	}
	return raw, true
}

// embedBase64 is a vector as OpenAI sends it for encoding_format base64: its float32 values in little-endian
// order, base64-encoded.
func embedBase64(v []float32) string {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return base64.StdEncoding.EncodeToString(b)
}
