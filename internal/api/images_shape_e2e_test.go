// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/gif"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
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
