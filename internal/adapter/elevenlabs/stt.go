// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"strings"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/core"
)

// sttAnswer is the part of a Scribe answer bobr reads. ElevenLabs adds fields, so it is not decoded strictly.
type sttAnswer struct {
	LanguageCode string    `json:"language_code"`
	Text         string    `json:"text"`
	Words        []sttWord `json:"words"`
}

// sttWord is one entry of a Scribe answer's words: a word, a spacing or an audio event. A null time reads as 0.
type sttWord struct {
	Text      string  `json:"text"`
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	Type      string  `json:"type"` // "word" | "spacing" | "audio_event"
	SpeakerID string  `json:"speaker_id"`
}

// Transcribe posts the media to {base_url}/v1/speech-to-text as multipart/form-data. An https URL goes as
// cloud_storage_url, which ElevenLabs fetches itself, so bobr never reads it; any other media goes as the file
// part, through MediaInput.Bytes. It bills the transcript's length in seconds, read from the end of its last entry:
// Scribe reports no duration. prompt and timestamp_granularities are not sent: Scribe takes neither. A multichannel
// request is unavailable, before any call: the route tries its next vendor.
func (a *Adapter) Transcribe(ctx context.Context, t core.Target, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
	if req.Multichannel {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: elevenlabs cannot transcribe channels apart"}
	}
	body, contentType, err := a.sttBody(ctx, t, req)
	if err != nil {
		return nil, err
	}
	status, h, raw, err := a.send(ctx, t, "/v1/speech-to-text", nil, contentType, "application/json", body, maxAnswer)
	switch {
	case errors.Is(err, errOverCap):
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "bobr: the vendor's answer is larger than 32 MiB"}
	case err != nil:
		return nil, err
	case status < 200 || status > 299:
		return nil, classify(status, h, raw)
	}
	var ans sttAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "bobr: the elevenlabs answer is not a JSON transcript"}
	}
	out, err := transcript(ans, req.Diarize)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "bobr: " + err.Error()}
	}
	return out, nil
}

// sttBody builds the multipart body of a transcription request and its Content-Type, in the order model_id, then
// cloud_storage_url or file, then language_code and diarize.
func (a *Adapter) sttBody(ctx context.Context, t core.Target, req *core.TranscribeRequest) ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if a.boundary != "" {
		if err := w.SetBoundary(a.boundary); err != nil {
			return nil, "", &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
		}
	}
	fields := [][2]string{{"model_id", t.VendorModel}}
	var file []byte
	if httpsURL(req.Media.URL) {
		fields = append(fields, [2]string{"cloud_storage_url", req.Media.URL})
	} else {
		data, err := req.Media.Bytes(ctx)
		if err != nil {
			return nil, "", mediaError(err)
		}
		file = data
	}
	for _, f := range fields {
		_ = w.WriteField(f[0], f[1]) // a bytes.Buffer never fails a write
	}
	if file != nil {
		name, mimeType := partValue(req.Media.Name), partValue(req.Media.MIME)
		if name == "" {
			name = "audio"
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", `form-data; name="file"; filename="`+quoteEscaper.Replace(name)+`"`)
		hdr.Set("Content-Type", mimeType)
		pw, _ := w.CreatePart(hdr)
		_, _ = pw.Write(file)
	}
	if req.Language != "" {
		_ = w.WriteField("language_code", req.Language)
	}
	if req.Diarize {
		_ = w.WriteField("diarize", "true")
	}
	_ = w.Close()
	return buf.Bytes(), w.FormDataContentType(), nil
}

// transcript builds the canonical answer from a Scribe answer: the duration is the largest end of any entry, the
// words are the entries of type word, and with diarize each word carries its speaker and the segments are the
// runs of words and spacing with one speaker. A negative time is an error.
func transcript(ans sttAnswer, diarize bool) (*core.TranscribeResponse, error) {
	out := &core.TranscribeResponse{Text: ans.Text, Language: ans.LanguageCode}
	for _, w := range ans.Words {
		if w.Start < 0 || w.End < 0 {
			return nil, errors.New("the elevenlabs answer has a negative time")
		}
		out.Duration = max(out.Duration, w.End)
		if w.Type != "word" {
			continue
		}
		tw := core.TranscribeWord{Word: w.Text, Start: w.Start, End: w.End}
		if diarize {
			tw.Speaker = w.SpeakerID
		}
		out.Words = append(out.Words, tw)
	}
	if diarize {
		out.Segments = segments(ans.Words)
	}
	out.Usage = core.Usage{Units: out.Duration, UnitKind: core.UnitSecond}
	if diarize {
		out.Usage.Facts = map[string]string{core.FactDiarize: "true"}
	}
	return out, nil
}

// segments groups the consecutive word and spacing entries with one speaker into segments, numbered from 0: each
// with its run's first start, last end and joined text, trimmed. A run with no text is left out.
func segments(words []sttWord) []core.TranscribeSegment {
	var out []core.TranscribeSegment
	var text strings.Builder
	var cur *core.TranscribeSegment
	flush := func() {
		if cur != nil {
			if cur.Text = strings.TrimSpace(text.String()); cur.Text != "" {
				cur.ID = len(out)
				out = append(out, *cur)
			}
		}
		cur = nil
		text.Reset()
	}
	for _, w := range words {
		if w.Type != "word" && w.Type != "spacing" {
			continue
		}
		if cur != nil && cur.Speaker != w.SpeakerID {
			flush()
		}
		if cur == nil {
			cur = &core.TranscribeSegment{Start: w.Start, Speaker: w.SpeakerID}
		}
		cur.End = w.End
		text.WriteString(w.Text)
	}
	flush()
	return out
}

// httpsURL reports whether s is an https URL with a host: one ElevenLabs fetches itself.
func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != ""
}

// mediaError is the error of media bobr could not read. A VendorError comes back as it is: the media's own
// bad_request, or the call's end (canceled, timeout). Any other error is bad_request: the caller's input.
func mediaError(err error) error {
	var ve *core.VendorError
	if errors.As(err, &ve) {
		return ve
	}
	return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media could not be read: " + cleanMessage(err.Error(), 300)}
}

// quoteEscaper escapes a multipart file name the way mime/multipart does.
var quoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// partValue is s without control characters, so a name or a type cannot break the part's headers.
func partValue(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
