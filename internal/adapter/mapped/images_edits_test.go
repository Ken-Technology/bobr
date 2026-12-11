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
