// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/sessionpin"
)

// The golden files in testdata/images are recorded from OpenAI's public image API reference
// (POST /v1/images/generations): request_*.json is a canonical request and the body bobr must send,
// answer_*.json a vendor answer and the canonical answer it must give, error_*.json a vendor error and its kind.

// imageGot is one request an imageServer received.
type imageGot struct {
	Method, Path string
	Header       http.Header
	Body         []byte
}

// imageServer answers every request with status, headers and body, and sends each request it gets on the
// returned channel.
func imageServer(t *testing.T, status int, headers map[string]string, body []byte) (*httptest.Server, chan imageGot) {
	t.Helper()
	got := make(chan imageGot, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- imageGot{r.Method, r.URL.Path, r.Header.Clone(), b}
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

// imageTarget is a target on srv's base URL + "/v1/" (a trailing "/" the adapter trims), with key k.
func imageTarget(srv *httptest.Server, vendorModel string) core.Target {
	return core.Target{Adapter: "openai", Vendor: "v", BaseURL: srv.URL + "/v1/", APIKey: "k", VendorModel: vendorModel}
}

// imageGoldens returns the golden files that match pattern, failing the test when none does.
func imageGoldens(t *testing.T, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "images", pattern))
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden files %s: %v", pattern, err)
	}
	return files
}

// imageReadGolden decodes a golden file into v, refusing a field v does not have.
func imageReadGolden(t *testing.T, file string, v any) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
}

// imageJSONEqual reports whether a and b hold the same JSON value.
func imageJSONEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("%v: %s", err, a)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return reflect.DeepEqual(x, y)
}

// imageOK is a minimal answer the request tests are served.
var imageOK = []byte(`{"created":1,"data":[{"b64_json":"aGk="}]}`)

func TestImageGoldenRequests(t *testing.T) {
	for _, file := range imageGoldens(t, "request_*.json") {
		t.Run(filepath.Base(file), func(t *testing.T) {
			var g struct {
				Request     core.ImageRequest `json:"request"`
				VendorModel string            `json:"vendor_model"`
				Body        json.RawMessage   `json:"body"`
			}
			imageReadGolden(t, file, &g)
			srv, got := imageServer(t, 200, nil, imageOK)
			if _, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, g.VendorModel), &g.Request); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.Method != http.MethodPost || r.Path != "/v1/images/generations" {
				t.Errorf("%s %s, want POST /v1/images/generations", r.Method, r.Path)
			}
			if r.Header.Get("Authorization") != "Bearer k" || r.Header.Get("Content-Type") != "application/json" ||
				r.Header.Get("Accept") != "application/json" {
				t.Errorf("headers %v", r.Header)
			}
			if !imageJSONEqual(t, r.Body, g.Body) {
				t.Errorf("body\n got %s\nwant %s", r.Body, g.Body)
			}
		})
	}
}

func TestImageGoldenAnswers(t *testing.T) {
	for _, file := range imageGoldens(t, "answer_*.json") {
		t.Run(filepath.Base(file), func(t *testing.T) {
			var g struct {
				Status  int                `json:"status"`
				Request core.ImageRequest  `json:"request"`
				Body    json.RawMessage    `json:"body"`
				Answer  core.ImageResponse `json:"answer"`
			}
			imageReadGolden(t, file, &g)
			srv, _ := imageServer(t, g.Status, nil, g.Body)
			out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &g.Request)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(out)
			want, _ := json.Marshal(g.Answer)
			if !imageJSONEqual(t, got, want) {
				t.Errorf("answer\n got %s\nwant %s", got, want)
			}
			if err := core.ValidFacts(out.Usage.Facts); err != nil {
				t.Errorf("facts: %v", err)
			}
		})
	}
}

func TestImageGoldenErrors(t *testing.T) {
	for _, file := range imageGoldens(t, "error_*.json") {
		t.Run(filepath.Base(file), func(t *testing.T) {
			var g struct {
				Status      int               `json:"status"`
				Headers     map[string]string `json:"headers"`
				Body        json.RawMessage   `json:"body"`
				Kind        core.ErrorKind    `json:"kind"`
				RetryAfterS int               `json:"retry_after_s"`
			}
			imageReadGolden(t, file, &g)
			srv, _ := imageServer(t, g.Status, g.Headers, g.Body)
			out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &core.ImageRequest{Prompt: "p"})
			var ve *core.VendorError
			if out != nil || !errors.As(err, &ve) {
				t.Fatalf("got %+v, %v; want only a *core.VendorError", out, err)
			}
			if ve.Kind != g.Kind || ve.HTTPStatus != g.Status || ve.RetryAfter != time.Duration(g.RetryAfterS)*time.Second {
				t.Errorf("got kind %s, status %d, retry after %v; want %s, %d, %ds", ve.Kind, ve.HTTPStatus, ve.RetryAfter, g.Kind, g.Status, g.RetryAfterS)
			}
			if ve.Message == "" {
				t.Error("no message")
			}
		})
	}
}

// An empty data array is billed but serves nothing: the response, which holds the usage, and an empty_output
// error, together.
func TestImageEmptyData(t *testing.T) {
	srv, _ := imageServer(t, 200, nil, []byte(`{"created": 1, "data": [], "quality": "high",
		"usage": {"input_tokens": 20, "output_tokens": 0, "input_tokens_details": {"image_tokens": 0}}}`))
	out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &core.ImageRequest{Prompt: "p", Size: "1024x1024"})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrEmptyOutput || ve.Message != "the vendor answered no image" || ve.HTTPStatus != 200 {
		t.Fatalf("error %v, want empty_output: the vendor answered no image", err)
	}
	if out == nil || out.Usage.InputTokens != 20 || out.Usage.Units != 0 || out.Usage.UnitKind != core.UnitImage ||
		len(out.Images) != 0 || out.Usage.Raw == nil ||
		!reflect.DeepEqual(out.Usage.Facts, map[string]string{"size": "1024x1024", "quality": "high"}) {
		t.Fatalf("response %+v, want the usage kept", out)
	}
}

func TestImageNotAnAnswer(t *testing.T) {
	for _, body := range []string{`{"id": "x"}`, `{"data": null}`, `not json`, `[]`, `{"data": {"url": "x"}}`} {
		srv, _ := imageServer(t, 200, nil, []byte(body))
		out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &core.ImageRequest{Prompt: "p"})
		var ve *core.VendorError
		if out != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || ve.Message != "the vendor's answer is not an image answer" {
			t.Errorf("%s: got %+v, %v; want bad_output", body, out, err)
		}
	}
}

func TestImageAnswerTooLarge(t *testing.T) {
	old := imageMaxAnswer
	imageMaxAnswer = 64
	t.Cleanup(func() { imageMaxAnswer = old })
	prefix, suffix := `{"created":1,"data":[{"b64_json":"`, `"}]}`
	body := []byte(prefix + strings.Repeat("A", 100-len(prefix)-len(suffix)) + suffix)
	srv, _ := imageServer(t, 200, nil, body)
	out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &core.ImageRequest{Prompt: "p"})
	var ve *core.VendorError
	if out != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || ve.HTTPStatus != 200 ||
		ve.Message != "the vendor's answer is larger than 100 MiB" {
		t.Fatalf("got %+v, %v; want bad_output", out, err)
	}

	// An answer of exactly the cap is read.
	imageMaxAnswer = len(imageOK)
	srv, _ = imageServer(t, 200, nil, imageOK)
	if _, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &core.ImageRequest{Prompt: "p"}); err != nil {
		t.Fatalf("an answer of exactly the cap: %v", err)
	}
}

func TestImageKeyHeader(t *testing.T) {
	srv, got := imageServer(t, 200, nil, imageOK)
	tg := imageTarget(srv, "m")
	tg.KeyHeader = "api-key"
	tg.Headers = map[string]string{"X-Extra": "yes", "OpenAI-Organization": "org-1"}
	if _, err := New(srv.Client()).Image(context.Background(), tg, &core.ImageRequest{Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	r := <-got
	if r.Header.Get("api-key") != "k" || r.Header.Get("Authorization") != "" {
		t.Errorf("api-key %q, Authorization %q; want k and none", r.Header.Get("api-key"), r.Header.Get("Authorization"))
	}
	if r.Header.Get("X-Extra") != "yes" || r.Header.Get("OpenAI-Organization") != "org-1" {
		t.Errorf("the target's headers did not arrive: %v", r.Header)
	}
}

// A "request" privacy claim's body fields are sent: the openai adapter is declared to send them for every type it
// serves. One that sets a field bobr wrote to another value is refused with kind privacy, and nothing is sent.
func TestImageExtraBody(t *testing.T) {
	srv, got := imageServer(t, 200, nil, imageOK)
	tg := imageTarget(srv, "dall-e-3")
	tg.ExtraBody = map[string]json.RawMessage{"zdr": json.RawMessage(`true`), "model": json.RawMessage(`"other"`)}
	if _, err := New(srv.Client()).Image(context.Background(), tg, &core.ImageRequest{Prompt: "p"}); !privacyRefused(err) {
		t.Fatalf("a claim's other model: %v, want a privacy refusal, not sent", err)
	}
	delete(tg.ExtraBody, "model")
	if _, err := New(srv.Client()).Image(context.Background(), tg, &core.ImageRequest{Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if r := <-got; !imageJSONEqual(t, r.Body, []byte(`{"model":"dall-e-3","prompt":"p","zdr":true}`)) {
		t.Errorf("body %s", r.Body)
	}
}

// A negative n and token counts out of range never reach the vendor or the row.
func TestImageClamps(t *testing.T) {
	srv, got := imageServer(t, 200, nil, []byte(`{"created": -5, "data": [{"url": "https://images.example/a.png"}],
		"usage": {"input_tokens": -3, "output_tokens": 10, "input_tokens_details": {"image_tokens": 7},
		"output_tokens_details": {"image_tokens": 99}}}`))
	out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &core.ImageRequest{Prompt: "p", N: -2})
	if err != nil {
		t.Fatal(err)
	}
	if r := <-got; !imageJSONEqual(t, r.Body, []byte(`{"model":"m","prompt":"p"}`)) {
		t.Errorf("body %s", r.Body)
	}
	u := out.Usage
	if out.Created != 0 || u.InputTokens != 0 || u.ImageInputTokens != 0 || u.OutputTokens != 10 || u.ImageOutputTokens != 10 {
		t.Errorf("created %d, usage %+v", out.Created, u)
	}
}

// A request that gets no answer goes through transportError: a fixed message, never the address dialed.
func TestImageTransportError(t *testing.T) {
	srv, _ := imageServer(t, 200, nil, imageOK)
	tg := imageTarget(srv, "m")
	srv.Close()
	_, err := New(srv.Client()).Image(context.Background(), tg, &core.ImageRequest{Prompt: "p"})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Fatalf("got %v, want server_error: connection failed", err)
	}
}

// A copying host's wrong type on created, size or quality never throws away a paid answer: the field is ignored,
// and the facts come from the request.
func TestImageLenientFields(t *testing.T) {
	for _, fields := range []string{`"created": 1713833628.5, "size": 1024, "quality": ["hd"]`,
		`"created": "today", "size": null, "quality": {"name": "hd"}`} {
		srv, _ := imageServer(t, 200, nil, []byte(`{`+fields+`, "data": [{"b64_json": "aGk="}, {"b64_json": "aGk="}]}`))
		req := &core.ImageRequest{Prompt: "p", Size: "1024x1024", Quality: "hd"}
		out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), req)
		if err != nil {
			t.Fatalf("%s: %v", fields, err)
		}
		u := out.Usage
		if out.Created != 0 || len(out.Images) != 2 || u.Units != 2 || u.Facts[core.FactSize] != "1024x1024" || u.Facts[core.FactQuality] != "hd" {
			t.Errorf("%s: created %d, %d images, usage %+v", fields, out.Created, len(out.Images), u)
		}
	}
}

// An answer cut off half way is server_error "the answer ended early"; a cancel or a deadline while the answer is
// read ends the call as canceled or timeout.
func TestImageCutOffOrCanceled(t *testing.T) {
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{\"data\": [")
		_ = buf.Flush()
	}))
	t.Cleanup(cut.Close)
	_, err := New(cut.Client()).Image(context.Background(), imageTarget(cut, "m"), &core.ImageRequest{Prompt: "p"})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != "the answer ended early" {
		t.Fatalf("cut off: got %v, want server_error: the answer ended early", err)
	}

	// The answer's head and a part of its body come, then the body stalls until the call ends.
	headed := make(chan struct{}, 2)
	done := make(chan struct{})
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data": [`)
		w.(http.Flusher).Flush()
		headed <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	t.Cleanup(stall.Close)
	t.Cleanup(func() { close(done) }) // runs first, so Close never waits on a stalled answer

	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-headed; cancel() }()
	_, err = New(stall.Client()).Image(ctx, imageTarget(stall, "m"), &core.ImageRequest{Prompt: "p"})
	if !errors.As(err, &ve) || ve.Kind != core.ErrCanceled {
		t.Fatalf("canceled: got %v, want canceled", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err = New(stall.Client()).Image(ctx, imageTarget(stall, "m"), &core.ImageRequest{Prompt: "p"})
	if !errors.As(err, &ve) || ve.Kind != core.ErrTimeout {
		t.Fatalf("deadline: got %v, want timeout", err)
	}
}

func TestImageRegistered(t *testing.T) {
	if !slices.Contains(core.ServedTypes(core.VendorSpec{Adapter: "openai"}), core.TypeImage) {
		t.Errorf("the openai adapter serves %v, want image among them", core.ServedTypes(core.VendorSpec{Adapter: "openai"}))
	}
	im, ok := core.AdapterAs[core.Imager](sessionpin.CacheKeys(New(http.DefaultClient)))
	if !ok || im == nil {
		t.Fatal("core.AdapterAs[core.Imager] does not find Image under sessionpin.CacheKeys")
	}
}

// aspect_ratio, resolution, frame_count and frame_duration_ms go at the body's top level under the same names; a
// request that sets none sends none of them.
func TestImageShapeFieldsWire(t *testing.T) {
	for _, c := range []struct {
		req  core.ImageRequest
		want string
	}{
		{core.ImageRequest{Prompt: "p", Size: "1024x1024", OutputFormat: "gif", AspectRatio: "3:2", Resolution: "1k",
			FrameCount: 9, FrameDurationMs: 200},
			`{"aspect_ratio":"3:2","frame_count":9,"frame_duration_ms":200,"model":"m","output_format":"gif","prompt":"p",` +
				`"resolution":"1k","size":"1024x1024"}`},
		{core.ImageRequest{Prompt: "p", Size: "1024x1024", OutputFormat: "png"},
			`{"model":"m","output_format":"png","prompt":"p","size":"1024x1024"}`},
	} {
		srv, got := imageServer(t, 200, nil, imageOK)
		if _, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &c.req); err != nil {
			t.Fatal(err)
		}
		if r := <-got; !imageJSONEqual(t, r.Body, []byte(c.want)) {
			t.Errorf("body\n got %s\nwant %s", r.Body, c.want)
		}
	}
}

// A 400 that names an image field the call set which not every host takes is unavailable, with the field in
// Declined, so the route tries its next vendor: by error.param, or by an unknown_parameter or
// unsupported_parameter code whose message names it. Every other 400 stays bad_request.
func TestImageDeclinedField(t *testing.T) {
	shaped := core.ImageRequest{Prompt: "p", AspectRatio: "16:9", Resolution: "4K", OutputFormat: "GIF", FrameCount: 9, FrameDurationMs: 200}
	answer := func(param, code, msg string) string {
		b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg, "type": "invalid_request_error", "param": param, "code": code}})
		return string(b)
	}
	for _, c := range []struct {
		name     string
		req      core.ImageRequest
		status   int
		body     string
		kind     core.ErrorKind
		declined string
	}{
		{"unknown aspect_ratio", shaped, 400, answer("aspect_ratio", "unknown_parameter", "Unknown parameter: 'aspect_ratio'."),
			core.ErrUnavailable, "aspect_ratio"},
		{"unsupported resolution, no param", shaped, 400, `{"error":{"message":"Unsupported parameter: 'resolution' is not supported with this model.","param":null,"code":"unsupported_parameter"}}`,
			core.ErrUnavailable, "resolution"},
		{"frame_count by param alone", shaped, 400, answer("frame_count", "invalid_value", "Invalid value: 9."),
			core.ErrUnavailable, "frame_count"},
		{"frame_duration_ms by message", shaped, 400, answer("", "unknown_parameter", "Unrecognized request argument supplied: frame_duration_ms"),
			core.ErrUnavailable, "frame_duration_ms"},
		{"gif output_format", shaped, 400, answer("output_format", "invalid_value", "Invalid value: 'gif'."),
			core.ErrUnavailable, "output_format"},
		{"png output_format", core.ImageRequest{Prompt: "p", OutputFormat: "png"}, 400, answer("output_format", "invalid_value", "Invalid value: 'png'."),
			core.ErrBadRequest, ""},
		{"a field the call did not set", core.ImageRequest{Prompt: "p"}, 400, answer("aspect_ratio", "unknown_parameter", "Unknown parameter: 'aspect_ratio'."),
			core.ErrBadRequest, ""},
		{"another field", shaped, 400, answer("quality", "invalid_value", "Invalid value: 'hd'."), core.ErrBadRequest, ""},
		{"a longer name in the message", core.ImageRequest{Prompt: "p", Resolution: "4K"}, 400,
			answer("", "unknown_parameter", "Unknown parameter: 'output_resolution'."), core.ErrBadRequest, ""},
		{"the field named with another code", shaped, 400, answer("", "invalid_request", "aspect_ratio must be one of 1:1, 3:2."),
			core.ErrBadRequest, ""},
		{"a 422", shaped, 422, answer("aspect_ratio", "unknown_parameter", "Unknown parameter: 'aspect_ratio'."), core.ErrBadRequest, ""},
		{"moderation stays refused", shaped, 400, answer("aspect_ratio", "moderation_blocked", "Your request was rejected."), core.ErrRefused, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, got := imageServer(t, c.status, nil, []byte(c.body))
			out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &c.req)
			var ve *core.VendorError
			if out != nil || !errors.As(err, &ve) {
				t.Fatalf("got %+v, %v; want only a *core.VendorError", out, err)
			}
			if ve.Kind != c.kind || ve.Declined != c.declined || ve.HTTPStatus != c.status || ve.NotSent {
				t.Fatalf("got kind %s, declined %q, status %d, not sent %v; want %s, %q, %d, sent", ve.Kind, ve.Declined, ve.HTTPStatus,
					ve.NotSent, c.kind, c.declined, c.status)
			}
			if r := <-got; r.Path != "/v1/images/generations" {
				t.Fatalf("posted to %s", r.Path)
			}
		})
	}
}

// A vendor's moderation refuses an image call, so the route stops rather than send the prompt to the next vendor:
// xAI's plain-string error, read as its message, and OpenRouter's 403 with moderation metadata. A 401 stays auth.
func TestImageModerationRefused(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		kind   core.ErrorKind
		msg    string
	}{
		{"a plain-string error", 400, `{"code":"Client specified an invalid argument","error":"Generated image rejected by content moderation."}`,
			core.ErrRefused, "Generated image rejected by content moderation."},
		{"a 403 with moderation metadata", 403, `{"error":{"code":403,"message":"Input flagged","metadata":{"reasons":["violence"]}}}`,
			core.ErrRefused, "Input flagged"},
		{"a 401", 401, `{"error":"Generated image rejected by content moderation."}`, core.ErrAuth,
			"Generated image rejected by content moderation."},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, got := imageServer(t, c.status, nil, []byte(c.body))
			out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &core.ImageRequest{Prompt: "p"})
			ve, ok := errors.AsType[*core.VendorError](err)
			if out != nil || !ok || ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.Message != c.msg || ve.NotSent {
				t.Fatalf("got %+v, %v; want %s %q", out, err, c.kind, c.msg)
			}
			if r := <-got; r.Path != "/v1/images/generations" || len(got) != 0 {
				t.Fatalf("posted to %s, %d more", r.Path, len(got))
			}
		})
	}
}

func TestNamesWord(t *testing.T) {
	for _, c := range []struct {
		s    string
		want bool
	}{
		{"resolution", true}, {"Unknown parameter: 'resolution'.", true}, {"image.resolution is not supported", true},
		{"output_resolution", false}, {"resolution2", false}, {"Resolution", false},
		{"output_resolution and resolution", true}, {"", false},
	} {
		if got := namesWord(c.s, "resolution"); got != c.want {
			t.Errorf("namesWord(%q) = %v, want %v", c.s, got, c.want)
		}
	}
}

// providerOptionsTarget is an imageTarget whose dialect sends image options under providerOptions.<maker>, with a
// request claim that writes providerOptions.gateway.disallowPromptTraining, as an AI-SDK gateway's no-training switch.
func providerOptionsTarget(srv *httptest.Server, vendorModel string) core.Target {
	tg := imageTarget(srv, vendorModel)
	tg.Dialect = core.Dialect{ImageOptions: core.DialectProviderOptions}
	tg.ExtraBody = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"gateway": {"disallowPromptTraining": true}}`)}
	return tg
}

// imageNothingSent fails the test when srv got a request.
func imageNothingSent(t *testing.T, got chan imageGot) {
	t.Helper()
	select {
	case r := <-got:
		t.Fatalf("the vendor got %s %s %s", r.Method, r.Path, r.Body)
	default:
	}
}

// With image_options provider_options, output_format, frame_count and frame_duration_ms go in camelCase under
// providerOptions.<maker>, merged with a claim's own providerOptions; every other field stays at the top level. A
// claim that sets one of them to another value, and a model that names no maker, are refused before anything is sent.
func TestImageProviderOptions(t *testing.T) {
	gif := core.ImageRequest{Prompt: "p", Size: "1024x1024", Quality: "high", OutputFormat: "gif", FrameCount: 9, FrameDurationMs: 200}

	t.Run("generation", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		if _, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "openai/gpt-image-x"), &gif); err != nil {
			t.Fatal(err)
		}
		r := <-got
		want := `{"model":"openai/gpt-image-x","prompt":"p","providerOptions":{"gateway":{"disallowPromptTraining":true},` +
			`"openai":{"frameCount":9,"frameDurationMs":200,"outputFormat":"gif"}},"quality":"high","size":"1024x1024"}`
		if r.Path != "/v1/images/generations" || string(r.Body) != want {
			t.Errorf("%s body\n got %s\nwant %s", r.Path, r.Body, want)
		}
	})

	t.Run("edit", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		req := core.ImageRequest{Prompt: "p", OutputFormat: "gif", FrameCount: 9, AspectRatio: "3:2",
			Images: []core.MediaInput{{URL: "data:image/png;base64,aGk="}}}
		if _, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "openai/gpt-image-x"), &req); err != nil {
			t.Fatal(err)
		}
		r := <-got
		want := `{"aspect_ratio":"3:2","images":[{"image_url":"data:image/png;base64,aGk="}],"model":"openai/gpt-image-x","prompt":"p",` +
			`"providerOptions":{"gateway":{"disallowPromptTraining":true},"openai":{"frameCount":9,"outputFormat":"gif"}}}`
		if r.Path != "/v1/images/edits" || string(r.Body) != want {
			t.Errorf("%s body\n got %s\nwant %s", r.Path, r.Body, want)
		}
	})

	t.Run("a claim that sets an option to another value", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		tg := providerOptionsTarget(srv, "openai/gpt-image-x")
		tg.ExtraBody = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"openai": {"outputFormat": "png"}}`)}
		_, err := New(srv.Client()).Image(context.Background(), tg, &gif)
		if !privacyRefused(err) || !strings.Contains(err.Error(), "providerOptions.openai.outputFormat") {
			t.Fatalf("got %v, want a privacy refusal naming providerOptions.openai.outputFormat", err)
		}
		imageNothingSent(t, got)
	})

	t.Run("a model that names no maker", func(t *testing.T) {
		for _, model := range []string{"gpt-image-x", "/gpt-image-x"} {
			srv, got := imageServer(t, 200, nil, imageOK)
			for _, req := range []core.ImageRequest{gif, {Prompt: "p", OutputFormat: "png"}, {Prompt: "p", OutputFormat: "gif", FrameDurationMs: 200}} {
				_, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, model), &req)
				ve, ok := errors.AsType[*core.VendorError](err)
				want := "bobr: vendor v sends image options under providerOptions.<maker>, and model " + model + " names no maker"
				if !ok || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != want {
					t.Fatalf("%s %+v: got %v, want unavailable, not sent: %s", model, req, err, want)
				}
			}
			imageNothingSent(t, got)

			// A call with none of the three is sent as on any vendor.
			if _, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, model), &core.ImageRequest{Prompt: "p", Size: "1024x1024"}); err != nil {
				t.Fatal(err)
			}
			want := `{"model":"` + model + `","prompt":"p","providerOptions":{"gateway":{"disallowPromptTraining":true}},"size":"1024x1024"}`
			if r := <-got; string(r.Body) != want {
				t.Errorf("%s with no options: body\n got %s\nwant %s", model, r.Body, want)
			}
		}
	})

	t.Run("a still image", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		req := core.ImageRequest{Prompt: "p", Size: "1024x1024", AspectRatio: "3:2", Resolution: "1k"}
		if _, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "openai/gpt-image-x"), &req); err != nil {
			t.Fatal(err)
		}
		want := `{"aspect_ratio":"3:2","model":"openai/gpt-image-x","prompt":"p","providerOptions":{"gateway":{"disallowPromptTraining":true}},` +
			`"resolution":"1k","size":"1024x1024"}`
		if r := <-got; string(r.Body) != want {
			t.Errorf("body\n got %s\nwant %s", r.Body, want)
		}
	})

	t.Run("top_level sends what no dialect sends", func(t *testing.T) {
		for _, extra := range []map[string]json.RawMessage{nil, {"providerOptions": json.RawMessage(`{"gateway":{"disallowPromptTraining":true}}`)}} {
			var bodies [][]byte
			for _, d := range []core.Dialect{{}, {ImageOptions: core.DialectTopLevel}} {
				srv, got := imageServer(t, 200, nil, imageOK)
				tg := imageTarget(srv, "openai/gpt-image-x")
				tg.Dialect, tg.ExtraBody = d, extra
				if _, err := New(srv.Client()).Image(context.Background(), tg, &gif); err != nil {
					t.Fatal(err)
				}
				bodies = append(bodies, (<-got).Body)
			}
			if !bytes.Equal(bodies[0], bodies[1]) || !bytes.Contains(bodies[1], []byte(`"frame_count":9,"frame_duration_ms":200`)) ||
				!bytes.Contains(bodies[1], []byte(`"output_format":"gif"`)) || bytes.Contains(bodies[1], []byte(`"openai"`)) {
				t.Errorf("claim %s: top_level sent %s, no dialect %s", extra, bodies[1], bodies[0])
			}
		}
	})
}
