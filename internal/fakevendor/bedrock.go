// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// Amazon Bedrock's Converse API. A key "AKID:SECRET" is an AWS access key: the fake checks the request's
// Signature Version 4 with it, so a test proves the signing with no AWS account. Any other key is checked the
// default way, as a Bedrock API key sent as "Authorization: Bearer <key>".

func init() {
	addFormat("POST /model/{id}/converse", format{answer: bedrockConverseAnswer, fail: bedrockFail, carries: bedrockCarries})
}

// bedrockSeq numbers the built Bedrock answers, for their request ids.
var bedrockSeq atomic.Int64

// bedrockSigV4 is the algorithm of a SigV4 Authorization header.
const bedrockSigV4 = "AWS4-HMAC-SHA256"

// bedrockCarries reports whether r carries key. A key with no ':' is checked the default way (carriesKey). A key
// "AKID:SECRET" (split at the first ':') must have signed r: the fake signs a copy of r with it, from the
// Authorization's credential scope, X-Amz-Date, X-Amz-Content-Sha256 and the signed headers, and the two
// signatures must be equal. The body is checked against X-Amz-Content-Sha256 when the request is answered.
func bedrockCarries(r *http.Request, key string) bool {
	akid, secret, ok := strings.Cut(key, ":")
	if !ok {
		return carriesKey(r.Header, key)
	}
	cred, signed, signature, ok := bedrockAuthorization(r.Header.Get("Authorization"))
	scope := strings.Split(cred, "/") // <akid>/<date>/<region>/<service>/aws4_request
	if !ok || len(scope) != 5 || scope[0] != akid || scope[4] != "aws4_request" {
		return false
	}
	at, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	hash := r.Header.Get("X-Amz-Content-Sha256")
	if err != nil || hash == "" {
		return false
	}
	u := "http://" + r.Host + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		u += "?" + r.URL.RawQuery
	}
	cp, err := http.NewRequest(r.Method, u, nil)
	if err != nil {
		return false
	}
	cp.Host, cp.ContentLength = r.Host, r.ContentLength
	for _, name := range strings.Split(signed, ";") {
		if name != "host" && name != "content-length" {
			for _, v := range r.Header.Values(name) {
				cp.Header.Add(name, v)
			}
		}
	}
	creds := aws.Credentials{AccessKeyID: akid, SecretAccessKey: secret, SessionToken: r.Header.Get("X-Amz-Security-Token")}
	if v4.NewSigner().SignHTTP(context.Background(), creds, cp, hash, scope[3], scope[2], at) != nil {
		return false
	}
	_, wantSigned, wantSignature, ok := bedrockAuthorization(cp.Header.Get("Authorization"))
	return ok && signed == wantSigned && signature == wantSignature
}

// bedrockAuthorization splits "AWS4-HMAC-SHA256 Credential=<c>, SignedHeaders=<s>, Signature=<sig>".
func bedrockAuthorization(value string) (credential, signed, signature string, ok bool) {
	rest, ok := strings.CutPrefix(value, bedrockSigV4+" ")
	if !ok {
		return "", "", "", false
	}
	for _, field := range strings.Split(rest, ",") {
		name, v, _ := strings.Cut(strings.TrimSpace(field), "=")
		switch name {
		case "Credential":
			credential = v
		case "SignedHeaders":
			signed = v
		case "Signature":
			signature = v
		}
	}
	return credential, signed, signature, credential != "" && signed != "" && signature != ""
}

// bedrockConverseAnswer writes a Converse answer for r. A request whose body is not the one it was signed for
// (bedrockBodySigned) answers 403 InvalidSignatureException. The text is the reply's, else "hello"; the stop
// reason is bedrockStop's and the usage bedrockUsage's.
func bedrockConverseAnswer(w http.ResponseWriter, req Request, r Reply) {
	if !bedrockBodySigned(req) {
		bedrockFail(w, http.StatusUnauthorized)
		return
	}
	text := r.Text
	if text == "" {
		text = "hello"
	}
	w.Header().Set("x-amzn-RequestId", fmt.Sprintf("fake-%d", bedrockSeq.Add(1)))
	writeJSON(w, http.StatusOK, map[string]any{
		"output":     map[string]any{"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"text": text}}}},
		"stopReason": bedrockStop(r.FinishReason),
		"usage":      bedrockUsage(r.Usage),
		"metrics":    map[string]any{"latencyMs": 1},
	})
}

// bedrockBodySigned reports whether req's body is the one it was signed for: a SigV4-signed request's
// X-Amz-Content-Sha256 must be the SHA-256 of the body the fake got. A request not signed with SigV4 passes.
func bedrockBodySigned(req Request) bool {
	if !strings.HasPrefix(req.Header.Get("Authorization"), bedrockSigV4) {
		return true
	}
	sum := sha256.Sum256(req.Body)
	return req.Header.Get("X-Amz-Content-Sha256") == hex.EncodeToString(sum[:])
}

// bedrockStop is Bedrock's stopReason for a reply's finish reason: length is max_tokens, content_filter is
// content_filtered, any other is end_turn.
func bedrockStop(finish string) string {
	switch finish {
	case "length":
		return "max_tokens"
	case "content_filter":
		return "content_filtered"
	}
	return "end_turn"
}

// bedrockUsage is Converse's usage object for a reply's usage u, nil meaning 12 input and 5 output tokens. As
// Bedrock does, inputTokens leaves out the cache reads (cacheReadInputTokens, u.Cached) and the cache writes
// (cacheWriteInputTokens, u.CacheWrite plus u.CacheWriteLong), never going below 0; totalTokens adds all four.
func bedrockUsage(u *Usage) map[string]any {
	in, out, read, write := 12, 5, 0, 0
	if u != nil {
		read, write = u.Cached, u.CacheWrite+u.CacheWriteLong
		in, out = max(0, u.Prompt-read-write), u.Completion
	}
	return map[string]any{"inputTokens": in, "outputTokens": out, "totalTokens": in + out + read + write,
		"cacheReadInputTokens": read, "cacheWriteInputTokens": write}
}

// bedrockFail writes Bedrock's error shape: {"message"} with the type in X-Amzn-ErrorType. A failed key check
// (401) answers 403 InvalidSignatureException: AWS never answers 401 to a bad signature.
func bedrockFail(w http.ResponseWriter, status int) {
	typ, msg := "InternalServerException", fmt.Sprintf("fake vendor error %d", status)
	switch {
	case status == http.StatusUnauthorized:
		status, typ = http.StatusForbidden, "InvalidSignatureException"
		msg = "The request signature we calculated does not match the signature you provided."
	case status == http.StatusBadRequest:
		typ = "ValidationException"
	case status == http.StatusForbidden:
		typ = "AccessDeniedException"
	case status == http.StatusNotFound:
		typ = "ResourceNotFoundException"
	case status == http.StatusRequestTimeout:
		typ = "ModelTimeoutException"
	case status == http.StatusFailedDependency:
		typ = "ModelErrorException"
	case status == http.StatusTooManyRequests:
		typ = "ThrottlingException"
	case status == http.StatusServiceUnavailable:
		typ = "ServiceUnavailableException"
	case status >= 400 && status < 500:
		typ = "ValidationException"
	}
	w.Header().Set("X-Amzn-ErrorType", typ+":http://internal.amazon.com/coral/com.amazon.bedrock/")
	writeJSON(w, status, map[string]string{"message": msg})
}
