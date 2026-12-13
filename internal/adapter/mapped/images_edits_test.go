// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestImageEditsNeedReqImages(t *testing.T) {
	ctx := context.Background()
	edit := &core.ImageRequest{Prompt: "a mug", Images: []core.MediaInput{{URL: "data:image/png;base64,aGk="}}}
	spec := func(request string) core.VendorSpec {
		return core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{core.TypeImage: {
			Path: "/draw", Request: request, Response: `{"images": resp.body.data.map(d, {"b64_json": d.b64})}`}}}
	}

	url, got := testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
	_, err := New(nil).Image(ctx, target(url, spec(`{"prompt": req.prompt, "refs": req.images.map(i, i.url)}`)), edit)
	if err != nil || string(got()[0].Body) != `{"prompt":"a mug","refs":["data:image/png;base64,aGk="]}` {
		t.Fatalf("reads req.images: %v %s", err, got()[0].Body)
	}

	url, got = testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
	_, err = New(nil).Image(ctx, target(url, spec(`{"prompt": req.prompt}`)), edit)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent || len(got()) != 0 {
		t.Fatalf("no req.images: %v, %d requests", err, len(got()))
	}

	masked := *edit
	masked.Mask = &core.MediaInput{URL: "data:image/png;base64,aGk="}
	url, got = testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
	_, err = New(nil).Image(ctx, target(url, spec(`{"prompt": req.prompt, "refs": req.images.map(i, i.url)}`)), &masked)
	if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent || len(got()) != 0 {
		t.Fatalf("mask not read: %v, %d requests", err, len(got()))
	}

	// No image mapping at all: the same answer as a generation gets.
	url, got = testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
	_, err = New(nil).Image(ctx, target(url, core.VendorSpec{Adapter: core.AdapterMapped}), edit)
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || len(got()) != 0 {
		t.Fatalf("no image mapping: %v, %d requests", err, len(got()))
	}

	// A generation has no req.images or req.mask, so a mapping that serves both guards them with has(), as the
	// docs say: the edit sends its references and the mask, the generation neither.
	both := spec(`{"prompt": req.prompt, "refs": has(req.images) ? req.images.map(i, i.url) : [],` +
		` "mask": has(req.mask) ? req.mask.url : ""}`)
	for _, c := range []struct {
		req  *core.ImageRequest
		want string
	}{
		{&masked, `{"mask":"data:image/png;base64,aGk=","prompt":"a mug","refs":["data:image/png;base64,aGk="]}`},
		{&core.ImageRequest{Prompt: "a mug"}, `{"mask":"","prompt":"a mug","refs":[]}`},
	} {
		url, got = testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
		if _, err := New(nil).Image(ctx, target(url, both), c.req); err != nil || len(got()) != 1 || string(got()[0].Body) != c.want {
			t.Fatalf("guarded mapping: %v %+v", err, got())
		}
	}
}

// A call that sets aspect_ratio, resolution, frame_count or frame_duration_ms, or output_format gif, goes only to an
// image mapping whose request reads that req.* name; any other answers unavailable before a call, so nothing is
// dropped.
func TestImageShapeFieldsNeedMapping(t *testing.T) {
	ctx := context.Background()
	spec := func(request string) core.VendorSpec {
		return core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{core.TypeImage: {
			Path: "/draw", Request: request, Response: `{"images": resp.body.data.map(d, {"b64_json": d.b64})}`}}}
	}
	for field, req := range map[string]*core.ImageRequest{
		"req.aspect_ratio":      {Prompt: "p", AspectRatio: "3:2"},
		"req.resolution":        {Prompt: "p", Resolution: "1K"},
		"req.frame_count":       {Prompt: "p", OutputFormat: "gif", FrameCount: 9},
		"req.frame_duration_ms": {Prompt: "p", OutputFormat: "gif", FrameDurationMs: 200},
	} {
		url, got := testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
		tg := target(url, spec(`{"prompt": req.prompt, "format": req.output_format}`))
		_, err := New(nil).Image(ctx, tg, req)
		var ve *core.VendorError
		want := "bobr: vendor " + tg.Vendor + "'s image mapping reads no " + field
		if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != want || len(got()) != 0 {
			t.Fatalf("%s: %v, %d requests; want unavailable %q", field, err, len(got()), want)
		}
	}

	// output_format gif alone asks for the vendor's default frames: a mapping that reads no req.output_format would
	// send a still image's request, so it is unavailable too. Another output_format is no GIF ask, and is sent.
	for _, c := range []struct {
		request, format string
		want            string // the body sent; "" for unavailable, nothing sent
	}{
		{`{"prompt": req.prompt}`, "gif", ""},
		{`{"prompt": req.prompt}`, "GIF", ""},
		{`{"prompt": req.prompt}`, "png", `{"prompt":"p"}`},
		{`{"prompt": req.prompt, "format": req.output_format}`, "gif", `{"format":"gif","prompt":"p"}`},
	} {
		url, got := testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
		tg := target(url, spec(c.request))
		_, err := New(nil).Image(ctx, tg, &core.ImageRequest{Prompt: "p", OutputFormat: c.format})
		if c.want == "" {
			var ve *core.VendorError
			want := "bobr: vendor " + tg.Vendor + "'s image mapping reads no req.output_format"
			if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != want || len(got()) != 0 {
				t.Fatalf("%s on %s: %v, %d requests; want unavailable %q", c.format, c.request, err, len(got()), want)
			}
			continue
		}
		if err != nil || len(got()) != 1 || string(got()[0].Body) != c.want {
			t.Fatalf("%s on %s: %v %+v, want %s sent", c.format, c.request, err, got(), c.want)
		}
	}

	url, got := testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
	tg := target(url, spec(`{"prompt": req.prompt, "ar": req.aspect_ratio, "res": req.resolution}`))
	_, err := New(nil).Image(ctx, tg, &core.ImageRequest{Prompt: "p", AspectRatio: "3:2", Resolution: "1K"})
	if err != nil || len(got()) != 1 || string(got()[0].Body) != `{"ar":"3:2","prompt":"p","res":"1K"}` {
		t.Fatalf("reads req.aspect_ratio and req.resolution: %v %+v", err, got())
	}
}

// output_compression, moderation, style and user are req.* names a mapping may read, each absent when the caller did
// not set it. A mapping that reads none of them serves the call without them, as before bobr passed them on.
func TestImageOptionalFieldsMapped(t *testing.T) {
	ctx := context.Background()
	spec := func(request string) core.VendorSpec {
		return core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{core.TypeImage: {
			Path: "/draw", Request: request, Response: `{"images": resp.body.data.map(d, {"b64_json": d.b64})}`}}}
	}
	req := &core.ImageRequest{Prompt: "p", OutputFormat: "jpeg", OutputCompression: new(90), Moderation: "low", Style: "vivid", User: "u"}
	for _, c := range []struct{ request, want string }{
		{`{"prompt": req.prompt, "quality": int(req.output_compression), "mod": req.moderation, "style": req.style, "user": req.user}`,
			`{"mod":"low","prompt":"p","quality":90,"style":"vivid","user":"u"}`},
		{`{"prompt": req.prompt}`, `{"prompt":"p"}`},
		{`{"prompt": req.prompt, "has": [has(req.output_compression), has(req.moderation), has(req.style), has(req.user)]}`,
			`{"has":[true,true,true,true],"prompt":"p"}`},
	} {
		url, got := testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
		if _, err := New(nil).Image(ctx, target(url, spec(c.request)), req); err != nil || len(got()) != 1 || string(got()[0].Body) != c.want {
			t.Fatalf("%s: %v %+v, want %s", c.request, err, got(), c.want)
		}
	}
	url, got := testVendor(t, 200, []byte(`{"data": [{"b64": "aGk="}]}`))
	tg := target(url, spec(`{"prompt": req.prompt, "has": [has(req.output_compression), has(req.moderation), has(req.style), has(req.user)]}`))
	if _, err := New(nil).Image(ctx, tg, &core.ImageRequest{Prompt: "p"}); err != nil || string(got()[0].Body) != `{"has":[false,false,false,false],"prompt":"p"}` {
		t.Fatalf("unset: %v %+v", err, got())
	}
}
