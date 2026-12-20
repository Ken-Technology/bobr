// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "imagestub", Types: []core.OperationType{core.TypeImage}})
}

// imageCall is one request an imageStub got, and the vendor it went to.
type imageCall struct {
	Vendor string
	Req    core.ImageRequest
}

// imageStub is a test image adapter: it records each request and answers what the test set, by vendor.
type imageStub struct {
	base.Base
	mu     sync.Mutex
	got    []imageCall
	answer func(t core.Target) (*core.ImageResponse, error)
}

func (*imageStub) Name() string { return "imagestub" }

func (s *imageStub) Image(_ context.Context, t core.Target, req *core.ImageRequest) (*core.ImageResponse, error) {
	s.mu.Lock()
	s.got = append(s.got, imageCall{t.Vendor, *req})
	answer := s.answer
	s.mu.Unlock()
	return answer(t)
}

// set sets the answer and forgets the requests seen so far.
func (s *imageStub) set(answer func(t core.Target) (*core.ImageResponse, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got, s.answer = nil, answer
}

func (s *imageStub) calls() []imageCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

// imageModel is the spec of model img-s: stub-i1, then stub-i2, each in its own tier, priced per image. on is
// stub-i1's on map, as JSON; "" for none.
func imageModel(on string) string {
	first := `{"vendor":"stub-i1","vendor_model":"img-1"`
	if on != "" {
		first += `,"on":` + on
	}
	return `{"spec":{"types":["image"],"price":{"per_unit":0.04,"unit_kind":"image"},"route":[{"vendors":[` + first +
		`}]},{"vendors":[{"vendor":"stub-i2","vendor_model":"img-1"}]}]}}`
}

func TestImageRoute(t *testing.T) {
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
	call := func(body string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", "/v1/images/generations", body, core.HeaderOperation, "art.make")
	}
	one, two := []byte("\x89PNG\r\n\x1a\nfirst image"), []byte("\x89PNG\r\n\x1a\nsecond image, longer")
	twoImages := func(core.Target) (*core.ImageResponse, error) {
		return &core.ImageResponse{
			Images: []core.ImageData{{B64JSON: base64.StdEncoding.EncodeToString(one), RevisedPrompt: "a red cube, lit"},
				{B64JSON: base64.StdEncoding.EncodeToString(two)}},
			Usage: core.Usage{Units: 2, UnitKind: core.UnitImage, Facts: core.ImageFacts("1024x1024", "")}}, nil
	}
	urlImage := func(t core.Target) (*core.ImageResponse, error) {
		return &core.ImageResponse{Created: 1700000000, Images: []core.ImageData{{URL: "https://img.example.com/" + t.Vendor + "/a.png?sig=s3cret"}},
			Usage: core.Usage{Units: 1, UnitKind: core.UnitImage}}, nil
	}

	t.Run("b64_json images", func(t *testing.T) {
		stub.set(twoImages)
		resp, body := call(`{"model":"img-s","prompt":"a red cube","n":2,"size":"1024x1024","user":"u-1","moderation":"low"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("image: %d %s", resp.StatusCode, body)
		}
		if got := stub.calls(); len(got) != 1 || got[0].Vendor != "stub-i1" ||
			!reflect.DeepEqual(got[0].Req, core.ImageRequest{Prompt: "a red cube", N: 2, Size: "1024x1024", Moderation: "low", User: "u-1"}) {
			t.Fatalf("the stub got %+v", got)
		}
		var out struct {
			Created int64            `json:"created"`
			Data    []core.ImageData `json:"data"`
			Usage   json.RawMessage  `json:"usage"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		if out.Created <= 0 || len(out.Data) != 2 || out.Data[0].B64JSON != base64.StdEncoding.EncodeToString(one) ||
			out.Data[0].RevisedPrompt != "a red cube, lit" || out.Data[1].URL != "" || out.Usage != nil {
			t.Fatalf("answer %s", body)
		}
		row := oneRow(t, srv, resp)
		if row.Type != core.TypeImage || row.Usage.Units != 2 || row.CostUSD != 0.08 || !row.HasCapture ||
			!maps.Equal(row.Usage.Facts, map[string]string{"size": "1024x1024"}) {
			t.Fatalf("row %+v", row)
		}
		req, answer := mediaCapture(t, srv, row.ID)
		if req != `{"model":"img-s","prompt":"a red cube","n":2,"size":"1024x1024","moderation":"low","user":"u-1"}` {
			t.Errorf("captured request %s", req)
		}
		want := []core.CapturedMedia{
			{Role: "output", MIME: "image/png", Size: int64(len(one)), SHA256: sha256Hex(one)},
			{Role: "output", MIME: "image/png", Size: int64(len(two)), SHA256: sha256Hex(two)},
		}
		if m := mediaList(t, answer); !slices.Equal(m, want) {
			t.Errorf("answer media %+v, want %+v", m, want)
		}
		if strings.Contains(answer, "b64_json") || strings.Contains(answer, base64.StdEncoding.EncodeToString(one)) ||
			!strings.Contains(answer, `"revised_prompts":["a red cube, lit"]`) {
			t.Errorf("captured answer %s", answer)
		}
	})

	t.Run("URL images and the output format", func(t *testing.T) {
		stub.set(urlImage)
		resp, body := call(`{"prompt":"a blue cone","response_format":"url","output_format":"webp","quality":"high"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("image: %d %s", resp.StatusCode, body)
		}
		v := decode(t, body)
		if at(v, "created") != float64(1700000000) || at(v, "data") == nil || hasKey(v, "usage") {
			t.Fatalf("answer %s", body)
		}
		if d := v["data"].([]any)[0].(map[string]any); d["url"] != "https://img.example.com/stub-i1/a.png?sig=s3cret" || hasKey(d, "b64_json") {
			t.Errorf("data %v", d)
		}
		row := oneRow(t, srv, resp)
		_, answer := mediaCapture(t, srv, row.ID)
		if m := mediaList(t, answer); len(m) != 1 || m[0] != (core.CapturedMedia{Role: "output", Host: "img.example.com"}) {
			t.Errorf("answer media %+v", m)
		}
		if strings.Contains(answer, "s3cret") || strings.Contains(answer, "a.png") {
			t.Errorf("the captured answer holds the URL: %s", answer)
		}
	})

	t.Run("token usage", func(t *testing.T) {
		stub.set(func(core.Target) (*core.ImageResponse, error) {
			return &core.ImageResponse{Images: []core.ImageData{{B64JSON: "aGk="}},
				Usage: core.Usage{InputTokens: 12, CacheReadTokens: 8, CacheWriteTokens: 3, CacheWriteLongTokens: 2,
					OutputTokens: 4160, ReasoningTokens: 5, ImageOutputTokens: 4160, Units: 1, UnitKind: core.UnitImage}}, nil
		})
		resp, body := call(`{"prompt":"a cube","output_format":"jpeg"}`)
		// input_tokens counts the cache reads and writes bobr keeps apart, and output_tokens the reasoning tokens, as
		// the vendor counted them: 12+8+3+2 and 4160+5.
		if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "usage", "input_tokens") != float64(25) ||
			at(v, "usage", "output_tokens") != float64(4165) || at(v, "usage", "total_tokens") != float64(4190) {
			t.Fatalf("answer %d %s", resp.StatusCode, body)
		}
		_, answer := mediaCapture(t, srv, oneRow(t, srv, resp).ID)
		if m := mediaList(t, answer); len(m) != 1 || m[0].MIME != "image/jpeg" || m[0].Size != 2 {
			t.Errorf("answer media %+v", m)
		}
	})

	t.Run("broken base64 and an unknown output format", func(t *testing.T) {
		abcdef := base64.StdEncoding.EncodeToString([]byte("abcdef"))
		stub.set(func(core.Target) (*core.ImageResponse, error) {
			return &core.ImageResponse{Images: []core.ImageData{{B64JSON: abcdef + "!"}, {B64JSON: "aGk="}},
				Usage: core.Usage{Units: 2, UnitKind: core.UnitImage}}, nil
		})
		resp, body := call(`{"prompt":"a cube","output_format":"pn\u0001g"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("image: %d %s", resp.StatusCode, body)
		}
		// The broken image gets no size or hash (a partial decode would give "abcdef"'s), and an output format other
		// than png, jpeg or webp gives no MIME type.
		_, answer := mediaCapture(t, srv, oneRow(t, srv, resp).ID)
		want := []core.CapturedMedia{{Role: "output"}, {Role: "output", Size: 2, SHA256: sha256Hex([]byte("hi"))}}
		if m := mediaList(t, answer); !slices.Equal(m, want) {
			t.Errorf("answer media %+v, want %+v", m, want)
		}
	})

	t.Run("a key bound to a tenant", func(t *testing.T) {
		stub.set(urlImage)
		acme := tbNewKey(t, srv, acmeKeyBody)
		resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"prompt":"a cube"}`, rolesAs(acme, core.HeaderOperation, "art.make")...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("image as a bound key: %d %s", resp.StatusCode, body)
		}
		if row := oneRow(t, srv, resp); row.Tenant != "acme" {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("an image with no url and no b64_json", func(t *testing.T) {
		stub.set(func(core.Target) (*core.ImageResponse, error) {
			return &core.ImageResponse{Images: []core.ImageData{{URL: "https://img.example.com/a.png"}, {RevisedPrompt: "r"}},
				Usage: core.Usage{Units: 2, UnitKind: core.UnitImage}}, nil
		})
		resp, body := call(`{"prompt":"a cube"}`)
		wantOpenAIError(t, resp, body, http.StatusBadGateway, "bad_output", "")
		if !strings.Contains(string(body), "image 2 has no url and no b64_json") {
			t.Errorf("message %s", body)
		}
		// bad_output moves on to the next vendor, which answers the same.
		if rows := rowsOf(t, srv, resp); len(rows) != 2 || rows[0].ErrorKind != core.ErrBadOutput || rows[0].CostUSD != 0.08 {
			t.Errorf("rows %+v", rows)
		}
	})

	t.Run("no images", func(t *testing.T) {
		stub.set(func(core.Target) (*core.ImageResponse, error) { return &core.ImageResponse{}, nil })
		resp, body := call(`{"prompt":"a cube"}`)
		wantOpenAIError(t, resp, body, http.StatusBadGateway, "empty_output", "")
		if !strings.Contains(string(body), "the vendor answered no images") {
			t.Errorf("message %s", body)
		}
	})

	t.Run("refused bodies", func(t *testing.T) {
		stub.set(twoImages)
		for _, c := range []struct{ body, msg string }{
			{`"a cube"`, "the body must be a JSON object"},
			{`{"model":1,"prompt":"a cube"}`, "model must be a string"},
			{`{"prompt":""}`, "prompt must be a non-empty string"},
			{`{"n":1}`, "prompt must be a non-empty string"},
			{`{"prompt":"a cube","n":11}`, "n must be from 1 to 10"},
			{`{"prompt":"a cube","n":0}`, "n must be from 1 to 10"},
			{`{"prompt":"a cube","size":"` + strings.Repeat("9", 33) + `"}`, "size must be a string of at most 32 bytes"},
			{`{"prompt":"a cube","quality":7}`, "quality must be a string of at most 32 bytes"},
			{`{"prompt":"a cube","background":true}`, "background must be a string of at most 32 bytes"},
			{`{"prompt":"a cube","output_format":["png"]}`, "output_format must be a string of at most 32 bytes"},
			{`{"prompt":"a cube","response_format":"png"}`, "response_format must be url or b64_json"},
			{`{"prompt":"a cube","stream":true}`, "stream is not supported; bobr answers the whole image"},
			{`{"prompt":"a cube","partial_images":2}`, "stream is not supported; bobr answers the whole image"},
		} {
			resp, body := call(c.body)
			wantOpenAIError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
			if row := oneRow(t, srv, resp); row.Status != "refused" || row.Type != core.TypeImage {
				t.Errorf("%s: row %+v", c.body, row)
			}
		}
		if n := len(stub.calls()); n != 0 {
			t.Errorf("the stub was called %d times for refused bodies", n)
		}
		resp, body := call(`{"prompt":"a cube","stream":false,"partial_images":0,"style":"vivid","output_compression":80}`)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("ignored fields: %d %s", resp.StatusCode, body)
		}
	})

	t.Run("a timeout stops the call", func(t *testing.T) {
		stub.set(func(t core.Target) (*core.ImageResponse, error) {
			if t.Vendor == "stub-i1" {
				return nil, &core.VendorError{Kind: core.ErrTimeout, Message: "the vendor did not answer in time"}
			}
			return urlImage(t)
		})
		resp, body := call(`{"prompt":"a cube"}`)
		wantOpenAIError(t, resp, body, http.StatusGatewayTimeout, "timeout", "")
		if got := stub.calls(); len(got) != 1 || got[0].Vendor != "stub-i1" {
			t.Errorf("calls %+v; want stub-i1 only", got)
		}
		if rows := rowsOf(t, srv, resp); len(rows) != 1 || rows[0].ErrorKind != core.ErrTimeout {
			t.Errorf("rows %+v", rows)
		}
	})

	t.Run("a server error falls back", func(t *testing.T) {
		stub.set(func(t core.Target) (*core.ImageResponse, error) {
			if t.Vendor == "stub-i1" {
				return nil, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}
			}
			return urlImage(t)
		})
		resp, body := call(`{"prompt":"a cube"}`)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" || resp.Header.Get(core.HeaderVendor) != "stub-i2" {
			t.Fatalf("server error: %d %v %s", resp.StatusCode, resp.Header, body)
		}
		if got := stub.calls(); len(got) != 2 || got[1].Vendor != "stub-i2" {
			t.Errorf("calls %+v", got)
		}
	})

	t.Run("the route vendor's own timeout action wins", func(t *testing.T) {
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/img-s", imageModel(`{"timeout":"next_vendor"}`), core.HeaderReason, "test")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("model img-s: %d %s", resp.StatusCode, body)
		}
		stub.set(func(t core.Target) (*core.ImageResponse, error) {
			if t.Vendor == "stub-i1" {
				return nil, &core.VendorError{Kind: core.ErrTimeout}
			}
			return urlImage(t)
		})
		resp, body = call(`{"prompt":"a cube"}`)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" || resp.Header.Get(core.HeaderVendor) != "stub-i2" {
			t.Fatalf("timeout with next_vendor: %d %v %s", resp.StatusCode, resp.Header, body)
		}
		rows := rowsOf(t, srv, resp)
		slices.SortFunc(rows, func(a, b core.CallRow) int { return a.Attempt - b.Attempt })
		if len(rows) != 2 || rows[0].ErrorKind != core.ErrTimeout || rows[1].Status != "ok" || rows[1].Vendor != "stub-i2" {
			t.Errorf("rows %+v", rows)
		}
	})

	t.Run("a sensitive operation keeps no capture", func(t *testing.T) {
		stub.set(twoImages)
		srv.MustCLI(t, "op", "add", "art.secret", "--group", "art", "--type", "image", "--model", "img-s", "--sensitive")
		resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"prompt":"a private cube"}`, core.HeaderOperation, "art.secret")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("sensitive: %d %s", resp.StatusCode, body)
		}
		row := oneRow(t, srv, resp)
		if row.HasCapture || !row.Sensitive {
			t.Errorf("row %+v", row)
		}
		resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+row.ID+"/capture", "")
		wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	})
}

// Acceptance step 7: a model whose route vendor's adapter cannot serve its type is refused at write, and not
// written.
func TestAdapterTypesWriteCheck(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	stdout, stderr, code := srv.CLI(t, "model", "add", "judge-bad", "--type", "evaluation", "--tier", "fake-a")
	out := stdout + stderr
	if code == 0 || !strings.Contains(out, "fake-a") || !strings.Contains(out, "openai") || !strings.Contains(out, "evaluation") {
		t.Fatalf("model add judge-bad: exit %d\n%s", code, out)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/judge-bad", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("judge-bad: %d %s", resp.StatusCode, body)
	}
}
