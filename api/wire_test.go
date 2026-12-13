// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/adapter/wire"
	"github.com/Ken-Technology/bobr/internal/core"
)

// wireSchemas maps each schema api/wire.yaml defines to the Go type it describes, or for a shape only the wire
// protocol has to the JSON keys internal/adapter/wire writes or reads, as a literal list.
var wireSchemas = map[string]any{
	"WireModel":   []string{"model"},           // the field every wire request body adds
	"WireError":   []string{"error"},           // the error envelope, read by the adapter's classify
	"WireFailure": []string{"kind", "message"}, // the envelope's error object
	"TypeList":    wire.TypeList{},
	// The adapter's chatAnswer: core.Response without format and extra, which a strict decode refuses.
	"ChatAnswer": slices.DeleteFunc(jsonKeys(reflect.TypeOf(core.Response{})), func(k string) bool { return k == "format" || k == "extra" }),
	// The adapter's transcribeBody without model: the media as a URL or base64 bytes, and the parameters.
	"TranscribeRequest": []string{"url", "data", "mime", "name", "language", "prompt", "diarize", "response_format",
		"timestamp_granularities"},
	// core.TranscribeResponse without channels, and core.TranscribeSegment without channel: multichannel is not part
	// of the protocol yet. The adapter answers a multichannel request unavailable, before any call, and an answer
	// that holds channels bad_output.
	"TranscribeResponse": slices.DeleteFunc(jsonKeys(reflect.TypeOf(core.TranscribeResponse{})), func(k string) bool { return k == "channels" }),
	"TranscribeSegment":  slices.DeleteFunc(jsonKeys(reflect.TypeOf(core.TranscribeSegment{})), func(k string) bool { return k == "channel" }),
	"TranscribeWord":     core.TranscribeWord{},
	// core.SpeakRequest without voice_settings, which is not part of the protocol yet: the adapter answers a request
	// that sets it unavailable, before any call, so no speak body carries it.
	"SpeakRequest": slices.DeleteFunc(jsonKeys(reflect.TypeOf(core.SpeakRequest{})), func(k string) bool { return k == "voice_settings" }),
	"OCRRequest":   core.OCRRequest{}, "OCRDocument": core.OCRDocument{}, "OCRResponse": core.OCRResponse{}, "OCRPage": core.OCRPage{},
	// core.ImageRequest without images and mask, aspect_ratio, resolution, frame_count and frame_duration_ms: an edit
	// and those shapes are not part of the wire protocol, and the adapter answers a call with any of them unavailable
	// before it sends anything. Nor are output_compression, moderation, style and user, which the adapter leaves out
	// of the body.
	"ImageRequest": slices.DeleteFunc(jsonKeys(reflect.TypeOf(core.ImageRequest{})), func(k string) bool {
		return slices.Contains([]string{"images", "mask", "aspect_ratio", "resolution", "frame_count", "frame_duration_ms",
			"output_compression", "moderation", "style", "user"}, k)
	}),
	"ImageResponse": core.ImageResponse{}, "ImageData": core.ImageData{},
	"EvalResponse": core.EvalResponse{},
}

// wireVendorKinds are the error kinds a wire server may name: the adapter's vendorKinds.
var wireVendorKinds = []core.ErrorKind{core.ErrRateLimit, core.ErrServer, core.ErrTimeout, core.ErrEmptyOutput,
	core.ErrBadOutput, core.ErrBilling, core.ErrRefused, core.ErrAuth, core.ErrBadRequest, core.ErrContextLength,
	core.ErrUnavailable}

func loadWire(t *testing.T) *openapi3.T {
	t.Helper()
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile("wire.yaml")
	if err != nil {
		t.Fatalf("load wire.yaml: %v", err)
	}
	if err := doc.Validate(loader.Context, openapi3.EnableSchemaPatternValidation()); err != nil {
		t.Fatalf("validate wire.yaml: %v", err)
	}
	return doc
}

func TestWireSpec(t *testing.T) {
	data, err := os.ReadFile("wire.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// yaml.v3 rejects duplicate keys, which kin-openapi would silently merge.
	var raw struct {
		OpenAPI string `yaml:"openapi"`
		Info    struct {
			Version string `yaml:"version"`
		} `yaml:"info"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parse wire.yaml: %v", err)
	}
	if !strings.HasPrefix(raw.OpenAPI, "3.1.") || raw.Info.Version != wire.Version {
		t.Errorf("openapi %q, info.version %q; want 3.1.x and %q", raw.OpenAPI, raw.Info.Version, wire.Version)
	}
	if grep := regexp.MustCompile(`enum: \[`).Find(data); grep != nil {
		t.Error("wire.yaml writes an enum in flow style; write each value on its own line")
	}

	doc := loadWire(t)
	if !doc.IsOpenAPI31OrLater() {
		t.Error("kin-openapi does not read wire.yaml as OpenAPI 3.1")
	}
	if s := doc.Components.SecuritySchemes["bearerAuth"]; s == nil || s.Value.Type != "http" || s.Value.Scheme != "bearer" ||
		!strings.Contains(s.Value.Description, "key_header") || len(doc.Security) != 1 {
		t.Error("wire.yaml has no bearerAuth security scheme, used by default, whose description names key_header")
	}

	// Every path of the protocol, with its method, and no other.
	want := map[string]string{wire.StreamPath: "POST", wire.TypesPath: "GET"}
	for _, p := range wire.Paths {
		want[p] = "POST"
	}
	if got := doc.Paths.Len(); got != len(want) {
		t.Errorf("wire.yaml has %d paths, want %d", got, len(want))
	}
	opIDs := map[string]bool{}
	for path, method := range want {
		item := doc.Paths.Value(path)
		if item == nil || item.GetOperation(method) == nil || len(item.Operations()) != 1 {
			t.Errorf("%s %s: missing, or the path has another method", method, path)
			continue
		}
		op := item.GetOperation(method)
		if op.OperationID == "" || opIDs[op.OperationID] {
			t.Errorf("%s %s: operationId %q missing or repeated", method, path, op.OperationID)
		}
		opIDs[op.OperationID] = true
		params := append(slices.Clone(item.Parameters), op.Parameters...)
		wireP, testP := params.GetByInAndName("header", "X-Bobr-Wire"), params.GetByInAndName("header", wire.TestHeader)
		if wireP == nil || !wireP.Required || !reflect.DeepEqual(wireP.Schema.Value.Enum, []any{wire.Version}) {
			t.Errorf("%s %s: no required X-Bobr-Wire header of %q", method, path, wire.Version)
		}
		if testP == nil || testP.Required || !reflect.DeepEqual(testP.Schema.Value.Enum, []any{"rate_limit", "slow"}) {
			t.Errorf("%s %s: no optional X-Bobr-Wire-Test header of rate_limit or slow", method, path)
		}
		if (method == "POST") != (op.RequestBody != nil && op.RequestBody.Value.Required) {
			t.Errorf("%s %s: a POST takes a required body, a GET none", method, path)
		}
		ok, def := op.Responses.Status(200), op.Responses.Default()
		if ok == nil || ok.Value == nil || len(ok.Value.Content) != 1 {
			t.Errorf("%s %s: no 200 answer of one media type", method, path)
		}
		if def == nil || def.Ref != "#/components/responses/Error" {
			t.Errorf("%s %s: the default answer is not #/components/responses/Error", method, path)
		}
		var media string
		if ok != nil && ok.Value != nil {
			for m := range ok.Value.Content {
				media = m
			}
		}
		switch path {
		case wire.Paths[core.TypeSpeech]:
			if media != "audio/*" || ok.Value.Headers[wire.UsageHeader] == nil {
				t.Errorf("%s: the 200 answer is %q with no %s header; want audio/* and the header", path, media, wire.UsageHeader)
			}
		case wire.StreamPath:
			if media != "text/event-stream" {
				t.Errorf("%s: the 200 answer is %q, want text/event-stream", path, media)
			}
		default:
			if media != "application/json" {
				t.Errorf("%s: the 200 answer is %q, want application/json", path, media)
			}
		}
	}
	errResp := doc.Components.Responses["Error"]
	if errResp == nil || errResp.Value.Content["application/json"] == nil ||
		errResp.Value.Content["application/json"].Schema.Ref != "#/components/schemas/WireError" {
		t.Error("components/responses/Error is not application/json of WireError")
	}
	if f := doc.Components.Schemas["WireFailure"]; f != nil {
		desc := f.Value.Properties["kind"].Value.Description
		for _, k := range wireVendorKinds {
			if !strings.Contains(desc, "`"+string(k)+"`") {
				t.Errorf("WireFailure.kind's description does not list %s", k)
			}
		}
	}

	// A schema of openapi.yaml is referred to only when openapi_test.go checks it against its core type.
	for _, m := range regexp.MustCompile(`\./openapi\.yaml#/components/schemas/(\w+)`).FindAllSubmatch(data, -1) {
		if _, checked := coreSchemas[string(m[1])]; !checked {
			t.Errorf("wire.yaml refers to openapi.yaml's %s, which coreSchemas does not check; define it in wire.yaml", m[1])
		}
	}
	// Every schema wire.yaml defines matches its Go type, or its literal keys.
	for name := range doc.Components.Schemas {
		if _, ok := wireSchemas[name]; !ok {
			t.Errorf("wire.yaml defines %s, which wireSchemas does not list", name)
		}
	}
	for name, v := range wireSchemas {
		ref := doc.Components.Schemas[name]
		if ref == nil || ref.Value == nil {
			t.Errorf("wire.yaml has no schema %s", name)
			continue
		}
		got := mapKeys(ref.Value.Properties)
		want, ok := v.([]string)
		if !ok {
			want = jsonKeys(reflect.TypeOf(v))
		}
		want = slices.Clone(want)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("schema %s properties:\n got  %v\n want %v", name, got, want)
		}
	}
	if err := doc.Validate(context.Background()); err != nil {
		t.Errorf("validate: %v", err)
	}
}
