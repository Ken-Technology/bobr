// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/gif"
	"image/png"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// shapeImageServer is a server whose operation art.make routes model img-s to the image stub, as TestImageRoute
// sets it up.
func shapeImageServer(t *testing.T) (*servertest.Server, *imageStub) {
	t.Helper()
	stub := &imageStub{}
	srv := servertest.Start(t, func(p *api.Parts) { p.Adapters["imagestub"] = stub })
	for _, v := range []string{"stub-i1", "stub-i2"} {
		srv.MustCLI(t, "vendor", "add", v, "--adapter", "imagestub", "--base-url", "http://127.0.0.1:9")
		srv.MustCLI(t, "vendor", "key", "set", v, "--value", "k")
	}
	srv.MustCLI(t, "model", "add", "img-s", "--type", "image", "--tier", "stub-i1=img-1", "--tier", "stub-i2=img-1")
	srv.MustCLI(t, "price", "set", "img-s", "--per-unit", "0.04", "--unit-kind", "image")
	srv.MustCLI(t, "group", "add", "art")
	srv.MustCLI(t, "op", "add", "art.make", "--group", "art", "--type", "image", "--model", "img-s")
	return srv, stub
}

// oneShapeImage answers one base64 image.
func oneShapeImage(core.Target) (*core.ImageResponse, error) {
	return &core.ImageResponse{Images: []core.ImageData{{B64JSON: base64.StdEncoding.EncodeToString([]byte("GIF89a"))}},
		Usage: core.Usage{Units: 1, UnitKind: core.UnitImage}}, nil
}

// An image call's aspect_ratio, resolution, frame_count and frame_duration_ms reach the adapter on both routes; a
// value of the wrong shape answers 400 and reaches no adapter.
func TestImageShapeFields(t *testing.T) {
	srv, stub := shapeImageServer(t)
	ref := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nreference"))
	call := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", path, body, core.HeaderOperation, "art.make")
	}

	for _, c := range []struct {
		name, path, body string
		want             core.ImageRequest
	}{
		{"aspect ratio and resolution", "/v1/images/generations",
			`{"model":"img-s","prompt":"p","aspect_ratio":"3:2","resolution":"1k"}`,
			core.ImageRequest{Prompt: "p", AspectRatio: "3:2", Resolution: "1k"}},
		{"gif frames", "/v1/images/generations",
			`{"model":"img-s","prompt":"p","size":"1024x1024","output_format":"GIF","frame_count":9,"frame_duration_ms":200}`,
			core.ImageRequest{Prompt: "p", Size: "1024x1024", OutputFormat: "GIF", FrameCount: 9, FrameDurationMs: 200}},
		{"gif with no frames", "/v1/images/generations",
			`{"model":"img-s","prompt":"p","output_format":"gif"}`,
			core.ImageRequest{Prompt: "p", OutputFormat: "gif"}},
		{"edit", "/v1/images/edits",
			`{"model":"img-s","prompt":"p","aspect_ratio":"2:3","images":[{"image_url":"` + ref + `"}]}`,
			core.ImageRequest{Prompt: "p", AspectRatio: "2:3", Images: []core.MediaInput{{URL: ref}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			stub.set(oneShapeImage)
			resp, body := call(c.path, c.body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%d %s", resp.StatusCode, body)
			}
			if got := stub.calls(); len(got) != 1 || !reflect.DeepEqual(got[0].Req, c.want) {
				t.Fatalf("the stub got %+v, want %+v", got, c.want)
			}
		})
	}

	const (
		ratio    = "aspect_ratio must be W:H, two whole numbers from 1 to 9999"
		res      = "resolution must be a string of at most 32 bytes"
		frames   = "frame_count must be from 2 to 100"
		duration = "frame_duration_ms must be from 1 to 60000"
		gif      = "frame_count and frame_duration_ms need output_format gif"
	)
	for _, c := range []struct{ name, fields, want string }{
		{"ratio with x", `"aspect_ratio":"3x2"`, ratio},
		{"ratio with zero", `"aspect_ratio":"0:1"`, ratio},
		{"ratio with leading zero", `"aspect_ratio":"03:2"`, ratio},
		{"ratio too large", `"aspect_ratio":"10000:1"`, ratio},
		{"ratio with sign", `"aspect_ratio":"+3:2"`, ratio},
		{"ratio with space", `"aspect_ratio":"3: 2"`, ratio},
		{"ratio with three sides", `"aspect_ratio":"3:2:1"`, ratio},
		{"ratio empty", `"aspect_ratio":""`, ratio},
		{"ratio a number", `"aspect_ratio":3`, ratio},
		{"resolution too long", `"resolution":"` + strings.Repeat("k", 33) + `"`, res},
		{"resolution a number", `"resolution":1`, res},
		{"one frame", `"output_format":"gif","frame_count":1`, frames},
		{"too many frames", `"output_format":"gif","frame_count":101`, frames},
		{"frames a string", `"output_format":"gif","frame_count":"9"`, frames},
		{"frames a fraction", `"output_format":"gif","frame_count":9.5`, frames},
		{"no duration", `"output_format":"gif","frame_duration_ms":0`, duration},
		{"too long a frame", `"output_format":"gif","frame_duration_ms":60001`, duration},
		{"frames with no format", `"frame_count":9`, gif},
		{"duration as png", `"output_format":"png","frame_duration_ms":200`, gif},
	} {
		t.Run(c.name, func(t *testing.T) {
			stub.set(oneShapeImage)
			for _, path := range []string{"/v1/images/generations", "/v1/images/edits"} {
				body := `{"model":"img-s","prompt":"p",` + c.fields
				if strings.HasSuffix(path, "/edits") {
					body += `,"images":[{"image_url":"` + ref + `"}]`
				}
				resp, out := call(path, body+"}")
				if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(out), c.want) {
					t.Fatalf("%s: %d %s, want 400 %q", path, resp.StatusCode, out, c.want)
				}
			}
			if got := stub.calls(); len(got) != 0 {
				t.Fatalf("a refused call reached the adapter: %+v", got)
			}
		})
	}
}

// A vendor whose dialect sends image options under providerOptions.<maker> serves a GIF end to end against the fake
// vendor: the frames reach it as providerOptions.openai, and the caller gets its 2-frame GIF.
func TestImageProviderOptionsThroughFakeVendor(t *testing.T) {
	srv := servertest.Start(t)
	fv := dialectVendor(t, srv, "fake-g", "k-g", "image_options=provider_options")
	srv.MustCLI(t, "model", "add", "img-g", "--type", "image", "--tier", "fake-g=openai/gpt-image-x")
	srv.MustCLI(t, "price", "set", "img-g", "--per-unit", "0.04", "--unit-kind", "image")
	srv.MustCLI(t, "group", "add", "art")
	srv.MustCLI(t, "op", "add", "art.gif", "--group", "art", "--type", "image", "--model", "img-g")

	resp, body := srv.Do(t, "POST", "/v1/images/generations",
		`{"model":"img-g","prompt":"a spinning wheel","output_format":"gif","frame_count":9,"frame_duration_ms":200}`,
		core.HeaderOperation, "art.gif")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var answer struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || len(answer.Data) != 1 {
		t.Fatalf("%v: %s", err, body)
	}
	raw, err := base64.StdEncoding.DecodeString(answer.Data[0].B64JSON)
	if err != nil {
		t.Fatal(err)
	}
	if g, err := gif.DecodeAll(bytes.NewReader(raw)); err != nil || len(g.Image) != 2 {
		t.Fatalf("the answer is not a 2-frame GIF: %v", err)
	}

	reqs := fv.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/images/generations" {
		t.Fatalf("the fake got %+v", reqs)
	}
	var sent struct {
		Model           string                    `json:"model"`
		OutputFormat    *string                   `json:"output_format"`
		FrameCount      *int                      `json:"frame_count"`
		ProviderOptions map[string]map[string]any `json:"providerOptions"`
	}
	if err := json.Unmarshal(reqs[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	o := sent.ProviderOptions["openai"]
	if sent.Model != "openai/gpt-image-x" || sent.OutputFormat != nil || sent.FrameCount != nil ||
		o["frameCount"] != 9.0 || o["frameDurationMs"] != 200.0 || o["outputFormat"] != "gif" {
		t.Fatalf("the fake got %s", reqs[0].Body)
	}
}

// A model whose route vendor serves images through Chat Completions (dialect image_api chat) answers an image
// generation end to end against the fake vendor: bobr posts the chat request with image output, and the caller gets
// the one PNG of the chat answer, priced as one image.
func TestChatServedImageThroughFakeVendor(t *testing.T) {
	srv := servertest.Start(t)
	fv := fakevendor.Start(t)
	fv.Key = "k-c"
	srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", fv.URL+"/v1")
	srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "k-c")
	spec := `{"spec":{"types":["image"],"price":{"per_unit":0.04,"unit_kind":"image"},"route":[{"vendors":[` +
		`{"vendor":"fake-c","vendor_model":"google/gemini-image-x","dialect":{"image_api":"chat"}}]}]}}`
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/img-c", spec, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("model img-c: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "group", "add", "art")
	srv.MustCLI(t, "op", "add", "art.chat", "--group", "art", "--type", "image", "--model", "img-c")

	resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-c","prompt":"a red cube","aspect_ratio":"3:2"}`,
		core.HeaderOperation, "art.chat")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var answer struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || len(answer.Data) != 1 || answer.Data[0].URL != "" {
		t.Fatalf("%v: %s", err, body)
	}
	raw, err := base64.StdEncoding.DecodeString(answer.Data[0].B64JSON)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
		t.Fatalf("the answer is not a PNG: %v", err)
	}

	reqs := fv.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/chat/completions" {
		t.Fatalf("the fake got %+v", reqs)
	}
	var sent struct {
		Model       string            `json:"model"`
		Modalities  []string          `json:"modalities"`
		ImageConfig map[string]string `json:"image_config"`
		Prompt      *string           `json:"prompt"`
	}
	if err := json.Unmarshal(reqs[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Model != "google/gemini-image-x" || !reflect.DeepEqual(sent.Modalities, []string{"image", "text"}) ||
		!reflect.DeepEqual(sent.ImageConfig, map[string]string{"aspect_ratio": "3:2"}) || sent.Prompt != nil {
		t.Fatalf("the fake got %s", reqs[0].Body)
	}

	row := oneRow(t, srv, resp)
	if row.Status != "ok" || row.Type != core.TypeImage || row.Usage.Units != 1 || row.Usage.UnitKind != core.UnitImage || row.CostUSD != 0.04 {
		t.Fatalf("row %+v", row)
	}
}

// output_compression, moderation, style and user reach the adapter on both routes, but for an edit's style, which
// OpenAI's edit body does not have: an edit ignores it, whatever its shape. A value of the wrong shape answers 400
// and reaches no adapter.
func TestImageOptionalFields(t *testing.T) {
	srv, stub := shapeImageServer(t)
	ref := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nreference"))
	call := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", path, body, core.HeaderOperation, "art.make")
	}
	long := strings.Repeat("u", 256)

	for _, c := range []struct {
		name, path, body string
		want             core.ImageRequest
	}{
		{"generation", "/v1/images/generations",
			`{"model":"img-s","prompt":"p","output_format":"jpeg","output_compression":90,"moderation":"low","style":"vivid","user":"end-user-7"}`,
			core.ImageRequest{Prompt: "p", OutputFormat: "jpeg", OutputCompression: new(90), Moderation: "low", Style: "vivid", User: "end-user-7"}},
		{"compression 0 and a 256-byte user", "/v1/images/generations",
			`{"model":"img-s","prompt":"p","output_compression":0,"user":"` + long + `"}`,
			core.ImageRequest{Prompt: "p", OutputCompression: new(0), User: long}},
		{"nulls are unset", "/v1/images/generations",
			`{"model":"img-s","prompt":"p","output_compression":null,"moderation":null,"style":null,"user":null}`,
			core.ImageRequest{Prompt: "p"}},
		{"edit", "/v1/images/edits",
			`{"model":"img-s","prompt":"p","output_compression":90,"moderation":"low","style":"` + strings.Repeat("s", 40) + `","user":"end-user-7",` +
				`"images":[{"image_url":"` + ref + `"}]}`,
			core.ImageRequest{Prompt: "p", OutputCompression: new(90), Moderation: "low", User: "end-user-7", Images: []core.MediaInput{{URL: ref}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			stub.set(oneShapeImage)
			resp, body := call(c.path, c.body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%d %s", resp.StatusCode, body)
			}
			if got := stub.calls(); len(got) != 1 || !reflect.DeepEqual(got[0].Req, c.want) {
				t.Fatalf("the stub got %+v, want %+v", got, c.want)
			}
		})
	}

	const (
		comp = "output_compression must be a whole number from 0 to 100"
		mod  = "moderation must be a string of at most 32 bytes"
		user = "user must be a string of at most 256 bytes"
	)
	for _, c := range []struct{ name, fields, want string }{
		{"compression below 0", `"output_compression":-1`, comp},
		{"compression above 100", `"output_compression":101`, comp},
		{"compression a fraction", `"output_compression":90.5`, comp},
		{"compression a string", `"output_compression":"90"`, comp},
		{"moderation too long", `"moderation":"` + strings.Repeat("m", 33) + `"`, mod},
		{"moderation a number", `"moderation":1`, mod},
		{"user too long", `"user":"` + long + `u"`, user},
		{"user a number", `"user":7`, user},
	} {
		t.Run(c.name, func(t *testing.T) {
			stub.set(oneShapeImage)
			for _, path := range []string{"/v1/images/generations", "/v1/images/edits"} {
				body := `{"model":"img-s","prompt":"p",` + c.fields
				if strings.HasSuffix(path, "/edits") {
					body += `,"images":[{"image_url":"` + ref + `"}]`
				}
				resp, out := call(path, body+"}")
				if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(out), c.want) {
					t.Fatalf("%s: %d %s, want 400 %q", path, resp.StatusCode, out, c.want)
				}
			}
			if got := stub.calls(); len(got) != 0 {
				t.Fatalf("a refused call reached the adapter: %+v", got)
			}
		})
	}
	t.Run("a generation's style too long", func(t *testing.T) {
		resp, out := call("/v1/images/generations", `{"model":"img-s","prompt":"p","style":"`+strings.Repeat("s", 33)+`"}`)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(out), "style must be a string of at most 32 bytes") {
			t.Fatalf("%d %s", resp.StatusCode, out)
		}
	})
}
