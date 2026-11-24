// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// The call pipeline: one fixed chain over the core interfaces, for every call
// type. A later task replaces a part behind its interface in wire.go and never
// edits this chain.

// CallInput is one call after its inbound format is decoded.
type CallInput struct {
	Principal core.Principal
	Operation string             // X-Bobr-Operation; "" when the caller named none
	Model     string             // the model in the request body
	Tenant    string             // X-Bobr-Tenant
	Entity    string             // X-Bobr-Entity
	Unit      string             // X-Bobr-Unit
	Session   string             // X-Bobr-Session; "" when absent
	Hop       int                // X-Bobr-Hop: the bobr gateways the call has already passed through
	Type      core.OperationType // the route's operation type; "" means chat
	Request   *core.Request      // the chat request; nil for a call that Do makes
	// Do makes one attempt of a call that is not a chat, with the adapter and
	// the target (key and hop header set), and returns what the vendor billed.
	// It keeps the answer itself. nil means chat: the pipeline calls ad.Chat.
	// A usage returned with an error is recorded and priced, like a chat's.
	Do   func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error)
	Sink StreamSink // the chat answer is streamed to it; nil means it is not streamed
}

// CallResult is what the inbound encoder answers with.
type CallResult struct {
	CallID   string
	Resolved *core.Resolved // nil when resolution failed
	Vendor   string         // the vendor of the last attempt; "" when none was tried
	Response *core.Response // the chat answer; nil unless a chat attempt succeeded
	CostUSD  float64        // the cost of every attempt of the call, summed, rounded to 9 decimal places
	FellBack bool           // an attempt before the last one failed
	Err      error          // nil on success; else a *core.VendorError, or an error wrapping core.ErrNotFound or core.ErrInvalid
}

// maxHops is the most bobr gateways a call may have passed through before this one.
const maxHops = 2

// Call runs one call through the chain. With in.Sink set, the chat answer is streamed to the sink, and Call
// returns when the stream has ended. The chain: check the input, resolve, route and send (mapping the thinking
// level per target), capture, record one row per attempt. Authentication ran before it, in the route's key check.
func (a *API) Call(ctx context.Context, in CallInput) *CallResult {
	res := &CallResult{CallID: core.NewID()}
	if in.Type == "" {
		in.Type = core.TypeChat
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
	}
	project := in.Principal.Project
	refused := func(err error) *CallResult {
		res.Resolved = nil
		a.p.Ledger.Record(a.refusedRow(ctx, res, in, "", err))
		res.Err = err
		return res
	}
	if err := checkCallInput(&in); err != nil {
		return refused(err)
	}

	// Resolve, which also picks the variant and builds the effective route.
	snap, err := a.p.Registry.Snapshot(project)
	if err == nil {
		res.Resolved, err = a.p.Resolver.Resolve(ctx, snap, core.ResolveInput{
			Project: project, Operation: in.Operation, RequestedModel: in.Model, Type: in.Type,
			Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit,
		})
	}
	if err != nil {
		return refused(err)
	}
	rs := res.Resolved

	// The registry wins over the request.
	var base core.Request
	var asked core.ThinkingLevel
	h := core.RouteHints{SessionID: in.Session}
	if in.Request != nil {
		base = *in.Request
		if rs.Settings.MaxTokens > 0 {
			base.MaxTokens = rs.Settings.MaxTokens
		}
		if rs.Settings.Temperature != nil {
			temp := *rs.Settings.Temperature
			base.Temperature = &temp
		}
		if asked = rs.Settings.Thinking; asked == core.ThinkingUnset {
			asked = in.Request.Thinking
		}
		if h.SessionID == "" {
			h.SessionID = in.Request.SessionID
		}
		h.CacheKey = cacheKey(in.Request)
	}

	// Route and send through the adapter. sent and resp are the request and the answer of the attempt that just ran.
	// callCtx is the call's own context: its deadline and the caller's cancel, which a stream keeps after the
	// router's deadline on the attempt is dropped.
	var sent *core.Request
	var resp, kept *core.Response
	callCtx := ctx
	attempts, succeeded := 0, false
	send := func(ctx context.Context, t core.Target) core.Attempt {
		sent, resp = nil, nil
		att := core.Attempt{Target: t, StartedAt: a.p.Clock.Now()}
		do := in.Do
		if do == nil {
			// The thinking level is mapped once per target: a vendor may accept other levels than the model declares.
			req := base
			caps := rs.Model.Capabilities
			if t.Route.Capabilities != nil {
				caps = *t.Route.Capabilities
			}
			req.Thinking = a.p.Thinking.Map(caps, asked)
			sent, att.ThinkingSent = &req, req.Thinking
			do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
				out, err := ad.Chat(ctx, t, &req)
				if out == nil {
					if err == nil {
						err = errors.New("the adapter returned no answer")
					}
					return core.Usage{}, err
				}
				if out.ID == "" {
					out.ID = "chatcmpl-" + res.CallID
				}
				resp = out
				return out.Usage, err
			}
			if in.Sink != nil {
				do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
					out := a.sendStream(ctx, callCtx, ad, t, &req, in.Sink, StreamStart{
						CallID: res.CallID, Resolved: rs, Vendor: t.Vendor, FellBack: attempts > 0,
					})
					att.Committed, att.TTFT, resp = out.Committed, out.TTFT, out.Response
					if out.Err != nil {
						return out.Usage, out.Err
					}
					return out.Usage, nil // never a nil *core.VendorError inside an error
				}
			}
		}
		start := time.Now()
		att.Usage, att.Err = a.attempt(ctx, snap, t, in.Hop, do)
		att.Latency = time.Since(start)
		if att.Err != nil {
			att.HTTPStatus = att.Err.HTTPStatus
		} else {
			att.HTTPStatus = http.StatusOK
		}
		return att
	}

	// Price, capture, then record one row per attempt.
	onAttempt := func(att core.Attempt) {
		attempts++
		row := a.attemptRow(res, in, attempts, att, asked)
		// A failed attempt the vendor billed is priced too: the ledger records what was charged.
		if hasUsage(att.Usage) {
			cost, src := a.p.Pricer.Cost(rs.Model, att.Target.Route, att.Usage)
			row.CostUSD, row.CostSource = round9(cost), src
			res.CostUSD = round9(res.CostUSD + row.CostUSD)
		}
		if att.Err == nil {
			succeeded = true
			if resp != nil {
				row.FinishReason, kept = resp.FinishReason, resp
				if rs.CaptureOn() {
					reqJSON, _ := json.Marshal(sent)
					respJSON, _ := json.Marshal(resp)
					row.HasCapture = a.p.Capturer.Capture(ctx, row, reqJSON, respJSON)
				}
			}
		}
		a.p.Ledger.Record(row)
		res.Vendor = att.Target.Vendor
		res.FellBack = attempts > 1
	}

	err = a.p.Router.Do(ctx, snap, rs, h, send, onAttempt)
	if err != nil && attempts == 0 {
		a.p.Ledger.Record(a.refusedRow(ctx, res, in, asked, err))
	}
	if err == nil && !succeeded {
		err = errors.New("the router reported success without an answer")
	}
	res.Err = err
	if err == nil {
		res.Response = kept
	}
	return res
}

// attempt makes one attempt at t through do: it finds the adapter, opens the
// vendor's key from the snapshot, sets X-Bobr-Hop, and turns every failure
// into a *core.VendorError whose message never holds the key. The usage comes
// back with an error too, when the vendor billed an answer bobr refused.
func (a *API) attempt(ctx context.Context, snap *core.Snapshot, t core.Target, hop int,
	do func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error)) (core.Usage, *core.VendorError) {
	if ctx.Err() != nil {
		return core.Usage{}, &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
	}
	ad := a.p.Adapters[t.Adapter]
	if ad == nil {
		return core.Usage{}, &core.VendorError{Kind: core.ErrServer, Message: fmt.Sprintf("bobr: no %s adapter is built", t.Adapter)}
	}
	key, err := a.vendorKey(snap, t.Vendor)
	if err != nil {
		a.p.Log.Warn("vendor key not readable", "project", t.Project, "vendor", t.Vendor, "err", err)
		return core.Usage{}, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor key could not be read"}
	}
	t.APIKey = key
	headers := maps.Clone(t.Headers)
	if headers == nil {
		headers = map[string]string{}
	}
	headers[core.HeaderHop] = strconv.Itoa(hop + 1)
	t.Headers = headers

	usage, err := do(ctx, ad, t)
	if err == nil {
		return usage, nil
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		ve = &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
	}
	if key != "" && strings.Contains(ve.Message, key) {
		scrubbed := *ve
		scrubbed.Message = strings.ReplaceAll(ve.Message, key, "[vendor key]")
		ve = &scrubbed
	}
	return usage, ve
}

// vendorKey returns the plaintext key of a vendor, opened from the snapshot's sealed secrets:
// "" when the vendor names no key_ref or no secret has that name.
func (a *API) vendorKey(snap *core.Snapshot, vendor string) (string, error) {
	keyRef := snap.Vendors[vendor].KeyRef
	sealed, ok := snap.Secrets[keyRef]
	if keyRef == "" || !ok {
		return "", nil
	}
	plain, err := a.p.Box.Open(sealed, secretbox.SecretAAD(snap.Project, keyRef))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// cacheKey is RouteHints.CacheKey for a chat request: its prompt_cache_key, else the hex SHA-256 of the
// tools, system and messages up to and including the last part with a cache hint; "" when nothing is marked.
func cacheKey(req *core.Request) string {
	if req.PromptCacheKey != "" {
		return req.PromptCacheKey
	}
	var prefix struct {
		Tools    []core.Tool        `json:"tools,omitempty"`
		System   []core.ContentPart `json:"system,omitempty"`
		Messages []core.Message     `json:"messages,omitempty"`
	}
	marked := false
	// Walk backwards: the first hint found is the last one of the request, and everything before it is the prefix.
	for i := len(req.Messages) - 1; i >= 0 && !marked; i-- {
		for j := len(req.Messages[i].Content) - 1; j >= 0; j-- {
			if req.Messages[i].Content[j].Cache != nil {
				last := req.Messages[i]
				last.Content = last.Content[:j+1]
				prefix.Tools, prefix.System = req.Tools, req.System
				prefix.Messages = append(append([]core.Message{}, req.Messages[:i]...), last)
				marked = true
				break
			}
		}
	}
	for j := len(req.System) - 1; j >= 0 && !marked; j-- {
		if req.System[j].Cache != nil {
			prefix.Tools, prefix.System, marked = req.Tools, req.System[:j+1], true
		}
	}
	for j := len(req.Tools) - 1; j >= 0 && !marked; j-- {
		if req.Tools[j].Cache != nil {
			prefix.Tools, marked = req.Tools[:j+1], true
		}
	}
	if !marked {
		return ""
	}
	b, _ := json.Marshal(prefix)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// hasUsage reports whether the vendor billed anything for an attempt.
func hasUsage(u core.Usage) bool {
	return u.InputTokens != 0 || u.CacheReadTokens != 0 || u.CacheWriteTokens != 0 || u.CacheWriteLongTokens != 0 ||
		u.ReasoningTokens != 0 || u.OutputTokens != 0 || u.Units != 0 || u.VendorCostUSD != nil
}

// maxCallField is the most bytes a caller's X-Bobr-* value or model name may have.
const maxCallField = 256

// plainText reports whether v is at most limit bytes of valid UTF-8 with no control characters.
func plainText(v string, limit int) bool {
	return len(v) <= limit && utf8.ValidString(v) && !strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// checkCallInput refuses a call whose X-Bobr-* values or model name are over 256 bytes, are not valid
// UTF-8 or hold control characters, and one that has passed through too many gateways. It empties each
// field it refuses, so the refused row never stores it. The error wraps core.ErrInvalid, or is errHops.
func checkCallInput(in *CallInput) error {
	var err error
	for _, f := range []struct {
		name  string
		value *string
	}{
		{core.HeaderOperation, &in.Operation}, {core.HeaderTenant, &in.Tenant}, {core.HeaderEntity, &in.Entity},
		{core.HeaderUnit, &in.Unit}, {core.HeaderSession, &in.Session}, {"model", &in.Model},
	} {
		if !plainText(*f.value, maxCallField) {
			*f.value = ""
			if err == nil {
				err = core.Errorf(core.ErrInvalid, "%s must be at most %d bytes of valid UTF-8, with no control characters", f.name, maxCallField)
			}
		}
	}
	if err == nil && in.Hop > maxHops {
		err = errHops
	}
	return err
}

// baseRow is what every row of the call shares. It never holds a Target, which holds the key, or any request or response text.
func (a *API) baseRow(res *CallResult, in CallInput) core.CallRow {
	typ := in.Type
	if typ == "" {
		typ = core.TypeChat
	}
	row := core.CallRow{
		ID: res.CallID, CallID: res.CallID, Attempt: 1, Project: in.Principal.Project, StartedAt: a.p.Clock.Now(),
		Operation: in.Operation, Type: typ, Model: in.Model, CostSource: core.CostNone, CacheStatus: "off",
		Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit, Trusted: true, Source: "gateway",
	}
	if rs := res.Resolved; rs != nil {
		row.Operation, row.Group, row.Variant, row.Type = rs.Operation, rs.Group, rs.Variant, rs.Type
		row.Model, row.ModelVersion, row.ConfigHash, row.Sensitive = rs.ModelName, rs.ModelVersion, rs.ConfigHash, rs.Sensitive
	}
	return row
}

// refusedRow is the one row of a call refused before any vendor attempt. Its error kind is canceled when
// the request was canceled, whatever it was doing; bad_request when the call itself is wrong (an error
// wrapping core.ErrInvalid or core.ErrNotFound, or too many hops); a vendor error's own kind; and
// server_error for anything else, such as a registry that could not be loaded.
func (a *API) refusedRow(ctx context.Context, res *CallResult, in CallInput, asked core.ThinkingLevel, err error) core.CallRow {
	row := a.baseRow(res, in)
	row.Status, row.ThinkingAsked = "refused", asked
	var ve *core.VendorError
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		row.ErrorKind = core.ErrCanceled
	case errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrNotFound), errors.Is(err, errHops):
		row.ErrorKind = core.ErrBadRequest
	case errors.As(err, &ve):
		row.ErrorKind = ve.Kind
	default:
		row.ErrorKind = core.ErrServer
	}
	if !row.Sensitive {
		row.ErrorMessage = cutRunes(err.Error(), 500)
	}
	return row
}

// refuse answers a call refused after the key check and before the pipeline: a call id, one refused row,
// the call headers, x-should-retry and the error. Every call route answers such a refusal through it, so
// every answer after the key check carries X-Bobr-Call-Id and leaves a row. The row's error kind is
// limited for code "limited" (answered with Retry-After: 1), canceled for code "canceled", server_error
// for another status of 500 or more, and bad_request for the rest. msg must be bobr's own words, never
// request text.
func (a *API) refuse(w http.ResponseWriter, f ErrorFormat, in CallInput, status int, code, msg string) {
	res := &CallResult{CallID: core.NewID()}
	_ = checkCallInput(&in) // only to empty a field the row must not store
	row := a.baseRow(res, in)
	row.Status, row.ErrorKind, row.HTTPStatus, row.ErrorMessage = "refused", core.ErrBadRequest, 0, cutRunes(msg, 500)
	retry := "false"
	switch {
	case code == string(core.ErrLimited):
		row.ErrorKind, retry = core.ErrLimited, "true"
		w.Header().Set("Retry-After", "1")
	case code == string(core.ErrCanceled):
		row.ErrorKind = core.ErrCanceled
	case status >= http.StatusInternalServerError:
		row.ErrorKind = core.ErrServer
	}
	a.p.Ledger.Record(row)
	setCallHeaders(w, res)
	w.Header().Set(core.HeaderShouldRetry, retry)
	writeError(w, f, status, code, msg)
}

// attemptRow is the row of the n-th attempt (1-based).
func (a *API) attemptRow(res *CallResult, in CallInput, n int, att core.Attempt, asked core.ThinkingLevel) core.CallRow {
	row := a.baseRow(res, in)
	if n > 1 {
		row.ID = core.NewID()
	}
	if !att.StartedAt.IsZero() {
		row.StartedAt = att.StartedAt
	}
	row.Attempt, row.FellBack, row.Tier = n, n > 1, att.Target.Tier
	row.Vendor, row.VendorModel = att.Target.Vendor, att.Target.VendorModel
	row.Status, row.HTTPStatus, row.Usage = "ok", att.HTTPStatus, att.Usage
	row.LatencyMS, row.ThinkingAsked, row.ThinkingSent = att.Latency.Milliseconds(), asked, att.ThinkingSent
	row.Stream = in.Sink != nil
	row.TTFTMS = att.TTFT.Milliseconds()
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

// callInputFrom reads the principal and the X-Bobr-* request headers into a CallInput (Request, Model, Type and Do left empty).
func callInputFrom(r *http.Request) CallInput {
	h := func(name string) string { return strings.TrimSpace(r.Header.Get(name)) }
	hop, _ := strconv.Atoi(h(core.HeaderHop)) // not a number counts as 0
	return CallInput{
		Principal: principal(r), Operation: h(core.HeaderOperation), Tenant: h(core.HeaderTenant),
		Entity: h(core.HeaderEntity), Unit: h(core.HeaderUnit), Session: h(core.HeaderSession), Hop: max(0, hop),
	}
}

// setCallHeaders writes the X-Bobr-* response headers for res. The error answer's own headers
// (Retry-After, x-should-retry) come from writeCallError and refuse.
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
	h.Set(core.HeaderCost, strconv.FormatFloat(res.CostUSD, 'f', -1, 64))
	if res.FellBack {
		h.Set(core.HeaderFellBack, "true")
	}
}

func round9(usd float64) float64 { return math.Round(usd*1e9) / 1e9 }

// cutRunes returns s cut to its first n runes.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
