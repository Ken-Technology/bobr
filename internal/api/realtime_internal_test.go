// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// How a socket ended decides its row: who closed it, with which code, and who broke a rule.
func TestRealtimeCloseError(t *testing.T) {
	refused := &core.VendorError{Kind: core.ErrPrivacy, Message: "bobr: the claim's field cannot be sent"}
	for _, c := range []struct {
		name string
		res  wsproto.PipeResult
		want core.ErrorKind // "" is ok
	}{
		{"the caller closes", wsproto.PipeResult{ClosedBy: wsproto.ByCaller, Code: wsproto.CloseInternal}, ""},
		{"the caller drops", wsproto.PipeResult{ClosedBy: wsproto.ByCaller, Code: wsproto.CloseAbnormal}, ""},
		{"the vendor closes normally", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.CloseNormal}, ""},
		{"the vendor goes away", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.CloseGoingAway}, ""},
		{"the vendor closes with no code", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.CloseNoStatus}, ""},
		{"the vendor's 1002", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.CloseProtocolError}, core.ErrBadRequest},
		{"the vendor's 1003", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: 1003}, core.ErrBadRequest},
		{"the vendor's 1007", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: 1007}, core.ErrBadRequest},
		{"the vendor's 1008", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.ClosePolicy}, core.ErrBadRequest},
		{"the vendor's 1009", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.CloseTooBig}, core.ErrBadRequest},
		{"the vendor drops", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.CloseAbnormal}, core.ErrServer},
		{"the vendor's 1011", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: wsproto.CloseInternal}, core.ErrServer},
		{"the vendor's 1014", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: 1014}, core.ErrServer},
		{"the vendor's 4000", wsproto.PipeResult{ClosedBy: wsproto.ByVendor, Code: 4000}, core.ErrServer},
		{"the caller breaks the protocol", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.CloseProtocolError,
			Fault: wsproto.ByCaller, Err: wsproto.ErrProtocol}, core.ErrBadRequest},
		{"the caller's message is too big", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.CloseTooBig,
			Fault: wsproto.ByCaller, Err: wsproto.ErrTooBig}, core.ErrBadRequest},
		{"the vendor breaks the protocol", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.CloseProtocolError,
			Fault: wsproto.ByVendor, Err: wsproto.ErrProtocol}, core.ErrBadOutput},
		{"the life ran out", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.CloseGoingAway, Err: context.DeadlineExceeded}, core.ErrTimeout},
		{"the request ended", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.CloseGoingAway, Err: context.Canceled}, core.ErrCanceled},
		{"the first message refused", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.ClosePolicy, Err: refused}, core.ErrPrivacy},
		{"a binary first message", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.ClosePolicy,
			Err: wsproto.ErrFirstNotText}, core.ErrPrivacy}, // only a claim sets FirstText
		{"a binary message on a text-only socket", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.ClosePolicy,
			Err: wsproto.ErrCallerBinary}, core.ErrBadRequest},
		{"another refusal", wsproto.PipeResult{ClosedBy: wsproto.ByBobr, Code: wsproto.ClosePolicy,
			Err: errors.New("not a vendor error")}, core.ErrBadRequest},
	} {
		err := closeError(c.res)
		var ve *core.VendorError
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v, want ok", c.name, err)
		case c.want != "" && (!errors.As(err, &ve) || ve.Kind != c.want):
			t.Errorf("%s: %v, want %s", c.name, err, c.want)
		}
	}
}

// X-Bobr-Deadline-Ms is the socket's life: 1 hour when absent, else 1 ms to 4 hours, digits only.
func TestRealtimeLifeHeader(t *testing.T) {
	for v, want := range map[string]time.Duration{"": time.Hour, "1": time.Millisecond, "300": 300 * time.Millisecond,
		" 14400000 ": 4 * time.Hour} {
		if got, err := realtimeLife(v); err != nil || got != want {
			t.Errorf("realtimeLife(%q) = %v, %v; want %v", v, got, err, want)
		}
	}
	for _, v := range []string{"0", "-1", "+300", "14400001", "1.5", "1e3", "an hour"} {
		if _, err := realtimeLife(v); err == nil {
			t.Errorf("realtimeLife(%q) took it", v)
		}
	}
}

// The spec's X-Bobr-Deadline-Ms on the realtime route takes every life the route takes, 1 ms to 4 hours, so a
// client that validates against it never refuses a valid socket life.
func TestRealtimeDeadlineInTheSpec(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range doc.Paths.Value("/v1/realtime/{kind}").Get.Parameters {
		if p.Value.In != openapi3.ParameterInHeader || p.Value.Name != core.HeaderDeadline {
			continue
		}
		if s := p.Value.Schema.Value; s.Min == nil || *s.Min != 1 || s.Max == nil || *s.Max != realtimeLifeMaxMS {
			t.Fatalf("the spec takes %v to %v, want 1 to %d", deref(s.Min), deref(s.Max), realtimeLifeMaxMS)
		}
		return
	}
	t.Fatalf("the realtime route lists no %s", core.HeaderDeadline)
}

func deref(f *float64) any {
	if f == nil {
		return "none"
	}
	return *f
}

// A refused handshake is the plan's error, with the vendor's status; a refusal the plan does not map, a dial that
// timed out and one that failed name no address.
func TestRealtimeDialError(t *testing.T) {
	he := &wsproto.HandshakeError{Status: http.StatusUnauthorized}
	plan := &core.RelayPlan{Refused: func(int, http.Header, []byte) *core.VendorError {
		return &core.VendorError{Kind: core.ErrAuth, Message: "refused"}
	}}
	var ve *core.VendorError
	if err := dialError(context.Background(), plan, he); !errors.As(err, &ve) || ve.Kind != core.ErrAuth || ve.HTTPStatus != 401 {
		t.Errorf("mapped refusal = %v", err)
	}
	plan.Refused = func(int, http.Header, []byte) *core.VendorError { return nil }
	if err := dialError(context.Background(), plan, he); !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.HTTPStatus != 401 {
		t.Errorf("unmapped refusal = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
	defer cancel()
	if err := dialError(ctx, plan, context.DeadlineExceeded); !errors.As(err, &ve) || ve.Kind != core.ErrTimeout {
		t.Errorf("timed out = %v", err)
	}
	err := dialError(context.Background(), plan, errors.New("dial tcp 10.1.2.3:443: connect: connection refused"))
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != "bobr: the vendor's socket did not open: connection failed" {
		t.Errorf("failed = %v", err)
	}
}

// New fills the realtime dialer: it follows the address rule, so the cloud metadata address is never dialed.
func TestRealtimeDialerDefault(t *testing.T) {
	d := New(Parts{}).Parts().RealtimeDialer
	if d == nil {
		t.Fatal("RealtimeDialer is nil")
	}
	if c, err := d.Dial("tcp", "169.254.169.254:80"); err == nil {
		c.Close()
		t.Fatal("the dialer reached the metadata address")
	}
}

type panicMeter struct{}

func (panicMeter) Message(bool, bool, []byte, int64) { panic("a vendor's garbage") }
func (panicMeter) Usage(time.Duration) core.Usage    { panic("a vendor's garbage") }

// Pipe calls the plan's meter and first-message hook on its own goroutines: a panic there is logged, never fatal.
func TestRealtimeGuardRecovers(t *testing.T) {
	a := &API{p: Parts{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	g := &relayGuard{a: a, plan: &core.RelayPlan{Meter: panicMeter{},
		FirstText:  func([]byte) ([]byte, error) { panic("a vendor's garbage") },
		CallerText: func([]byte) error { panic("a vendor's garbage") }}}
	g.onMessage()(true, true, []byte("hi"), 2)
	g.onMessage()(true, true, []byte("hi"), 2) // a broken meter is not called again
	if !g.broken {
		t.Error("the meter is not marked broken")
	}
	if u := g.usage(time.Second); hasUsage(u) {
		t.Errorf("usage = %+v", u)
	}
	var ve *core.VendorError
	if out, err := g.firstText()([]byte("hi")); out != nil || !errors.As(err, &ve) || ve.Kind != core.ErrServer {
		t.Errorf("first text = %q, %v", out, err)
	}
	if err := g.callerText()([]byte("hi")); !errors.As(err, &ve) || ve.Kind != core.ErrServer {
		t.Errorf("caller text = %v", err)
	}
	none := &relayGuard{a: a, plan: &core.RelayPlan{}}
	if none.onMessage() != nil || none.firstText() != nil || none.callerText() != nil || hasUsage(none.usage(time.Second)) {
		t.Error("a plan with no meter and no first-message hook got hooks")
	}
}
