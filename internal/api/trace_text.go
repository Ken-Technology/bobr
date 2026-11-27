// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// A span's text and media (observability task 44). A model-call span's text is its row's capture; another span's
// is the capture under its own id, in the stored shape (core.SpanText); media items are sealed trace_media rows.

// spanDetail is the SpanDetail answer.
type spanDetail struct {
	Span       core.SpanRecord `json:"span"`
	TextFormat string          `json:"text_format"` // span, call or none
	Input      any             `json:"input"`
	Output     any             `json:"output"`
	Truncated  bool            `json:"truncated"`
	Media      []string        `json:"media"`
}

// getSpan answers one span with its text, unless it is sensitive.
func (a *API) getSpan(w http.ResponseWriter, r *http.Request) {
	traceID, spanID := r.PathValue("trace_id"), r.PathValue("span_id")
	if !traces.ValidTraceID(traceID) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
		return
	}
	if !traces.ValidSpanID(spanID) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "span_id must be 16 lowercase hex characters, not all zeros")
		return
	}
	project := principal(r).Project
	spans, err := a.p.Store.TraceSpans(r.Context(), project, traceID)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	i := slices.IndexFunc(spans, func(s core.SpanRecord) bool { return s.SpanID == spanID })
	if i < 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "span "+spanID+" of trace "+traceID+" is not stored")
		return
	}
	out := spanDetail{Span: spans[i], TextFormat: "none", Media: []string{}}
	if rd, ok := a.p.Capturer.(captureReader); ok && out.Span.HasText {
		id, format := out.Span.ID, "span"
		if out.Span.CallID != "" {
			id, format = out.Span.CallID, "call"
		}
		req, resp, truncated, err := rd.Read(r.Context(), project, id)
		switch {
		case errors.Is(err, core.ErrNotFound): // expired: no text
		case errors.Is(err, capture.ErrCannotOpen):
			a.p.Log.Warn("capture cannot be decrypted", "call_id", id)
			writeError(w, FormatAdmin, http.StatusInternalServerError, "internal", "the capture cannot be decrypted")
			return
		case err != nil:
			a.writeStoreError(w, FormatAdmin, err)
			return
		case format == "call":
			out.TextFormat, out.Input, out.Output, out.Truncated = format, string(req), string(resp), truncated
		default:
			var cutIn, cutOut bool
			out.Input, cutIn = spanSide(req)
			out.Output, cutOut = spanSide(resp)
			out.TextFormat, out.Truncated = format, truncated || cutIn || cutOut
		}
		for _, m := range append(traces.MediaIDs(string(req)), traces.MediaIDs(string(resp))...) {
			if !slices.Contains(out.Media, m) {
				out.Media = append(out.Media, m)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// spanSide is one side of a span's stored text: nil when empty, the object without its "truncated" key (cut
// reports it was there), or the text as a string when it is not a JSON object.
func spanSide(text []byte) (side any, cut bool) {
	if len(text) == 0 {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(text))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil || m == nil || d.More() {
		return string(text), false
	}
	if m["truncated"] == true {
		delete(m, "truncated")
		cut = true
	}
	return m, cut
}

// inlineMedia is the media types a browser may show in place: still images it decodes itself, audio and video.
// Any other type (text/html, image/svg+xml) is answered as an attachment, so it never runs in bobr's origin.
func inlineMedia(contentType string) bool {
	t, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	switch t = strings.TrimSpace(t); t {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return strings.HasPrefix(t, "audio/") || strings.HasPrefix(t, "video/")
}

// getMedia answers a media item's bytes.
func (a *API) getMedia(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	if a.p.TraceMedia == nil {
		a.notBuilt(w, r)
		return
	}
	id, project := r.PathValue("id"), principal(r).Project
	m, sealed, err := a.p.Store.GetMedia(r.Context(), project, id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "media "+id+" does not exist")
		return
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	case sealed == nil:
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "media "+id+" has no bytes yet")
		return
	}
	data, err := a.p.TraceMedia.Open(sealed, traces.MediaAAD(project, m.SHA256))
	if err != nil {
		a.p.Log.Warn("media cannot be decrypted", "media_id", id)
		writeError(w, FormatAdmin, http.StatusInternalServerError, "internal", "the media cannot be decrypted")
		return
	}
	h.Set("Content-Type", m.ContentType)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	if !inlineMedia(m.ContentType) {
		h.Set("Content-Disposition", "attachment")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
