// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The only AWS credentials in tests are AWS's published examples.
const (
	sigV4TestAKID   = "AKIDEXAMPLE"
	sigV4TestSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	sigV4TestKey    = `{"access_key_id":"` + sigV4TestAKID + `","secret_access_key":"` + sigV4TestSecret + `"}`
	sigV4TestURL    = "https://bedrock-runtime.us-east-1.amazonaws.com/model/anthropic.claude-x-v1%3A0/converse"
	// sigV4TestSignature is the signature of sigV4TestRequest at sigV4TestTime, recorded once from signSigV4,
	// checked by hand against a SigV4 computation outside Go (the canonical path double-escaped, %253A), and checked
	// against the SDK's signer called directly in TestSigV4SignsTheRequest.
	sigV4TestSignature = "0e047b3d223c5eaec9e2c510aa531e179768e4807d9adbb844057000a706d825"
)

var sigV4TestTime = time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)

// sigV4TestFixTime fixes sigV4Now at sigV4TestTime for the test.
func sigV4TestFixTime(t *testing.T) {
	t.Helper()
	old := sigV4Now
	sigV4Now = func() time.Time { return sigV4TestTime }
	t.Cleanup(func() { sigV4Now = old })
}

// sigV4TestRequest is a POST of {"a":1} to the Converse URL of anthropic.claude-x-v1:0, with Content-Type set.
func sigV4TestRequest(t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequest("POST", sigV4TestURL, strings.NewReader(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

// sigV4TestTarget is an aws_sigv4 target in us-east-1 with the AWS example key.
func sigV4TestTarget() core.Target {
	return core.Target{Vendor: "fake-br", Adapter: "bedrock", APIKey: sigV4TestKey,
		VendorSpec: core.VendorSpec{Adapter: "bedrock", Auth: core.AuthSigV4, Region: "us-east-1"}}
}

func TestSigV4CheckSecret(t *testing.T) {
	spec := core.VendorSpec{Adapter: "bedrock", Auth: core.AuthSigV4, Region: "us-east-1"}
	pretty := "{\n  \"access_key_id\": \"AKIDEXAMPLE\",\n  \"secret_access_key\": \"" + sigV4TestSecret + "\"\n}\n"
	got, err := checkSigV4Secret(spec, []byte(pretty))
	if err != nil || string(got) != sigV4TestKey {
		t.Fatalf("pretty key: %q, %v; want %q", got, err, sigV4TestKey)
	}
	withToken := `{"access_key_id": "AKIDEXAMPLE", "secret_access_key": "` + sigV4TestSecret + `", "session_token": "tok"}`
	got, err = checkSigV4Secret(spec, []byte(withToken))
	if want := `{"access_key_id":"AKIDEXAMPLE","secret_access_key":"` + sigV4TestSecret + `","session_token":"tok"}`; err != nil || string(got) != want {
		t.Fatalf("key with a session token: %q, %v; want %q", got, err, want)
	}

	for _, tc := range []struct{ name, secret, msg string }{
		{"not JSON", sigV4TestSecret, "the AWS key must be a JSON object with access_key_id and secret_access_key"},
		{"an array", `["` + sigV4TestSecret + `"]`, "the AWS key must be a JSON object with access_key_id and secret_access_key"},
		{"null", `null`, "the AWS key must be a JSON object with access_key_id and secret_access_key"},
		{"a number field", `{"access_key_id": 1, "secret_access_key": "` + sigV4TestSecret + `"}`, "the AWS key must be a JSON object with access_key_id and secret_access_key"},
		{"trailing data", sigV4TestKey + ` {}`, "the AWS key must be a JSON object with access_key_id and secret_access_key"},
		{"unknown field", `{"access_key_id": "A", "secret_access_key": "` + sigV4TestSecret + `", "region": "x"}`, `unknown field "region" in the AWS key`},
		{"long unknown field", `{"` + strings.Repeat("é", 50) + `": 1}`, `unknown field "` + strings.Repeat("é", 40) + `" in the AWS key`},
		{"no access_key_id", `{"secret_access_key": "` + sigV4TestSecret + `"}`, "access_key_id is required"},
		{"empty access_key_id", `{"access_key_id": "", "secret_access_key": "` + sigV4TestSecret + `"}`, "access_key_id is required"},
		{"no secret_access_key", `{"access_key_id": "AKIDEXAMPLE"}`, "secret_access_key is required"},
	} {
		got, err := checkSigV4Secret(spec, []byte(tc.secret))
		if got != nil || err == nil || err.Error() != tc.msg || !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: %q, %v; want the error %q wrapping ErrInvalid", tc.name, got, err, tc.msg)
			continue
		}
		if strings.Contains(err.Error(), sigV4TestSecret) || strings.Contains(err.Error(), "EXAMPLEKEY") {
			t.Errorf("%s: the error %q holds the secret", tc.name, err)
		}
	}
}

func TestSigV4SignsTheRequest(t *testing.T) {
	sigV4TestFixTime(t)
	req := sigV4TestRequest(t)
	if err := signSigV4(context.Background(), http.DefaultClient, req, sigV4TestTarget()); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(`{"a":1}`))
	hash := hex.EncodeToString(sum[:])
	if got := req.Header.Get("X-Amz-Date"); got != "20150830T123600Z" {
		t.Errorf("X-Amz-Date = %q", got)
	}
	if got := req.Header.Get("X-Amz-Content-Sha256"); got != hash {
		t.Errorf("X-Amz-Content-Sha256 = %q, want %q", got, hash)
	}
	authz := req.Header.Get("Authorization")
	const prefix = "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/bedrock/aws4_request, SignedHeaders="
	if !strings.HasPrefix(authz, prefix) {
		t.Fatalf("Authorization = %q, want the prefix %q", authz, prefix)
	}
	signed, signature := sigV4TestParts(t, authz)
	if signed != "content-length;content-type;host;x-amz-content-sha256;x-amz-date" {
		t.Errorf("SignedHeaders = %q", signed)
	}
	if req.Header.Get("X-Amz-Security-Token") != "" {
		t.Error("X-Amz-Security-Token is set with no session token")
	}

	// The SDK's signer, called directly on the same request with the same inputs, gives the same signature.
	direct := sigV4TestRequest(t)
	direct.Header.Set("X-Amz-Content-Sha256", hash)
	creds := aws.Credentials{AccessKeyID: sigV4TestAKID, SecretAccessKey: sigV4TestSecret}
	if err := v4.NewSigner().SignHTTP(context.Background(), creds, direct, hash, "bedrock", "us-east-1", sigV4TestTime); err != nil {
		t.Fatal(err)
	}
	if want := direct.Header.Get("Authorization"); authz != want {
		t.Errorf("Authorization = %q, the SDK called directly gives %q", authz, want)
	}
	if signature != sigV4TestSignature {
		t.Errorf("Signature = %s, recorded %s", signature, sigV4TestSignature)
	}

	// The escaped model id stays escaped, and the body is still there to send.
	if got := req.URL.EscapedPath(); got != "/model/anthropic.claude-x-v1%3A0/converse" {
		t.Errorf("the path is %q after signing", got)
	}
	body, err := io.ReadAll(req.Body)
	if err != nil || string(body) != `{"a":1}` {
		t.Errorf("the body reads %q, %v after signing", body, err)
	}
}

func TestSigV4SessionTokenAndService(t *testing.T) {
	sigV4TestFixTime(t)
	target := sigV4TestTarget()
	target.APIKey = `{"access_key_id":"AKIDEXAMPLE","secret_access_key":"` + sigV4TestSecret + `","session_token":"tok-1"}`
	target.VendorSpec.Service = "bedrock-runtime"
	req := sigV4TestRequest(t)
	if err := signSigV4(context.Background(), http.DefaultClient, req, target); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("X-Amz-Security-Token"); got != "tok-1" {
		t.Errorf("X-Amz-Security-Token = %q", got)
	}
	authz := req.Header.Get("Authorization")
	if !strings.Contains(authz, "/us-east-1/bedrock-runtime/aws4_request,") {
		t.Errorf("Authorization = %q, want the service bedrock-runtime in the scope", authz)
	}
	if signed, _ := sigV4TestParts(t, authz); !strings.Contains(";"+signed+";", ";x-amz-security-token;") {
		t.Errorf("SignedHeaders = %q, want x-amz-security-token", signed)
	}

	// A request with no body is signed with the hash of the empty string.
	get, err := http.NewRequest("GET", "https://bedrock-runtime.us-east-1.amazonaws.com/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := signSigV4(context.Background(), http.DefaultClient, get, sigV4TestTarget()); err != nil {
		t.Fatal(err)
	}
	if got := get.Header.Get("X-Amz-Content-Sha256"); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("the hash of no body is %q", got)
	}
}

func TestSigV4Refusals(t *testing.T) {
	sigV4TestFixTime(t)
	noRegion := sigV4TestTarget()
	noRegion.VendorSpec.Region = ""
	notKey := sigV4TestTarget()
	notKey.APIKey = sigV4TestSecret
	for _, tc := range []struct {
		name   string
		target core.Target
		msg    string
	}{
		{"no region", noRegion, "bobr: vendor fake-br uses aws_sigv4 and has no region"},
		{"not an AWS key", notKey, "bobr: the vendor's secret is not an AWS key"},
	} {
		req := sigV4TestRequest(t)
		err := signSigV4(context.Background(), http.DefaultClient, req, tc.target)
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != tc.msg {
			t.Errorf("%s: %v, want server_error %q", tc.name, err, tc.msg)
		}
		if strings.Contains(err.Error(), "EXAMPLEKEY") {
			t.Errorf("%s: the error %q holds the secret", tc.name, err)
		}
		for _, h := range []string{"Authorization", "X-Amz-Date", "X-Amz-Content-Sha256", "X-Amz-Security-Token"} {
			if req.Header.Get(h) != "" {
				t.Errorf("%s: %s is set", tc.name, h)
			}
		}
	}
}

func TestSigV4Registered(t *testing.T) {
	if !core.KnownAuth("aws_sigv4") {
		t.Fatal("aws_sigv4 is not a known auth mode")
	}
	spec := core.VendorSpec{Adapter: "bedrock", Auth: "aws_sigv4", Region: "us-east-1"}
	if _, err := core.CheckSecret(spec, []byte(`{"x": 1}`)); err == nil || !errors.Is(err, core.ErrInvalid) {
		t.Errorf("CheckSecret of {\"x\": 1} = %v, want a refusal", err)
	}
	if got, err := core.CheckSecret(spec, []byte(" "+sigV4TestKey+"\n")); err != nil || !bytes.Equal(got, []byte(sigV4TestKey)) {
		t.Errorf("CheckSecret of the key = %q, %v", got, err)
	}
	// Apply signs with the mode.
	sigV4TestFixTime(t)
	req := sigV4TestRequest(t)
	if err := Apply(context.Background(), http.DefaultClient, req, sigV4TestTarget()); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(req.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") {
		t.Errorf("Apply set Authorization %q", req.Header.Get("Authorization"))
	}
}

// sigV4TestParts returns the SignedHeaders and Signature of an Authorization value.
func sigV4TestParts(t *testing.T, authz string) (signed, signature string) {
	t.Helper()
	for _, f := range strings.Split(authz, ", ") {
		if v, ok := strings.CutPrefix(f, "SignedHeaders="); ok {
			signed = v
		}
		if v, ok := strings.CutPrefix(f, "Signature="); ok {
			signature = v
		}
	}
	if signed == "" || signature == "" {
		t.Fatalf("Authorization %q has no SignedHeaders or Signature", authz)
	}
	return signed, signature
}
