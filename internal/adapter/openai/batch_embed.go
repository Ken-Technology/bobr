// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The embeddings entry of the OpenAI batch encoder table. Its body is what Embed sends, and its answer is
// checked as Embed checks one; embed.go is read, never edited, so the two are kept equal by
// TestEmbedLineMatchesSync and TestEmbedDecodeMatchesSync. A results line is read up to the cap Embed reads an
// answer to, since a full row of large vectors is far over a chat line's.

func init() {
	addBatchCodec(core.TypeEmbedding, batchCodec{URL: "/v1/embeddings", Encode: encodeEmbedLine, Decode: decodeEmbedLine,
		Item: embedLineItem, Error: embedLineError, MaxLine: maxEmbedAnswer})
}

// encodeEmbedLine is the body of one embeddings line: Embed's wire struct for it.Embed, with the target's extra
// body fields. An item with no Embed is a bad_request.
func encodeEmbedLine(it core.BatchItem, t core.Target) ([]byte, error) {
	if it.Embed == nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: an embedding row has no input"}
	}
	wire := struct {
		Model          string   `json:"model"`
		Input          []string `json:"input"`
		Dimensions     int      `json:"dimensions,omitempty"`
		EncodingFormat string   `json:"encoding_format"`
	}{t.VendorModel, it.Embed.Input, max(0, it.Embed.Dimensions), "float"}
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
	return body, nil
}

// decodeEmbedLine reads a 200 body into r.Embed and r.Usage, or sets r.Err and r.Status "errored" with exactly
// the kind and message Embed gives for the same body. The usage is set even when the vectors are wrong, so the
// row is still priced. An item with no Embed (a line the input file did not hold) is errored: the count of
// vectors the answer must hold is not known.
func decodeEmbedLine(it core.BatchItem, body []byte, r *core.BatchResult) {
	fail := func(ve *core.VendorError) { r.Status, r.Err = "errored", ve }
	var answer struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		fail(badAnswer(core.ErrBadOutput, "the vendor's answer is not a JSON embeddings list"))
		return
	}
	var u usage
	if present(answer.Usage) && json.Unmarshal(answer.Usage, &u) == nil {
		r.Usage = core.Usage{InputTokens: max(0, u.PromptTokens), Raw: keepRaw(answer.Usage)}
	}
	if len(answer.Data) == 0 {
		fail(badAnswer(core.ErrEmptyOutput, "the vendor's answer holds no vector"))
		return
	}
	if it.Embed == nil {
		fail(badAnswer(core.ErrBadOutput, "bobr: the row's inputs are not known"))
		return
	}
	vectors := make([][]float32, len(it.Embed.Input))
	wrong := fmt.Sprintf("the vendor's answer does not hold one vector for each of the %d inputs", len(vectors))
	for _, d := range answer.Data {
		if d.Index < 0 || d.Index >= len(vectors) || vectors[d.Index] != nil || len(d.Embedding) == 0 {
			fail(badAnswer(core.ErrBadOutput, wrong))
			return
		}
		vectors[d.Index] = d.Embedding
	}
	if len(answer.Data) != len(vectors) {
		fail(badAnswer(core.ErrBadOutput, wrong))
		return
	}
	r.Status, r.Embed = "succeeded", &core.EmbedResponse{Vectors: vectors, Usage: r.Usage}
}

// embedLineItem is how many inputs an embeddings line's body holds: the count decodeEmbedLine checks the answer
// against. Only the count is kept, not the text.
func embedLineItem(body []byte) (int, error) {
	var line struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(body, &line); err != nil {
		return 0, err
	}
	return len(line.Input), nil
}

// embedLineError is Embed's rule over an error answer: a bad_request whose status is 413 or whose message says the
// input is too long becomes context_length, since the route may hold a vendor with a longer window.
func embedLineError(status int, ve *core.VendorError) {
	lower := strings.ToLower(ve.Message)
	if ve.Kind == core.ErrBadRequest &&
		(status == http.StatusRequestEntityTooLarge || strings.Contains(lower, "too long") || strings.Contains(lower, "maximum context length")) {
		ve.Kind = core.ErrContextLength
	}
}
