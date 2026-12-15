// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

const evalTestKey = "k-wire-s3cret"

func evalRequest() *core.EvalRequest {
	return &core.EvalRequest{
		Items: []core.EvalItem{
			{ID: "c1", Text: "Acme sells payroll software to mid-size firms."},
			{ID: "c2", JSON: json.RawMessage(`{"name":"Bob's Bakery","founded":1998}`)},
		},
		Questions: []core.EvalQuestion{
			{ID: "b2b", Kind: core.EvalBoolean, Instructions: "Does the company sell to businesses?"},
			{ID: "size", Kind: core.EvalChoice, Instructions: "Company size", Options: []string{"small", "mid", "large"}},
			{ID: "intent", Kind: core.EvalScore, Instructions: "Buying intent", Levels: []string{"low", "medium", "high"}},
		},
		Extra: json.RawMessage(`{"temperature":0}`),
	}
}

func evalTarget(baseURL string) core.Target {
	return core.Target{Project: "demo", Model: "judge-1", Vendor: "fake-w1", Adapter: "wire", BaseURL: baseURL,
		APIKey: evalTestKey, VendorModel: "judge-v1"}
}

func TestEvalWireAdapter(t *testing.T) {
	fake := fakevendor.Start(t)
	fake.Key = evalTestKey
	ad := New(outbound.NewClient(false))
	ctx := context.Background()

	tg := evalTarget(fake.URL + "/wire/")
	tg.VendorSpec.Query = map[string]string{"api-version": "2026-01"}
	tg.Headers = map[string]string{"X-Team": "red", "Authorization": "Bearer not-the-key"}
	resp, err := ad.Evaluate(ctx, tg, evalRequest())
	if err != nil {
		t.Fatal(err)
	}
	got := fake.Requests()[0]
	if got.Method != http.MethodPost || got.Path != "/wire/evaluate" || got.Query != "api-version=2026-01" {
		t.Fatalf("request %s %s?%s", got.Method, got.Path, got.Query)
	}
	if got.Header.Get("Authorization") != "Bearer "+evalTestKey || got.Header.Get("X-Bobr-Wire") != "1" ||
		got.Header.Get("X-Team") != "red" || got.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", got.Header)
	}
	var sent struct {
		Model     string              `json:"model"`
		Items     []core.EvalItem     `json:"items"`
		Questions []core.EvalQuestion `json:"questions"`
		Extra     map[string]any      `json:"extra"`
	}
	if err := json.Unmarshal(got.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Model != "judge-v1" || len(sent.Items) != 2 || sent.Items[0].Text != evalRequest().Items[0].Text ||
		len(sent.Questions) != 3 || sent.Extra["temperature"] != float64(0) {
		t.Fatalf("body %s", got.Body)
	}

	if resp.ProbabilitySource != core.ProbabilityVendor || len(resp.Verdicts) != 2 ||
		resp.Usage.Units != 600 || resp.Usage.UnitKind != core.UnitVendorUnit {
		t.Fatalf("answer %+v", resp)
	}
	if err := core.CheckEval(evalRequest(), resp); err != nil {
		t.Fatalf("the fake's default answer fails the check: %v", err)
	}
	if a := resp.Verdicts[0].Answers[1]; a.Choice != "small" || *a.Confidence != 0.7 {
		t.Fatalf("choice answer %+v", a)
	}

	// key_header carries the bare key.
	tg = evalTarget(fake.URL + "/wire")
	tg.KeyHeader = "X-Judge-Key"
	if _, err := ad.Evaluate(ctx, tg, evalRequest()); err != nil {
		t.Fatal(err)
	}
	got = fake.Requests()[1]
	if got.Header.Get("X-Judge-Key") != evalTestKey || got.Header.Get("Authorization") != "" || got.Query != "" {
		t.Fatalf("key_header request: %v ?%s", got.Header, got.Query)
	}

	// tenancy: a privacy claim's body fields are added; a field bobr wrote with the same value meets the claim.
	tg = evalTarget(fake.URL + "/wire")
	tg.ExtraBody = map[string]json.RawMessage{"store": json.RawMessage("false"), "model": json.RawMessage(`"judge-v1"`)}
	if _, err := ad.Evaluate(ctx, tg, evalRequest()); err != nil {
		t.Fatal(err)
	}
	var withExtra map[string]any
	_ = json.Unmarshal(fake.Requests()[2].Body, &withExtra)
	if withExtra["store"] != false || withExtra["model"] != "judge-v1" {
		t.Fatalf("extra body %s", fake.Requests()[2].Body)
	}
}

func TestEvalWireErrors(t *testing.T) {
	fake := fakevendor.Start(t)
	fake.Key = evalTestKey
	// bare answers /<status>/evaluate with that status and no body.
	bare := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/evaluate"))
		w.WriteHeader(status)
	}))
	defer bare.Close()
	ad := New(outbound.NewClient(false))
	ctx := context.Background()
	call := func(baseURL string, r ...fakevendor.Reply) *core.VendorError {
		t.Helper()
		fake.Script(r...)
		resp, err := ad.Evaluate(ctx, evalTarget(baseURL), evalRequest())
		var ve *core.VendorError
		if !errors.As(err, &ve) || resp != nil {
			t.Fatalf("err %v, resp %v; want a *core.VendorError and no answer", err, resp)
		}
		if strings.Contains(ve.Error(), evalTestKey) || strings.Contains(ve.Error(), "127.0.0.1") {
			t.Fatalf("the message holds the key or the address: %v", ve)
		}
		return ve
	}
	want := func(ve *core.VendorError, kind core.ErrorKind, status int, msg string) {
		t.Helper()
		if ve.Kind != kind || ve.HTTPStatus != status || (msg != "" && ve.Message != msg) {
			t.Fatalf("%+v, want kind %s status %d message %q", ve, kind, status, msg)
		}
	}
	wireURL := fake.URL + "/wire"

	ve := call(wireURL, fakevendor.Reply{Status: 429, RetryAfter: "2", Body: `{"error":{"kind":"rate_limit","message":"slow down"}}`})
	want(ve, core.ErrRateLimit, 429, "slow down")
	if ve.RetryAfter != 2*time.Second {
		t.Fatalf("retry after %v", ve.RetryAfter)
	}
	ve = call(wireURL, fakevendor.Reply{Status: 503, Body: `{"error":{"kind":"budget","message":"over budget"}}`})
	want(ve, core.ErrServer, 503, "over budget") // a bobr-only kind is ignored
	ve = call(wireURL, fakevendor.Reply{Status: 400, Body: `{"error":{"kind":"context_length","message":"too long\nby far"}}`})
	want(ve, core.ErrContextLength, 400, "too longby far")
	ve = call(wireURL, fakevendor.Reply{Status: 400, Body: `{"error":{"message":"` + strings.Repeat("é", 300) + `"}}`})
	want(ve, core.ErrBadRequest, 400, strings.Repeat("é", 250)) // cut to 500 bytes
	ve = call(wireURL, fakevendor.Reply{Status: 500})           // the fake's own envelope
	want(ve, core.ErrServer, 500, "fake vendor error")

	for status, kind := range map[int]core.ErrorKind{504: core.ErrTimeout, 408: core.ErrTimeout, 404: core.ErrUnavailable,
		401: core.ErrAuth, 403: core.ErrAuth, 422: core.ErrBadRequest, 500: core.ErrServer, 502: core.ErrServer} {
		want(call(bare.URL+"/"+strconv.Itoa(status)), kind, status, "HTTP "+strconv.Itoa(status))
	}

	ve = call(wireURL, fakevendor.Reply{Body: `{"verdicts":[],"usage":{"units":1},"note":"x"}`})
	want(ve, core.ErrBadOutput, 200, `bobr: the wire answer does not match the protocol: json: unknown field "note"`)
	ve = call(wireURL, fakevendor.Reply{Body: `{"verdicts":[],"usage":{}} {}`})
	want(ve, core.ErrBadOutput, 200, "bobr: the wire answer does not match the protocol: data after the JSON value")
	ve = call(wireURL, fakevendor.Reply{Body: `{"verdicts":[],"usage":{},"` + strings.Repeat("n", 100_000) + `":1}`})
	if prefix := "bobr: the wire answer does not match the protocol: json: unknown field "; ve.Kind != core.ErrBadOutput ||
		!strings.HasPrefix(ve.Message, prefix) || len(ve.Message) > len("bobr: the wire answer does not match the protocol: ")+300 {
		t.Fatalf("a long decode error is not cut: kind %s, %d bytes", ve.Kind, len(ve.Message))
	}

	old := maxAnswer
	maxAnswer = 64
	ve = call(wireURL, fakevendor.Reply{Body: `{"verdicts":[],"usage":{"units":1,"unit_kind":"vendor_unit"},"x":"` + strings.Repeat("a", 64) + `"}`})
	maxAnswer = old
	want(ve, core.ErrBadOutput, 200, "bobr: the wire answer is larger than 32 MiB")

	// A wrong key: the fake answers 401 in the wire envelope.
	tg := evalTarget(wireURL)
	tg.APIKey = "k-wrong-s3cret"
	_, err := ad.Evaluate(ctx, tg, evalRequest())
	var auth *core.VendorError
	if !errors.As(err, &auth) || auth.Kind != core.ErrAuth || auth.HTTPStatus != 401 || strings.Contains(auth.Error(), "s3cret") {
		t.Fatalf("wrong key: %v", err)
	}

	// No vendor listens: server_error with fixed text.
	ve = call("http://127.0.0.1:1/wire")
	want(ve, core.ErrServer, 0, "bobr: the wire vendor could not be reached")
	// A deadline that passes: timeout.
	tctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	fake.Script(fakevendor.Reply{Delay: time.Second})
	_, err = ad.Evaluate(tctx, evalTarget(wireURL), evalRequest())
	if !errors.As(err, &ve) || ve.Kind != core.ErrTimeout {
		t.Fatalf("deadline: %v", err)
	}
}

// tenancy: a privacy claim's headers and body fields reach a wire vendor.
func TestEvalWireSendsPrivacyClaim(t *testing.T) {
	fake := fakevendor.Start(t)
	fake.Key = evalTestKey
	tg := evalTarget(fake.URL + "/wire")
	tg.Headers = map[string]string{"X-Zero-Retention": "on"}
	tg.ExtraBody = map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}
	if _, err := New(outbound.NewClient(false)).Evaluate(context.Background(), tg, evalRequest()); err != nil {
		t.Fatal(err)
	}
	got := fake.Requests()[0]
	var body map[string]any
	_ = json.Unmarshal(got.Body, &body)
	if got.Header.Get("X-Zero-Retention") != "on" || body["zdr"] != true {
		t.Fatalf("headers %v body %s", got.Header, got.Body)
	}
}

// tenancy: a claim's body field that the wire body already holds must hold the same JSON value. Another value, such
// as a caller's own extra where the claim sets extra, fails closed with kind privacy, and nothing is sent: on the
// decoded paths (post) and on the streamed ones (send). A security rule.
func TestWireRefusesAClaimTheBodyContradicts(t *testing.T) {
	fake := fakevendor.Start(t)
	fake.Key = evalTestKey
	ad := New(outbound.NewClient(false))
	ctx := context.Background()

	tg := evalTarget(fake.URL + "/wire")
	tg.ExtraBody = map[string]json.RawMessage{"extra": json.RawMessage(`{"zdr":true}`)}
	_, err := ad.Evaluate(ctx, tg, evalRequest()) // the caller sends extra {"temperature":0}
	ve := vendorErr(t, err)
	want := "bobr: the wire request writes extra, which a privacy claim sets to another value: the call was not sent"
	if ve.Kind != core.ErrPrivacy || ve.Message != want || !ve.NotSent {
		t.Fatalf("kind %s message %q not sent %v, want privacy %q, not sent: its row is refused", ve.Kind, ve.Message, ve.NotSent, want)
	}
	if n := len(fake.Requests()); n != 0 {
		t.Fatalf("%d requests sent, want none", n)
	}

	// The same value, keys in another order, meets the claim: sent once.
	tg.ExtraBody = map[string]json.RawMessage{"extra": json.RawMessage(`{ "temperature": 0 }`)}
	if _, err := ad.Evaluate(ctx, tg, evalRequest()); err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	_ = json.Unmarshal(fake.Requests()[0].Body, &body)
	if string(body["extra"]) != `{"temperature":0}` {
		t.Fatalf("extra on the wire %s", body["extra"])
	}

	// A stream goes through send: the same rule.
	srv, g := wireServer(t, sse("data: [DONE]\n\n"))
	st := testTarget(srv.URL, "chat-v1")
	st.ExtraBody = map[string]json.RawMessage{"model": json.RawMessage(`"other"`)}
	s, err := ad.ChatStream(ctx, st, chatRequest())
	if s != nil {
		_ = s.Close()
	}
	if ve := vendorErr(t, err); ve.Kind != core.ErrPrivacy || !ve.NotSent {
		t.Fatalf("stream: kind %s (%s) not sent %v, want privacy, not sent", ve.Kind, ve.Message, ve.NotSent)
	}
	if method, _, _, _ := g.get(); method != "" {
		t.Fatal("stream: a request was sent")
	}
}

// TestEvalWireEncodeEval: EncodeEval builds the body Evaluate posts, byte for byte, the whole request with the vendor
// model, and sends nothing. A met privacy claim's body fields, which only the attempt's target carries, stay out.
func TestEvalWireEncodeEval(t *testing.T) {
	fake := fakevendor.Start(t)
	fake.Key = evalTestKey
	ad := New(outbound.NewClient(false))
	tg := evalTarget(fake.URL + "/wire/")
	body, err := ad.EncodeEval(context.Background(), tg, evalRequest())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(fake.Requests()); n != 0 {
		t.Fatalf("EncodeEval sent %d requests", n)
	}
	if _, err := ad.Evaluate(context.Background(), tg, evalRequest()); err != nil {
		t.Fatal(err)
	}
	if sent := fake.Requests(); len(sent) != 1 || string(sent[0].Body) != string(body) {
		t.Fatalf("sent %+v, want the encoded body %s", sent, body)
	}
	tg.ExtraBody = map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}
	if claimed, err := ad.EncodeEval(context.Background(), tg, evalRequest()); err != nil || string(claimed) != string(body) {
		t.Fatalf("with a claim: %s %v, want %s", claimed, err, body)
	}
}
