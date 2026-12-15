// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// The realtime relay: GET /v1/realtime/{kind} upgrades to a websocket, and bobr relays it frame for frame to
// the vendor the operation's route picks. The vendor is picked once, at connect; the socket's one row is
// written when it closes.

const (
	realtimePattern     = "GET /v1/realtime/{kind}"
	realtimeLifeDefault = time.Hour
	realtimeLifeMaxMS   = 14_400_000       // 4 hours
	realtimeMaxMessage  = 1 << 20          // the most bytes of one message, either way
	realtimeOpenDefault = 30 * time.Second // the dial's bound when the route entry sets no timeout_ms
	realtimeCloseWait   = 5 * time.Second  // how long the closing handshake may take, after the socket's life
)

// realtime is GET /v1/realtime/{kind}.
func (a *API) realtime(w http.ResponseWriter, r *http.Request) {
	in := callInputFrom(r)
	in.Type = core.TypeRealtime // first, so a refusal leaves a realtime row
	kind := core.RealtimeKind(r.PathValue("kind"))
	if !slices.Contains(core.RealtimeKinds, kind) {
		a.refuse(w, FormatAdmin, in, http.StatusNotFound, "not_found", "the realtime kind must be listen, speak or agent")
		return
	}
	if err := wsproto.CheckUpgrade(r); err != nil {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", "a realtime call is a websocket upgrade: "+err.Error())
		return
	}
	in.DeadlineMS = 0  // the socket's life is not a call deadline: Call refuses one over 10 minutes
	in.ReserveMS = nil // nor does a socket keep a reserve for the route's last tier: X-Bobr-Reserve-Ms is ignored
	life, err := realtimeLife(r.Header.Get(core.HeaderDeadline))
	if err != nil {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	in.HoldFor = life + realtimeCloseWait // the budgets count an open socket's money in flight until its row
	query := r.URL.Query()
	in.Model = query.Get("model")
	query.Del("model")
	in.CallID = core.NewID() // the 101 carries it before Call returns
	ctx, cancel := context.WithTimeout(r.Context(), life)
	defer cancel()
	// The socket's slot, held from before the dial until the handler returns. DrainRealtime ends ctx with
	// errStopping as its cause, which Pipe sends as the close reason, when the socket outlasts the drain.
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	release, refusal := a.sockets.take(in.Principal.Project, stop)
	if refusal != "" {
		a.refuse(w, FormatAdmin, in, http.StatusServiceUnavailable, string(core.ErrLimited), refusal)
		return
	}
	defer release()

	// committed: an attempt reached the caller's upgrade, so no other vendor is tried after it. hijacked: the
	// caller's connection left net/http (its 101 went out, or failed to), so the handler writes nothing more.
	committed, hijacked := false, false
	in.Committed = func() bool { return committed }
	// The rate limits' wait and mark, which Call sets before the first attempt; the 101 carries them.
	var rateWait time.Duration
	var rateMark *core.RateLimitMark
	in.rated = func(wait time.Duration, mark *core.RateLimitMark) { rateWait, rateMark = wait, mark }
	// tenancy: whether the call has a privacy requirement, as the row's privacy_met says. Every route entry left
	// meets it, by any claim, and the plan keeps the socket within that claim.
	private := false
	var renamed []string // the notes on the former names the call named, which the 101 carries
	in.resolved = func(rs *core.Resolved, notes []string) { private, renamed = rs.Privacy != nil, notes }
	in.Do = func(actx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		rl, ok := core.AdapterAs[core.Relayer](ad)
		if !ok {
			return core.Usage{}, &core.VendorError{Kind: core.ErrBadRequest, NotSent: true, Message: "bobr: vendor " + t.Vendor + " cannot relay realtime sockets"}
		}
		plan, err := rl.Relay(t, core.RelayRequest{Kind: kind, Query: query, Private: private})
		if err != nil {
			return core.Usage{}, err
		}
		if plan == nil {
			return core.Usage{}, errors.New("the adapter returned no relay plan") // the pipeline makes it server_error "bobr: ..."
		}
		// tenancy: a privacy claim's fields reach the vendor or the socket never opens. bobr adds the headers
		// itself; only the adapter knows where the vendor takes body fields, so its plan must say it sent them.
		if len(t.ExtraBody) > 0 && !plan.ExtraBodySent {
			return core.Usage{}, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
				Message: "bobr: vendor " + t.Vendor + " does not send the privacy claim's body fields on a realtime socket: the socket was not opened"}
		}
		header := plan.Header.Clone()
		if header == nil {
			header = http.Header{}
		}
		for k, v := range t.Headers {
			header.Set(k, v)
		}
		// actx is the attempt's: the route entry's timeout_ms bounds the dial and the handshake only. With none,
		// the open timeout does, so a vendor that never answers the upgrade fails like any dial and the route
		// moves on. Dial stops watching dctx when it returns: the timeout never reaches the open socket.
		dctx := actx
		if t.Route.TimeoutMS <= 0 {
			open := a.p.RealtimeOpen
			if open <= 0 {
				open = realtimeOpenDefault
			}
			var cancel context.CancelFunc
			dctx, cancel = context.WithTimeout(actx, open)
			defer cancel()
		}
		vendor, resp, err := wsproto.Dial(dctx, plan.URL, header, a.p.RealtimeDialer, nil)
		if err != nil {
			return core.Usage{}, dialError(dctx, plan, err)
		}
		// The 101 is the gate's success: how the socket ends, maybe hours later, counts toward no circuit. Its
		// concurrency slot is still held until it closes.
		core.ScoreAttempt(actx, nil)
		start := time.Now()
		h := http.Header{}
		h.Set(core.HeaderCallID, in.CallID)
		h.Set(core.HeaderVendor, t.Vendor)
		h.Set(core.HeaderModel, t.Model)
		setRateHeaders(h, rateWait, rateMark)
		for _, note := range renamed {
			h.Add(core.HeaderRenamed, note)
		}
		for _, name := range plan.PassHeaders {
			if v := resp.Header.Get(name); v != "" {
				h.Set(name, v)
			}
		}
		committed = true
		caller, err := wsproto.Accept(w, r, h)
		if err != nil {
			_ = vendor.WriteRaw(wsproto.CloseFrame(wsproto.CloseGoingAway, "", true))
			_ = vendor.Close()
			if errors.Is(err, http.ErrNotSupported) { // the connection cannot be taken: it is still the handler's to answer
				return core.Usage{}, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the caller's connection cannot be upgraded"}
			}
			hijacked = true
			return core.Usage{}, &core.VendorError{Kind: core.ErrCanceled, Message: "bobr: the caller's upgrade failed"}
		}
		hijacked = true
		g := &relayGuard{a: a, plan: plan, callID: in.CallID, vendor: t.Vendor}
		// ctx is the socket's: its life, and the caller's request.
		end := wsproto.Pipe(ctx, caller, vendor, wsproto.PipeOptions{MaxMessage: realtimeMaxMessage, CloseWait: realtimeCloseWait,
			OnMessage: g.onMessage(), FirstCallerText: g.firstText(), CallerText: g.callerText(), CallerBinary: g.callerBinary(),
			CallerTextOnly: plan.CallerTextOnly})
		return g.usage(time.Since(start)), closeError(end)
	}
	res := a.Call(ctx, in)
	if hijacked {
		return // the socket ran, or the caller's connection was taken for it; its row is written
	}
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatAdmin, res)
		return
	}
	writeError(w, FormatAdmin, http.StatusInternalServerError, "internal", "the call ended without a socket")
}

// realtimeLife is a socket's most life from X-Bobr-Deadline-Ms: 1 hour when absent, else 1 ms to 4 hours.
func realtimeLife(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return realtimeLifeDefault, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 || n > realtimeLifeMaxMS || strings.ContainsFunc(v, func(r rune) bool { return r < '0' || r > '9' }) {
		return 0, fmt.Errorf("%s must be a whole number from 1 to %d on a realtime socket", core.HeaderDeadline, realtimeLifeMaxMS)
	}
	return time.Duration(n) * time.Millisecond, nil
}

// dialError is the attempt's error for a dial that did not reach a 101. Its message is fixed text: Go's own
// names the address bobr dialed, which a caller must never see.
func dialError(ctx context.Context, plan *core.RelayPlan, err error) error {
	var he *wsproto.HandshakeError
	var ne net.Error
	switch {
	case errors.As(err, &he):
		var ve *core.VendorError
		if plan.Refused != nil {
			ve = plan.Refused(he.Status, he.Header, he.Body)
		}
		if ve == nil {
			ve = &core.VendorError{Kind: core.ErrServer, Message: fmt.Sprintf("bobr: the vendor answered the upgrade with %d", he.Status)}
		}
		if ve.HTTPStatus == 0 {
			ve.HTTPStatus = he.Status
		}
		return ve
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: the vendor's socket did not open in time"}
	case ctx.Err() != nil:
		return &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
	case errors.Is(err, wsproto.ErrProtocol):
		return &core.VendorError{Kind: core.ErrBadOutput, Message: "bobr: the vendor's 101 is not a websocket upgrade bobr accepts"}
	}
	return &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's socket did not open: connection failed"}
}

// closeError is the row's error for how a socket ended; nil is ok.
func closeError(res wsproto.PipeResult) error {
	var ve *core.VendorError
	if errors.As(res.Err, &ve) {
		return ve // the plan's FirstText or CallerText refused a message
	}
	if errors.Is(res.Err, wsproto.ErrFirstNotText) { // only a plan under a privacy claim sets FirstText
		return &core.VendorError{Kind: core.ErrPrivacy,
			Message: "bobr: under a privacy claim, the first message of the socket must be text, for bobr to check it"}
	}
	if errors.Is(res.Err, wsproto.ErrCallerBinary) {
		return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: this socket takes only text messages from the caller"}
	}
	msg := fmt.Sprintf("the socket closed with %d", res.Code)
	if res.Reason != "" {
		msg += ": " + res.Reason
	}
	switch res.ClosedBy {
	case wsproto.ByCaller:
		return nil
	case wsproto.ByVendor:
		switch res.Code {
		case wsproto.CloseNormal, wsproto.CloseGoingAway, wsproto.CloseNoStatus:
			return nil
		case wsproto.CloseProtocolError, 1003, 1007, wsproto.ClosePolicy, wsproto.CloseTooBig:
			return &core.VendorError{Kind: core.ErrBadRequest, Message: "vendor: " + msg}
		}
		return &core.VendorError{Kind: core.ErrServer, Message: "vendor: " + msg}
	}
	switch {
	case res.Fault == wsproto.ByCaller:
		return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the caller broke the protocol; " + msg}
	case res.Fault == wsproto.ByVendor:
		return &core.VendorError{Kind: core.ErrBadOutput, Message: "bobr: the vendor broke the protocol; " + msg}
	case res.Code == wsproto.ClosePolicy: // a message was refused with an error that is not a *VendorError
		return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the first message was refused: " + errText(res.Err)}
	case errors.Is(res.Err, context.DeadlineExceeded):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: the socket reached its most life"}
	}
	return &core.VendorError{Kind: core.ErrCanceled, Message: "bobr: " + msg}
}

func errText(err error) string {
	if err == nil {
		return "no reason given"
	}
	return err.Error()
}

// relayGuard runs the plan's adapter code that Pipe calls on its own goroutines, past the router's recover: a
// panic there (an adapter tripping on a vendor's garbage) is logged, its type and stack only, and never takes
// the process down. A meter that panicked counts nothing more.
type relayGuard struct {
	a      *API
	plan   *core.RelayPlan
	callID string
	vendor string
	broken bool // the meter panicked; Pipe calls OnMessage under its lock, and usage runs after Pipe returned
}

func (g *relayGuard) recovered(v any) {
	g.a.p.Log.Error("panic", "route", realtimePattern, "call_id", g.callID, "vendor", g.vendor,
		"type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
}

func (g *relayGuard) onMessage() func(fromCaller, text bool, data []byte, size int64) {
	if g.plan.Meter == nil {
		return nil
	}
	return func(fromCaller, text bool, data []byte, size int64) {
		if g.broken {
			return
		}
		defer func() {
			if v := recover(); v != nil {
				g.broken = true
				g.recovered(v)
			}
		}()
		g.plan.Meter.Message(fromCaller, text, data, size)
	}
}

func (g *relayGuard) firstText() func(msg []byte) ([]byte, error) {
	if g.plan.FirstText == nil {
		return nil
	}
	return func(msg []byte) (out []byte, err error) {
		defer func() {
			if v := recover(); v != nil {
				g.recovered(v)
				out, err = nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the adapter failed on the first message"}
			}
		}()
		return g.plan.FirstText(msg)
	}
}

func (g *relayGuard) callerText() func(msg []byte) error { return g.check(g.plan.CallerText) }

func (g *relayGuard) callerBinary() func(msg []byte) error { return g.check(g.plan.CallerBinary) }

// check guards one of the plan's message checks: nil stays nil, and a panic refuses the message.
func (g *relayGuard) check(f func(msg []byte) error) func(msg []byte) error {
	if f == nil {
		return nil
	}
	return func(msg []byte) (err error) {
		defer func() {
			if v := recover(); v != nil {
				g.recovered(v)
				err = &core.VendorError{Kind: core.ErrServer, Message: "bobr: the adapter failed on a message"}
			}
		}()
		return f(msg)
	}
}

func (g *relayGuard) usage(life time.Duration) (u core.Usage) {
	if g.plan.Meter == nil {
		return core.Usage{}
	}
	defer func() {
		if v := recover(); v != nil {
			g.recovered(v)
			u = core.Usage{}
		}
	}()
	return g.plan.Meter.Usage(life)
}

// withErrorHeaders wraps the realtime route, key check included: an answer that is not a 101 gets X-Bobr-Error,
// its body's error.code, and X-Bobr-Error-Kind, its error.kind when it has one. A websocket client reads a
// refused upgrade's status and headers, never its body.
func withErrorHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ew := &errorHeaderWriter{ResponseWriter: w}
		next.ServeHTTP(ew, r)
		ew.flush() // a status written with no body
	})
}

// errorHeaderWriter holds an error status until its body comes, to copy the body's code into the headers. Every
// error answer goes through writeJSON, which writes the whole body in one Write.
type errorHeaderWriter struct {
	http.ResponseWriter
	status int // the held status; 0 when none is held
}

func (e *errorHeaderWriter) WriteHeader(status int) {
	if status < http.StatusBadRequest {
		e.ResponseWriter.WriteHeader(status)
		return
	}
	e.status = status
}

func (e *errorHeaderWriter) Write(b []byte) (int, error) {
	if e.status != 0 {
		var body struct {
			Error struct {
				Code string `json:"code"`
				Kind string `json:"kind"`
			} `json:"error"`
		}
		if json.Unmarshal(b, &body) == nil && body.Error.Code != "" {
			e.Header().Set(core.HeaderError, body.Error.Code)
			if body.Error.Kind != "" {
				e.Header().Set(core.HeaderErrorKind, body.Error.Kind)
			}
		}
		e.flush()
	}
	return e.ResponseWriter.Write(b)
}

func (e *errorHeaderWriter) flush() {
	if e.status != 0 {
		e.ResponseWriter.WriteHeader(e.status)
		e.status = 0
	}
}

// Unwrap lets http.ResponseController reach the connection to hijack it and set its deadlines.
func (e *errorHeaderWriter) Unwrap() http.ResponseWriter { return e.ResponseWriter }
