// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The first bytes of a PNG, a JPEG, a WebP and a GIF, base64: what http.DetectContentType names each type by. The PNG's
// 16 bytes end its base64 with padding.
var (
	chatPNG  = base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	chatJPEG = base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"))
	chatWebP = base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "))
	chatGIF  = base64.StdEncoding.EncodeToString([]byte("GIF89a\x01\x00\x01\x00"))
)

// chatImageOK is a chat answer with one image, as a host that serves image models through Chat Completions gives it.
var chatImageOK = []byte(`{"id":"gen-1","object":"chat.completion","created":1,"model":"google/gemini-image-x",
	"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"",
	"images":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + chatPNG + `"}}]}}],
	"usage":{"prompt_tokens":10,"completion_tokens":1290,"total_tokens":1300,"completion_tokens_details":{"image_tokens":1290},"cost":0.039}}`)

// chatImageTarget is an imageTarget whose dialect, d with image_api chat, serves images through Chat Completions.
func chatImageTarget(srv *httptest.Server, vendorModel string, d core.Dialect) core.Target {
	tg := imageTarget(srv, vendorModel)
	d.ImageAPI = core.DialectChat
	tg.Dialect = d
	return tg
}

// The chat request: the prompt and each reference image as one user message, modalities image and text, and the
// aspect ratio and resolution where image_options puts them, merged with a privacy claim's own providerOptions.
func TestImageChatRequest(t *testing.T) {
	for _, c := range []struct {
		name    string
		dialect core.Dialect
		extra   map[string]json.RawMessage
		model   string
		req     core.ImageRequest
		want    string
	}{
		{"an edit with provider_options and a claim", core.Dialect{ImageOptions: core.DialectProviderOptions},
			map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"gateway": {"disallowPromptTraining": true}}`)},
			"google/gemini-image-x",
			core.ImageRequest{Prompt: "p", AspectRatio: "3:2", Images: []core.MediaInput{{URL: "data:image/png;base64,aGk="}}},
			`{"messages":[{"content":[{"text":"p","type":"text"},{"image_url":{"url":"data:image/png;base64,aGk="},"type":"image_url"}],"role":"user"}],` +
				`"modalities":["image","text"],"model":"google/gemini-image-x","providerOptions":{"gateway":{"disallowPromptTraining":true},` +
				`"google":{"imageConfig":{"aspectRatio":"3:2"}}}}`},
		{"a generation with top_level and cost_field openrouter", core.Dialect{ImageOptions: core.DialectTopLevel, CostField: core.DialectOpenRouter},
			nil, "google/gemini-image-x",
			core.ImageRequest{Prompt: "p", AspectRatio: "3:2", Resolution: "1K"},
			`{"image_config":{"aspect_ratio":"3:2","image_size":"1K"},"messages":[{"content":[{"text":"p","type":"text"}],"role":"user"}],` +
				`"modalities":["image","text"],"model":"google/gemini-image-x","usage":{"include":true}}`},
		{"the default image_options is top_level", core.Dialect{}, nil, "m",
			core.ImageRequest{Prompt: "p", Resolution: "2K"},
			`{"image_config":{"image_size":"2K"},"messages":[{"content":[{"text":"p","type":"text"}],"role":"user"}],` +
				`"modalities":["image","text"],"model":"m"}`},
		{"provider_options with a resolution", core.Dialect{ImageOptions: core.DialectProviderOptions}, nil, "google/gemini-image-x",
			core.ImageRequest{Prompt: "p", Resolution: "1K"},
			`{"messages":[{"content":[{"text":"p","type":"text"}],"role":"user"}],"modalities":["image","text"],` +
				`"model":"google/gemini-image-x","providerOptions":{"google":{"imageConfig":{"imageSize":"1K"}}}}`},
		{"no aspect ratio or resolution sends no image config", core.Dialect{ImageOptions: core.DialectProviderOptions}, nil, "gemini-x",
			core.ImageRequest{Prompt: "p", N: 1, ResponseFormat: "b64_json"},
			`{"messages":[{"content":[{"text":"p","type":"text"}],"role":"user"}],"modalities":["image","text"],"model":"gemini-x"}`},
		{"reference images in order", core.Dialect{}, nil, "m",
			core.ImageRequest{Prompt: "p", Images: []core.MediaInput{{URL: "https://img.example.com/a.png"}, {URL: "data:image/png;base64,aGk="}}},
			`{"messages":[{"content":[{"text":"p","type":"text"},{"image_url":{"url":"https://img.example.com/a.png"},"type":"image_url"},` +
				`{"image_url":{"url":"data:image/png;base64,aGk="},"type":"image_url"}],"role":"user"}],"modalities":["image","text"],"model":"m"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, got := imageServer(t, 200, nil, chatImageOK)
			tg := chatImageTarget(srv, c.model, c.dialect)
			tg.ExtraBody = c.extra
			out, err := New(srv.Client()).Image(context.Background(), tg, &c.req)
			if err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.Method != http.MethodPost || r.Path != "/v1/chat/completions" {
				t.Errorf("%s %s, want POST /v1/chat/completions", r.Method, r.Path)
			}
			if r.Header.Get("Authorization") != "Bearer k" || r.Header.Get("Content-Type") != "application/json" ||
				r.Header.Get("Accept") != "application/json" {
				t.Errorf("headers %v", r.Header)
			}
			if string(r.Body) != c.want {
				t.Errorf("body\n got %s\nwant %s", r.Body, c.want)
			}
			if len(out.Images) != 1 || out.Images[0].B64JSON != chatPNG || out.Usage.Units != 1 || out.Usage.UnitKind != core.UnitImage {
				t.Errorf("answer %+v", out)
			}
		})
	}
}

// The answer: every image of every choice, in order; a base64 data URI labeled image/* whose bytes are a PNG, JPEG,
// WebP or GIF as b64_json with the type its bytes show, an http or https URL as url, anything else skipped. The usage
// is chat's, with the image tokens, one unit per image and the host's cost when the dialect reads one.
func TestImageChatAnswer(t *testing.T) {
	answer := func(choices string) []byte {
		return []byte(`{"id":"gen-1","object":"chat.completion","choices":` + choices + `}`)
	}
	image := func(url string) string { return `{"type":"image_url","image_url":{"url":"` + url + `"}}` }
	choice := func(images ...string) string {
		return `{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"here","images":[` + strings.Join(images, ",") + `]}}`
	}
	png := "data:image/png;base64," + chatPNG
	for _, c := range []struct {
		name string
		body []byte
		want []core.ImageData
	}{
		{"one data URI", chatImageOK, []core.ImageData{{B64JSON: chatPNG, MIME: "image/png"}}},
		{"two images over two choices", answer(`[` + choice(image(png)) + `,` + choice(image("data:image/webp;base64,"+chatWebP)) + `]`),
			[]core.ImageData{{B64JSON: chatPNG, MIME: "image/png"}, {B64JSON: chatWebP, MIME: "image/webp"}}},
		{"two images in one choice", answer(`[` + choice(image(png), image("https://img.example.com/b.png")) + `]`),
			[]core.ImageData{{B64JSON: chatPNG, MIME: "image/png"}, {URL: "https://img.example.com/b.png"}}},
		{"each image type, in any case", answer(`[` + choice(image("data:image/jpeg;base64,"+chatJPEG), image("DATA:IMAGE/GIF;BASE64,"+chatGIF),
			image("data:Image/WebP;base64,"+chatWebP)) + `]`),
			[]core.ImageData{{B64JSON: chatJPEG, MIME: "image/jpeg"}, {B64JSON: chatGIF, MIME: "image/gif"}, {B64JSON: chatWebP, MIME: "image/webp"}}},
		{"the type is the bytes', whatever image type the label names", answer(`[` + choice(image("data:image/jpg;base64,"+chatJPEG),
			image("data:image/png;base64,"+chatGIF), image("data:image/x-anything;charset=x;base64,"+chatWebP)) + `]`),
			[]core.ImageData{{B64JSON: chatJPEG, MIME: "image/jpeg"}, {B64JSON: chatGIF, MIME: "image/gif"}, {B64JSON: chatWebP, MIME: "image/webp"}}},
		{"unpadded base64 comes back padded", answer(`[` + choice(image("data:image/png;base64,"+strings.TrimRight(chatPNG, "="))) + `]`),
			[]core.ImageData{{B64JSON: chatPNG, MIME: "image/png"}}},
		{"an https URL", answer(`[` + choice(image("https://img.example.com/a.png?sig=1")) + `]`),
			[]core.ImageData{{URL: "https://img.example.com/a.png?sig=1"}}},
		{"an http URL", answer(`[` + choice(image("http://img.example.com/a.png")) + `]`),
			[]core.ImageData{{URL: "http://img.example.com/a.png"}}},
		{"entries that are no image are skipped",
			answer(`[` + choice(image("ftp://x"), image("data:image/png,"+chatPNG), image(""), image("data:image/png;base64"), `{"type":"image_url"}`,
				image("javascript:x"), image("data:text/html;base64,PHNjcmlwdD4="), image("data:image/svg+xml;base64,PHN2Zz4="),
				image("data:text/plain;base64,"+chatPNG), image("data:application/octet-stream;base64,"+chatPNG), image("data:;base64,"+chatPNG),
				image("data:image/png;base64,aGk="), image("data:image/png;base64,"), image("data:image/png;base64,!!!!"),
				image(png)) + `]`),
			[]core.ImageData{{B64JSON: chatPNG, MIME: "image/png"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := imageServer(t, 200, nil, c.body)
			out, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "m", core.Dialect{}), &core.ImageRequest{Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(out.Images, c.want) || out.Usage.Units != float64(len(c.want)) || out.Usage.UnitKind != core.UnitImage {
				t.Errorf("images %+v, units %v; want %+v", out.Images, out.Usage.Units, c.want)
			}
		})
	}

	t.Run("usage", func(t *testing.T) {
		for _, d := range []core.Dialect{{CostField: core.DialectOpenRouter}, {}} {
			srv, _ := imageServer(t, 200, nil, chatImageOK)
			out, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "m", d), &core.ImageRequest{Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			u := out.Usage
			if u.InputTokens != 10 || u.OutputTokens != 1290 || u.ImageOutputTokens != 1290 || u.Units != 1 || u.UnitKind != core.UnitImage ||
				u.Facts != nil || u.Raw == nil {
				t.Errorf("%+v: usage %+v", d, u)
			}
			if d.CostField == core.DialectOpenRouter && (u.VendorCostUSD == nil || *u.VendorCostUSD != 0.039) {
				t.Errorf("cost_field openrouter: VendorCostUSD %v, want 0.039", u.VendorCostUSD)
			}
			if d.CostField == "" && u.VendorCostUSD != nil {
				t.Errorf("no cost_field: VendorCostUSD %v, want nil", *u.VendorCostUSD)
			}
		}
	})

	t.Run("image tokens are at most the output tokens", func(t *testing.T) {
		for details, want := range map[string]int64{
			`{"image_tokens":5000}`: 1290, `{"image_tokens":-4}`: 0, `{"image_tokens":"x"}`: 0, `{}`: 0, `null`: 0,
			`{"image_tokens":1000,"reasoning_tokens":290}`: 1000,
		} {
			body := []byte(`{"choices":[` + choice(image("data:image/png;base64,"+chatPNG)) + `],` +
				`"usage":{"prompt_tokens":10,"completion_tokens":1290,"completion_tokens_details":` + details + `}}`)
			srv, _ := imageServer(t, 200, nil, body)
			out, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "m", core.Dialect{}), &core.ImageRequest{Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			if out.Usage.ImageOutputTokens != want || out.Usage.ImageOutputTokens > out.Usage.OutputTokens {
				t.Errorf("%s: ImageOutputTokens %d of %d, want %d", details, out.Usage.ImageOutputTokens, out.Usage.OutputTokens, want)
			}
		}
	})
}

// An answer with no image is an error that carries the response, whose usage the vendor billed: refused when a
// choice was filtered, else empty_output. An answer that is not a chat completion is bad_output, and an error
// answer is classified as chat's.
func TestImageChatRefusals(t *testing.T) {
	usage := `"usage":{"prompt_tokens":10,"completion_tokens":3}`
	for _, c := range []struct {
		name   string
		status int
		body   string
		kind   core.ErrorKind
		billed bool
	}{
		{"content_filter and no image", 200, `{"choices":[{"finish_reason":"content_filter","message":{"role":"assistant","content":null}}],` + usage + `}`,
			core.ErrRefused, true},
		{"content_filter on any choice", 200, `{"choices":[{"finish_reason":"stop","message":{"content":"no"}},` +
			`{"finish_reason":"content_filter","message":{"images":[{"image_url":{"url":"ftp://x"}}]}}],` + usage + `}`, core.ErrRefused, true},
		{"stop and no image", 200, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"I cannot draw that."}}],` + usage + `}`,
			core.ErrEmptyOutput, true},
		{"no choices", 200, `{"choices":[],` + usage + `}`, core.ErrEmptyOutput, true},
		{"only a data URI that is no image", 200, `{"choices":[{"finish_reason":"stop","message":{"images":[` +
			`{"type":"image_url","image_url":{"url":"data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg=="}}]}}],` + usage + `}`,
			core.ErrEmptyOutput, true},
		{"an images answer", 200, `{"data":[]}`, core.ErrBadOutput, false},
		{"choices null", 200, `{"choices":null}`, core.ErrBadOutput, false},
		{"not JSON", 200, `not json`, core.ErrBadOutput, false},
		{"choices of the wrong type", 200, `{"choices":{"x":1}}`, core.ErrBadOutput, false},
		{"400", 400, `{"error":{"message":"bad prompt","type":"invalid_request_error","code":null}}`, core.ErrBadRequest, false},
		{"429", 429, `{"error":{"message":"slow down","type":"rate_limit"}}`, core.ErrRateLimit, false},
		{"404", 404, `{"error":{"message":"no such model"}}`, core.ErrUnavailable, false},
		{"403 moderation", 403, `{"error":{"code":403,"message":"Input flagged","metadata":{"reasons":["violence"],"flagged_input":"a...b"}}}`,
			core.ErrRefused, false},
		{"403 not moderation", 403, `{"error":{"code":403,"message":"Key limit exceeded"}}`, core.ErrAuth, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := imageServer(t, c.status, nil, []byte(c.body))
			out, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "m", core.Dialect{}), &core.ImageRequest{Prompt: "p"})
			ve, ok := errors.AsType[*core.VendorError](err)
			if !ok || ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.NotSent {
				t.Fatalf("error %v, want %s with status %d", err, c.kind, c.status)
			}
			if !c.billed {
				if out != nil {
					t.Fatalf("response %+v, want none", out)
				}
				return
			}
			if out == nil || len(out.Images) != 0 || out.Usage.InputTokens != 10 || out.Usage.OutputTokens != 3 ||
				out.Usage.Units != 0 || out.Usage.UnitKind != core.UnitImage {
				t.Fatalf("response %+v, want the usage kept", out)
			}
		})
	}

	t.Run("too large", func(t *testing.T) {
		old := imageMaxAnswer
		imageMaxAnswer = 64
		t.Cleanup(func() { imageMaxAnswer = old })
		srv, _ := imageServer(t, 200, nil, chatImageOK)
		out, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "m", core.Dialect{}), &core.ImageRequest{Prompt: "p"})
		ve, ok := errors.AsType[*core.VendorError](err)
		if out != nil || !ok || ve.Kind != core.ErrBadOutput || ve.Message != "the vendor's answer is larger than 100 MiB" {
			t.Fatalf("got %+v, %v; want bad_output", out, err)
		}
	})

	t.Run("no answer", func(t *testing.T) {
		srv, _ := imageServer(t, 200, nil, chatImageOK)
		tg := chatImageTarget(srv, "m", core.Dialect{})
		srv.Close()
		_, err := New(srv.Client()).Image(context.Background(), tg, &core.ImageRequest{Prompt: "p"})
		if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrServer || ve.Message != "connection failed" {
			t.Fatalf("got %v, want server_error: connection failed", err)
		}
	})
}

// What chat cannot carry is refused before any request, unavailable and not sent, so the route tries its next
// vendor and nothing the caller asked for is dropped.
func TestImageChatUnavailable(t *testing.T) {
	ref := []core.MediaInput{{URL: "data:image/png;base64,aGk="}}
	for _, c := range []struct {
		field string
		req   core.ImageRequest
	}{
		{"mask", core.ImageRequest{Prompt: "p", Images: ref, Mask: &core.MediaInput{URL: "data:image/png;base64,aGk="}}},
		{"n above 1", core.ImageRequest{Prompt: "p", N: 2}},
		{"size", core.ImageRequest{Prompt: "p", Size: "1024x1024"}},
		{"quality", core.ImageRequest{Prompt: "p", Quality: "high"}},
		{"background", core.ImageRequest{Prompt: "p", Background: "transparent"}},
		{"output_format", core.ImageRequest{Prompt: "p", OutputFormat: "png"}},
		{"frame_count", core.ImageRequest{Prompt: "p", FrameCount: 9}},
		{"frame_duration_ms", core.ImageRequest{Prompt: "p", FrameDurationMs: 200}},
		{"response_format url", core.ImageRequest{Prompt: "p", ResponseFormat: "url"}},
	} {
		t.Run(c.field, func(t *testing.T) {
			srv, got := imageServer(t, 200, nil, chatImageOK)
			_, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "google/gemini-image-x", core.Dialect{}), &c.req)
			want := "bobr: vendor v serves images through chat, which takes no " + c.field
			if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != want {
				t.Fatalf("got %v, want unavailable, not sent: %s", err, want)
			}
			imageNothingSent(t, got)
		})
	}

	t.Run("provider_options and a model that names no maker", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, chatImageOK)
		for _, req := range []core.ImageRequest{{Prompt: "p", AspectRatio: "3:2"}, {Prompt: "p", Resolution: "1K"}} {
			_, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "gemini-x", core.Dialect{ImageOptions: core.DialectProviderOptions}), &req)
			want := "bobr: vendor v sends image options under providerOptions.<maker>, and model gemini-x names no maker"
			if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != want {
				t.Fatalf("%+v: got %v, want unavailable, not sent: %s", req, err, want)
			}
		}
		imageNothingSent(t, got)
	})
}

// A privacy claim that sets a field the chat request writes to another value is refused, kind privacy, not sent.
func TestImageChatClaimConflict(t *testing.T) {
	for _, c := range []struct {
		dialect core.Dialect
		claim   string
		path    string
	}{
		{core.Dialect{ImageOptions: core.DialectProviderOptions}, `{"providerOptions":{"google":{"imageConfig":{"aspectRatio":"1:1"}}}}`,
			"providerOptions.google.imageConfig.aspectRatio"},
		{core.Dialect{}, `{"image_config":{"aspect_ratio":"1:1"}}`, "image_config.aspect_ratio"},
		{core.Dialect{}, `{"modalities":["text"]}`, "modalities"},
	} {
		srv, got := imageServer(t, 200, nil, chatImageOK)
		tg := chatImageTarget(srv, "google/gemini-image-x", c.dialect)
		var claim map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.claim), &claim); err != nil {
			t.Fatal(err)
		}
		tg.ExtraBody = claim
		_, err := New(srv.Client()).Image(context.Background(), tg, &core.ImageRequest{Prompt: "p", AspectRatio: "3:2"})
		if !privacyRefused(err) || !strings.Contains(err.Error(), c.path) {
			t.Fatalf("claim %s: got %v, want a privacy refusal naming %s", c.claim, err, c.path)
		}
		imageNothingSent(t, got)
	}
}

// image_api images, or none, sends the images request, byte for byte as a dialect without the field.
func TestImageChatOffSendsImages(t *testing.T) {
	req := core.ImageRequest{Prompt: "p", Size: "1024x1024", AspectRatio: "3:2", OutputFormat: "gif", FrameCount: 9}
	for _, opts := range []string{"", core.DialectProviderOptions} {
		var bodies [][]byte
		for _, api := range []string{"", core.DialectImages} {
			srv, got := imageServer(t, 200, nil, imageOK)
			tg := imageTarget(srv, "openai/gpt-image-x")
			tg.Dialect = core.Dialect{ImageOptions: opts, ImageAPI: api}
			if _, err := New(srv.Client()).Image(context.Background(), tg, &req); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.Path != "/v1/images/generations" {
				t.Errorf("image_api %q: path %s", api, r.Path)
			}
			bodies = append(bodies, r.Body)
		}
		if !bytes.Equal(bodies[0], bodies[1]) || bytes.Contains(bodies[1], []byte("modalities")) {
			t.Errorf("image_options %q: images sent %s, none %s", opts, bodies[1], bodies[0])
		}
	}
}

// A host that labels a JPEG image/jpg, a common mislabel, gets its image through as image/jpeg and billed as one,
// not skipped into empty_output with its cost kept and a failure toward its circuit. A label of an image type that
// hides another, such as HTML labeled image/png, is no image: an answer with nothing else is empty_output, its usage
// kept, as for any entry that is no image.
func TestImageChatTypeFromBytes(t *testing.T) {
	html := base64.StdEncoding.EncodeToString([]byte("<!DOCTYPE html><html><body><script>alert(1)</script></body></html>"))
	for _, c := range []struct {
		name, uri string
		want      []core.ImageData
	}{
		{"a JPEG labeled image/jpg", "data:image/jpg;base64," + chatJPEG, []core.ImageData{{B64JSON: chatJPEG, MIME: "image/jpeg"}}},
		{"HTML labeled image/png", "data:image/png;base64," + html, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := bytes.Replace(chatImageOK, []byte("data:image/png;base64,"+chatPNG), []byte(c.uri), 1)
			srv, _ := imageServer(t, 200, nil, body)
			out, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "m", core.Dialect{CostField: core.DialectOpenRouter}),
				&core.ImageRequest{Prompt: "p"})
			var ve *core.VendorError
			switch {
			case c.want != nil && err != nil:
				t.Fatalf("err %v, want the image", err)
			case c.want == nil && (!errors.As(err, &ve) || ve.Kind != core.ErrEmptyOutput):
				t.Fatalf("err %v, want empty_output", err)
			}
			u := out.Usage
			if len(out.Images) != len(c.want) || len(c.want) > 0 && !reflect.DeepEqual(out.Images, c.want) ||
				u.Units != float64(len(c.want)) || u.OutputTokens != 1290 || u.VendorCostUSD == nil || *u.VendorCostUSD != 0.039 {
				t.Errorf("images %+v, usage %+v; want %+v with the host's usage and cost", out.Images, u, c.want)
			}
		})
	}
}
