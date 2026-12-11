// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// deepInfraNative is the spec of testdata/deepinfra_native.json, the example in docs/adapters/mapped.md.
func deepInfraNative(t *testing.T) core.VendorSpec {
	t.Helper()
	raw, err := os.ReadFile("testdata/deepinfra_native.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.VendorSpec
	if err := decodeStrictBytes(raw, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

// TestDeepInfraNativeDocs keeps the deepinfra-native example in docs/adapters/mapped.md the spec these tests run.
func TestDeepInfraNativeDocs(t *testing.T) {
	page, err := os.ReadFile("../../../docs/adapters/mapped.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(page), "```yaml\nkind: vendor\nname: deepinfra-native\n")
	block, _, closed := strings.Cut(rest, "\n```")
	if !ok || !closed {
		t.Fatal("docs/adapters/mapped.md has no deepinfra-native yaml block")
	}
	var doc struct {
		Spec any `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(block), &doc); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc.Spec)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile("testdata/deepinfra_native.json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(file, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the docs example differs from testdata/deepinfra_native.json:\n docs     %v\n testdata %v", got, want)
	}
}

const (
	diAnswer  = `{"images": ["data:image/png;base64,aGk="], "nsfw_content_detected": [false], "inference_status": {"status": "succeeded", "cost": 0.0179}}`
	diFlagged = `{"images": ["data:image/png;base64,aGk="], "nsfw_content_detected": [true], "inference_status": {"status": "succeeded", "cost": 0.0179}}`
)

func diTarget(url string, spec core.VendorSpec) core.Target {
	tg := target(url, spec)
	tg.VendorModel = "black-forest-labs/FLUX-2-dev"
	return tg
}

func TestDeepInfraNativeExample(t *testing.T) {
	spec := deepInfraNative(t)
	if err := check(spec); err != nil {
		t.Fatalf("check: %v", err)
	}
	ctx := context.Background()
	edit := &core.ImageRequest{Prompt: "a mug", Size: "1024x768",
		Images: []core.MediaInput{{URL: "data:image/png;base64,cmVmMQ=="}, {URL: "https://img.example.com/b.png"}}}

	url, got := testVendor(t, 200, []byte(diAnswer))
	out, err := New(nil).Image(ctx, diTarget(url, spec), edit)
	if err != nil {
		t.Fatal(err)
	}
	r := got()[0]
	want := `{"height":768,"input_image_1":"data:image/png;base64,cmVmMQ==","input_image_2":"https://img.example.com/b.png","prompt":"a mug","width":1024}`
	if r.Method != "POST" || r.Path != "/v1/inference/black-forest-labs/FLUX-2-dev" || string(r.Body) != want ||
		r.Header.Get("Authorization") != "Bearer k-j" {
		t.Fatalf("sent %s %s %s %v", r.Method, r.Path, r.Body, r.Header)
	}
	if len(out.Images) != 1 || out.Images[0].B64JSON != "aGk=" || out.Usage.Units != 1 || out.Usage.UnitKind != core.UnitImage ||
		out.Usage.VendorCostUSD == nil || *out.Usage.VendorCostUSD != 0.0179 {
		t.Fatalf("answer %+v", out)
	}

	// A generation (no references) sends no input_image field and a default size.
	url, got = testVendor(t, 200, []byte(diAnswer))
	if _, err := New(nil).Image(ctx, diTarget(url, spec), &core.ImageRequest{Prompt: "a mug"}); err != nil {
		t.Fatal(err)
	}
	if b := string(got()[0].Body); b != `{"height":1024,"prompt":"a mug","width":1024}` {
		t.Fatalf("generation body %s", b)
	}

	// A size that is not WxH, such as the "auto" OpenAI clients send, gets the default size, not bad_request.
	for _, size := range []string{"auto", "1024", "x768", "1024x"} {
		url, got = testVendor(t, 200, []byte(diAnswer))
		if _, err := New(nil).Image(ctx, diTarget(url, spec), &core.ImageRequest{Prompt: "a mug", Size: size}); err != nil {
			t.Fatalf("size %q: %v", size, err)
		}
		if b := string(got()[0].Body); b != `{"height":1024,"prompt":"a mug","width":1024}` {
			t.Fatalf("size %q: body %s", size, b)
		}
	}

	// A flagged 200 is refused, with the refuse mapping's text as the message, and keeps what the vendor billed.
	url, _ = testVendor(t, 200, []byte(diFlagged))
	out, err = New(nil).Image(ctx, diTarget(url, spec), &core.ImageRequest{Prompt: "a mug"})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrRefused || ve.Message != "the vendor flagged the image as unsafe" || ve.HTTPStatus != 200 {
		t.Fatalf("flagged: %v", err)
	}
	if out == nil || out.Usage.VendorCostUSD == nil || *out.Usage.VendorCostUSD != 0.0179 || out.Usage.Units != 1 || len(out.Images) != 0 {
		t.Fatalf("flagged answer %+v", out)
	}

	// A moderated status is refused too, with no NSFW flags.
	url, _ = testVendor(t, 200, []byte(`{"images": [], "inference_status": {"status": "moderated", "cost": 0.01}}`))
	if _, err := New(nil).Image(ctx, diTarget(url, spec), &core.ImageRequest{Prompt: "a mug"}); !errors.As(err, &ve) || ve.Kind != core.ErrRefused {
		t.Fatalf("moderated: %v", err)
	}

	// An image answered by URL is left out; with none left the answer is empty_output.
	url, _ = testVendor(t, 200, []byte(`{"images": ["https://cdn.example.com/x.png"], "nsfw_content_detected": [false]}`))
	if _, err := New(nil).Image(ctx, diTarget(url, spec), &core.ImageRequest{Prompt: "a mug"}); !errors.As(err, &ve) || ve.Kind != core.ErrEmptyOutput {
		t.Fatalf("url answer: %v", err)
	}

	// 402 is billing; any other status follows the standard table.
	url, _ = testVendor(t, 402, []byte(`{"detail": {"error": "insufficient balance"}}`))
	if _, err := New(nil).Image(ctx, diTarget(url, spec), &core.ImageRequest{Prompt: "a mug"}); !errors.As(err, &ve) || ve.Kind != core.ErrBilling {
		t.Fatalf("402: %v", err)
	}
	url, _ = testVendor(t, 422, []byte(`{"detail": "input_image_5 is not allowed"}`))
	if _, err := New(nil).Image(ctx, diTarget(url, spec), &core.ImageRequest{Prompt: "a mug"}); !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest {
		t.Fatalf("422: %v", err)
	}
}

func TestRefuseSampleAndCheck(t *testing.T) {
	spec := deepInfraNative(t)
	results, err := RunSamples(context.Background(), spec, core.TypeImage)
	if err != nil || len(results) != 3 || !results[0].Passed || results[0].ErrorKind != "" ||
		!results[1].Passed || results[1].ErrorKind != "refused" || !results[2].Passed || results[2].ErrorKind != "billing" {
		t.Fatalf("samples %+v (%v)", results, err)
	}
	if u := results[1].Usage; u == nil || u.VendorCostUSD == nil || *u.VendorCostUSD != 0.0179 {
		t.Fatalf("refused sample usage %+v", u)
	}
	bad := spec
	m := bad.Mapping[core.TypeImage]
	m.Refuse = `{"x": 1}`
	bad.Mapping = map[core.OperationType]core.Mapping{core.TypeImage: m}
	if err := check(bad); err == nil || !strings.Contains(err.Error(), "mapping.image.refuse: must give a string") {
		t.Fatalf("check: %v", err)
	}

	// A refuse that gives a non-string at run time fails the sample on refuse.
	m.Refuse = `dyn(resp.body.nsfw_content_detected)`
	bad.Mapping = map[core.OperationType]core.Mapping{core.TypeImage: m}
	if err := check(bad); err == nil || !strings.Contains(err.Error(), "mapping.image.refuse: sample 1: must give a string") {
		t.Fatalf("check dyn: %v", err)
	}
}

// A refused sample runs no response, so a type with a refuse needs a 2xx sample the refuse lets stand: else a refuse
// that fires on every answer hides a broken response, and in production refuses every call while each is billed.
func TestCheckNeedsAnAnswerThatStands(t *testing.T) {
	const want = "mapping.image.refuse: needs a 2xx sample it does not refuse"
	withImage := func(spec core.VendorSpec, f func(m *core.Mapping)) core.VendorSpec {
		m := spec.Mapping[core.TypeImage]
		f(&m)
		spec.Mapping = map[core.OperationType]core.Mapping{core.TypeImage: m}
		return spec
	}

	always := withImage(deepInfraNative(t), func(m *core.Mapping) { m.Response, m.Refuse = `{"images": resp.body.no_such_key}`, `"always"` })
	if err := check(always); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("a refuse that fires on every sample: %v", err)
	}

	// The example without its standing sample: a refused 2xx sample and a 402, then the 402 alone.
	spec := deepInfraNative(t)
	spec.Samples = spec.Samples[1:]
	if err := check(spec); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("only a refused sample: %v", err)
	}
	spec.Samples = spec.Samples[1:]
	if err := check(spec); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("only a 402 sample: %v", err)
	}

	// With no refuse, the 402 alone checks the type.
	if err := check(withImage(spec, func(m *core.Mapping) { m.Refuse = "" })); err != nil {
		t.Fatalf("no refuse, only a 402 sample: %v", err)
	}

	// A standing sample that fails names its own field, not the missing standing sample.
	broken := withImage(deepInfraNative(t), func(m *core.Mapping) { m.Response = `{"images": resp.body.no_such_key}` })
	if err := check(broken); err == nil || !strings.Contains(err.Error(), "mapping.image.response: sample 1: ") || strings.Contains(err.Error(), want) {
		t.Fatalf("a broken response: %v", err)
	}
}

func TestModelPathPlaceholder(t *testing.T) {
	spec := withMapping(judgeX(t), func(m *core.Mapping) { m.Path = "/v1/{model_path}/score" })
	if err := check(spec); err != nil {
		t.Fatalf("check: %v", err)
	}
	for _, c := range []struct{ model, path string }{
		{"a/b", "/v1/a/b/score"},
		{"org/m 1", "/v1/org/m%201/score"},
		{"plain", "/v1/plain/score"},
	} {
		url, got := testVendor(t, 200, golden(t, "judgex_answer.json"))
		tg := target(url, spec)
		tg.VendorModel = c.model
		if _, err := New(nil).Evaluate(context.Background(), tg, evalReq(t)); err != nil {
			t.Fatal(err)
		}
		if p := got()[0].Path; p != c.path {
			t.Errorf("model %q: path %q, want %q", c.model, p, c.path)
		}
	}
	for _, bad := range []string{"a//b", "../x", "a/./b", "a/", ""} {
		url, got := testVendor(t, 200, golden(t, "judgex_answer.json"))
		tg := target(url, spec)
		tg.VendorModel = bad
		_, err := New(nil).Evaluate(context.Background(), tg, evalReq(t))
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || len(got()) != 0 {
			t.Errorf("model %q: %v, %d requests", bad, err, len(got()))
		}
	}
	spec = withMapping(judgeX(t), func(m *core.Mapping) { m.Path = "/v1/{region}/score" })
	if err := check(spec); err == nil || !strings.Contains(err.Error(), "the only placeholders are {model} and {model_path}") {
		t.Fatalf("check: %v", err)
	}
}
