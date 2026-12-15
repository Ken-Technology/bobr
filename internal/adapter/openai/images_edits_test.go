// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestImageEditsBody(t *testing.T) {
	srv, got := imageServer(t, 200, nil, imageOK)
	tg := imageTarget(srv, "gpt-image-1")
	tg.ExtraBody = map[string]json.RawMessage{"store": json.RawMessage("false")}
	req := &core.ImageRequest{Prompt: "p", Size: "1024x1024",
		Images: []core.MediaInput{{URL: "data:image/png;base64,aGk="}, {URL: "https://img.example.com/b.png"}},
		Mask:   &core.MediaInput{URL: "data:image/png;base64,bWFzaw=="}}
	out, err := New(srv.Client()).Image(context.Background(), tg, req)
	if err != nil || len(out.Images) != 1 {
		t.Fatalf("edit: %+v %v", out, err)
	}
	r := <-got
	if r.Path != "/v1/images/edits" {
		t.Fatalf("path %q", r.Path)
	}
	want := `{"model":"gpt-image-1","prompt":"p","size":"1024x1024","store":false,` +
		`"images":[{"image_url":"data:image/png;base64,aGk="},{"image_url":"https://img.example.com/b.png"}],` +
		`"mask":{"image_url":"data:image/png;base64,bWFzaw=="}}`
	if !imageJSONEqual(t, r.Body, []byte(want)) {
		t.Fatalf("body %s\nwant %s", r.Body, want)
	}

	// No images: the generation path, unchanged.
	srv, got = imageServer(t, 200, nil, imageOK)
	if _, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "gpt-image-1"), &core.ImageRequest{Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if r := <-got; r.Path != "/v1/images/generations" || !imageJSONEqual(t, r.Body, []byte(`{"model":"gpt-image-1","prompt":"p"}`)) {
		t.Fatalf("generation %s %s", r.Path, r.Body)
	}
}

// A dialect with image_inputs url sends an edit's images as {"url": ...}: one reference as image, several as images,
// as xAI's edits endpoint takes them.
func TestImageEditsURLInputs(t *testing.T) {
	for _, c := range []struct {
		name   string
		images []core.MediaInput
		want   string
	}{
		{"one reference", []core.MediaInput{{URL: "data:image/png;base64,aGk="}},
			`{"model":"grok-image","prompt":"p","aspect_ratio":"16:9","image":{"url":"data:image/png;base64,aGk="}}`},
		{"several references", []core.MediaInput{{URL: "data:image/png;base64,aGk="}, {URL: "https://img.example.com/b.png"}},
			`{"model":"grok-image","prompt":"p","aspect_ratio":"16:9",` +
				`"images":[{"url":"data:image/png;base64,aGk="},{"url":"https://img.example.com/b.png"}]}`},
	} {
		srv, got := imageServer(t, 200, nil, imageOK)
		tg := imageTarget(srv, "grok-image")
		tg.Dialect.ImageInputs = core.DialectURL
		req := &core.ImageRequest{Prompt: "p", AspectRatio: "16:9", Images: c.images}
		if _, err := New(srv.Client()).Image(context.Background(), tg, req); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if r := <-got; r.Path != "/v1/images/edits" || !imageJSONEqual(t, r.Body, []byte(c.want)) {
			t.Fatalf("%s: %s %s\nwant %s", c.name, r.Path, r.Body, c.want)
		}
	}
}

// A dialect with image_inputs url takes no mask: the edit is refused before anything is sent, unavailable and
// declined mask, so the route tries its next vendor.
func TestImageEditsURLInputsRefuseMask(t *testing.T) {
	srv, got := imageServer(t, 200, nil, imageOK)
	tg := imageTarget(srv, "grok-image")
	tg.Dialect.ImageInputs = core.DialectURL
	req := &core.ImageRequest{Prompt: "p", Images: []core.MediaInput{{URL: "data:image/png;base64,aGk="}},
		Mask: &core.MediaInput{URL: "data:image/png;base64,bWFzaw=="}}
	_, err := New(srv.Client()).Image(context.Background(), tg, req)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Declined != "mask" {
		t.Fatalf("err = %#v, want unavailable, not sent, declined mask", err)
	}
	select {
	case r := <-got:
		t.Fatalf("sent %s %s", r.Path, r.Body)
	default:
	}
}
