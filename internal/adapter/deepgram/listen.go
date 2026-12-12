// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// listenPath is Deepgram's prerecorded transcription endpoint.
const listenPath = "/v1/listen"

// listenAnswer holds the fields of a /v1/listen answer the adapter reads. Deepgram adds fields often, so the
// decode is not strict.
type listenAnswer struct {
	Metadata struct {
		Duration float64 `json:"duration"`
	} `json:"metadata"`
	Results struct {
		Channels []struct {
			DetectedLanguage string `json:"detected_language"`
			Alternatives     []struct {
				Transcript string `json:"transcript"`
				Words      []struct {
					Word           string  `json:"word"`
					PunctuatedWord string  `json:"punctuated_word"`
					Start          float64 `json:"start"`
					End            float64 `json:"end"`
					Speaker        *int    `json:"speaker"`
				} `json:"words"`
			} `json:"alternatives"`
		} `json:"channels"`
		Utterances []struct {
			Start      float64 `json:"start"`
			End        float64 `json:"end"`
			Transcript string  `json:"transcript"`
			Speaker    *int    `json:"speaker"`
			Channel    *int    `json:"channel"`
		} `json:"utterances"`
	} `json:"results"`
}

// Transcribe posts to {base_url}/v1/listen. An http or https media URL goes to Deepgram as {"url": ...}, for
// Deepgram to fetch: bobr never fetches it, and refuses one that names localhost or an address its own media
// fetch refuses (see privateHost). Other media goes as its bytes, with its MIME type. The request's
// prompt and timestamp granularities are not sent: Deepgram's prerecorded API has no prompt, and word timings
// always come back. A privacy request claim's body fields go in the query (see withClaim). The request's
// detect_language goes as one detect_language pair per language, so Deepgram picks the audio's language among
// them. The meter does not read it: the units stay the audio's seconds.
//
// The meter reads multichannel and diarize (listenMetered), which Deepgram reads in any case, so the query must
// hold each as true or false (see metered): a vendor's static query in another form is unavailable, and a privacy
// claim's field privacy_unmet, before any call. The caller's request is a boolean, sent as true.
//
// A multichannel request sends multichannel=true and utterances=true; one whose vendor's static query sets
// multichannel to false is unavailable, before any call. The answer follows what Deepgram was sent, so a
// static multichannel=true answers the same way: one TranscribeChannel per channel Deepgram answered, in order,
// each with its words; Text is their texts joined with "\n", the top-level Words stay empty, and the segments are
// Deepgram's utterances in its order, each with its channel (and its speaker when the request also asked to
// diarize). It fails only when no channel holds a transcript.
//
// The usage is the seconds Deepgram reports, times the channels it answered when multichannel=true was sent:
// Deepgram bills each channel's audio. Every failure is a *core.VendorError; an answer with no transcript comes
// back as the response, which carries the usage, together with the error.
func (a *Adapter) Transcribe(ctx context.Context, t core.Target, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
	pairs := [][2]string{{"model", t.VendorModel}, {"smart_format", "true"}}
	if req.Language != "" {
		pairs = append(pairs, [2]string{"language", req.Language})
	}
	if req.Diarize || req.Multichannel {
		pairs = append(pairs, [2]string{"utterances", "true"})
	}
	if req.Diarize {
		pairs = append(pairs, [2]string{"diarize", "true"})
	}
	if req.Multichannel {
		pairs = append(pairs, [2]string{"multichannel", "true"})
	}
	q := query(t, pairs...)
	// Deepgram takes detect_language once per language. A vendor's static detect_language wins, as for any field,
	// and so does a static language: Deepgram's detection would override it, so the caller's list is not sent.
	_, staticDetect := t.VendorSpec.Query["detect_language"]
	_, staticLanguage := t.VendorSpec.Query["language"]
	if !staticDetect && !staticLanguage {
		for _, l := range req.DetectLanguage {
			q.Add("detect_language", l)
		}
	}
	q, err := withClaim(q, t)
	if err != nil {
		return nil, err
	}
	for _, k := range listenMetered {
		form := unmetered(k, q.Get(k))
		if !q.Has(k) || form == "" {
			continue
		}
		// bobr's own parameters are always true; the vendor's registry write refuses a static query in another form.
		if _, static := t.VendorSpec.Query[k]; static {
			return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
				Message: "bobr: vendor " + t.Vendor + "'s static query sets " + k + " in a form bobr does not meter; it must be " + form}
		}
		return nil, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
			Message: "bobr: the privacy claim's field " + k + " must be " + form + ", the form bobr meters: the call was not sent"}
	}
	multi := q.Get("multichannel") == "true" // what Deepgram is sent, which shapes and bills its answer
	if req.Multichannel && !multi {
		// Deepgram would mix the channels into one transcript; another vendor of the route may split them.
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: vendor " + t.Vendor + "'s static query turns multichannel off"}
	}

	var body []byte
	var contentType string
	if httpURL(req.Media.URL) {
		if privateHost(req.Media.URL) {
			return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media URL names localhost or a private address"}
		}
		body, _ = json.Marshal(struct {
			URL string `json:"url"`
		}{req.Media.URL})
		contentType = "application/json"
	} else {
		data, err := req.Media.Bytes(ctx)
		if err != nil {
			return nil, mediaError(err)
		}
		body, contentType = data, cmp.Or(req.Media.MIME, "application/octet-stream")
	}

	status, h, raw, err := a.send(ctx, t, listenPath, q, contentType, body, maxAnswer)
	if errors.Is(err, errOverCap) {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "the vendor's answer is larger than 32 MiB"}
	}
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classify(status, h, raw)
	}

	var answer listenAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "the vendor's answer is not a JSON transcription"}
	}
	if answer.Metadata.Duration < 0 {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "the vendor's answer holds a negative duration"}
	}
	out := &core.TranscribeResponse{
		Duration: answer.Metadata.Duration,
		Usage:    core.Usage{Units: answer.Metadata.Duration, UnitKind: core.UnitSecond},
	}
	// The fact follows what Deepgram was sent, which bills it: a static query may set diarize itself.
	if q.Get("diarize") == "true" {
		out.Usage.Facts = map[string]string{core.FactDiarize: "true"}
	}
	channels := answer.Results.Channels
	if multi && len(channels) > 1 {
		out.Usage.Units *= float64(len(channels)) // Deepgram bills each channel's audio
	}
	transcripts := 0 // the channels read that hold one: all of them when multi, else the first
	for i, ch := range channels {
		if (multi || i == 0) && len(ch.Alternatives) > 0 {
			transcripts++
		}
	}
	if transcripts == 0 {
		return out, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "the vendor's answer holds no transcript"}
	}
	out.Language = cmp.Or(channels[0].DetectedLanguage, req.Language)
	speaker := func(s *int) string {
		if !req.Diarize || s == nil {
			return ""
		}
		return strconv.Itoa(*s)
	}
	if multi {
		texts := make([]string, 0, len(channels))
		for i, ch := range channels {
			c := core.TranscribeChannel{Channel: i, Language: ch.DetectedLanguage}
			if len(ch.Alternatives) > 0 {
				c.Text = ch.Alternatives[0].Transcript
				for _, w := range ch.Alternatives[0].Words {
					c.Words = append(c.Words, core.TranscribeWord{
						Word: cmp.Or(w.PunctuatedWord, w.Word), Start: w.Start, End: w.End, Speaker: speaker(w.Speaker),
					})
				}
			}
			out.Channels = append(out.Channels, c)
			texts = append(texts, c.Text)
		}
		out.Text = strings.Join(texts, "\n")
		for i, u := range answer.Results.Utterances {
			out.Segments = append(out.Segments, core.TranscribeSegment{
				ID: i, Start: u.Start, End: u.End, Text: u.Transcript, Speaker: speaker(u.Speaker), Channel: u.Channel,
			})
		}
		return out, nil
	}
	alt := channels[0].Alternatives[0]
	out.Text = alt.Transcript // an empty transcript is valid: silence
	for _, w := range alt.Words {
		out.Words = append(out.Words, core.TranscribeWord{
			Word: cmp.Or(w.PunctuatedWord, w.Word), Start: w.Start, End: w.End, Speaker: speaker(w.Speaker),
		})
	}
	if req.Diarize {
		for i, u := range answer.Results.Utterances {
			out.Segments = append(out.Segments, core.TranscribeSegment{
				ID: i, Start: u.Start, End: u.End, Text: u.Transcript, Speaker: speaker(u.Speaker),
			})
		}
	}
	return out, nil
}

// listenMetered are the parameters both listen meters read, prerecorded and live: multichannel multiplies the
// seconds by the channels, and diarize sets the diarize fact. A vendor's static query must hold each in the form
// the meters read (checkSpec).
var listenMetered = []string{"diarize", "multichannel"}

// httpURL reports whether s is an absolute http or https URL with a host.
func httpURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

// privateHost reports whether URL s names localhost, or an IP address bobr's own media fetch refuses: loopback,
// private, link-local, 100.64.0.0/10 or a cloud metadata address. Deepgram fetches a URL itself, so a self-hosted
// Deepgram inside the operator's network would otherwise fetch such an address for any caller. A name that
// resolves to one is not caught: only the fetcher sees what a name resolves to.
func privateHost(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && !outbound.Allowed(ip, true)
}

// mediaError is the error of media that could not be read: bad_request, the caller's input, so final.
func mediaError(err error) *core.VendorError {
	msg := err.Error()
	var ve *core.VendorError
	if errors.As(err, &ve) {
		msg = ve.Message
	}
	return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media could not be read: " + strings.TrimPrefix(msg, "bobr: ")}
}
