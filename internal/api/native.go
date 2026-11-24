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

	// A field the body sets replaces its header, trimmed as headers are; the pipeline checks every value.
	in.Operation = strings.TrimSpace(body.Operation)
	in.Model, in.Request = body.Model, body.Request
	in.Tenant = cmp.Or(strings.TrimSpace(body.Tenant), in.Tenant)
	in.Entity = cmp.Or(strings.TrimSpace(body.Entity), in.Entity)
	in.Unit = cmp.Or(strings.TrimSpace(body.Unit), in.Unit)
	if msg := nativeRefusal(in.Operation, &body); msg != "" {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", msg)
		return
	}
	body.Request.Format = "native"
	// With no X-Bobr-Session, request.session_id is the session: it goes on in.Session so the pipeline checks
	// it. Trimmed in place, a blank one is no session and the pipeline's own fallback finds nothing unchecked.
	body.Request.SessionID = strings.TrimSpace(body.Request.SessionID)
	in.Session = cmp.Or(in.Session, body.Request.SessionID)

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
	case slices.ContainsFunc(req.Messages, func(m core.Message) bool { return !slices.Contains(nativeRoles, m.Role) }):
		return "request.messages: unknown role" // the role is the caller's text
	case req.Stream:
		return "the native route does not stream; use /v1/chat/completions"
	}
	if msg := nativeUnsupported(req); msg != "" {
		return msg
	}
	switch {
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

// nativeRoles are the message roles of the Request schema.
var nativeRoles = []core.Role{core.RoleSystem, core.RoleUser, core.RoleAssistant, core.RoleTool}

// nativeUnsupported returns the 400 message for a request part the native route cannot carry yet, or "".
// The tools task removes it.
func nativeUnsupported(req *core.Request) string {
	toolResult := func(p core.ContentPart) bool { return p.Type == core.PartToolResult }
	toolTurn := func(m core.Message) bool {
		return len(m.ToolCalls) > 0 || m.ToolCallID != "" || m.Role == core.RoleTool || slices.ContainsFunc(m.Content, toolResult)
	}
	switch {
	case len(req.Tools) > 0 || req.ToolChoice != nil || slices.ContainsFunc(req.Messages, toolTurn) ||
		slices.ContainsFunc(req.System, toolResult):
		return "tools arrive in a later release"
	case req.ResponseFormat != nil && req.ResponseFormat.Type != "" && req.ResponseFormat.Type != "text":
		return "JSON output arrives in a later release"
	}
	return ""
}
