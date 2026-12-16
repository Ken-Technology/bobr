// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package mapped serves a vendor described as data: CEL mappings checked on recorded samples.
//
// A mapped vendor's spec holds one mapping per operation type: a method and path, and CEL expressions that build
// the vendor's JSON body from the canonical request (req), and the canonical answer, usage and error kind from the
// vendor's answer (resp: status, headers, body). Every expression is compiled and every recorded sample is run when
// the vendor is written, so a mapping that fails is refused before it serves a call. A mapped vendor is untrusted:
// its answers are size-capped, decoded strictly and checked like any vendor's.
package mapped

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Adapter is the mapped adapter. ChatStream stays base.Base's core.ErrUnsupported: a mapping is JSON in, JSON out.
type Adapter struct {
	base.Base
	hc *http.Client
}

var (
	_ core.Adapter     = (*Adapter)(nil)
	_ core.Evaluator   = (*Adapter)(nil)
	_ core.OCRer       = (*Adapter)(nil)
	_ core.Imager      = (*Adapter)(nil)
	_ core.Transcriber = (*Adapter)(nil)
)

// New returns the adapter. hc is the outbound client.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "mapped".
func (a *Adapter) Name() string { return core.AdapterMapped }

func init() {
	core.RegisterAdapter(core.AdapterInfo{
		Name: core.AdapterMapped,
		Types: []core.OperationType{core.TypeChat, core.TypeEmbedding, core.TypeRerank, core.TypeEvaluation,
			core.TypeOCR, core.TypeImage, core.TypeTranscription},
		Served: served,
		// The modes auth.Apply signs today. The aws_sigv4 and google_service_account modes add themselves to the
		// adapters that take them with core.AddAdapterAuth when they are built.
		Auth:       []string{core.AuthHeader},
		KeyHeader:  "Authorization",
		BodyFields: true,
		Check:      check,
	})
}

// maxAnswer is the most of a vendor's answer the adapter reads.
const maxAnswer = 32 << 20

// maxRetryAfter caps the wait a vendor asks for.
const maxRetryAfter = time.Hour

// Chat serves a chat call (not streamed) through the chat mapping. The mapping's req carries no temperature when
// the target takes none; the caller's request is not changed.
func (a *Adapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	if t.NoTemperature && req.Temperature != nil {
		c := *req
		c.Temperature = nil
		req = &c
	}
	out, err := call[core.Response](ctx, a, t, core.TypeChat, req)
	if out != nil && out.VendorModel == "" {
		out.VendorModel = t.VendorModel
	}
	return out, err
}

// Embed serves an embedding call through the embedding mapping.
func (a *Adapter) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	return call[core.EmbedResponse](ctx, a, t, core.TypeEmbedding, req)
}

// Rerank serves a rerank call through the rerank mapping.
func (a *Adapter) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	return call[core.RerankResponse](ctx, a, t, core.TypeRerank, req)
}

// Evaluate serves an evaluation call through the evaluation mapping. The probabilities are the vendor's.
func (a *Adapter) Evaluate(ctx context.Context, t core.Target, req *core.EvalRequest) (*core.EvalResponse, error) {
	return call[core.EvalResponse](ctx, a, t, core.TypeEvaluation, req)
}

var _ core.EvalEncoder = (*Adapter)(nil)

// EncodeEval is the body Evaluate would send at t, built by the evaluation mapping's request as do builds it: only
// what the mapping reads of req, without a met privacy claim's body fields. It sends nothing.
func (a *Adapter) EncodeEval(ctx context.Context, t core.Target, req *core.EvalRequest) ([]byte, error) {
	_, _, body, err := encode(ctx, t, core.TypeEvaluation, req)
	return body, err
}

// OCR serves an OCR call through the ocr mapping.
func (a *Adapter) OCR(ctx context.Context, t core.Target, req *core.OCRRequest) (*core.OCRResponse, error) {
	return call[core.OCRResponse](ctx, a, t, core.TypeOCR, req)
}

// Image serves an image call through the image mapping; the images come back as base64. An edit's reference images
// are req.images and its mask req.mask, each {"url": ...} as the caller sent it. An edit goes only to a mapping
// whose request reads req.images (and req.mask, for an edit with a mask); any other answers unavailable before a
// call, so the route tries its next vendor and no reference image is dropped. The same holds for req.aspect_ratio,
// req.resolution, req.frame_count and req.frame_duration_ms, and for req.output_format when it asks for a GIF: a
// call that sets one goes only to a mapping whose request reads it. A vendor with no image mapping at all answers
// as it does for a generation.
func (a *Adapter) Image(ctx context.Context, t core.Target, req *core.ImageRequest) (*core.ImageResponse, error) {
	m, mapped := t.VendorSpec.Mapping[core.TypeImage]
	for _, f := range []struct {
		set  bool
		name string
	}{{len(req.Images) > 0, "req.images"}, {req.Mask != nil, "req.mask"},
		{req.AspectRatio != "", "req.aspect_ratio"}, {req.Resolution != "", "req.resolution"},
		{req.FrameCount > 0, "req.frame_count"}, {req.FrameDurationMs > 0, "req.frame_duration_ms"},
		{strings.EqualFold(req.OutputFormat, "gif"), "req.output_format"}} {
		if mapped && f.set && !strings.Contains(m.Request, f.name) {
			return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
				Message: "bobr: vendor " + t.Vendor + "'s image mapping reads no " + f.name}
		}
	}
	return call[core.ImageResponse](ctx, a, t, core.TypeImage, req)
}

// Transcribe serves a transcription call through the transcription mapping. The media goes to the vendor as
// req.url: its URL, never fetched by bobr, or a data URI of its bytes. A multichannel request is unavailable,
// before any call, unless the mapping's request reads req.multichannel: the route tries its next vendor.
func (a *Adapter) Transcribe(ctx context.Context, t core.Target, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
	if req.Multichannel && !strings.Contains(t.VendorSpec.Mapping[core.TypeTranscription].Request, "req.multichannel") {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
			Message: "bobr: vendor " + t.Vendor + "'s transcription mapping reads no req.multichannel"}
	}
	return call[core.TranscribeResponse](ctx, a, t, core.TypeTranscription, req)
}

// call runs do and types its answer.
func call[T any](ctx context.Context, a *Adapter, t core.Target, typ core.OperationType, req any) (*T, error) {
	out, err := a.do(ctx, t, typ, req)
	r, _ := out.(*T)
	return r, err
}

// do makes one call through the mapping of typ. Every failure but an auth.Apply error is a *core.VendorError. A 2xx
// answer bobr refuses comes back as the answer it has (a zero one when none decoded), carrying the usage, beside the
// error, so the attempt's row keeps what the vendor billed.
func (a *Adapter) do(ctx context.Context, t core.Target, typ core.OperationType, req any) (any, error) {
	m := t.VendorSpec.Mapping[typ]
	k := kinds[typ]
	p, vars, body, err := encode(ctx, t, typ, req)
	if err != nil {
		return nil, err
	}
	// tenancy: a met privacy claim's body fields. A field the mapping contradicts fails closed: nothing is sent, so
	// the attempt's row is refused (NotSent).
	if body, err = base.WithClaimBody(body, t.ExtraBody); err != nil {
		return nil, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
			Message: fmt.Sprintf("bobr: mapping.%s.request %v: the call was not sent", typ, err)}
	}

	hr, err := newRequest(ctx, t, m, body)
	if err != nil {
		return nil, err
	}
	if err := auth.Apply(ctx, a.hc, hr, t); err != nil { // the key goes last, so a header cannot replace it
		return nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAnswer)+1))
	if err != nil {
		return nil, transportError(ctx, err, true)
	}
	if len(data) > maxAnswer {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "bobr: the vendor's answer is larger than 32 MiB"}
	}

	headers := make(map[string]string, len(resp.Header))
	for name, values := range resp.Header {
		if len(values) > 0 {
			headers[name] = values[0]
		}
	}
	vars["resp"] = respVar(resp.StatusCode, headers, data)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		kind := statusKind(resp.StatusCode)
		if p.error != nil {
			if named, err := vendorKind(ctx, p, vars); err == nil && named != "" {
				kind = named
			}
		}
		return nil, &core.VendorError{Kind: kind, HTTPStatus: resp.StatusCode, RetryAfter: retryAfter(resp.Header),
			Message: statusMessage(resp.StatusCode, data)}
	}

	out, _, field, err := mapAnswer(ctx, k, p, req, vars)
	if err != nil {
		if ctx.Err() != nil {
			return out, transportError(ctx, ctx.Err(), true)
		}
		if refused(field, err) { // the vendor's refusal, in the refuse mapping's words
			return out, &core.VendorError{Kind: core.ErrRefused, HTTPStatus: resp.StatusCode, Message: message(err)}
		}
		kind := core.ErrBadOutput
		var ve *core.VendorError
		if errors.As(err, &ve) {
			kind = ve.Kind
		}
		return out, &core.VendorError{Kind: kind, HTTPStatus: resp.StatusCode,
			Message: fmt.Sprintf("bobr: mapping.%s.%s: %s", typ, field, cleanText(message(err), 500))}
	}
	return out, nil
}

// encode builds the body of a call through the mapping of typ, before a privacy claim's body fields: the compiled
// mapping, the variables its programs read (req and model), and the body. Its error is a *core.VendorError. It sends
// nothing.
func encode(ctx context.Context, t core.Target, typ core.OperationType, req any) (*programs, map[string]any, []byte, error) {
	m, ok := t.VendorSpec.Mapping[typ]
	k, served := kinds[typ]
	if !ok || !served {
		return nil, nil, nil, &core.VendorError{Kind: core.ErrBadRequest, Message: fmt.Sprintf("bobr: vendor %s has no mapping for %s", t.Vendor, typ)}
	}
	p, err := compileMapping(m)
	if err != nil {
		return nil, nil, nil, &core.VendorError{Kind: core.ErrServer, Message: fmt.Sprintf("bobr: mapping.%s: %v", typ, err)}
	}
	rv, err := k.reqVar(ctx, req)
	if err != nil {
		return nil, nil, nil, err
	}
	vars := map[string]any{"req": rv, "model": t.VendorModel}
	body, err := mapRequest(ctx, p, vars)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, nil, transportError(ctx, ctx.Err(), false)
		}
		return nil, nil, nil, &core.VendorError{Kind: core.ErrBadRequest, Message: fmt.Sprintf("bobr: mapping.%s.request: %v", typ, err)}
	}
	return p, vars, body, nil
}

// newRequest builds the request to the base URL plus the mapping's path, with the vendor's static query. In the
// path, {model} is the path-escaped vendor model (a "/" sent as %2F) and {model_path} the vendor model as path
// segments (each part path-escaped, the slashes kept). It sets Content-Type, Accept and the vendor's headers;
// auth.Apply adds the key after. Its error is a *core.VendorError.
func newRequest(ctx context.Context, t core.Target, m core.Mapping, body []byte) (*http.Request, error) {
	path := strings.ReplaceAll(m.Path, "{model}", url.PathEscape(t.VendorModel))
	if strings.Contains(path, "{model_path}") {
		segments, ok := modelPath(t.VendorModel)
		if !ok {
			return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the vendor model has an empty, . or .. path segment"}
		}
		path = strings.ReplaceAll(path, "{model_path}", segments)
	}
	u := strings.TrimRight(t.BaseURL, "/") + path
	if len(t.VendorSpec.Query) > 0 {
		q := url.Values{}
		for k, v := range t.VendorSpec.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode()
	}
	method := m.Method
	if method == "" {
		method = http.MethodPost
	}
	hr, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL or mapping path is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	return hr, nil
}

// modelPath is model as URL path segments: each "/"-separated part path-escaped, the slashes kept. ok is false
// when a part is empty, "." or "..", which would change the path's meaning.
func modelPath(model string) (string, bool) {
	parts := strings.Split(model, "/")
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", false
		}
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/"), true
}

// transportError turns a request that got no answer, or lost it half way, into a VendorError. Its message is fixed
// text: Go's own names the address bobr dialed, which a caller must never see.
func transportError(ctx context.Context, err error, answered bool) *core.VendorError {
	var ne net.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
	case answered:
		return &core.VendorError{Kind: core.ErrServer, Message: "the answer ended early"}
	}
	return &core.VendorError{Kind: core.ErrServer, Message: "connection failed"}
}

// retryAfter reads Retry-After, in seconds or as an HTTP date, between 0 and one hour.
func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseFloat(v, 64); err == nil {
		if !(s > 0) { // NaN too
			return 0
		}
		return time.Duration(min(s, maxRetryAfter.Seconds()) * float64(time.Second))
	}
	if at, err := http.ParseTime(v); err == nil {
		return min(maxRetryAfter, max(0, time.Until(at)))
	}
	return 0
}

// statusMessage is the message of a non-2xx answer: "vendor answered <status>", then ": " and the first 300 bytes of
// the body's text when it has some.
func statusMessage(status int, body []byte) string {
	msg := "vendor answered " + strconv.Itoa(status)
	if text := cleanText(string(body), 300); strings.TrimSpace(text) != "" {
		msg += ": " + text
	}
	return msg
}

// cleanText is s without control characters or invalid UTF-8, cut to at most n bytes on a character boundary.
func cleanText(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > n {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
