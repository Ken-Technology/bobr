// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// The only AWS credentials in tests are AWS's published examples.
const (
	bedrockTestAKID   = "AKIDEXAMPLE"
	bedrockTestSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	bedrockTestBody   = `{"messages":[{"role":"user","content":[{"text":"hi"}]}]}`
	bedrockTestPath   = "/model/anthropic.claude-x-v1%3A0/converse"
)

// bedrockAnswer is the part of a Converse answer the tests read.
type bedrockAnswer struct {
	Output struct {
		Message struct {
			Role    string `json:"role"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	} `json:"output"`
	StopReason string `json:"stopReason"`
	Usage      struct {
		InputTokens           int `json:"inputTokens"`
		OutputTokens          int `json:"outputTokens"`
		TotalTokens           int `json:"totalTokens"`
		CacheReadInputTokens  int `json:"cacheReadInputTokens"`
		CacheWriteInputTokens int `json:"cacheWriteInputTokens"`
	} `json:"usage"`
	Message string `json:"message"`
}

// bedrockRequest is a POST of body to the fake's Converse path for anthropic.claude-x-v1:0.
func bedrockRequest(t *testing.T, v *Vendor, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+bedrockTestPath, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return req
}

// bedrockSign signs req with the SDK's signer as the adapter does: X-Amz-Content-Sha256 is hash, set first so it
// is signed.
func bedrockSign(t *testing.T, req *http.Request, secret, token, hash string) {
	t.Helper()
	req.Header.Set("X-Amz-Content-Sha256", hash)
	creds := aws.Credentials{AccessKeyID: bedrockTestAKID, SecretAccessKey: secret, SessionToken: token}
	if err := v4.NewSigner().SignHTTP(context.Background(), creds, req, hash, "bedrock", "us-east-1", time.Now()); err != nil {
		t.Fatal(err)
	}
}

// bedrockHash is the hex SHA-256 of s.
func bedrockHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// bedrockDo sends req and reads the answer.
func bedrockDo(t *testing.T, req *http.Request) (*http.Response, bedrockAnswer) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out bedrockAnswer
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%d %s: %v", resp.StatusCode, raw, err)
	}
	return resp, out
}

func TestBedrockFakeSigV4(t *testing.T) {
	v := Start(t)
	v.Key = bedrockTestAKID + ":" + bedrockTestSecret

	req := bedrockRequest(t, v, bedrockTestBody)
	bedrockSign(t, req, bedrockTestSecret, "", bedrockHash(bedrockTestBody))
	resp, out := bedrockDo(t, req)
	if resp.StatusCode != 200 || len(out.Output.Message.Content) != 1 || out.Output.Message.Content[0].Text != "hello" ||
		out.Output.Message.Role != "assistant" || out.StopReason != "end_turn" || out.Usage.InputTokens != 12 || out.Usage.OutputTokens != 5 ||
		out.Usage.TotalTokens != 17 || !strings.HasPrefix(resp.Header.Get("x-amzn-RequestId"), "fake-") {
		t.Fatalf("a signed request: %d %+v %v", resp.StatusCode, out, resp.Header)
	}
	last := v.Requests()[len(v.Requests())-1]
	if last.Path != "/model/anthropic.claude-x-v1:0/converse" || last.Pattern != "POST /model/{id}/converse" {
		t.Errorf("the log holds path %q, pattern %q", last.Path, last.Pattern)
	}

	// A session token is signed too.
	req = bedrockRequest(t, v, bedrockTestBody)
	bedrockSign(t, req, bedrockTestSecret, "tok-1", bedrockHash(bedrockTestBody))
	if resp, _ := bedrockDo(t, req); resp.StatusCode != 200 {
		t.Errorf("a request signed with a session token: %d", resp.StatusCode)
	}

	refused := map[string]*http.Request{}
	req = bedrockRequest(t, v, bedrockTestBody)
	bedrockSign(t, req, "another-secret", "", bedrockHash(bedrockTestBody))
	refused["another secret"] = req

	req = bedrockRequest(t, v, `{"messages":[{"role":"user","content":[{"text":"changed"}]}]}`)
	bedrockSign(t, req, bedrockTestSecret, "", bedrockHash(bedrockTestBody))
	refused["a body changed after signing"] = req

	req = bedrockRequest(t, v, bedrockTestBody)
	bedrockSign(t, req, bedrockTestSecret, "", bedrockHash(bedrockTestBody))
	req.Header.Del("X-Amz-Content-Sha256")
	refused["no X-Amz-Content-Sha256"] = req

	req = bedrockRequest(t, v, bedrockTestBody)
	bedrockSign(t, req, bedrockTestSecret, "", bedrockHash(bedrockTestBody))
	req.Header.Set("Accept", "text/plain") // a signed header changed after signing
	refused["a signed header changed"] = req

	req = bedrockRequest(t, v, bedrockTestBody)
	bedrockSign(t, req, bedrockTestSecret, "", bedrockHash(bedrockTestBody))
	req.URL.RawQuery = "x=1"
	refused["a query added after signing"] = req

	req = bedrockRequest(t, v, bedrockTestBody)
	req.Header.Set("Authorization", "Bearer "+v.Key)
	refused["unsigned"] = req

	for name, req := range refused {
		resp, out := bedrockDo(t, req)
		if resp.StatusCode != 403 || !strings.HasPrefix(resp.Header.Get("X-Amzn-ErrorType"), "InvalidSignatureException:") || out.Message == "" {
			t.Errorf("%s: %d %s %+v, want 403 InvalidSignatureException", name, resp.StatusCode, resp.Header.Get("X-Amzn-ErrorType"), out)
		}
	}
}

func TestBedrockFakeBearer(t *testing.T) {
	v := Start(t)
	v.Key = "br-key"
	for key, want := range map[string]int{"br-key": 200, "other": 403} {
		req := bedrockRequest(t, v, bedrockTestBody)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, _ := bedrockDo(t, req)
		if resp.StatusCode != want {
			t.Errorf("Bearer %s: %d, want %d", key, resp.StatusCode, want)
		}
	}
}

func TestBedrockFakeAnswers(t *testing.T) {
	v := Start(t)
	send := func() (*http.Response, bedrockAnswer) {
		t.Helper()
		return bedrockDo(t, bedrockRequest(t, v, bedrockTestBody))
	}

	v.Script(Reply{Status: 429})
	resp, out := send()
	if resp.StatusCode != 429 || resp.Header.Get("X-Amzn-ErrorType") != "ThrottlingException:http://internal.amazon.com/coral/com.amazon.bedrock/" || out.Message == "" {
		t.Errorf("429: %d %s %+v", resp.StatusCode, resp.Header.Get("X-Amzn-ErrorType"), out)
	}

	v.Script(Reply{Text: "x", FinishReason: "length", Usage: &Usage{Prompt: 30, Completion: 9, Cached: 10}})
	resp, out = send()
	if resp.StatusCode != 200 || out.Output.Message.Content[0].Text != "x" || out.StopReason != "max_tokens" ||
		out.Usage.InputTokens != 20 || out.Usage.OutputTokens != 9 || out.Usage.CacheReadInputTokens != 10 || out.Usage.TotalTokens != 39 {
		t.Errorf("a scripted reply: %d %+v", resp.StatusCode, out)
	}

	// Cache writes, short and long, are counted apart from inputTokens, as cache reads are.
	v.Script(Reply{Usage: &Usage{Prompt: 100, Completion: 9, Cached: 20, CacheWrite: 30, CacheWriteLong: 10}})
	if _, out = send(); out.Usage.InputTokens != 40 || out.Usage.CacheReadInputTokens != 20 ||
		out.Usage.CacheWriteInputTokens != 40 || out.Usage.OutputTokens != 9 || out.Usage.TotalTokens != 109 {
		t.Errorf("cache writes: %+v", out.Usage)
	}
	// inputTokens never goes below 0, even when a Go test scripts more cached tokens than prompt tokens.
	v.Script(Reply{Usage: &Usage{Prompt: 5, Completion: 1, Cached: 10}})
	if _, out = send(); out.Usage.InputTokens != 0 || out.Usage.CacheReadInputTokens != 10 || out.Usage.TotalTokens != 11 {
		t.Errorf("cached above prompt: %+v", out.Usage)
	}

	v.Script(Reply{FinishReason: "content_filter"})
	if _, out = send(); out.StopReason != "content_filtered" {
		t.Errorf("content_filter: stopReason %q", out.StopReason)
	}

	// Each status answers its Bedrock error type.
	for status, typ := range map[int]string{
		400: "ValidationException", 401: "InvalidSignatureException", 403: "AccessDeniedException", 404: "ResourceNotFoundException",
		408: "ModelTimeoutException", 424: "ModelErrorException", 500: "InternalServerException", 503: "ServiceUnavailableException",
		422: "ValidationException", 502: "InternalServerException",
	} {
		v.Script(Reply{Status: status})
		resp, _ := send()
		want := status
		if status == 401 {
			want = 403
		}
		if resp.StatusCode != want || !strings.HasPrefix(resp.Header.Get("X-Amzn-ErrorType"), typ+":") {
			t.Errorf("status %d: %d %s, want %d %s", status, resp.StatusCode, resp.Header.Get("X-Amzn-ErrorType"), want, typ)
		}
	}
}
