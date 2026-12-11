// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Claude on a cloud platform: a vendor with platform vertex posts the same Messages body to Vertex AI's
// rawPredict (streamRawPredict for a stream), and reads the same answer. Its key is a Google access token in
// header mode, or a service-account key with auth google_service_account, which auth.Apply turns into a token.

func init() {
	// Core registers the anthropic adapter with header auth only: this lets its vendors sign with a service account.
	core.AddAdapterAuth("anthropic", core.AuthGoogleServiceAccount)
}

// vertexVersion is the anthropic_version a Vertex body carries in place of the anthropic-version header.
const vertexVersion = "vertex-2023-10-16"

// platformPost is wirePost for a vendor with a platform: it serves vertex and refuses any other platform before
// any request. The error is a *core.VendorError.
func (a *Adapter) platformPost(ctx context.Context, t core.Target, body []byte, accept string) (*http.Response, error) {
	spec := t.VendorSpec
	if spec.Platform != "vertex" {
		return nil, vertexServer(fmt.Sprintf("bobr: the anthropic adapter does not serve platform %q", wireCut(spec.Platform, 40)))
	}
	if spec.Region == "" {
		return nil, vertexServer("bobr: vendor " + t.Vendor + " on the vertex platform has no region")
	}
	project := spec.Project
	if project == "" && spec.Auth == core.AuthGoogleServiceAccount {
		project = vertexProjectID(t.APIKey)
	}
	if project == "" {
		return nil, vertexServer("bobr: vendor " + t.Vendor + " on the vertex platform has no project")
	}

	method := ":rawPredict"
	if accept == "text/event-stream" {
		method = ":streamRawPredict"
	}
	// The project from a key file is not checked as the spec's is: it is escaped, like the model id. A Vertex
	// model id holds '@' (claude-sonnet-4@20250514), which PathEscape keeps.
	u := strings.TrimRight(t.BaseURL, "/") + "/v1/projects/" + url.PathEscape(project) + "/locations/" + url.PathEscape(spec.Region) +
		"/publishers/anthropic/models/" + url.PathEscape(t.VendorModel) + method
	if len(spec.Query) > 0 {
		q := url.Values{}
		for k, v := range spec.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode() // sorted by name
	}

	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body)) // wireEncode made it vertexBody
	if err != nil {
		return nil, vertexServer("bobr: the vendor's base URL is not valid")
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", accept)
	header := spec.Auth == "" || spec.Auth == core.AuthHeader
	if header && t.APIKey != "" {
		if t.KeyHeader != "" {
			hr.Header.Set(t.KeyHeader, t.APIKey)
		} else {
			hr.Header.Set("Authorization", "Bearer "+t.APIKey) // the key is an access token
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
			return nil, vertexServer("bobr: " + err.Error())
		}
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, wireTransportError(ctx, err, false)
	}
	return resp, nil
}

// vertexBody is the Messages body as Vertex takes it: no model (the URL names it) and anthropic_version added.
// Every other field keeps the bytes wireEncode wrote. wireEncode calls it before a privacy claim's fields are
// merged, so a claim field is checked against this body and nothing replaces it later.
func vertexBody(body []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return nil, vertexServer("bobr: the request body is not a JSON object")
	}
	delete(fields, "model")
	fields["anthropic_version"] = json.RawMessage(`"` + vertexVersion + `"`)
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		return nil, vertexServer("bobr: the request body is not a JSON object")
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// vertexProjectID is the project_id of a service-account key, or "".
func vertexProjectID(secret string) string {
	var k struct {
		ProjectID string `json:"project_id"`
	}
	_ = json.Unmarshal([]byte(secret), &k)
	return k.ProjectID
}

// vertexServer is a server_error bobr raises itself, before any request.
func vertexServer(msg string) *core.VendorError {
	return &core.VendorError{Kind: core.ErrServer, Message: msg}
}
