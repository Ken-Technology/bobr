// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/Ken-Technology/bobr/internal/core"
)

// kind is how the mapped adapter serves one operation type.
type kind struct {
	newReq func() any                                                 // a pointer to the canonical request type
	reqVar func(ctx context.Context, req any) (map[string]any, error) // the req variable
	// decode reads the response mapping's output strictly into the canonical answer, sets its usage (to *usage when
	// the mapping has a usage expression), then runs the type's check. It returns the answer, which a failed check
	// keeps beside its error, or nil when the output does not decode. Its error is a *core.VendorError with the
	// kind of the miss.
	decode func(req, answer any, usage *core.Usage) (any, error)
	zero   func(usage core.Usage) any   // a zero answer that carries usage
	usage  func(answer any) *core.Usage // the usage an answer of this type carries
}

// kinds are the types a mapping serves: JSON in, JSON out. Speech, streams, video and external are not here.
var kinds = map[core.OperationType]kind{
	core.TypeChat: entry(chatVar, func(r *core.Response) *core.Usage { return &r.Usage }, checkChat),
	core.TypeEmbedding: entry(plainVar[core.EmbedRequest], func(r *core.EmbedResponse) *core.Usage { return &r.Usage },
		checkEmbed),
	core.TypeRerank: entry(plainVar[core.RerankRequest], func(r *core.RerankResponse) *core.Usage { return &r.Usage },
		checkRerank),
	core.TypeEvaluation: entry(plainVar[core.EvalRequest], func(r *core.EvalResponse) *core.Usage { return &r.Usage },
		checkEval),
	core.TypeOCR:   entry(plainVar[core.OCRRequest], func(r *core.OCRResponse) *core.Usage { return &r.Usage }, checkOCR),
	core.TypeImage: entry(plainVar[core.ImageRequest], func(r *core.ImageResponse) *core.Usage { return &r.Usage }, checkImage),
	core.TypeTranscription: entry(transcribeVar, func(r *core.TranscribeResponse) *core.Usage { return &r.Usage },
		checkTranscribe),
}

// entry builds the kind of one request and answer type.
func entry[Req, Resp any](reqVar func(context.Context, *Req) (map[string]any, error), usageOf func(*Resp) *core.Usage,
	check func(*Req, *Resp) error) kind {
	zero := func(u core.Usage) *Resp {
		out := new(Resp)
		*usageOf(out) = u
		return out
	}
	return kind{
		newReq: func() any { return new(Req) },
		reqVar: func(ctx context.Context, req any) (map[string]any, error) { return reqVar(ctx, req.(*Req)) },
		zero:   func(u core.Usage) any { return zero(u) },
		usage:  func(answer any) *core.Usage { return usageOf(answer.(*Resp)) },
		decode: func(req, answer any, usage *core.Usage) (any, error) {
			out := new(Resp)
			if err := decodeStrict(answer, out); err != nil {
				return nil, answerError(core.ErrBadOutput, "the answer does not decode: %v", err)
			}
			who := "the usage mapping"
			if usage != nil {
				*usageOf(out) = *usage
			} else {
				who = "the response mapping"
			}
			if err := checkUsage(usageOf(out), who); err != nil {
				*usageOf(out) = core.Usage{}
				return out, err
			}
			return out, check(req.(*Req), out)
		},
	}
}

// answerError is a miss of a type's decode or check: its kind and what is wrong. bobr adds the field.
func answerError(k core.ErrorKind, format string, args ...any) error {
	return &core.VendorError{Kind: k, Message: fmt.Sprintf(format, args...)}
}

// decodeStrict reads a JSON value into out, refusing unknown fields.
func decodeStrict(v, out any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return decodeStrictBytes(raw, out)
}

// decodeStrictBytes reads one JSON value into out, refusing unknown fields and trailing data.
func decodeStrictBytes(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		return errors.New("data after the JSON value")
	}
	return nil
}

// plainVar is the request's JSON as a map: numbers are float64.
func plainVar[Req any](_ context.Context, req *Req) (map[string]any, error) {
	return objectVar(req)
}

func objectVar(req any) (map[string]any, error) {
	v, err := jsonValue(req)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
	}
	m, _ := v.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// chatVar is the chat request without extra and without any part's raw field, as an adapter of another format sends.
func chatVar(_ context.Context, r *core.Request) (map[string]any, error) {
	c := *r
	c.Extra = nil
	c.System = withoutRaw(r.System)
	c.Messages = make([]core.Message, len(r.Messages))
	for i, m := range r.Messages {
		m.Content = withoutRaw(m.Content)
		c.Messages[i] = m
	}
	return objectVar(&c)
}

func withoutRaw(parts []core.ContentPart) []core.ContentPart {
	if parts == nil {
		return nil
	}
	out := make([]core.ContentPart, len(parts))
	for i, p := range parts {
		p.Raw = nil
		out[i] = p
	}
	return out
}

// transcribeVar is the transcription request with media replaced by url: the media's URL when it has one, which
// bobr never fetches, else a data URI of its bytes.
func transcribeVar(ctx context.Context, r *core.TranscribeRequest) (map[string]any, error) {
	u := r.Media.URL
	if u == "" {
		data, err := r.Media.Bytes(ctx)
		if err != nil {
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				ve = &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media could not be read"}
			}
			return nil, ve
		}
		mime := r.Media.MIME
		if mime == "" {
			mime = "application/octet-stream"
		}
		u = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	c := *r
	c.Media = core.MediaInput{}
	m, err := objectVar(&c)
	if err != nil {
		return nil, err
	}
	delete(m, "media")
	m["url"] = u
	return m, nil
}

// maxUsageRaw is the largest usage.raw kept; a larger one, or one holding \u0000 (which Postgres jsonb cannot
// store), is dropped, so a ledger row never fails on what a mapping gave.
const maxUsageRaw = 4 << 10

// decodeUsage reads the usage mapping's output strictly into core.Usage and checks it.
func decodeUsage(v any) (core.Usage, error) {
	var u core.Usage
	if err := decodeStrict(v, &u); err != nil {
		return core.Usage{}, answerError(core.ErrBadOutput, "the usage mapping gave a value that is not a usage: %v", err)
	}
	if err := checkUsage(&u, "the usage mapping"); err != nil {
		return core.Usage{}, err
	}
	return u, nil
}

// checkUsage refuses a usage bobr cannot bill: a negative count, unit or cost, or facts over the limit. who names
// the mapping that gave it. It drops a raw object it cannot keep.
func checkUsage(u *core.Usage, who string) error {
	for _, f := range []struct {
		name string
		n    int64
	}{
		{"input_tokens", u.InputTokens}, {"cache_read_tokens", u.CacheReadTokens}, {"cache_write_tokens", u.CacheWriteTokens},
		{"cache_write_long_tokens", u.CacheWriteLongTokens}, {"reasoning_tokens", u.ReasoningTokens},
		{"output_tokens", u.OutputTokens}, {"audio_input_tokens", u.AudioInputTokens},
		{"image_input_tokens", u.ImageInputTokens}, {"audio_output_tokens", u.AudioOutputTokens},
		{"image_output_tokens", u.ImageOutputTokens},
	} {
		if f.n < 0 {
			return answerError(core.ErrBadOutput, "%s gave a negative %s", who, f.name)
		}
	}
	if u.Units < 0 {
		return answerError(core.ErrBadOutput, "%s gave negative units", who)
	}
	if u.VendorCostUSD != nil && *u.VendorCostUSD < 0 {
		return answerError(core.ErrBadOutput, "%s gave a negative vendor_cost_usd", who)
	}
	if err := core.ValidFacts(u.Facts); err != nil {
		return answerError(core.ErrBadOutput, "%s gave %v", who, err)
	}
	if len(u.Raw) > maxUsageRaw || bytes.Contains(u.Raw, []byte(`\u0000`)) {
		u.Raw = nil
	}
	return nil
}

// The checks of each type, after the strict decode.

// checkChat: at least one content part with text, or one tool call (empty_output); a known finish_reason, "" meaning
// stop, and each tool call's arguments a JSON object (bad_output). A mapped answer is in no vendor's format, so
// format, extra and each part's raw are cleared: an encoder writes a raw part to the caller as it is, past bobr's
// checks.
func checkChat(_ *core.Request, r *core.Response) error {
	r.Format, r.Extra = "", nil
	for i := range r.Content {
		r.Content[i].Raw = nil
	}
	switch r.FinishReason {
	case "":
		r.FinishReason = "stop"
	case "stop", "length", "tool_calls", "content_filter":
	default:
		return answerError(core.ErrBadOutput, "finish_reason must be stop, length, tool_calls or content_filter, got %q", cut(r.FinishReason, 32))
	}
	text := len(r.ToolCalls) > 0
	for _, p := range r.Content {
		text = text || p.Text != ""
	}
	if !text {
		return answerError(core.ErrEmptyOutput, "the answer has no text and no tool call")
	}
	// CEL cannot parse JSON, so a vendor's arguments string (OpenAI's form) comes through as a JSON string: it
	// becomes the JSON it holds. No arguments are {}. Then they must be an object, as every caller format's are.
	for i := range r.ToolCalls {
		var s string
		switch args := r.ToolCalls[i].Arguments; {
		case len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null":
			r.ToolCalls[i].Arguments = json.RawMessage(`{}`)
		case json.Unmarshal(args, &s) == nil && json.Valid([]byte(s)):
			r.ToolCalls[i].Arguments = json.RawMessage(s)
		}
		// The arguments are valid JSON here, so a leading { makes them an object.
		if args := bytes.TrimSpace(r.ToolCalls[i].Arguments); len(args) == 0 || args[0] != '{' {
			return answerError(core.ErrBadOutput, "tool call %d: arguments must be a JSON object", i+1)
		}
	}
	return nil
}

// checkEmbed: one vector per input, all of one length above 0 (bad_output).
func checkEmbed(req *core.EmbedRequest, r *core.EmbedResponse) error {
	if len(r.Vectors) != len(req.Input) {
		return answerError(core.ErrBadOutput, "the answer has %d vectors for %d inputs", len(r.Vectors), len(req.Input))
	}
	for _, v := range r.Vectors {
		if len(v) == 0 || len(v) != len(r.Vectors[0]) {
			return answerError(core.ErrBadOutput, "the vectors must all have one length above 0")
		}
	}
	return nil
}

// checkRerank: every index within the documents, no index twice (bad_output).
func checkRerank(req *core.RerankRequest, r *core.RerankResponse) error {
	seen := make(map[int]bool, len(r.Results))
	for _, x := range r.Results {
		if x.Index < 0 || x.Index >= len(req.Documents) {
			return answerError(core.ErrBadOutput, "index %d is not one of the %d documents", x.Index, len(req.Documents))
		}
		if seen[x.Index] {
			return answerError(core.ErrBadOutput, "index %d is answered twice", x.Index)
		}
		seen[x.Index] = true
	}
	return nil
}

// checkEval: core.CheckEval (bad_output). The probabilities are the vendor's.
func checkEval(req *core.EvalRequest, r *core.EvalResponse) error {
	r.ProbabilitySource = core.ProbabilityVendor
	if err := core.CheckEval(req, r); err != nil {
		return answerError(core.ErrBadOutput, "%v", err)
	}
	return nil
}

// checkOCR: at least one page (empty_output).
func checkOCR(_ *core.OCRRequest, r *core.OCRResponse) error {
	if len(r.Pages) == 0 {
		return answerError(core.ErrEmptyOutput, "the answer has no pages")
	}
	return nil
}

// checkImage: at least one image, each with base64 data (empty_output). With no facts from the mapping, the usage
// gets the request's size and quality, as the other image adapters set them.
func checkImage(req *core.ImageRequest, r *core.ImageResponse) error {
	if len(r.Images) == 0 {
		return answerError(core.ErrEmptyOutput, "the answer has no image")
	}
	for i, im := range r.Images {
		if im.B64JSON == "" {
			return answerError(core.ErrEmptyOutput, "image %d has no base64 data", i+1)
		}
		if _, err := base64.StdEncoding.DecodeString(im.B64JSON); err != nil {
			return answerError(core.ErrBadOutput, "image %d is not base64", i+1)
		}
	}
	if r.Usage.Facts == nil {
		r.Usage.Facts = core.ImageFacts(req.Size, req.Quality)
	}
	return nil
}

// checkTranscribe: the text may be empty; the duration is 0 or more (bad_output).
func checkTranscribe(req *core.TranscribeRequest, r *core.TranscribeResponse) error {
	if r.Duration < 0 {
		return answerError(core.ErrBadOutput, "the duration must be 0 or more")
	}
	for _, c := range r.Channels {
		if !req.Multichannel || c.Channel < 0 {
			return answerError(core.ErrBadOutput, "channels answer only a multichannel call, each numbered 0 or more")
		}
	}
	for _, s := range r.Segments {
		if s.Channel != nil && (!req.Multichannel || *s.Channel < 0) {
			return answerError(core.ErrBadOutput, "a segment's channel answers only a multichannel call, numbered 0 or more")
		}
	}
	return nil
}

// cut returns s cut to its first n runes.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
