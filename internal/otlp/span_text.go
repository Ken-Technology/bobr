// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The text and media of spans that have no ledger row (observability task 44). A span's text is the values of
// its own text attributes (span_text_sources.go), its status message and its exception events. It is stored as a
// capture under the span's id, under a call's capture rules: never for a sensitive span, never with capture off.
// Its base64 data URIs become sealed trace_media items first. Text never reaches a column or a log line. Capture
// is decided for the whole trace (traceCapture): capture off for any span of it keeps no text of any.

// maxTextKey is the longest attribute name read as text, as JSON writes it without its quotes (a control
// character takes 6 bytes there). Longer names are not read, so the names of a side's at most 512 attributes
// (maxAttrs) always fit its maxTextSide, and a name never carries a data URI's base64.
const maxTextKey = 1 << 10

// keepSpanText stores the text of a span that has no ledger row as a capture under rec.ID, and its
// data URIs as media. It answers whether text was stored, and whether text was dropped because the
// span is sensitive.
func (in *Ingester) keepSpanText(ctx context.Context, snap *core.Snapshot, s *spanIn, rec *core.SpanRecord) (hasText, dropped bool) {
	t, found := spanText(s)
	switch {
	case !found:
		return false, false
	case rec.Sensitive:
		return false, true
	case s.captureOff || in.capturer == nil:
		return false, false // capture off for the span's trace (traceCapture), or no capture writer
	}
	in.keepMedia(ctx, snap, rec, &t)
	var input, output []byte
	if len(t.Input) > 0 {
		cutSide(t.Input, maxTextSide)
		input = marshal(t.Input)
	}
	if len(t.Output) > 0 {
		cutSide(t.Output, maxTextSide)
		output = marshal(t.Output)
	}
	// A capture the writer refuses leaves its media rows to expire.
	return in.capturer.Capture(ctx, core.CallRow{ID: rec.ID, CallID: rec.ID, Project: rec.Project, Operation: rec.Operation,
		TraceID: rec.TraceID}, input, output), false
}

// spanText builds a span's text in the stored shape: each side keyed by the attribute names found on it, the
// output also holding status_message and exceptions. found is false when it has none.
func spanText(s *spanIn) (t core.SpanText, found bool) {
	t.Input, t.Output = map[string]any{}, map[string]any{}
	add := func(name, v string) {
		if v == "" || len(name) > maxTextKey {
			return
		}
		side := textSide(name)
		if side == "" || len(marshal(name)) > maxTextKey+len(`""`) {
			return
		}
		switch side {
		case "input":
			t.Input[name] = textValue(v)
		case "output":
			t.Output[name] = textValue(v)
		}
	}
	// The span's own attributes only. Every span of a resource shares its attributes: text read there would be
	// parsed, cut, sealed and stored once per span, so one request of many spans would multiply it.
	for name, v := range s.own {
		add(name, v)
	}
	msg := s.raw.GetStatus().GetMessage()
	if msg == "" {
		msg = s.own["langfuse.observation.status_message"]
	}
	if msg != "" {
		t.Output["status_message"] = msg
	}
	var exceptions []core.SpanException
	for _, e := range s.raw.GetEvents() {
		if e.GetName() != "exception" {
			continue
		}
		a := Attrs{}
		addAttrs(a, e.GetAttributes())
		exceptions = append(exceptions, core.SpanException{Type: a["exception.type"], Message: a["exception.message"],
			Stacktrace: a["exception.stacktrace"], Time: unixNano(e.GetTimeUnixNano())})
	}
	if len(exceptions) > 0 {
		t.Output["exceptions"] = exceptions
	}
	return t, len(t.Input) > 0 || len(t.Output) > 0
}

// textValue parses v as JSON (numbers keep their digits) when it is valid JSON, else answers v as a string.
func textValue(v string) any {
	if !json.Valid([]byte(v)) {
		return v
	}
	d := json.NewDecoder(strings.NewReader(v))
	d.UseNumber()
	var x any
	if d.Decode(&x) != nil {
		return v
	}
	return x
}

// cutSide cuts the largest values of a side whose JSON is over limit bytes until the side, with "truncated":
// true added, fits, and reports whether it cut. A cut value becomes a string: the first bytes of the string, or
// of the value's JSON text, ending at a UTF-8 character boundary. A side that fits is not touched. Each value is
// marshaled once, and again only when it is cut, so the work grows with the side, not with its square.
func cutSide(side map[string]any, limit int) bool {
	keys := slices.Sorted(maps.Keys(side))
	sizes := make(map[string]int, len(keys))
	n := 1 // the side's JSON {"key":value,...}: each entry adds its key, a colon, its value and a comma or the "}"
	for _, k := range keys {
		sizes[k] = len(marshal(side[k]))
		n += len(marshal(k)) + 1 + sizes[k] + 1
	}
	if n <= limit || len(keys) == 0 {
		return false
	}
	over := n + len(`,"truncated":true`) - limit
	for over > 0 {
		key := keys[0] // the value with the longest JSON, the first by key on a tie
		for _, k := range keys[1:] {
			if sizes[k] > sizes[key] {
				key = k
			}
		}
		text, ok := side[key].(string)
		if !ok {
			text = string(marshal(side[key]))
		}
		if text == "" {
			break // every value is an empty string: nothing left to cut
		}
		keep := max(0, len(text)-over-64)
		for keep > 0 && !utf8.RuneStart(text[keep]) {
			keep--
		}
		side[key] = text[:keep]
		size := len(marshal(side[key]))
		over -= sizes[key] - size
		sizes[key] = size
		if over <= 0 { // one full check of what the sizes add up to
			side["truncated"] = true
			over = len(marshal(side)) - limit
			delete(side, "truncated")
		}
	}
	side["truncated"] = true
	return true
}

// keepMedia replaces the data URIs in every string of the shape, object keys included, storing the kept ones in
// trace_media: the first MediaMaxPerSpan URIs of the span (input before output, keys in order) that decode to at
// most MediaMaxBytes, one copy per project by SHA-256. Every other URI becomes MediaNotKept.
func (in *Ingester) keepMedia(ctx context.Context, snap *core.Snapshot, rec *core.SpanRecord, t *core.SpanText) {
	seen := 0
	fix := func(s string) string {
		uris := traces.FindDataURIs(s)
		if len(uris) == 0 {
			return s
		}
		var b strings.Builder
		last := 0
		for _, u := range uris {
			seen++
			b.WriteString(s[last:u.Start])
			b.WriteString(in.keepURI(ctx, snap, rec, u, seen))
			last = u.End
		}
		b.WriteString(s[last:])
		return b.String()
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return fix(x)
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				nk := fix(k)
				v := walk(x[k])
				delete(x, k)
				// Two keys can become one: two URIs dropped between the same text, or a key that already reads as
				// a replacement. The later one takes a number, so no value is lost.
				for i, base := 2, nk; nk != k; i++ {
					if _, taken := x[nk]; !taken {
						break
					}
					nk = base + " (" + strconv.Itoa(i) + ")"
				}
				x[nk] = v
			}
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case []core.SpanException:
			for i := range x {
				x[i].Type, x[i].Message, x[i].Stacktrace = fix(x[i].Type), fix(x[i].Message), fix(x[i].Stacktrace)
			}
		}
		return v // a json.Number, bool or nil is left alone
	}
	walk(t.Input)
	walk(t.Output)
}

// keepURI stores the n-th data URI of a span as a media item and answers its token, or MediaNotKept.
func (in *Ingester) keepURI(ctx context.Context, snap *core.Snapshot, rec *core.SpanRecord, u traces.DataURI, n int) string {
	padding := len(u.Base64) - len(strings.TrimRight(u.Base64, "="))
	if n > traces.MediaMaxPerSpan || in.media == nil || len(u.Base64)/4*3-padding > traces.MediaMaxBytes {
		return traces.MediaNotKept
	}
	data, err := base64.StdEncoding.DecodeString(u.Base64)
	if err != nil {
		return traces.MediaNotKept
	}
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	sealed, err := in.media.Seal(data, traces.MediaAAD(rec.Project, hexSum))
	id := ""
	if err == nil {
		// Not the request's context alone, as the spans' own write: an app that hangs up still gets its text kept.
		tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), in.o.InsertTimeout)
		id, _, err = in.st.PutMedia(tctx, core.TraceMedia{Project: rec.Project, TraceID: rec.TraceID, SpanID: rec.SpanID,
			ContentType: u.ContentType, Size: int64(len(data)), SHA256: hexSum, Source: core.MediaSourceDataURI,
			ExpiresAt: traces.MediaExpiry(snap.Settings.CaptureDays, in.clock.Now())}, sealed)
		cancel()
	}
	if err != nil {
		in.log.Warn("otel ingest: span media not kept", "project", rec.Project, "span_id", rec.SpanID, "err", err)
		return traces.MediaNotKept
	}
	return traces.MediaToken(u.ContentType, id)
}
