// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	for _, t := range []core.OperationType{core.TypeTranscription, core.TypeSpeech, core.TypeOCR, core.TypeImage} {
		core.AddAdapterType("wire", t)
	}
}

var (
	_ core.Transcriber = (*Adapter)(nil)
	_ core.Speaker     = (*Adapter)(nil)
	_ core.OCRer       = (*Adapter)(nil)
	_ core.Imager      = (*Adapter)(nil)
)

// maxUsageRaw is the largest usage object kept in Usage.Raw.
const maxUsageRaw = 4 << 10

// defaultSpeechMax caps a speech answer when the request sets no MaxBytes (the route always does): 25 MiB, the
// default of BOBR_SPEECH_MAX_BYTES.
const defaultSpeechMax = 25 << 20

// maxCostUSD bounds a vendor's cost: the ledger's numeric(18,9) column holds less.
const maxCostUSD = 1e9

// unitKinds are the unit kinds a price can name; "" is none.
var unitKinds = map[string]bool{"": true, core.UnitSecond: true, core.UnitCharacter: true, core.UnitImage: true,
	core.UnitPage: true, core.UnitRequest: true, core.UnitItem: true, core.UnitVendorUnit: true}

// readUsage reads a wire answer's usage object: strictly, with no negative count or unit, a cost from 0 to below
// 1,000,000,000 USD, facts within core.ValidFacts and a unit kind a price can name, else bad_output.
// UnitsCounted is always cleared (only bobr counts), and Raw is the object as sent when it is at most 4 KiB and
// holds no \u0000. An absent or null usage is the zero usage.
func readUsage(raw json.RawMessage) (core.Usage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return core.Usage{}, nil
	}
	bad := func(what string) (core.Usage, error) {
		return core.Usage{}, badOutput(core.ErrBadOutput, "the vendor's usage "+what)
	}
	var u core.Usage
	if err := decodeStrict(raw, &u); err != nil {
		return bad("does not match the protocol: " + err.Error())
	}
	for _, n := range []int64{u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWriteLongTokens, u.ReasoningTokens,
		u.OutputTokens, u.AudioInputTokens, u.ImageInputTokens, u.AudioOutputTokens, u.ImageOutputTokens} {
		if n < 0 {
			return bad("has a negative token count")
		}
	}
	if u.Units < 0 {
		return bad("has negative units")
	}
	if c := u.VendorCostUSD; c != nil && !(*c >= 0 && *c < maxCostUSD) {
		return bad("has a cost below 0 or of 1,000,000,000 USD or more")
	}
	if !unitKinds[u.UnitKind] {
		return bad("has a unit_kind that is not second, character, image, page, request, item or vendor_unit")
	}
	if err := core.ValidFacts(u.Facts); err != nil {
		return bad(err.Error())
	}
	u.UnitsCounted = false
	u.Raw = nil
	if len(raw) <= maxUsageRaw && !bytes.Contains(raw, []byte(`\u0000`)) {
		u.Raw = raw
	}
	return u, nil
}

// transcribeBody is the body of POST {base_url}/transcribe: the media as a URL or as base64 bytes, and the
// request's parameters. Empty fields are left out.
type transcribeBody struct {
	Model                  string   `json:"model"`
	URL                    string   `json:"url,omitempty"`
	Data                   []byte   `json:"data,omitempty"` // base64
	MIME                   string   `json:"mime,omitempty"`
	Name                   string   `json:"name,omitempty"`
	Language               string   `json:"language,omitempty"`
	Prompt                 string   `json:"prompt,omitempty"`
	Diarize                bool     `json:"diarize,omitempty"`
	ResponseFormat         string   `json:"response_format,omitempty"`
	TimestampGranularities []string `json:"timestamp_granularities,omitempty"`
}

// transcribeAnswer is a transcription answer.
type transcribeAnswer struct {
	core.TranscribeResponse
	Usage json.RawMessage `json:"usage"`
}

// Transcribe posts the request to {base_url}/transcribe. Media given as a URL goes as url and is never fetched:
// the vendor can. Media given as bytes goes base64 in data. An answer with no units is billed by its duration,
// in seconds. Multichannel is not part of the wire protocol yet: a multichannel request is unavailable, before any
// call, so the route tries its next vendor, and an answer that holds channels is bad_output.
func (a *Adapter) Transcribe(ctx context.Context, t core.Target, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
	if req.Multichannel {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: wire cannot transcribe channels apart"}
	}
	body := transcribeBody{Model: t.VendorModel, MIME: req.Media.MIME, Name: req.Media.Name, Language: req.Language,
		Prompt: req.Prompt, Diarize: req.Diarize, ResponseFormat: req.ResponseFormat, TimestampGranularities: req.TimestampGranularities}
	if req.Media.URL != "" {
		body.URL = req.Media.URL
	} else {
		data, err := req.Media.Bytes(ctx)
		if err != nil {
			msg := err.Error()
			var ve *core.VendorError
			if errors.As(err, &ve) {
				msg = ve.Message
			}
			return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media could not be read: " + msg}
		}
		body.Data = data
	}
	var ans transcribeAnswer
	if err := a.post(ctx, t, Paths[core.TypeTranscription], body, &ans); err != nil {
		return nil, err
	}
	usage, err := readUsage(ans.Usage)
	if err != nil {
		return nil, err
	}
	if usage.Units == 0 && ans.Duration > 0 {
		usage.Units, usage.UnitKind = ans.Duration, core.UnitSecond
	}
	resp := &ans.TranscribeResponse
	resp.Usage = usage
	if ans.Duration < 0 {
		return resp, badOutput(core.ErrBadOutput, "bobr: the wire answer's duration is negative")
	}
	if len(resp.Channels) > 0 || slices.ContainsFunc(resp.Segments, func(s core.TranscribeSegment) bool { return s.Channel != nil }) {
		return resp, badOutput(core.ErrBadOutput, "bobr: the wire answer holds channels, which the protocol does not have")
	}
	return resp, nil
}

// speakBody is the body of POST {base_url}/speak.
type speakBody struct {
	Model string `json:"model"`
	*core.SpeakRequest
}

// Speak posts the request to {base_url}/speak and reads the audio bytes, at most req.MaxBytes of them. The usage
// is the X-Bobr-Wire-Usage header's; with no header, or one with no count, units or cost, bobr counts the
// input's characters. voice_settings is not part of the wire protocol yet: a request with them is unavailable,
// before any call.
func (a *Adapter) Speak(ctx context.Context, t core.Target, req *core.SpeakRequest) (*core.SpeakResponse, error) {
	if req.VoiceSettings != nil { // another vendor of the route may take them
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: vendor " + t.Vendor + " takes no voice_settings"}
	}
	resp, err := a.send(ctx, t, Paths[core.TypeSpeech], "*/*", speakBody{Model: t.VendorModel, SpeakRequest: req})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, failure(resp)
	}
	var usage core.Usage
	if h := resp.Header.Get(UsageHeader); h != "" {
		if usage, err = readUsage(json.RawMessage(h)); err != nil {
			return nil, err
		}
	}
	if !billed(usage) {
		usage.Units, usage.UnitKind, usage.UnitsCounted = float64(utf8.RuneCountInString(req.Input)), core.UnitCharacter, true
	}
	limit := req.MaxBytes
	if limit <= 0 {
		limit = defaultSpeechMax
	}
	out := &core.SpeakResponse{ContentType: audioType(resp.Header.Get("Content-Type"), req.ResponseFormat), Usage: usage}
	audio, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		ve := transportError(ctx, err)
		if ve.Kind == core.ErrServer {
			ve.Message = "the audio ended early"
		}
		return out, ve // the vendor made the audio: its usage stays
	}
	if int64(len(audio)) > limit {
		// The caller asked for more audio than bobr buffers; the vendor still billed it.
		return out, &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: http.StatusOK,
			Message: fmt.Sprintf("bobr: the audio is larger than %d bytes", limit)}
	}
	out.Audio = audio
	return out, nil
}

// billed reports whether u holds anything a price bills: a token count, units or the vendor's own cost.
func billed(u core.Usage) bool {
	return u.InputTokens != 0 || u.CacheReadTokens != 0 || u.CacheWriteTokens != 0 || u.CacheWriteLongTokens != 0 ||
		u.ReasoningTokens != 0 || u.OutputTokens != 0 || u.AudioInputTokens != 0 || u.ImageInputTokens != 0 ||
		u.AudioOutputTokens != 0 || u.ImageOutputTokens != 0 || u.Units != 0 || u.VendorCostUSD != nil
}

// audioType is the answer's Content-Type, cleaned, else the speech format's.
func audioType(header, format string) string {
	if header != "" {
		if mt, params, err := mime.ParseMediaType(header); err == nil {
			if ct := mime.FormatMediaType(mt, params); ct != "" {
				return ct
			}
		}
	}
	return core.AudioContentType(format)
}

// ocrBody is the body of POST {base_url}/ocr.
type ocrBody struct {
	Model string `json:"model"`
	*core.OCRRequest
}

// ocrAnswer is an OCR answer.
type ocrAnswer struct {
	core.OCRResponse
	Usage json.RawMessage `json:"usage"`
}

// OCR posts the request to {base_url}/ocr. An answer with no page is empty_output; one with no units is billed
// by its page count.
func (a *Adapter) OCR(ctx context.Context, t core.Target, req *core.OCRRequest) (*core.OCRResponse, error) {
	var ans ocrAnswer
	if err := a.post(ctx, t, Paths[core.TypeOCR], ocrBody{Model: t.VendorModel, OCRRequest: req}, &ans); err != nil {
		return nil, err
	}
	usage, err := readUsage(ans.Usage)
	if err != nil {
		return nil, err
	}
	if usage.Units == 0 && len(ans.Pages) > 0 {
		usage.Units, usage.UnitKind = float64(len(ans.Pages)), core.UnitPage
	}
	resp := &ans.OCRResponse
	resp.Usage = usage
	if len(resp.Pages) == 0 {
		return resp, badOutput(core.ErrEmptyOutput, "bobr: the wire answer has no page")
	}
	return resp, nil
}

// imageBody is the body of POST {base_url}/image.
type imageBody struct {
	Model string `json:"model"`
	*core.ImageRequest
}

// imageAnswer is an image answer.
type imageAnswer struct {
	core.ImageResponse
	Usage json.RawMessage `json:"usage"`
}

// Image posts the request to {base_url}/image. An answer with no image is empty_output; one with no units is
// billed by its image count, and one with no facts takes the request's size and quality. An edit (reference images
// or a mask) is not part of the wire protocol, nor are aspect_ratio, resolution and frames: a call with any of them
// answers unavailable before any call, so the route tries its next vendor and nothing is dropped.
// output_compression, moderation, style and user are not part of the protocol either; they are left out of the
// body and the call is served without them, as it always was.
func (a *Adapter) Image(ctx context.Context, t core.Target, req *core.ImageRequest) (*core.ImageResponse, error) {
	if len(req.Images) > 0 || req.Mask != nil {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: a wire vendor cannot edit images"}
	}
	if req.AspectRatio != "" || req.Resolution != "" || req.FrameCount > 0 || req.FrameDurationMs > 0 {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: a wire vendor takes no aspect_ratio, resolution or frames"}
	}
	sent := *req
	sent.OutputCompression, sent.Moderation, sent.Style, sent.User = nil, "", "", ""
	var ans imageAnswer
	if err := a.post(ctx, t, Paths[core.TypeImage], imageBody{Model: t.VendorModel, ImageRequest: &sent}, &ans); err != nil {
		return nil, err
	}
	usage, err := readUsage(ans.Usage)
	if err != nil {
		return nil, err
	}
	if usage.Units == 0 && len(ans.Images) > 0 {
		usage.Units, usage.UnitKind = float64(len(ans.Images)), core.UnitImage
	}
	if len(usage.Facts) == 0 {
		usage.Facts = core.ImageFacts(req.Size, req.Quality)
	}
	resp := &ans.ImageResponse
	resp.Usage = usage
	if len(resp.Images) == 0 {
		return resp, badOutput(core.ErrEmptyOutput, "bobr: the wire answer has no image")
	}
	return resp, nil
}
