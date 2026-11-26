// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

func init() { core.AddAdapterType("gemini", core.TypeEmbedding) }

// embedBatch is the most requests one batchEmbedContents call takes.
const embedBatch = 100

// embedRequest is one embedContent request, or one entry of a batchEmbedContents request, which names the model.
type embedRequest struct {
	Model                string  `json:"model,omitempty"`
	Content              content `json:"content"`
	OutputDimensionality int     `json:"outputDimensionality,omitempty"`
}

type embedValues struct {
	Values []float32 `json:"values"`
}

// embedAnswer is an embedContent answer (embedding) or a batchEmbedContents answer (embeddings, in request order).
type embedAnswer struct {
	Embedding     *embedValues  `json:"embedding"`
	Embeddings    []embedValues `json:"embeddings"`
	UsageMetadata struct {
		PromptTokenCount int64 `json:"promptTokenCount"`
	} `json:"usageMetadata"`
}

// Embed posts one input to models/{m}:embedContent and more to models/{m}:batchEmbedContents, embedBatch at a
// time, one after another, in input order. Gemini reports no usage, so bobr counts the input tokens
// (UnitsCounted); an answer that does report promptTokenCount is billed by it. Every failure is a
// *core.VendorError. A failure after a batch the vendor answered comes back with the response, which carries
// the usage of every batch answered and no vectors.
func (a *Adapter) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	if t.VendorSpec.Platform == platformVertex {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, Message: "gemini: embeddings on platform vertex are not served yet"}
	}
	if len(req.Input) == 0 {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "embeddings need at least one input"}
	}
	model := strings.TrimPrefix(t.VendorModel, "models/")
	verb := "batchEmbedContents"
	if len(req.Input) == 1 {
		verb = "embedContent"
	}
	u, err := endpoint(t, verb)
	if err != nil {
		return nil, err
	}

	out := &core.EmbedResponse{}
	answered := false // a batch was answered 200: from then on a failure carries the usage
	failed := func(err error) (*core.EmbedResponse, error) {
		if !answered {
			return nil, err
		}
		out.Vectors = nil
		return out, err
	}
	vectors := make([][]float32, 0, len(req.Input))
	for start := 0; start < len(req.Input); start += embedBatch {
		batch := req.Input[start:min(start+embedBatch, len(req.Input))]
		var body []byte
		if verb == "embedContent" {
			body, err = json.Marshal(embedPart(batch[0], "", req.Dimensions))
		} else {
			wire := struct {
				Requests []embedRequest `json:"requests"`
			}{make([]embedRequest, len(batch))}
			for i, in := range batch {
				wire.Requests[i] = embedPart(in, "models/"+model, req.Dimensions)
			}
			body, err = json.Marshal(wire)
		}
		if err != nil {
			return failed(&core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"})
		}
		raw, err := a.embedPost(ctx, t, u, body)
		if err != nil {
			return failed(err)
		}
		answered = true // the vendor answered 200 and bills the batch, whatever bobr makes of the answer

		var answer embedAnswer
		bad := ""
		switch {
		case len(raw) > maxAnswer:
			bad = "the vendor's answer is larger than 32 MiB"
		case json.Unmarshal(raw, &answer) != nil:
			bad = "the vendor's answer is not a JSON embeddings answer"
		}
		if n := answer.UsageMetadata.PromptTokenCount; bad == "" && n > 0 {
			out.Usage.InputTokens += n
		} else {
			for _, in := range batch {
				out.Usage.InputTokens += base.TokensFromBytes(len(in))
			}
			out.Usage.UnitsCounted = true
		}
		if bad != "" {
			return failed(&core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: bad})
		}
		got := answer.Embeddings
		if verb == "embedContent" {
			got = nil
			if answer.Embedding != nil {
				got = []embedValues{*answer.Embedding}
			}
		}
		if len(got) != len(batch) || !allValues(got) {
			return failed(&core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK,
				Message: fmt.Sprintf("the vendor's answer does not hold one vector for each of the %d inputs", len(req.Input))})
		}
		for _, e := range got {
			vectors = append(vectors, e.Values)
		}
	}
	out.Vectors = vectors
	return out, nil
}

// embedPart is the request for one input text. model is "" for embedContent, which names it in the path.
func embedPart(text, model string, dimensions int) embedRequest {
	return embedRequest{Model: model, Content: content{Parts: []part{{Text: &text}}}, OutputDimensionality: max(0, dimensions)}
}

// allValues reports whether every embedding holds a vector.
func allValues(list []embedValues) bool {
	for _, e := range list {
		if len(e.Values) == 0 {
			return false
		}
	}
	return true
}

// embedPost sends one embeddings request with Chat's headers and returns a 2xx answer's body, read up to
// maxAnswer + 1 bytes: more than maxAnswer means the answer is too large. Its error is a *core.VendorError: an
// error answer classified as Chat's is.
func (a *Adapter) embedPost(ctx context.Context, t core.Target, u string, body []byte) ([]byte, error) {
	resp, err := a.post(ctx, t, u, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAnswer)+1))
	if err != nil {
		ve := transportError(ctx, err, true)
		ve.HTTPStatus = resp.StatusCode
		return nil, ve
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	return raw, nil
}
