// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// The call pipeline: one fixed chain over the core interfaces. A later task
// replaces a part behind its interface in wire.go and never edits this chain.

// CallInput is one call after its inbound format is decoded.
type CallInput struct {
	Principal core.Principal
	Operation string // X-Bobr-Operation; "" when the caller named none
	Model     string // the model in the request body
	Tenant    string // X-Bobr-Tenant
	Entity    string // X-Bobr-Entity
	Unit      string // X-Bobr-Unit
	Session   string // X-Bobr-Session; "" when absent
	Request   *core.Request
}

// CallResult is what the inbound encoder answers with.
type CallResult struct {
	CallID   string
	Resolved *core.Resolved // nil when resolution failed
	Vendor   string         // the vendor of the last attempt; "" when none was tried
	Response *core.Response // nil unless an attempt succeeded
	CostUSD  float64        // the successful attempt's cost, rounded to 9 decimal places
	FellBack bool           // an attempt before the last one failed
	Err      error          // nil on success; else a *core.VendorError, or an error wrapping core.ErrNotFound or core.ErrInvalid
}

// Call runs one call that is not streamed through the chain: resolve, map the
// thinking level, route and send, capture, record one row per attempt.
// Authentication ran before it, in the route's key check.
func (a *API) Call(ctx context.Context, in CallInput) *CallResult {
	res := &CallResult{CallID: core.NewID()}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
	}
	project := in.Principal.Project

	// Resolve, which also picks the variant.
	snap, err := a.p.Registry.Snapshot(project)
	if err == nil {
		res.Resolved, err = a.p.Resolver.Resolve(ctx, snap, core.ResolveInput{
			Project: project, Operation: in.Operation, RequestedModel: in.Model, Type: core.TypeChat,
			Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit,
		})
	}
	if err != nil {
		res.Resolved = nil
		a.p.Ledger.Record(a.refusedRow(res, in, "", "", err))
		res.Err = err
		return res
	}
	rs := res.Resolved

	// The registry wins over the request; then map the thinking level.
	r := *in.Request
	if rs.Settings.MaxTokens > 0 {
		r.MaxTokens = rs.Settings.MaxTokens
	}
	if rs.Settings.Temperature != nil {
		temp := *rs.Settings.Temperature
		r.Temperature = &temp
	}
	asked := rs.Settings.Thinking
	if asked == core.ThinkingUnset {
		asked = in.Request.Thinking
	}
	r.Thinking = a.p.Thinking.Map(rs.Model.Capabilities, asked)

	// Route and send through the adapter. resp is the answer of the attempt that just ran.
	var resp, kept *core.Response
	send := func(ctx context.Context, t core.Target) core.Attempt {
		resp = nil
		att := core.Attempt{Target: t, StartedAt: a.p.Clock.Now()}
		start := time.Now()
		out, verr := a.sendChat(ctx, snap, t, &r)
		att.Latency = time.Since(start)
		if verr != nil {
			att.Err, att.HTTPStatus = verr, verr.HTTPStatus
			return att
		}
		if out.ID == "" {
			out.ID = "chatcmpl-" + res.CallID
		}
		resp, att.Usage, att.HTTPStatus = out, out.Usage, http.StatusOK
		return att
	}

	// Capture, then record one row per attempt.
	attempts := 0
	onAttempt := func(att core.Attempt) {
		attempts++
		row := a.attemptRow(res, in, attempts, att, asked, r.Thinking)
		if att.Err == nil && resp != nil {
			cost, src := a.p.Pricer.Cost(rs.Model, att.Target.Route, att.Usage)
			row.CostUSD, row.CostSource = round9(cost), src
			if rs.CaptureOn() {
				reqJSON, _ := json.Marshal(&r)
				respJSON, _ := json.Marshal(resp)
				row.HasCapture = a.p.Capturer.Capture(ctx, row, reqJSON, respJSON)
			}
			kept, res.CostUSD = resp, row.CostUSD
		}
		a.p.Ledger.Record(row)
		res.Vendor = att.Target.Vendor
		res.FellBack = attempts > 1
	}

	h := core.RouteHints{SessionID: in.Session}
	if h.SessionID == "" {
		h.SessionID = in.Request.SessionID
	}
	err = a.p.Router.Do(ctx, snap, rs, h, send, onAttempt)
	if err != nil && attempts == 0 {
		a.p.Ledger.Record(a.refusedRow(res, in, asked, r.Thinking, err))
	}
	if err == nil && kept == nil {
		err = errors.New("the router reported success without an answer")
	}
	res.Err = err
	if err == nil {
		res.Response = kept
	}
	return res
}

// sendChat makes one attempt. Every failure is a *core.VendorError.
func (a *API) sendChat(ctx context.Context, snap *core.Snapshot, t core.Target, req *core.Request) (*core.Response, *core.VendorError) {
	ad := a.p.Adapters[t.Adapter]
	if ad == nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: fmt.Sprintf("bobr: no %s adapter is built", t.Adapter)}
	}
	key, err := a.vendorKey(ctx, t.Project, snap.Vendors[t.Vendor].KeyRef)
	if err != nil {
		a.p.Log.Warn("vendor key not readable", "project", t.Project, "vendor", t.Vendor, "err", err)
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor key could not be read"}
	}
	t.APIKey = key
	out, err := ad.Chat(ctx, t, req)
	var ve *core.VendorError
	switch {
	case errors.As(err, &ve):
		return nil, ve
	case err != nil:
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
	case out == nil:
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the adapter returned no answer"}
	}
	return out, nil
}

// vendorKey returns the plaintext key a vendor's key_ref names: "" when keyRef is "" or no secret has that name.
func (a *API) vendorKey(ctx context.Context, project, keyRef string) (string, error) {
	if keyRef == "" {
		return "", nil
	}
	sealed, err := a.p.Store.GetSecret(ctx, project, keyRef)
	if errors.Is(err, core.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := a.p.Box.Open(sealed, secretbox.SecretAAD(project, keyRef))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// baseRow is what every row of the call shares. It never holds a Target, which holds the key, or any request or response text.
func (a *API) baseRow(res *CallResult, in CallInput) core.CallRow {
	row := core.CallRow{
		ID: res.CallID, CallID: res.CallID, Attempt: 1, Project: in.Principal.Project, StartedAt: a.p.Clock.Now(),
		Operation: in.Operation, Type: core.TypeChat, Model: in.Model, CostSource: core.CostNone, CacheStatus: "off",
		Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit, Trusted: true, Source: "gateway",
	}
	if rs := res.Resolved; rs != nil {
		row.Operation, row.Group, row.Variant, row.Type = rs.Operation, rs.Group, rs.Variant, rs.Type
		row.Model, row.ModelVersion, row.ConfigHash, row.Sensitive = rs.ModelName, rs.ModelVersion, rs.ConfigHash, rs.Sensitive
	}
	return row
}

// refusedRow is the one row of a call refused before any vendor attempt.
func (a *API) refusedRow(res *CallResult, in CallInput, asked, sent core.ThinkingLevel, err error) core.CallRow {
	row := a.baseRow(res, in)
	row.Status, row.ErrorKind, row.ThinkingAsked, row.ThinkingSent = "refused", core.ErrBadRequest, asked, sent
	if !row.Sensitive {
		row.ErrorMessage = cutRunes(err.Error(), 500)
	}
	return row
}

// attemptRow is the row of the n-th attempt (1-based).
func (a *API) attemptRow(res *CallResult, in CallInput, n int, att core.Attempt, asked, sent core.ThinkingLevel) core.CallRow {
	row := a.baseRow(res, in)
	if n > 1 {
		row.ID = core.NewID()
	}
	if !att.StartedAt.IsZero() {
		row.StartedAt = att.StartedAt
	}
	row.Attempt, row.FellBack = n, n > 1
	row.Vendor, row.VendorModel = att.Target.Vendor, att.Target.VendorModel
	row.Status, row.HTTPStatus, row.Usage = "ok", att.HTTPStatus, att.Usage
	row.LatencyMS, row.ThinkingAsked, row.ThinkingSent = att.Latency.Milliseconds(), asked, sent
	if e := att.Err; e != nil {
		row.Status, row.ErrorKind = "error", e.Kind
		if e.HTTPStatus != 0 {
			row.HTTPStatus = e.HTTPStatus
		}
		if !row.Sensitive {
			row.ErrorMessage = cutRunes(e.Message, 500)
		}
	}
	return row
}

// callInputFrom reads the principal and the X-Bobr-* request headers into a CallInput (Request and Model left empty).
func callInputFrom(r *http.Request) CallInput {
	h := func(name string) string { return strings.TrimSpace(r.Header.Get(name)) }
	return CallInput{
		Principal: principal(r), Operation: h(core.HeaderOperation), Tenant: h(core.HeaderTenant),
		Entity: h(core.HeaderEntity), Unit: h(core.HeaderUnit), Session: h(core.HeaderSession),
	}
}

// setCallHeaders writes the X-Bobr-* response headers for res, and Retry-After when res.Err is a vendor
// error of kind rate_limit, limited or circuit_open.
func setCallHeaders(w http.ResponseWriter, res *CallResult) {
	h := w.Header()
	h.Set(core.HeaderCallID, res.CallID)
	if res.Vendor != "" {
		h.Set(core.HeaderVendor, res.Vendor)
	}
	if res.Resolved != nil {
		h.Set(core.HeaderModel, res.Resolved.ModelName)
		h.Set(core.HeaderVariant, res.Resolved.Variant)
	}
	h.Set(core.HeaderCache, "off")
	cost := 0.0
	if res.Err == nil {
		cost = res.CostUSD
	}
	h.Set(core.HeaderCost, strconv.FormatFloat(cost, 'f', -1, 64))
	if res.FellBack {
		h.Set(core.HeaderFellBack, "true")
	}
	var ve *core.VendorError
	if errors.As(res.Err, &ve) && (ve.Kind == core.ErrRateLimit || ve.Kind == core.ErrLimited || ve.Kind == core.ErrCircuitOpen) {
		secs := max(1, int64(math.Ceil(ve.RetryAfter.Seconds())))
		h.Set("Retry-After", strconv.FormatInt(secs, 10))
	}
}

// callErrorStatus maps a CallResult's error to an HTTP status and an error code.
func callErrorStatus(err error) (status int, code string) {
	var ve *core.VendorError
	switch {
	case errors.Is(err, core.ErrInvalid):
		return http.StatusBadRequest, "invalid"
	case errors.Is(err, core.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case !errors.As(err, &ve):
		return http.StatusInternalServerError, "internal"
	}
	switch ve.Kind {
	case core.ErrRateLimit:
		return http.StatusTooManyRequests, string(ve.Kind)
	case core.ErrTimeout:
		return http.StatusGatewayTimeout, string(ve.Kind)
	case core.ErrCanceled:
		return 499, string(ve.Kind)
	case core.ErrBadRequest, core.ErrRefused:
		return http.StatusBadRequest, string(ve.Kind)
	case core.ErrCircuitOpen, core.ErrLimited:
		return http.StatusServiceUnavailable, string(ve.Kind)
	case core.ErrServer, core.ErrAuth, core.ErrBilling, core.ErrEmptyOutput, core.ErrBadOutput:
		return http.StatusBadGateway, string(ve.Kind)
	}
	return http.StatusInternalServerError, "internal"
}

// writeCallError answers a failed call in format f, with the status and code of callErrorStatus.
func (a *API) writeCallError(w http.ResponseWriter, f ErrorFormat, res *CallResult) {
	status, code := callErrorStatus(res.Err)
	msg := res.Err.Error()
	var ve *core.VendorError
	switch {
	case status == http.StatusInternalServerError:
		a.p.Log.Error("call failed", "call_id", res.CallID, "err", res.Err)
		msg = "internal error; the server log has the details"
	case errors.As(res.Err, &ve):
		msg = fmt.Sprintf("vendor %s: %s", res.Vendor, ve.Kind)
		if ve.Message != "" {
			msg += ": " + ve.Message
		}
	}
	writeError(w, f, status, code, msg)
}

func round9(usd float64) float64 { return math.Round(usd*1e9) / 1e9 }

// cutRunes returns s cut to its first n runes.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
