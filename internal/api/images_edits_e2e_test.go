// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/base64"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestImageEditsRoute(t *testing.T) {
	stub := &imageStub{}
	srv := servertest.Start(t, func(p *api.Parts) { p.Adapters["imagestub"] = stub })
	srv.MustCLI(t, "vendor", "add", "stub-e1", "--adapter", "imagestub", "--base-url", "http://127.0.0.1:9")
	srv.MustCLI(t, "vendor", "key", "set", "stub-e1", "--value", "k")
	srv.MustCLI(t, "model", "add", "img-e", "--type", "image", "--tier", "stub-e1=img-1")
	srv.MustCLI(t, "price", "set", "img-e", "--per-unit", "0.04", "--unit-kind", "image")
	srv.MustCLI(t, "group", "add", "art")
	srv.MustCLI(t, "op", "add", "art.edit", "--group", "art", "--type", "image", "--model", "img-e")
	png := []byte("\x89PNG\r\n\x1a\nreference")
	ref := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	stub.set(func(core.Target) (*core.ImageResponse, error) {
		return &core.ImageResponse{Images: []core.ImageData{{B64JSON: base64.StdEncoding.EncodeToString([]byte("out"))}},
			Usage: core.Usage{Units: 1, UnitKind: core.UnitImage}}, nil
	})
	call := func(path, body string, headers ...string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", path, body, append([]string{core.HeaderOperation, "art.edit"}, headers...)...)
	}

	t.Run("references and a mask reach the vendor", func(t *testing.T) {
		resp, body := call("/v1/images/edits", `{"model":"img-e","prompt":"put the logo on the mug","size":"1024x1024",`+
			`"images":[{"image_url":"`+ref+`"},{"image_url":"https://img.example.com/b.png?sig=s3cret"}],`+
			`"mask":{"image_url":"`+ref+`"}}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("edit: %d %s", resp.StatusCode, body)
		}
		want := core.ImageRequest{Prompt: "put the logo on the mug", Size: "1024x1024",
			Images: []core.MediaInput{{URL: ref}, {URL: "https://img.example.com/b.png?sig=s3cret"}},
			Mask:   &core.MediaInput{URL: ref}}
		if got := stub.calls(); len(got) != 1 || !reflect.DeepEqual(got[0].Req, want) {
			t.Fatalf("the stub got %+v", got)
		}
		row := oneRow(t, srv, resp)
		if row.Type != core.TypeImage || row.Usage.Units != 1 || row.CostUSD != 0.04 || !row.HasCapture {
			t.Fatalf("row %+v", row)
		}
		req, _ := mediaCapture(t, srv, row.ID)
		if strings.Contains(req, "base64") || strings.Contains(req, "s3cret") || strings.Contains(req, "image_url") {
			t.Errorf("the captured request holds an image: %s", req)
		}
		in := core.CapturedMedia{Role: "input", MIME: "image/png", Size: int64(len(png)), SHA256: sha256Hex(png)}
		wantMedia := []core.CapturedMedia{in, {Role: "input", Host: "img.example.com"}, in}
		if m := mediaList(t, req); !slices.Equal(m, wantMedia) {
			t.Errorf("request media %+v, want %+v", m, wantMedia)
		}
	})

	many := strings.TrimSuffix(strings.Repeat(`{"image_url":"`+ref+`"},`, core.MaxImageInputs+1), ",")
	for _, c := range []struct{ name, path, body, contentType, want string }{
		{"no images", "/v1/images/edits", `{"prompt":"p"}`, "", "images must be"},
		{"empty images", "/v1/images/edits", `{"prompt":"p","images":[]}`, "", "images must be"},
		{"too many", "/v1/images/edits", `{"prompt":"p","images":[` + many + `]}`, "", "images must be"},
		{"ftp url", "/v1/images/edits", `{"prompt":"p","images":[{"image_url":"ftp://h/a.png"}]}`, "", "images[0].image_url"},
		{"not an image", "/v1/images/edits", `{"prompt":"p","images":[{"image_url":"data:text/plain;base64,aGk="}]}`, "", "images[0].image_url"},
		{"file_id", "/v1/images/edits", `{"prompt":"p","images":[{"file_id":"file-1"}]}`, "", "images[0]"},
		{"bad mask", "/v1/images/edits", `{"prompt":"p","images":[{"image_url":"` + ref + `"}],"mask":"x"}`, "", "mask"},
		{"multipart", "/v1/images/edits", "--b--", "multipart/form-data; boundary=b", "send a JSON body"},
		{"images on generations", "/v1/images/generations", `{"prompt":"p","images":[{"image_url":"` + ref + `"}]}`, "", "/v1/images/edits"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var headers []string
			if c.contentType != "" {
				headers = []string{"Content-Type", c.contentType}
			}
			resp, body := call(c.path, c.body, headers...)
			if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) {
				t.Fatalf("%s: %d %s", c.name, resp.StatusCode, body)
			}
		})
	}
}
