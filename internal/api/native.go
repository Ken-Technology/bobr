// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// nativeCallRequest is the body of POST /v1/calls (NativeCallRequest in api/openapi.yaml).
type nativeCallRequest struct {
	Operation  string        `json:"operation"`
	Model      string        `json:"model,omitempty"`
	Request    *core.Request `json:"request"`
	Tenant     string        `json:"tenant,omitempty"`
	Entity     string        `json:"entity,omitempty"`
	Unit       string        `json:"unit,omitempty"`
	DeadlineMS int64         `json:"deadline_ms,omitempty"`
}

// nativeCallResponse is the 200 body of POST /v1/calls (NativeCallResponse in api/openapi.yaml).
type nativeCallResponse struct {
	CallID   string         `json:"call_id"`
	Response *core.Response `json:"response"`
	Vendor   string         `json:"vendor"`
	Model    string         `json:"model"`
	Variant  string         `json:"variant"`
	CostUSD  float64        `json:"cost_usd"`
}

// maxNativeDeadlineMS is the largest deadline_ms the route takes (api/openapi.yaml: maximum 600000).
const maxNativeDeadlineMS = 600000

// nativeCall answers POST /v1/calls: a call in bobr's canonical format, run through the same pipeline as
// every call route, answered with one JSON body (it does not stream) in the admin error format.
func (a *API) nativeCall(w http.ResponseWriter, r *http.Request) {
	raw, ok := a.readCallBody(w, r, FormatAdmin, core.TypeChat)
	if !ok {
		return
	}
	in := callInputFrom(r)

	// One object of the schema, unknown fields refused at any depth, and nothing after it.
	var body nativeCallRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		// The decoder's own text quotes the body, and a refusal keeps only bobr's own words.
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid",
			"the body is not a valid NativeCallRequest: an unknown field, a wrong type or not JSON")
		return
	}

	// A field the body sets replaces its header; the pipeline checks every value.
	in.Operation = strings.TrimSpace(body.Operation)
	in.Model, in.Request = body.Model, body.Request
	in.Tenant = cmp.Or(body.Tenant, in.Tenant)
	in.Entity = cmp.Or(body.Entity, in.Entity)
	in.Unit = cmp.Or(body.Unit, in.Unit)
	if msg := nativeRefusal(in.Operation, &body); msg != "" {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", msg)
		return
	}
	body.Request.Format = "native"

	ctx := r.Context()
	if body.DeadlineMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(body.DeadlineMS)*time.Millisecond)
		defer cancel()
	}
	res := a.Call(ctx, in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatAdmin, res)
		return
	}
	// Extra holds answer fields of the vendor's own format, which only a route of that format writes back.
	out := *res.Response
	out.Extra = nil
	writeJSON(w, http.StatusOK, nativeCallResponse{
		CallID: res.CallID, Response: &out, Vendor: res.Vendor,
		Model: res.Resolved.ModelName, Variant: res.Resolved.Variant, CostUSD: res.CostUSD,
	})
}

// nativeRefusal returns the 400 message for a decoded body the native route does not take, or "".
// op is the body's operation, trimmed.
func nativeRefusal(op string, body *nativeCallRequest) string {
	req := body.Request
	switch {
	case op == "":
		return "operation is required"
	case req == nil:
		return "request is required"
	case len(req.Messages) == 0:
		return "request.messages needs at least one message"
	case req.Stream:
		return "the native route does not stream; use /v1/chat/completions"
	case nativeUnsupported(req) != "":
		return nativeUnsupported(req)
	case len(req.Extra) > 0:
		// Extra holds fields of an inbound format bobr does not model; the native format is the model.
		return "request.extra is not accepted on the native route"
	case req.Thinking != core.ThinkingUnset && !slices.Contains(core.ThinkingLadder, req.Thinking):
		return "request.thinking: unknown level" // the level is the caller's text
	case body.DeadlineMS < 0 || body.DeadlineMS > maxNativeDeadlineMS:
		return "deadline_ms must be from 0 to 600000"
	}
	return ""
}

// nativeUnsupported returns the 400 message for a request part the native route cannot carry yet, or "".
// The tools task removes it.
func nativeUnsupported(req *core.Request) string {
	switch {
	case len(req.Tools) > 0 || req.ToolChoice != nil:
		return "tools arrive in a later release"
	case req.ResponseFormat != nil && req.ResponseFormat.Type != "" && req.ResponseFormat.Type != "text":
		return "JSON output arrives in a later release"
	}
	return ""
}
