// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// nativeCallRequest is the body of POST /v1/calls (NativeCallRequest in api/openapi.yaml).
type nativeCallRequest struct {
	Operation  string         `json:"operation"`
	Model      string         `json:"model,omitempty"`
	Request    *core.Request  `json:"request"`
	Tenant     string         `json:"tenant,omitempty"`
	Entity     string         `json:"entity,omitempty"`
	Unit       string         `json:"unit,omitempty"`
	DeadlineMS int64          `json:"deadline_ms,omitempty"`
	Variant    string         `json:"variant,omitempty"`
	Run        string         `json:"run,omitempty"`
	Settings   *core.Settings `json:"settings,omitempty"`

	// prompts: the values that fill the bound prompt; strings, numbers or booleans.
	Variables json.RawMessage `json:"variables,omitempty"`

	Privacy *core.PrivacyNeed `json:"privacy,omitempty"` // tenancy: as X-Bobr-Privacy
	Pick    string            `json:"pick,omitempty"`    // tenancy: as X-Bobr-Pick
}

// nativeCallResponse is the 200 body of POST /v1/calls (NativeCallResponse in api/openapi.yaml).
type nativeCallResponse struct {
	CallID   string          `json:"call_id"`
	Response *core.Response  `json:"response"`
	Vendor   string          `json:"vendor"`
	Model    string          `json:"model"`
	Variant  string          `json:"variant"`
	CostUSD  float64         `json:"cost_usd"`
	Attempts []nativeAttempt `json:"attempts"`
}

// nativeAttempt is one row of the call, as the native answer lists it (NativeAttempt in api/openapi.yaml).
type nativeAttempt struct {
	Attempt     int             `json:"attempt"`
	Vendor      string          `json:"vendor"`
	VendorModel string          `json:"vendor_model"`
	Tier        int             `json:"tier"`
	Status      string          `json:"status"`
	ErrorKind   core.ErrorKind  `json:"error_kind,omitempty"`
	HTTPStatus  int             `json:"http_status,omitempty"`
	LatencyMS   int64           `json:"latency_ms"`
	Usage       core.Usage      `json:"usage"` // the row's usage without raw
	CostUSD     float64         `json:"cost_usd"`
	CostSource  core.CostSource `json:"cost_source"`
	FellBack    bool            `json:"fell_back"`
	SchemaMode  string          `json:"schema_mode,omitempty"`
	Payer       string          `json:"payer,omitempty"`         // tenancy: as the row's
	TenantKeyID string          `json:"tenant_key_id,omitempty"` // tenancy: as the row's; absent for the operator's key
}

// nativeAttempts lists the rows of a call, in order, each usage without the vendor's raw object.
func nativeAttempts(rows []core.CallRow) []nativeAttempt {
	out := make([]nativeAttempt, 0, len(rows))
	for _, r := range rows {
		u := r.Usage
		u.Raw = nil
		out = append(out, nativeAttempt{Attempt: r.Attempt, Vendor: r.Vendor, VendorModel: r.VendorModel, Tier: r.Tier,
			Status: r.Status, ErrorKind: r.ErrorKind, HTTPStatus: r.HTTPStatus, LatencyMS: r.LatencyMS, Usage: u,
			CostUSD: r.CostUSD, CostSource: r.CostSource, FellBack: r.FellBack, SchemaMode: r.SchemaMode,
			Payer: r.Payer, TenantKeyID: r.TenantKeyID})
	}
	return out
}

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
	bv, br := strings.TrimSpace(body.Variant), strings.TrimSpace(body.Run)
	bad := func(status int, code, msg string) { a.refuse(w, FormatAdmin, in, status, code, msg) }
	switch {
	case bv != "" && in.Variant != "" && bv != in.Variant:
		bad(http.StatusBadRequest, "invalid", "variant is set in the body and in X-Bobr-Variant with different values")
		return
	case br != "" && in.Run != "" && br != in.Run:
		bad(http.StatusBadRequest, "invalid", "run is set in the body and in X-Bobr-Run with different values")
		return
	}
	in.Variant, in.Run = cmp.Or(bv, in.Variant), cmp.Or(br, in.Run)
	// tenancy: the body's pick as variant is: both set with different values is refused; the pipeline checks the value.
	// Two spellings of one model at one level, such as its name and an alias, are the same value.
	bp := strings.TrimSpace(body.Pick)
	if bp != "" && in.Pick != "" && !a.samePick(in.Principal.Project, bp, in.Pick) {
		bad(http.StatusBadRequest, "invalid", "pick is set in the body and in X-Bobr-Pick with different values")
		return
	}
	in.Pick = cmp.Or(bp, in.Pick)
	// prompts: the top-level variables go on the request, where the fill step reads them. A number or a
	// boolean is written as JSON writes it; request.variables takes strings only. A value the parse refuses goes
	// to the fill step as it came, in bobr_variables (set below, after nativeRefusal reads request.extra), so the
	// refusal and its row name the prompt and its version, as on the OpenAI and Anthropic routes.
	var badVars json.RawMessage
	if v := bytes.TrimSpace(body.Variables); len(v) > 0 && string(v) != "null" {
		switch {
		case body.Request == nil:
			bad(http.StatusBadRequest, "invalid", "variables need a request: they fill the prompt of a chat call")
			return
		case body.Request.Variables != nil:
			bad(http.StatusBadRequest, "invalid", "variables are set at the top level and in request; send them once")
			return
		}
		if vars, err := core.ParseVariables(v); err != nil {
			badVars = v
		} else {
			body.Request.Variables = vars
		}
	}
	if !body.Privacy.Empty() {
		// tenancy: the body's requirement, in the header's form; the pipeline checks it as it checks the header. A bad
		// header stays, so the pipeline refuses it. The labels are checked first: a comma inside one would turn into
		// more items in the header form, such as another allowed region.
		if err := core.ValidatePrivacyNeed(body.Privacy); err != nil {
			bad(http.StatusBadRequest, "invalid", err.Error())
			return
		}
		want := body.Privacy.String()
		if in.Privacy != "" {
			if hn, err := core.ParsePrivacy(in.Privacy); err == nil && hn.String() != want {
				bad(http.StatusBadRequest, "invalid", "privacy is set in the body and in X-Bobr-Privacy with different values")
				return
			} else if err != nil {
				want = in.Privacy
			}
		}
		in.Privacy = want
	}
	if body.Settings != nil {
		// Settings change what a call sends without a registry write: only inside a named run, from a key
		// that could make the registry write itself.
		switch {
		case in.Run == "":
			bad(http.StatusBadRequest, "invalid", "settings need a run tag")
			return
		case !RoleAtLeast(in.Principal.Role, core.RoleChange):
			bad(http.StatusForbidden, "forbidden", "settings need a key with role change or admin")
			return
		}
		in.Override = body.Settings
	}
	if msg := nativeRefusal(in.Operation, &body); msg != "" {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", msg)
		return
	}
	body.Request.Format = "native"
	if badVars != nil {
		body.Request.Extra = map[string]json.RawMessage{"bobr_variables": badVars}
	}
	// With no X-Bobr-Session, request.session_id is the session: it goes on in.Session so the pipeline checks
	// it. Trimmed in place, a blank one is no session and the pipeline's own fallback finds nothing unchecked.
	body.Request.SessionID = strings.TrimSpace(body.Request.SessionID)
	in.Session = cmp.Or(in.Session, body.Request.SessionID)

	// deadline_ms wins over X-Bobr-Deadline-Ms; Call applies it. A bad header is still refused by the pipeline.
	if in.DeadlineMS >= 0 {
		in.DeadlineMS = cmp.Or(body.DeadlineMS, in.DeadlineMS)
	}
	res := a.callFlexFirst(r.Context(), in, r.Header.Get(core.HeaderLane))
	setCallHeaders(w, res)
	w.Header().Set(core.HeaderLane, servedLane(res))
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
		Attempts: nativeAttempts(res.Rows),
	})
}

// samePick reports whether two picks name the same model at the same level in project's registry: an alias, in
// any case, is its model. A pick that does not resolve, or a registry that cannot be read, compares as written.
func (a *API) samePick(project, x, y string) bool {
	if x == y {
		return true
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		return false
	}
	xm, xl, xerr := snap.CanonicalModel(x)
	ym, yl, yerr := snap.CanonicalModel(y)
	return xerr == nil && yerr == nil && xm == ym && xl == yl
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
	case len(req.Extra) > 0:
		// Extra holds fields of an inbound format bobr does not model; the native format is the model.
		return "request.extra is not accepted on the native route"
	case req.Thinking != core.ThinkingUnset && !slices.Contains(core.ThinkingLadder, req.Thinking):
		return "request.thinking: unknown level" // the level is the caller's text
	case body.DeadlineMS < 0 || body.DeadlineMS > maxDeadlineMS:
		return "deadline_ms must be from 0 to 600000"
	}
	return ""
}

// nativeRoles are the message roles of the Request schema.
var nativeRoles = []core.Role{core.RoleSystem, core.RoleUser, core.RoleAssistant, core.RoleTool}
