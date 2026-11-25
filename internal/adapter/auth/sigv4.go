// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The aws_sigv4 auth mode: the vendor's secret is an AWS access key as JSON, and each request is signed with
// AWS Signature Version 4 by the AWS SDK's signer. Instance credentials (EC2 or ECS roles, SSO) are never read:
// the key lives only in the secret.

func init() {
	core.RegisterAuth(core.AuthSigV4, checkSigV4Secret)
	Register(core.AuthSigV4, signSigV4)
}

// sigV4Now is the signing time. A variable so a test can fix it.
var sigV4Now = time.Now

// sigV4Key is the secret of an aws_sigv4 vendor.
type sigV4Key struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// sigV4Fields are the fields an AWS key may hold.
var sigV4Fields = []string{"access_key_id", "secret_access_key", "session_token"}

// checkSigV4Secret checks an AWS key before it is stored and returns it compact. Its errors wrap
// core.ErrInvalid and never hold any part of the secret.
func checkSigV4Secret(_ core.VendorSpec, secret []byte) ([]byte, error) {
	if _, err := parseSigV4Key(secret); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Compact(&out, secret); err != nil { // parseSigV4Key has decoded it, so this cannot fail
		return nil, core.Errorf(core.ErrInvalid, "the AWS key must be a JSON object with access_key_id and secret_access_key")
	}
	return out.Bytes(), nil
}

// parseSigV4Key decodes an AWS key strictly: a JSON object of string fields, no field but the three known,
// access_key_id and secret_access_key set.
func parseSigV4Key(secret []byte) (sigV4Key, error) {
	notObject := core.Errorf(core.ErrInvalid, "the AWS key must be a JSON object with access_key_id and secret_access_key")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(secret, &fields); err != nil || fields == nil {
		return sigV4Key{}, notObject
	}
	// The first unknown name in sorted order, so the message is the same on every run.
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if !slices.Contains(sigV4Fields, name) {
			return sigV4Key{}, core.Errorf(core.ErrInvalid, "unknown field %q in the AWS key", sigV4Cut(name, 40))
		}
	}
	value := func(name string) (string, bool) {
		raw, ok := fields[name]
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return "", true
		}
		var s string
		return s, json.Unmarshal(raw, &s) == nil
	}
	var k sigV4Key
	var ok [3]bool
	k.AccessKeyID, ok[0] = value("access_key_id")
	k.SecretAccessKey, ok[1] = value("secret_access_key")
	k.SessionToken, ok[2] = value("session_token")
	switch {
	case !ok[0] || !ok[1] || !ok[2]:
		return sigV4Key{}, notObject
	case k.AccessKeyID == "":
		return sigV4Key{}, core.Errorf(core.ErrInvalid, "access_key_id is required")
	case k.SecretAccessKey == "":
		return sigV4Key{}, core.Errorf(core.ErrInvalid, "secret_access_key is required")
	}
	return k, nil
}

// signSigV4 signs req with the AWS key in t.APIKey, for t.VendorSpec.Region and Service ("" means bedrock). It
// sets X-Amz-Content-Sha256 first, so the payload hash is a signed header, then X-Amz-Date, Authorization and,
// with a session token, X-Amz-Security-Token. It signs every header req holds, so it runs after the others are
// set. Its errors are *core.VendorError of kind server_error, and set no header.
func signSigV4(ctx context.Context, _ *http.Client, req *http.Request, t core.Target) error {
	region := t.VendorSpec.Region
	if region == "" {
		return &core.VendorError{Kind: core.ErrServer, Message: fmt.Sprintf("bobr: vendor %s uses aws_sigv4 and has no region", t.Vendor)}
	}
	service := t.VendorSpec.Service
	if service == "" {
		service = "bedrock"
	}
	key, err := parseSigV4Key([]byte(t.APIKey))
	if err != nil {
		return &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's secret is not an AWS key"}
	}
	hash, err := sigV4PayloadHash(req)
	if err != nil {
		return &core.VendorError{Kind: core.ErrServer, Message: "bobr: the request body could not be read for signing"}
	}
	req.Header.Set("X-Amz-Content-Sha256", hash)
	creds := aws.Credentials{AccessKeyID: key.AccessKeyID, SecretAccessKey: key.SecretAccessKey, SessionToken: key.SessionToken}
	if err := v4.NewSigner().SignHTTP(ctx, creds, req, hash, service, region, sigV4Now()); err != nil {
		return &core.VendorError{Kind: core.ErrServer, Message: "bobr: the request could not be signed"}
	}
	return nil
}

// sigV4PayloadHash is the hex SHA-256 of req's body, read through GetBody so the body itself is still unread
// when the request is sent. A request with no body hashes the empty string.
func sigV4PayloadHash(req *http.Request) (string, error) {
	h := sha256.New()
	switch {
	case req.GetBody != nil:
		body, err := req.GetBody()
		if err != nil {
			return "", err
		}
		defer body.Close()
		if _, err := io.Copy(h, body); err != nil {
			return "", err
		}
	case req.Body != nil && req.Body != http.NoBody:
		return "", fmt.Errorf("the body cannot be read twice")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sigV4Cut returns s cut to its first n runes.
func sigV4Cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
