// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package gemini speaks Google's Gemini API (generateContent), on AI Studio and on Vertex AI.
//
// AI Studio is {base_url}/models/{model}:generateContent with the key in x-goog-api-key; the base URL holds the
// API version, like https://generativelanguage.googleapis.com/v1beta. Vertex AI is
// {base_url}/v1/projects/{project}/locations/{region}/publishers/google/models/{model}:generateContent, with an
// access token: bare in header mode, or minted by the google_service_account auth mode.
package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Adapter calls a Gemini vendor over plain net/http. ChatStream, Embed and Rerank are base.Base's until a later
// task adds streaming and embeddings in their own files.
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

// Name is "gemini".
func (a *Adapter) Name() string { return "gemini" }

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "gemini", Types: []core.OperationType{core.TypeChat},
		Auth: []string{"header", "google_service_account"}, KeyHeader: "x-goog-api-key", Check: checkSpec, Served: served})
}

// served is the types a gemini vendor serves: the adapter's types, but embedding on the vertex platform, where
// Embed answers unavailable (Vertex embeds through predict, which this adapter does not speak). So a model
// write that routes embeddings to a Vertex vendor is refused, not each call.
func served(s core.VendorSpec) []core.OperationType {
	info, _ := core.LookupAdapter("gemini")
	if s.Platform != platformVertex {
		return info.Types
	}
	return slices.DeleteFunc(info.Types, func(t core.OperationType) bool { return t == core.TypeEmbedding })
}

// maxAnswer is the most of a vendor's answer the adapter reads. A variable so a test can lower it.
var maxAnswer = 32 << 20

// The platforms of a Gemini vendor.
const (
	platformAIStudio = "ai_studio"
	platformVertex   = "vertex"
)

// checkSpec is the gemini adapter's own check of a vendor spec, after the shared checks pass.
func checkSpec(s core.VendorSpec) error {
	var problems []string
	switch s.Platform {
	case "", platformAIStudio, platformVertex:
	default:
		problems = append(problems, fmt.Sprintf("platform must be ai_studio or vertex, got %q", s.Platform))
	}
	if s.Platform == platformVertex && s.Region == "" {
		problems = append(problems, "region is required on the vertex platform")
	}
	if s.Auth == core.AuthGoogleServiceAccount && s.Platform != platformVertex {
		problems = append(problems, "auth google_service_account needs platform vertex")
	}
	for _, f := range []struct{ name, value string }{{"region", s.Region}, {"project", s.Project}} {
		if f.value != "" && !googleName(f.value) {
			problems = append(problems, f.name+" must be lowercase letters, digits and dashes")
		}
	}
	// A key or token in the spec would replace the stored secret, and any read key can read a spec. The shared
	// check guards x-goog-api-key; on Vertex in header mode the key travels in Authorization, and Google reads a
	// key or a token from the query on either platform.
	if s.Platform == platformVertex && (s.Auth == "" || s.Auth == core.AuthHeader) && s.KeyHeader == "" {
		for _, name := range slices.Sorted(maps.Keys(s.Headers)) {
			if strings.EqualFold(name, "Authorization") {
				problems = append(problems, "headers must not set "+name+
					", which carries the vendor key on the vertex platform; store the key as a secret and name it in key_ref")
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Query)) {
		if strings.EqualFold(name, "key") || strings.EqualFold(name, "access_token") {
			problems = append(problems, "query must not set "+name+
				", which carries a Google key or token; store the key as a secret and name it in key_ref")
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

// googleName reports whether s is 1 to 63 of a-z, 0-9 and "-", as Google's regions and project ids are.
func googleName(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// Chat posts to the model's generateContent. Every failure is a *core.VendorError, but for an auth.Apply error
// that is one already. A 200 answer the vendor billed but bobr refuses (blocked, cut by a safety filter, empty,
// a malformed call) comes back as the response, which carries the usage, together with the error.
func (a *Adapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	body, mode, err := encodeRequest(req, t)
	if err != nil {
		return nil, err
	}
	u, err := endpoint(t, "generateContent")
	if err != nil {
		return nil, err
	}
	resp, err := a.post(ctx, t, u, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAnswer)+1))
	if err != nil {
		ve := transportError(ctx, err, true)
		ve.HTTPStatus = resp.StatusCode
		return nil, ve
	}
	if len(raw) > maxAnswer {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 32 MiB"}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	out, err := decodeResponse(raw, t)
	if out == nil {
		return nil, err // never a nil *core.Response beside a nil error
	}
	out.SchemaMode = mode
	return out, err
}

// endpoint is the URL of verb (generateContent) on t's model: the AI Studio or the Vertex path, then the
// vendor's static query, sorted by name. The key never goes in the URL. Its error is a *core.VendorError.
func endpoint(t core.Target, verb string) (string, error) {
	model := url.PathEscape(strings.TrimPrefix(t.VendorModel, "models/"))
	base := strings.TrimRight(t.BaseURL, "/")
	var u string
	if t.VendorSpec.Platform == platformVertex {
		project, err := vertexProject(t)
		if err != nil {
			return "", err
		}
		u = base + "/v1/projects/" + url.PathEscape(project) + "/locations/" + url.PathEscape(t.VendorSpec.Region) +
			"/publishers/google/models/" + model + ":" + verb
	} else {
		u = base + "/models/" + model + ":" + verb
	}
	if len(t.VendorSpec.Query) > 0 {
		q := url.Values{}
		for k, v := range t.VendorSpec.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode() // Encode sorts by name
	}
	return u, nil
}

// vertexProject is the Google project of a Vertex vendor: the spec's project, else the project_id of the
// service account JSON in the secret when the auth mode is google_service_account. With neither it is a
// server_error: the vendor is set up wrong, and the call fails before any request.
func vertexProject(t core.Target) (string, error) {
	if t.VendorSpec.Project != "" {
		return t.VendorSpec.Project, nil
	}
	if t.VendorSpec.Auth == core.AuthGoogleServiceAccount {
		var sa struct {
			ProjectID string `json:"project_id"`
		}
		if json.Unmarshal([]byte(t.APIKey), &sa) == nil && sa.ProjectID != "" {
			if !googleName(sa.ProjectID) { // the secret is not checked on write as the spec is
				return "", &core.VendorError{Kind: core.ErrServer,
					Message: "bobr: the project_id in the secret of vendor " + t.Vendor + " must be lowercase letters, digits and dashes"}
			}
			return sa.ProjectID, nil
		}
	}
	return "", &core.VendorError{Kind: core.ErrServer, Message: "bobr: vendor " + t.Vendor + " on the vertex platform has no project"}
}

// post sends body to u with the adapter's headers, in this order: Content-Type, Accept, the key (header mode),
// then t.Headers; in any other auth mode auth.Apply signs the request last, after every header is set.
func (a *Adapter) post(ctx context.Context, t core.Target, u string, body []byte) (*http.Response, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	header := t.VendorSpec.Auth == "" || t.VendorSpec.Auth == core.AuthHeader
	if header && t.APIKey != "" {
		switch {
		case t.KeyHeader != "":
			hr.Header.Set(t.KeyHeader, t.APIKey)
		case t.VendorSpec.Platform == platformVertex: // the key is an access token
			hr.Header.Set("Authorization", "Bearer "+t.APIKey)
		default:
			hr.Header.Set("x-goog-api-key", t.APIKey)
		}
	}
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	if !header {
		if err := auth.Apply(ctx, a.hc, hr, t); err != nil {
			var ve *core.VendorError
			if errors.As(err, &ve) { // a signer may wrap its VendorError
				return nil, ve
			}
			return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
		}
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	return resp, nil
}
