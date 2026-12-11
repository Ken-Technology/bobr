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
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// OpenAI's audio API: POST /audio/transcriptions (multipart in, JSON out) and POST /audio/speech (JSON in, the
// audio bytes out). Any OpenAI-compatible host with the same paths works too.

func init() {
	core.AddAdapterType("openai", core.TypeTranscription)
	core.AddAdapterType("openai", core.TypeSpeech)
}

var (
	_ core.Transcriber = (*Adapter)(nil)
	_ core.Speaker     = (*Adapter)(nil)
)

// defaultSpeechMax is the speech cap when a request carries none; the route always sets one.
const defaultSpeechMax = 25 << 20

// errOverCap is audioPost's error for a 200 answer longer than the cap it was given. Each caller words it.
var errOverCap = errors.New("the answer is over the cap")

// testBoundary, when set, is the multipart boundary of a transcription body, so a test can compare the body
// with a golden file. Only tests set it.
var testBoundary string

// audioExt is the file name extension a media type gets when the media has no name.
var audioExt = map[string]string{
	"audio/mpeg": ".mp3", "audio/mp3": ".mp3",
	"audio/mp4": ".m4a", "audio/m4a": ".m4a", "audio/x-m4a": ".m4a",
	"video/mp4": ".mp4",
	"audio/wav": ".wav", "audio/x-wav": ".wav", "audio/wave": ".wav",
	"audio/webm": ".webm", "video/webm": ".webm",
	"audio/ogg":  ".ogg",
	"audio/flac": ".flac",
}

// Transcribe posts the media to t.BaseURL (trailing "/" trimmed) + "/audio/transcriptions" as multipart form
// data. OpenAI cannot fetch a URL, so a URL input is fetched first through req.Media.Bytes. The vendor always
// gets json or verbose_json, since bobr reads the usage from the JSON answer; the route writes a caller's text.
// Every failure is a *core.VendorError. A multichannel request is unavailable, before any call: the route tries
// its next vendor.
func (a *Adapter) Transcribe(ctx context.Context, t core.Target, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
	if req.Multichannel {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: openai cannot transcribe channels apart"}
	}
	data, err := req.Media.Bytes(ctx)
	if err != nil {
		return nil, mediaError(err)
	}
	body, contentType, err := transcribeBody(t, req, data)
	if ve, ok := errors.AsType[*core.VendorError](err); ok {
		return nil, ve // a privacy claim's field the form cannot carry: nothing is sent
	}
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
	}
	status, h, raw, err := audioPost(ctx, a.hc, t, "/audio/transcriptions", contentType, "application/json", body, maxAnswer)
	if errors.Is(err, errOverCap) {
		return nil, badAnswer(core.ErrBadOutput, "the vendor's answer is larger than 32 MiB")
	}
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classify(status, h, raw)
	}
	return decodeTranscription(raw)
}

// mediaError is the error of media whose bytes could not be read: the caller's input, so bad_request. The call's
// own end keeps its kind.
func mediaError(err error) error {
	msg := err.Error()
	var ve *core.VendorError
	if errors.As(err, &ve) {
		if ve.Kind == core.ErrCanceled || ve.Kind == core.ErrTimeout {
			return ve
		}
		msg = strings.TrimPrefix(ve.Message, "bobr: ")
	}
	return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media could not be read: " + msg}
}

// transcribeBody builds the multipart body: model, file, language, prompt, response_format and
// timestamp_granularities[], in that order, then a privacy claim's request fields (claimForm). It returns the body
// and its Content-Type. A claim field the form cannot carry is claimForm's *core.VendorError, before any write.
func transcribeBody(t core.Target, req *core.TranscribeRequest, data []byte) (*bytes.Buffer, string, error) {
	format := core.TranscribeJSON
	if req.ResponseFormat == core.TranscribeVerbose {
		format = core.TranscribeVerbose
	}
	tail := [][2]string{{"language", req.Language}, {"prompt", req.Prompt}, {"response_format", format}}
	if format == core.TranscribeVerbose {
		for _, g := range req.TimestampGranularities {
			tail = append(tail, [2]string{"timestamp_granularities[]", g})
		}
	}
	written := map[string][]string{"file": nil} // the file part holds the media, never a claim's text
	for _, f := range append([][2]string{{"model", t.VendorModel}}, tail...) {
		if f[1] != "" {
			written[f[0]] = append(written[f[0]], f[1])
		}
	}
	claims, err := claimForm(t.ExtraBody, written)
	if err != nil {
		return nil, "", err
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if testBoundary != "" {
		if err := w.SetBoundary(testBoundary); err != nil {
			return nil, "", err
		}
	}
	field := func(name, value string) {
		if value != "" {
			_ = w.WriteField(name, value) // a bytes.Buffer never fails a write
		}
	}
	field("model", t.VendorModel)

	mimeType := req.Media.MIME
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	name := req.Media.Name
	if name == "" {
		name = "audio" + audioExt[mediaType(mimeType)]
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", multipart.FileContentDisposition("file", name)) // escapes ", \, CR and LF
	h.Set("Content-Type", mimeType)
	part, err := w.CreatePart(h)
	if err != nil {
		return nil, "", err
	}
	_, _ = part.Write(data)

	for _, f := range tail {
		field(f[0], f[1])
	}
	for _, f := range claims {
		_ = w.WriteField(f[0], f[1])
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

// claimForm is a privacy claim's request fields (extra, Target.ExtraBody) as form fields, in name order, under the
// rule base.WithClaimBody keeps on a JSON body (tenancy). A form field is text: a JSON string goes as its text, any
// other JSON value as its compact JSON. A field the form already writes (written: its values by name, the file part
// included) must hold exactly that text, once, and is then sent once, as the form writes it. Another value, a field
// the form writes more than once, the file part, or a value that is not JSON fails closed with kind privacy and
// NotSent (claimRefused), so nothing is sent, the attempt's row is refused, and the route tries its next vendor.
func claimForm(extra map[string]json.RawMessage, written map[string][]string) ([][2]string, error) {
	var out [][2]string
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		s, ok := formText(extra[k])
		if !ok {
			return nil, claimRefused("cannot add " + k + ", which a privacy claim sets: its value is not JSON")
		}
		if have, ok := written[k]; ok {
			if len(have) != 1 || have[0] != s {
				return nil, claimRefused("writes " + k + ", which a privacy claim sets to another value")
			}
			continue
		}
		out = append(out, [2]string{k, s})
	}
	return out, nil
}

// formText is raw as a form field's text: a JSON string's text, else its compact JSON. ok is false when raw is not
// one JSON value.
func formText(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return "", false
	}
	return b.String(), true
}

// mediaType is the lowercase media type of a Content-Type value, without its parameters.
func mediaType(v string) string {
	if mt, _, err := mime.ParseMediaType(v); err == nil {
		return mt
	}
	return strings.ToLower(strings.TrimSpace(v))
}

// decodeTranscription reads a json or verbose_json transcription answer. The decode is not strict: OpenAI adds
// fields.
func decodeTranscription(raw []byte) (*core.TranscribeResponse, error) {
	var answer struct {
		Text     string  `json:"text"`
		Language string  `json:"language"`
		Duration float64 `json:"duration"`
		Segments []struct {
			ID    int     `json:"id"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Text  string  `json:"text"`
		} `json:"segments"`
		Words []struct {
			Word  string  `json:"word"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"words"`
		Usage json.RawMessage `json:"usage"`
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(raw, &answer) != nil {
		return nil, badAnswer(core.ErrBadOutput, "the vendor's answer is not a JSON transcription")
	}
	if answer.Duration < 0 {
		return nil, badAnswer(core.ErrBadOutput, "the vendor's answer holds a negative duration")
	}
	out := &core.TranscribeResponse{Text: answer.Text, Language: answer.Language, Duration: answer.Duration}
	for _, s := range answer.Segments {
		out.Segments = append(out.Segments, core.TranscribeSegment{ID: s.ID, Start: s.Start, End: s.End, Text: s.Text})
	}
	for _, w := range answer.Words {
		out.Words = append(out.Words, core.TranscribeWord{Word: w.Word, Start: w.Start, End: w.End})
	}

	var u struct {
		Type              string  `json:"type"`
		Seconds           float64 `json:"seconds"`
		InputTokens       int64   `json:"input_tokens"`
		OutputTokens      int64   `json:"output_tokens"`
		InputTokenDetails struct {
			AudioTokens int64 `json:"audio_tokens"`
		} `json:"input_token_details"`
	}
	if !present(answer.Usage) || json.Unmarshal(answer.Usage, &u) != nil {
		u.Type = ""
	}
	switch u.Type {
	case "duration":
		if u.Seconds < 0 {
			return nil, badAnswer(core.ErrBadOutput, "the vendor's answer holds negative seconds")
		}
		seconds := u.Seconds
		if seconds == 0 { // a copying host may leave seconds out; the answer's own duration then bills
			seconds = answer.Duration
		}
		out.Usage = core.Usage{Units: seconds, UnitKind: core.UnitSecond, Raw: keepRaw(answer.Usage)}
	case "tokens":
		out.Usage = core.Usage{InputTokens: max(0, u.InputTokens), OutputTokens: max(0, u.OutputTokens),
			AudioInputTokens: max(0, u.InputTokenDetails.AudioTokens), Raw: keepRaw(answer.Usage)}
	default:
		if answer.Duration > 0 {
			out.Usage = core.Usage{Units: answer.Duration, UnitKind: core.UnitSecond}
		}
	}
	return out, nil
}

// Speak posts the text to t.BaseURL (trailing "/" trimmed) + "/audio/speech" and buffers the audio, at most
// req.MaxBytes. OpenAI reports no usage for speech, so bobr counts the input's characters (UnitsCounted). Every
// failure is a *core.VendorError; one the vendor billed comes back with the response, which carries the usage.
// voice_settings is unavailable before any call: OpenAI's speech takes none, and bobr never drops them.
func (a *Adapter) Speak(ctx context.Context, t core.Target, req *core.SpeakRequest) (*core.SpeakResponse, error) {
	if req.VoiceSettings != nil { // another vendor of the route may take them
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: vendor " + t.Vendor + " takes no voice_settings"}
	}
	wire := struct {
		Model          string  `json:"model"`
		Input          string  `json:"input"`
		Voice          string  `json:"voice,omitempty"`
		ResponseFormat string  `json:"response_format,omitempty"`
		Speed          float64 `json:"speed,omitempty"`
		Instructions   string  `json:"instructions,omitempty"`
	}{t.VendorModel, req.Input, req.Voice, req.ResponseFormat, req.Speed, req.Instructions}
	body, err := json.Marshal(wire)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
	}
	if body, err = withClaim(body, t); err != nil {
		return nil, err
	}
	limit := req.MaxBytes
	if limit <= 0 {
		limit = defaultSpeechMax
	}

	u := core.Usage{Units: float64(utf8.RuneCountInString(req.Input)), UnitKind: core.UnitCharacter, UnitsCounted: true}
	// A voice with a control character is sent, but makes no fact: the store would drop the whole facts map.
	if f := map[string]string{core.FactVoice: cut(req.Voice, core.MaxFactLen)}; req.Voice != "" && core.ValidFacts(f) == nil {
		u.Facts = f
	}
	status, h, raw, err := audioPost(ctx, a.hc, t, "/audio/speech", "application/json", "*/*", bytes.NewReader(body), limit)
	switch {
	case errors.Is(err, errOverCap):
		return &core.SpeakResponse{Usage: u}, &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: http.StatusOK,
			Message: fmt.Sprintf("bobr: the audio is larger than %d bytes", limit)}
	case err != nil && status == http.StatusOK:
		return &core.SpeakResponse{Usage: u}, err // the audio ended early; the vendor billed it
	case err != nil:
		return nil, err
	case status != http.StatusOK:
		return nil, classify(status, h, raw) // the vendor billed nothing
	case len(raw) == 0:
		return &core.SpeakResponse{Usage: u}, badAnswer(core.ErrEmptyOutput, "the vendor answered no audio")
	}
	contentType := h.Get("Content-Type")
	if mt := mediaType(contentType); !strings.HasPrefix(mt, "audio/") && mt != "application/octet-stream" {
		contentType = core.AudioContentType(req.ResponseFormat)
	}
	return &core.SpeakResponse{Audio: raw, ContentType: contentType, Usage: u}, nil
}

// audioPost sends one audio request and reads at most max bytes of the answer. The key and headers are set
// as newRequest sets them for chat. A 200 longer than max returns errOverCap; a non-200 is read up to
// maxAnswer. Every other error is a *core.VendorError; one met while reading the answer comes with its status.
func audioPost(ctx context.Context, hc *http.Client, t core.Target, path, contentType, accept string,
	body io.Reader, max int64) (status int, h http.Header, raw []byte, err error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+path, body)
	if err != nil {
		return 0, nil, nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", contentType)
	hr.Header.Set("Accept", accept)
	setVendorHeaders(hr.Header, t)
	resp, err := hc.Do(hr)
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	limit := int64(maxAnswer)
	if resp.StatusCode == http.StatusOK {
		limit = max
	}
	raw, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, transportError(ctx, err, true)
	}
	if int64(len(raw)) > limit {
		if resp.StatusCode == http.StatusOK {
			return resp.StatusCode, resp.Header, nil, errOverCap
		}
		raw = raw[:limit]
	}
	return resp.StatusCode, resp.Header, raw, nil
}
