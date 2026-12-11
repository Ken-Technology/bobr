// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/gif"
	"net/http"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// A GIF request goes to the vendor with its frames, and the animated GIF it answers comes back as one image, billed
// as one image unit.
func TestImageGIFAnswer(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	req := &core.ImageRequest{Prompt: "p", Size: "1024x1024", OutputFormat: "gif", FrameCount: 9, FrameDurationMs: 200}
	out, err := openai.New(http.DefaultClient).Image(context.Background(), target(fv), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Images) != 1 || out.Images[0].B64JSON == "" || out.Usage.Units != 1 || out.Usage.UnitKind != core.UnitImage {
		t.Fatalf("answer %+v", out)
	}
	data, err := base64.StdEncoding.DecodeString(out.Images[0].B64JSON)
	if err != nil || !bytes.HasPrefix(data, []byte("GIF89a")) {
		t.Fatalf("not a GIF: %v %q", err, data)
	}
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil || len(g.Image) != 2 {
		t.Fatalf("decode: %v, want 2 frames", err)
	}
	reqs := fv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	var got, want any
	if err := json.Unmarshal(reqs[0].Body, &got); err != nil {
		t.Fatalf("%v: %s", err, reqs[0].Body)
	}
	wantBody := `{"frame_count":9,"frame_duration_ms":200,"model":"small-1","output_format":"gif","prompt":"p","size":"1024x1024"}`
	_ = json.Unmarshal([]byte(wantBody), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body\n got %s\nwant %s", reqs[0].Body, wantBody)
	}
}
