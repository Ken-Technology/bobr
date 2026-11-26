// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package bedrock calls Amazon Bedrock's Converse API: POST {base_url}/model/{id}/converse, one shape for every
// model Bedrock hosts. The base URL is https://bedrock-runtime.<region>.amazonaws.com.
//
// A vendor signs with an AWS access key (auth aws_sigv4) or sends a Bedrock API key (header mode,
// "Authorization: Bearer <key>"). ChatStream posts to /model/{id}/converse-stream (stream.go).
package bedrock

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "bedrock", Types: []core.OperationType{core.TypeChat},
		Auth: []string{"header", "aws_sigv4"}, KeyHeader: "Authorization", Check: checkSpec})
}

// maxAnswer is the most of a vendor's answer the adapter reads. A variable so a test can lower it.
var maxAnswer int64 = 32 << 20

// Adapter calls Bedrock's Converse API over plain net/http.
type Adapter struct {
	base.Base
	hc *http.Client
}

var _ core.Adapter = (*Adapter)(nil)

// New returns the adapter. hc is the outbound client; it carries no overall timeout: each call's context holds
// its deadline.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "bedrock".
func (a *Adapter) Name() string { return "bedrock" }

// checkSpec is the bedrock adapter's own check of a vendor spec, after the shared checks.
func checkSpec(s core.VendorSpec) error {
	var p []string
	if s.Auth == core.AuthSigV4 && s.Region == "" {
		p = append(p, "region: is required with auth aws_sigv4")
	}
	for _, f := range []struct{ name, value string }{{"region", s.Region}, {"service", s.Service}} {
		if f.value != "" && !awsName(f.value) {
			p = append(p, f.name+": must be lowercase letters, digits and dashes")
		}
	}
	if s.Platform != "" {
		p = append(p, "platform: the bedrock adapter takes no platform")
	}
	if len(p) == 0 {
		return nil
	}
	return errors.New(strings.Join(p, "; "))
}

// awsName reports whether s is 1 to 40 of a-z, 0-9 and '-', as AWS regions and service names are.
func awsName(s string) bool {
	if len(s) == 0 || len(s) > 40 {
		return false
	}
	for _, c := range []byte(s) {
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Chat posts req to the Converse endpoint of t. Every failure is a *core.VendorError. A 200 answer the vendor
// billed but bobr refuses (no text, or a guardrail) comes back as the response, which carries the usage,
// together with the error.
func (a *Adapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	body, schemaMode, err := encodeRequest(req, t)
	if err != nil {
		return nil, err
	}
	hr, err := a.newRequest(ctx, t, "converse", "application/json", body)
	if err != nil {
		return nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		ve := transportError(ctx, err, true)
		ve.HTTPStatus = resp.StatusCode
		return nil, ve
	}
	if int64(len(raw)) > maxAnswer {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 32 MiB"}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	out, err := decodeAnswer(resp.StatusCode, resp.Header, raw, t)
	if out == nil {
		return nil, err // never a nil *core.Response beside a nil error
	}
	out.SchemaMode = schemaMode
	return out, err
}

// newRequest builds the POST of body to /model/{id}/<verb> of t ("converse" or "converse-stream"), with the
// vendor's static query sorted by name. The headers go in this order: Content-Type, Accept, the key, then
// t.Headers; in a mode other than header, auth.Apply signs last, so the signature covers every other header.
// Its error is a *core.VendorError.
func (a *Adapter) newRequest(ctx context.Context, t core.Target, verb, accept string, body []byte) (*http.Request, error) {
	u := strings.TrimRight(t.BaseURL, "/") + "/model/" + escapeModelID(t.VendorModel) + "/" + verb
	if len(t.VendorSpec.Query) > 0 {
		q := url.Values{}
		for k, v := range t.VendorSpec.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode() // Encode sorts by name
	}
	// Built from the string, the request keeps the escaped path (URL.RawPath): it goes on the wire as written,
	// and the signer reads the same path.
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", accept)
	header := t.VendorSpec.Auth == "" || t.VendorSpec.Auth == core.AuthHeader
	if header && t.APIKey != "" {
		if t.KeyHeader != "" {
			hr.Header.Set(t.KeyHeader, t.APIKey)
		} else {
			hr.Header.Set("Authorization", "Bearer "+t.APIKey) // a Bedrock API key
		}
	}
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	if !header {
		if err := auth.Apply(ctx, a.hc, hr, t); err != nil {
			var ve *core.VendorError
			if errors.As(err, &ve) {
				return nil, ve
			}
			return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
		}
	}
	return hr, nil
}

// escapeModelID writes every byte of a model id outside A-Z, a-z, 0-9, '-', '.', '_' and '~' as %XX with
// uppercase hex, as AWS's SDK does: "anthropic.claude-x-v1:0" is "anthropic.claude-x-v1%3A0", and the "/" of an
// inference-profile ARN stays inside one path segment as %2F. url.PathEscape is not enough: it keeps ':'.
func escapeModelID(id string) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	for _, c := range []byte(id) {
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(digits[c>>4])
		b.WriteByte(digits[c&15])
	}
	return b.String()
}
