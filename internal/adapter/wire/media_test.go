// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

func TestTranscribeURLNotFetched(t *testing.T) {
	srv, g := wireServer(t, answerJSON(200, `{"text":"hi","duration":3,"usage":{"units":3,"unit_kind":"second"}}`))
	req := &core.TranscribeRequest{
		Media: core.MediaInput{URL: "https://example.com/a.mp3", MIME: "audio/mpeg",
			Fetch: func(context.Context, string) ([]byte, string, error) {
				t.Error("bobr fetched a URL the wire vendor can fetch itself")
				return nil, "", nil
			}},
		Language: "en", Diarize: true, ResponseFormat: core.TranscribeVerbose, TimestampGranularities: []string{"word"},
	}
	resp, err := New(outbound.NewClient(false)).Transcribe(context.Background(), testTarget(srv.URL, "stt-v1"), req)
	if err != nil || resp.Text != "hi" || resp.Usage.Units != 3 {
		t.Fatalf("%+v %v", resp, err)
	}
	_, path, h, body := g.get()
	want := `{"model":"stt-v1","url":"https://example.com/a.mp3","mime":"audio/mpeg","language":"en","diarize":true,` +
		`"response_format":"verbose_json","timestamp_granularities":["word"]}`
	if path != "/transcribe" || string(body) != want || h.Get("X-Bobr-Wire") != "1" {
		t.Fatalf("request %s %s", path, body)
	}
	if len(req.Media.Data) != 0 {
		t.Fatal("the media was read")
	}
}

func TestTranscribeMultichannelUnavailable(t *testing.T) {
	srv, g := wireServer(t, answerJSON(200, `{"text":"hi","duration":3}`))
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/a.mp3"}, Multichannel: true}
	resp, err := New(outbound.NewClient(false)).Transcribe(context.Background(), testTarget(srv.URL, "stt-v1"), req)
	if ve := vendorErr(t, err); resp != nil || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != "bobr: wire cannot transcribe channels apart" {
		t.Fatalf("%+v %+v", resp, ve)
	}
	if method, _, _, _ := g.get(); method != "" {
		t.Fatal("the vendor got a request")
	}

	// An answer that holds channels is not the protocol's: bad_output, with the usage.
	for _, answer := range []string{
		`{"text":"hi","duration":3,"channels":[{"channel":0,"text":"hi"}]}`,
		`{"text":"hi","duration":3,"segments":[{"id":0,"start":0,"end":1,"text":"hi","channel":0}]}`,
	} {
		srv, _ = wireServer(t, answerJSON(200, answer))
		resp, err = New(outbound.NewClient(false)).Transcribe(context.Background(), testTarget(srv.URL, "stt-v1"),
			&core.TranscribeRequest{Media: req.Media})
		if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput || resp == nil || resp.Usage.Units != 3 {
			t.Fatalf("%s: %+v %+v", answer, resp, ve)
		}
	}
}

func TestTranscribeBytes(t *testing.T) {
	srv, g := wireServer(t, answerJSON(200, `{"text":"hello world","language":"en","duration":12.5,
		"segments":[{"id":0,"start":0,"end":12.5,"text":"hello world"}]}`))
	ad := New(outbound.NewClient(false))
	req := &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("abc"), MIME: "audio/wav", Name: "a.wav"}}
	resp, err := ad.Transcribe(context.Background(), testTarget(srv.URL, "stt-v1"), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, body := g.get(); string(body) != `{"model":"stt-v1","data":"YWJj","mime":"audio/wav","name":"a.wav"}` {
		t.Fatalf("body %s", body)
	}
	if resp.Text != "hello world" || len(resp.Segments) != 1 || resp.Usage.Units != 12.5 || resp.Usage.UnitKind != core.UnitSecond || resp.Usage.UnitsCounted {
		t.Fatalf("answer %+v", resp)
	}

	// Media that cannot be read: bad_request, and the vendor gets nothing.
	_, _, _, before := g.get()
	_, err = ad.Transcribe(context.Background(), testTarget(srv.URL, "stt-v1"), &core.TranscribeRequest{})
	if ve := vendorErr(t, err); ve.Kind != core.ErrBadRequest || ve.Message != "bobr: the media could not be read: bobr: the media has no url and no data" {
		t.Fatalf("no media: %+v", ve)
	}
	if _, _, _, after := g.get(); !bytes.Equal(after, before) {
		t.Fatal("the vendor got a request")
	}

	// A negative duration: bad_output, with the usage the vendor sent.
	srv, _ = wireServer(t, answerJSON(200, `{"text":"hi","duration":-12.5,"usage":{"input_tokens":4}}`))
	resp, err = ad.Transcribe(context.Background(), testTarget(srv.URL, "stt-v1"), req)
	if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput || resp == nil || resp.Usage.InputTokens != 4 || resp.Usage.Units != 0 {
		t.Fatalf("negative duration: %+v %+v", resp, ve)
	}

	// An unknown field: bad_output.
	srv, _ = wireServer(t, answerJSON(200, `{"text":"hi","duration":1,"confidence":0.9}`))
	_, err = ad.Transcribe(context.Background(), testTarget(srv.URL, "stt-v1"), req)
	if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput {
		t.Fatalf("unknown field: %+v", ve)
	}
}

// speechServer answers 200 with n bytes of audio and, when usage is set, the usage header.
func speechServer(t *testing.T, n int, contentType, usage string) (string, *got) {
	t.Helper()
	srv, g := wireServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header()["Content-Type"] = nil // no Content-Type, and none sniffed
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		if usage != "" {
			w.Header().Set(UsageHeader, usage)
		}
		w.WriteHeader(200)
		_, _ = w.Write(bytes.Repeat([]byte{0xff}, n))
	})
	return srv.URL, g
}

func TestSpeakUsageHeader(t *testing.T) {
	ad := New(outbound.NewClient(false))
	input := "Hello there, this is a test."
	req := &core.SpeakRequest{Input: input, Voice: "alloy", ResponseFormat: "opus", MaxBytes: 1 << 20}

	url, g := speechServer(t, 1024, "audio/mpeg", `{"units": 28, "unit_kind": "character"}`)
	resp, err := ad.Speak(context.Background(), testTarget(url, "tts-v1"), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Audio) != 1024 || resp.ContentType != "audio/mpeg" || resp.Usage.Units != 28 ||
		resp.Usage.UnitKind != core.UnitCharacter || resp.Usage.UnitsCounted || string(resp.Usage.Raw) != `{"units": 28, "unit_kind": "character"}` {
		t.Fatalf("with the header: %+v", resp.Usage)
	}
	_, path, h, body := g.get()
	if path != "/speak" || h.Get("X-Bobr-Wire") != "1" ||
		string(body) != `{"model":"tts-v1","input":"Hello there, this is a test.","voice":"alloy","response_format":"opus"}` {
		t.Fatalf("request %s %s", path, body)
	}

	// No header: bobr counts the input's characters (runes), and says it counted them.
	url, _ = speechServer(t, 10, "", "")
	resp, err = ad.Speak(context.Background(), testTarget(url, "tts-v1"), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.Units != 28 || resp.Usage.UnitKind != core.UnitCharacter || !resp.Usage.UnitsCounted || resp.ContentType != "audio/opus" {
		t.Fatalf("no header: %+v %q", resp.Usage, resp.ContentType)
	}
	url, _ = speechServer(t, 10, "", "")
	resp, err = ad.Speak(context.Background(), testTarget(url, "tts-v1"), &core.SpeakRequest{Input: "héllo wörld", MaxBytes: 100})
	if err != nil || resp.Usage.Units != 11 {
		t.Fatalf("runes: %+v %v", resp, err)
	}

	// A usage header that bills nothing: bobr counts the characters too. One with only tokens, or with the
	// vendor's own cost (0 included), is the vendor's.
	for header, want := range map[string]core.Usage{
		`{}`:                                     {Units: 28, UnitKind: core.UnitCharacter, UnitsCounted: true},
		`{"unit_kind": "character", "units": 0}`: {Units: 28, UnitKind: core.UnitCharacter, UnitsCounted: true},
		`{"input_tokens": 7}`:                    {InputTokens: 7},
		`{"vendor_cost_usd": 0}`:                 {VendorCostUSD: new(float64)},
	} {
		url, _ = speechServer(t, 10, "audio/mpeg", header)
		resp, err = ad.Speak(context.Background(), testTarget(url, "tts-v1"), req)
		if err != nil {
			t.Fatal(err)
		}
		got := resp.Usage
		got.Raw = nil
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("header %s: %+v, want %+v", header, got, want)
		}
	}

	// A usage header that is not the protocol's: bad_output.
	for _, bad := range []string{`{"units": -1}`, `{"units": 2, "tokens": 3}`, `not json`} {
		url, _ = speechServer(t, 10, "audio/mpeg", bad)
		_, err = ad.Speak(context.Background(), testTarget(url, "tts-v1"), req)
		if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput {
			t.Fatalf("header %s: %+v", bad, ve)
		}
	}
}

// voice_settings is not part of the wire protocol yet: unavailable, before any call.
func TestSpeakVoiceSettingsUnavailable(t *testing.T) {
	url, g := speechServer(t, 10, "audio/mpeg", "")
	s := 0.5
	req := &core.SpeakRequest{Input: "Hi", MaxBytes: 64, VoiceSettings: &core.VoiceSettings{Stability: &s}}
	_, err := New(outbound.NewClient(false)).Speak(context.Background(), testTarget(url, "tts-v1"), req)
	if ve := vendorErr(t, err); ve.Kind != core.ErrUnavailable || !ve.NotSent || !strings.Contains(ve.Message, "takes no voice_settings") {
		t.Fatalf("voice_settings: %+v", ve)
	}
	if method, _, _, _ := g.get(); method != "" {
		t.Fatalf("the vendor got a %s request", method)
	}
}

func TestSpeakOverCap(t *testing.T) {
	ad := New(outbound.NewClient(false))
	req := &core.SpeakRequest{Input: "Hello there, this is a test.", MaxBytes: 64}

	url, _ := speechServer(t, 64, "audio/mpeg", "")
	if resp, err := ad.Speak(context.Background(), testTarget(url, "tts-v1"), req); err != nil || len(resp.Audio) != 64 {
		t.Fatalf("at the cap: %v", err)
	}
	url, _ = speechServer(t, 65, "audio/mpeg", "")
	resp, err := ad.Speak(context.Background(), testTarget(url, "tts-v1"), req)
	if ve := vendorErr(t, err); ve.Kind != core.ErrBadRequest || ve.Message != "bobr: the audio is larger than 64 bytes" {
		t.Fatalf("over the cap: %+v", ve)
	}
	if resp == nil || resp.Usage.Units != 28 || len(resp.Audio) != 0 {
		t.Fatalf("over the cap, the usage is lost: %+v", resp)
	}
}

func TestOCRAndImage(t *testing.T) {
	ad := New(outbound.NewClient(false))
	ctx := context.Background()
	ocrReq := &core.OCRRequest{Document: core.OCRDocument{Type: core.OCRDocumentURL, DocumentURL: "https://example.com/invoice.pdf", Name: "invoice.pdf"}, Pages: []int{0, 1}}

	srv, g := wireServer(t, answerJSON(200, `{"model":"ocr-v1-2026","pages":[{"index":0,"markdown":"# Invoice"},{"index":1,"markdown":"Total: 10"}]}`))
	resp, err := ad.OCR(ctx, testTarget(srv.URL, "ocr-v1"), ocrReq)
	if err != nil || len(resp.Pages) != 2 || resp.Model != "ocr-v1-2026" || resp.Usage.Units != 2 || resp.Usage.UnitKind != core.UnitPage {
		t.Fatalf("ocr: %+v %v", resp, err)
	}
	_, path, _, body := g.get()
	if path != "/ocr" {
		t.Fatalf("path %s", path)
	}
	golden(t, "ocr_request.json", body)

	srv, _ = wireServer(t, answerJSON(200, `{"pages":[],"usage":{"units":1,"unit_kind":"page"}}`))
	resp, err = ad.OCR(ctx, testTarget(srv.URL, "ocr-v1"), ocrReq)
	if ve := vendorErr(t, err); ve.Kind != core.ErrEmptyOutput || resp == nil || resp.Usage.Units != 1 {
		t.Fatalf("no pages: %+v %+v", resp, ve)
	}

	imgReq := &core.ImageRequest{Prompt: "A red bicycle against a white wall", N: 2, Size: "1024x1024", Quality: "high", ResponseFormat: "b64_json"}
	srv, g = wireServer(t, answerJSON(200, `{"created":1767225600,"images":[{"b64_json":"aGk="},{"url":"https://example.com/b.png"}]}`))
	img, err := ad.Image(ctx, testTarget(srv.URL, "image-v1"), imgReq)
	if err != nil || len(img.Images) != 2 || img.Created != 1767225600 || img.Usage.Units != 2 || img.Usage.UnitKind != core.UnitImage ||
		!reflect.DeepEqual(img.Usage.Facts, map[string]string{"size": "1024x1024", "quality": "high"}) {
		t.Fatalf("image: %+v %v", img, err)
	}
	_, path, _, body = g.get()
	if path != "/image" {
		t.Fatalf("path %s", path)
	}
	golden(t, "image_request.json", body)

	// The vendor's own units win over the count.
	srv, _ = wireServer(t, answerJSON(200, `{"images":[{"b64_json":"aGk="}],"usage":{"output_tokens":4160,"image_output_tokens":4160}}`))
	img, err = ad.Image(ctx, testTarget(srv.URL, "image-v1"), imgReq)
	if err != nil || img.Usage.OutputTokens != 4160 || img.Usage.Units != 1 {
		t.Fatalf("image tokens: %+v %v", img, err)
	}
	srv, _ = wireServer(t, answerJSON(200, `{"images":[{"b64_json":"aGk="}],"usage":{"units":3,"unit_kind":"vendor_unit"}}`))
	img, err = ad.Image(ctx, testTarget(srv.URL, "image-v1"), imgReq)
	if err != nil || img.Usage.Units != 3 || img.Usage.UnitKind != core.UnitVendorUnit {
		t.Fatalf("image units: %+v %v", img, err)
	}
	// The vendor's own facts win over the request's.
	srv, _ = wireServer(t, answerJSON(200, `{"images":[{"b64_json":"aGk="}],"usage":{"facts":{"size":"512x512"}}}`))
	img, err = ad.Image(ctx, testTarget(srv.URL, "image-v1"), imgReq)
	if err != nil || !reflect.DeepEqual(img.Usage.Facts, map[string]string{"size": "512x512"}) {
		t.Fatalf("vendor facts: %+v %v", img, err)
	}
	srv, _ = wireServer(t, answerJSON(200, `{"images":[]}`))
	if _, err = ad.Image(ctx, testTarget(srv.URL, "image-v1"), imgReq); vendorErr(t, err).Kind != core.ErrEmptyOutput {
		t.Fatalf("no images: %v", err)
	}
}

// An edit (reference images or a mask) is not part of the wire protocol: it answers unavailable before any call,
// so the route tries its next vendor and no reference image is dropped.
func TestImageEditUnavailable(t *testing.T) {
	ad := New(outbound.NewClient(false))
	ref := core.MediaInput{URL: "data:image/png;base64,aGk="}
	for name, req := range map[string]*core.ImageRequest{
		"images": {Prompt: "a mug", Images: []core.MediaInput{ref}},
		"mask":   {Prompt: "a mug", Mask: &ref},
	} {
		srv, g := wireServer(t, answerJSON(200, `{"images":[{"b64_json":"aGk="}]}`))
		_, err := ad.Image(context.Background(), testTarget(srv.URL, "image-v1"), req)
		if ve := vendorErr(t, err); ve.Kind != core.ErrUnavailable || !ve.NotSent {
			t.Fatalf("%s: %+v", name, ve)
		}
		if method, _, _, _ := g.get(); method != "" {
			t.Fatalf("%s: the wire vendor got a request", name)
		}
	}
}

func TestUsageIsUntrusted(t *testing.T) {
	facts := map[string]string{}
	for i := range 9 {
		facts[fmt.Sprintf("k%d", i)] = "v"
	}
	nine, _ := json.Marshal(facts)
	for _, raw := range []string{
		`{"input_tokens": -1}`,
		`{"units": -0.5}`,
		`{"vendor_cost_usd": -1}`,
		`{"facts": ` + string(nine) + `}`,
		`{"facts": {"size": "` + strings.Repeat("x", 65) + `"}}`,
		`{"unit_kind": "` + strings.Repeat("x", 65) + `"}`,
		`{"unit_kind": "char\nacter"}`,
		`{"units": 2, "unit_kind": "pages"}`,
		`{"vendor_cost_usd": 1e9}`,
		`{"input_tokens": 1, "cost": 2}`,
		`[1]`,
	} {
		_, err := readUsage(json.RawMessage(raw))
		if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput || !strings.HasPrefix(ve.Message, "the vendor's usage ") {
			t.Fatalf("%s: %+v", raw, ve)
		}
	}

	u, err := readUsage(json.RawMessage(`{"units": 3, "unit_kind": "page", "units_counted": true, "facts": {"size": "a4"}}`))
	if err != nil || u.UnitsCounted || u.Units != 3 || u.Facts["size"] != "a4" || u.Raw == nil {
		t.Fatalf("counted: %+v %v", u, err)
	}
	// Every unit kind a price can name is taken, and a cost just under the ledger's bound.
	for _, kind := range []string{"", "second", "character", "image", "page", "request", "item", "vendor_unit"} {
		if _, err := readUsage(json.RawMessage(`{"units": 1, "unit_kind": "` + kind + `", "vendor_cost_usd": 999999999.5}`)); err != nil {
			t.Fatalf("unit_kind %q: %v", kind, err)
		}
	}
	if u, err = readUsage(nil); err != nil || !reflect0(u) {
		t.Fatalf("absent: %+v %v", u, err)
	}
	if u, err = readUsage(json.RawMessage(`null`)); err != nil || !reflect0(u) {
		t.Fatalf("null: %+v %v", u, err)
	}
	// Raw is kept up to 4 KiB, and never with \u0000.
	big := `{"input_tokens": 1, "raw": "` + strings.Repeat("x", 4<<10) + `"}`
	if u, err = readUsage(json.RawMessage(big)); err != nil || u.Raw != nil || u.InputTokens != 1 {
		t.Fatalf("big: %v %v", len(u.Raw), err)
	}
	if u, err = readUsage(json.RawMessage(`{"input_tokens": 1, "raw": "a\u0000b"}`)); err != nil || u.Raw != nil {
		t.Fatalf("NUL: %s %v", u.Raw, err)
	}

	// Through a chat answer: a vendor's units_counted is cleared, a negative count refused.
	srv, _ := wireServer(t, answerJSON(200, `{"content":[{"type":"text","text":"hi"}],"usage":{"units":2,"unit_kind":"request","units_counted":true}}`))
	ad := New(outbound.NewClient(false))
	resp, err := ad.Chat(context.Background(), testTarget(srv.URL, "m"), chatRequest())
	if err != nil || resp.Usage.UnitsCounted || resp.Usage.Units != 2 {
		t.Fatalf("chat: %+v %v", resp, err)
	}
	srv, _ = wireServer(t, answerJSON(200, `{"content":[{"type":"text","text":"hi"}],"usage":{"output_tokens":-3}}`))
	_, err = ad.Chat(context.Background(), testTarget(srv.URL, "m"), chatRequest())
	if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput {
		t.Fatalf("chat negative: %+v", ve)
	}
}

// reflect0 reports whether u is the zero usage.
func reflect0(u core.Usage) bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.Units == 0 && u.UnitKind == "" && u.Raw == nil && u.Facts == nil
}

func TestEveryTypeRegistered(t *testing.T) {
	got := core.ServedTypes(core.VendorSpec{Adapter: "wire"})
	want := []core.OperationType{core.TypeChat, core.TypeEmbedding, core.TypeRerank, core.TypeTranscription,
		core.TypeSpeech, core.TypeOCR, core.TypeImage, core.TypeEvaluation}
	if len(got) != len(want) {
		t.Fatalf("wire serves %v, want %v", got, want)
	}
	for _, ty := range want {
		if !slices.Contains(got, ty) {
			t.Fatalf("wire serves %v, not %s", got, ty)
		}
		if Paths[ty] == "" {
			t.Fatalf("no path for %s", ty)
		}
	}
	if len(Paths) != len(want) {
		t.Fatalf("Paths %v", Paths)
	}
}

// aspect_ratio, resolution and frames are not part of the wire protocol: a call that sets one answers unavailable
// before any call, so the route tries its next vendor and nothing is dropped.
func TestImageShapeFieldsUnavailable(t *testing.T) {
	ad := New(outbound.NewClient(false))
	for name, req := range map[string]*core.ImageRequest{
		"aspect_ratio":      {Prompt: "p", AspectRatio: "3:2"},
		"resolution":        {Prompt: "p", Resolution: "1k"},
		"frame_count":       {Prompt: "p", OutputFormat: "gif", FrameCount: 9},
		"frame_duration_ms": {Prompt: "p", OutputFormat: "gif", FrameDurationMs: 200},
	} {
		srv, g := wireServer(t, answerJSON(200, `{"images":[{"b64_json":"aGk="}]}`))
		_, err := ad.Image(context.Background(), testTarget(srv.URL, "image-v1"), req)
		if ve := vendorErr(t, err); ve.Kind != core.ErrUnavailable || !ve.NotSent ||
			ve.Message != "bobr: a wire vendor takes no aspect_ratio, resolution or frames" {
			t.Fatalf("%s: %+v", name, ve)
		}
		if method, _, _, _ := g.get(); method != "" {
			t.Fatalf("%s: the wire vendor got a request", name)
		}
	}
}

// output_compression, moderation, style and user are not part of the wire protocol: the body leaves them out and
// the call is served without them, as it was before bobr read them, never refused.
func TestImageOptionalFieldsLeftOut(t *testing.T) {
	ad := New(outbound.NewClient(false))
	req := &core.ImageRequest{Prompt: "p", OutputFormat: "jpeg", OutputCompression: new(90), Moderation: "low", Style: "vivid", User: "u"}
	srv, g := wireServer(t, answerJSON(200, `{"images":[{"b64_json":"aGk="}]}`))
	if _, err := ad.Image(context.Background(), testTarget(srv.URL, "image-v1"), req); err != nil {
		t.Fatal(err)
	}
	if _, _, _, body := g.get(); string(body) != `{"model":"image-v1","prompt":"p","output_format":"jpeg"}` {
		t.Fatalf("body %s", body)
	}
	if req.OutputCompression == nil || req.User != "u" {
		t.Fatalf("the caller's request changed: %+v", req)
	}
}
