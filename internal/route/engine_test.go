// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// world is a snapshot with vendors v1 to v4 and a model whose route is the given tiers.
func world(tiers ...[]core.RouteVendor) (*core.Snapshot, *core.Resolved) {
	snap := &core.Snapshot{Project: "demo", Vendors: map[string]core.VendorSpec{}}
	for _, v := range []string{"v1", "v2", "v3", "v4"} {
		snap.Vendors[v] = core.VendorSpec{Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}
	}
	m := core.ModelSpec{Types: []core.OperationType{core.TypeChat}}
	for _, vs := range tiers {
		m.Route = append(m.Route, core.Tier{Vendors: vs})
	}
	return snap, &core.Resolved{ModelName: "small-1", Model: m}
}

func rv(vendor string) core.RouteVendor {
	return core.RouteVendor{Vendor: vendor, VendorModel: "small-1"}
}

// fakeSend answers each vendor from its queue of errors; an empty queue is a success.
// It records each vendor sent to, the context it got, and the time left on it (0 with no deadline).
type fakeSend struct {
	queue map[string][]*core.VendorError
	sent  []string
	ctxs  []context.Context
	left  []time.Duration
}

func (f *fakeSend) send(ctx context.Context, t core.Target) core.Attempt {
	f.sent = append(f.sent, t.Vendor)
	f.ctxs = append(f.ctxs, ctx)
	var left time.Duration
	if dl, ok := ctx.Deadline(); ok {
		left = time.Until(dl)
	}
	f.left = append(f.left, left)
	q := f.queue[t.Vendor]
	if len(q) == 0 {
		return core.Attempt{Target: t, Usage: core.Usage{InputTokens: 1}}
	}
	f.queue[t.Vendor] = q[1:]
	return core.Attempt{Target: t, Err: q[0]}
}

// gate lets every target through and counts Allow and done calls; it refuses the vendors in refuse,
// and call number n (from 1) to Allow when refuseCall[n] is set. ended holds the error each done got.
type gate struct {
	refuse     map[string]*core.VendorError
	refuseCall map[int]*core.VendorError
	calls      int
	done       int
	ended      []*core.VendorError
}

func (g *gate) Allow(t core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	g.calls++
	if r := g.refuse[t.Vendor]; r != nil {
		return nil, r
	}
	if r := g.refuseCall[g.calls]; r != nil {
		return nil, r
	}
	return func(_ core.Usage, err *core.VendorError) { g.done++; g.ended = append(g.ended, err) }, nil
}

type run struct {
	err      error
	reported []core.Attempt
	waits    []time.Duration
}

func do(t *testing.T, e *route.Engine, f *fakeSend, snap *core.Snapshot, r *core.Resolved) run {
	t.Helper()
	var out run
	if e.Rand == nil {
		e.Rand = func() float64 { return 0 } // the first untried vendor in route order, the low end of the jitter
	}
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) // a retry budget's clock: only the waits move it
	if e.Now == nil {
		e.Now = func() time.Time { return clock }
	}
	e.Sleep = func(ctx context.Context, d time.Duration) error {
		out.waits = append(out.waits, d)
		clock = clock.Add(d)
		return nil
	}
	out.err = e.Do(context.Background(), snap, r, core.RouteHints{}, f.send, func(a core.Attempt) { out.reported = append(out.reported, a) })
	return out
}

func vendors(as []core.Attempt) []string {
	var s []string
	for _, a := range as {
		s = append(s, a.Target.Vendor)
	}
	return s
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func ve(k core.ErrorKind) *core.VendorError { return &core.VendorError{Kind: k} }

func TestFallsBackAcrossTiers(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1")}, []core.RouteVendor{rv("v2")})
	g := &gate{}
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {{Kind: core.ErrRateLimit, HTTPStatus: 429}}}}
	out := do(t, route.New(g), f, snap, r)
	if out.err != nil {
		t.Fatalf("err = %v, want a plain nil", out.err)
	}
	if got := vendors(out.reported); !same(got, []string{"v1", "v2"}) {
		t.Fatalf("reported %v", got)
	}
	if out.reported[0].Target.Tier != 0 || out.reported[1].Target.Tier != 1 || g.done != 2 || len(out.waits) != 0 {
		t.Fatalf("tiers %d %d, done %d, waits %v", out.reported[0].Target.Tier, out.reported[1].Target.Tier, g.done, out.waits)
	}
}

func TestRules(t *testing.T) {
	retryRL := rv("v1")
	retryRL.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	skipTier := rv("v1")
	skipTier.On = map[core.ErrorKind]core.Action{core.ErrServer: core.ActionNextTier}
	cases := []struct {
		name  string
		tiers [][]core.RouteVendor
		queue map[string][]*core.VendorError
		sent  []string
		waits []time.Duration
		errIs core.ErrorKind // "" means success
	}{
		{"next vendor in the tier", [][]core.RouteVendor{{rv("v1"), rv("v2")}, {rv("v3")}},
			map[string][]*core.VendorError{"v1": {ve(core.ErrServer)}}, []string{"v1", "v2"}, nil, ""},
		{"stop on bad request", [][]core.RouteVendor{{rv("v1"), rv("v2")}, {rv("v3")}},
			map[string][]*core.VendorError{"v1": {ve(core.ErrBadRequest)}}, []string{"v1"}, nil, core.ErrBadRequest},
		{"context length moves on", [][]core.RouteVendor{{rv("v1")}, {rv("v2")}},
			map[string][]*core.VendorError{"v1": {ve(core.ErrContextLength)}}, []string{"v1", "v2"}, nil, ""},
		{"next tier skips the rest of the tier", [][]core.RouteVendor{{skipTier, rv("v2")}, {rv("v3")}},
			map[string][]*core.VendorError{"v1": {ve(core.ErrServer)}}, []string{"v1", "v3"}, nil, ""},
		{"retry honors Retry-After exactly", [][]core.RouteVendor{{retryRL}},
			map[string][]*core.VendorError{"v1": {{Kind: core.ErrRateLimit, RetryAfter: 2 * time.Second}}},
			[]string{"v1", "v1"}, []time.Duration{2 * time.Second}, ""},
		{"retry backs off without Retry-After", [][]core.RouteVendor{{retryRL}},
			map[string][]*core.VendorError{"v1": {ve(core.ErrRateLimit), ve(core.ErrRateLimit)}},
			[]string{"v1", "v1", "v1"}, []time.Duration{200 * time.Millisecond, 400 * time.Millisecond}, ""},
		{"two retries then the next vendor", [][]core.RouteVendor{{retryRL, rv("v2")}},
			map[string][]*core.VendorError{"v1": {ve(core.ErrRateLimit), ve(core.ErrRateLimit), ve(core.ErrRateLimit)}},
			[]string{"v1", "v1", "v1", "v2"}, []time.Duration{200 * time.Millisecond, 400 * time.Millisecond}, ""},
		{"a wait above 10 seconds is not made", [][]core.RouteVendor{{retryRL}, {rv("v2")}},
			map[string][]*core.VendorError{"v1": {{Kind: core.ErrRateLimit, RetryAfter: time.Minute}}},
			[]string{"v1", "v2"}, nil, ""},
		{"every vendor fails: the last error", [][]core.RouteVendor{{rv("v1")}, {rv("v2")}},
			map[string][]*core.VendorError{"v1": {ve(core.ErrServer)}, "v2": {ve(core.ErrTimeout)}}, []string{"v1", "v2"}, nil, core.ErrTimeout},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world(c.tiers...)
			f := &fakeSend{queue: c.queue}
			out := do(t, route.New(&gate{}), f, snap, r)
			if !same(f.sent, c.sent) || len(out.waits) != len(c.waits) {
				t.Fatalf("sent %v waits %v, want %v %v", f.sent, out.waits, c.sent, c.waits)
			}
			for i := range c.waits {
				if out.waits[i] != c.waits[i] {
					t.Fatalf("waits %v, want %v", out.waits, c.waits)
				}
			}
			var vErr *core.VendorError
			switch {
			case c.errIs == "" && out.err != nil:
				t.Fatalf("err = %v", out.err)
			case c.errIs != "" && (!errors.As(out.err, &vErr) || vErr.Kind != c.errIs):
				t.Fatalf("err = %v, want kind %s", out.err, c.errIs)
			}
			if len(out.reported) != len(c.sent) {
				t.Fatalf("reported %d attempts for %d sends", len(out.reported), len(c.sent))
			}
		})
	}
}

func TestWeights(t *testing.T) {
	a, b := rv("v1"), rv("v2")
	a.Weight, b.Weight = 3, 0 // 0 counts as 1
	snap, r := world([]core.RouteVendor{a, b})
	src := rand.New(rand.NewPCG(1, 2))
	first := map[string]int{}
	for i := 0; i < 4000; i++ {
		f := &fakeSend{}
		out := do(t, &route.Engine{Gate: &gate{}, Rand: src.Float64}, f, snap, r)
		first[out.reported[0].Target.Vendor]++
	}
	if share := float64(first["v1"]) / 4000; share < 0.70 || share > 0.80 {
		t.Fatalf("v1 took %.2f of first picks, want about 0.75", share)
	}
}

// TestRefusalDoesNotHideASentError: v1 is sent and fails, v2 is refused by the gate. The call's error is v1's,
// and its message says why each target was dropped.
func TestRefusalDoesNotHideASentError(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1")}, []core.RouteVendor{rv("v2")})
	g := &gate{refuse: map[string]*core.VendorError{"v2": {Kind: core.ErrCircuitOpen, RetryAfter: 30 * time.Second}}}
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {{Kind: core.ErrServer, HTTPStatus: 500, Message: "boom"}}}}
	out := do(t, route.New(g), f, snap, r)
	var vErr *core.VendorError
	if !errors.As(out.err, &vErr) || vErr.Kind != core.ErrServer || vErr.HTTPStatus != 500 {
		t.Fatalf("err = %v, want v1's server_error", out.err)
	}
	if vErr.Message != "boom; tried v1: server_error, v2: circuit_open" {
		t.Fatalf("message %q", vErr.Message)
	}
	if out.reported[0].Err.Message != "boom" {
		t.Fatalf("the attempt's own error was changed: %q", out.reported[0].Err.Message)
	}
}

// TestTriedSummaryWithoutMessage: when the last sent error has no message, the text starts at "tried",
// and the summary keeps the error's status and wait.
func TestTriedSummaryWithoutMessage(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1"), rv("v2")})
	f := &fakeSend{queue: map[string][]*core.VendorError{
		"v1": {ve(core.ErrServer)},
		"v2": {{Kind: core.ErrRateLimit, HTTPStatus: 429, RetryAfter: 3 * time.Second}},
	}}
	out := do(t, route.New(&gate{}), f, snap, r)
	var vErr *core.VendorError
	if !errors.As(out.err, &vErr) || vErr.Kind != core.ErrRateLimit || vErr.HTTPStatus != 429 || vErr.RetryAfter != 3*time.Second {
		t.Fatalf("err = %#v", out.err)
	}
	if vErr.Message != "tried v1: server_error, v2: rate_limit" {
		t.Fatalf("message %q", vErr.Message)
	}
	if vErr == out.reported[1].Err || out.reported[1].Err.Message != "" {
		t.Fatalf("the attempt's own error was changed or returned: %+v", out.reported[1].Err)
	}
}

// TestDeclinedOnlyWhenNoRetryCouldServeIt: the call's error keeps the field a vendor declined (Declined), and is
// then that vendor's error, only when every other vendor the route considered could not serve the call either,
// however often it was retried: it declined too, or it failed or was skipped as unavailable (a request shape its
// adapter cannot send, a model the vendor no longer serves), privacy, bad_request or context_length. A vendor
// that failed or was skipped for a reason a retry can change (a 5xx, an open circuit, a limit, a budget) might
// have served it, so the call is not one whose request has to change, in either route order.
func TestDeclinedOnlyWhenNoRetryCouldServeIt(t *testing.T) {
	declined := func() *core.VendorError {
		return &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	}
	cases := map[string]struct {
		refused, failed *core.VendorError // the gate refuses the other vendor with refused, or its send fails with failed
		keep            bool
	}{
		"declined too":     {failed: declined(), keep: true},
		"a 5xx":            {failed: &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}},
		"a circuit open":   {refused: &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: time.Second}},
		"a limit":          {refused: &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second}},
		"a budget":         {failed: &core.VendorError{Kind: core.ErrBudget}}, // the admitter refuses in send
		"a timeout":        {failed: &core.VendorError{Kind: core.ErrTimeout}},
		"a shape refusal":  {failed: &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "takes no aspect_ratio"}, keep: true},
		"a gone model":     {failed: &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 404}, keep: true},
		"privacy":          {failed: &core.VendorError{Kind: core.ErrPrivacy, NotSent: true}, keep: true},
		"a context_length": {failed: &core.VendorError{Kind: core.ErrContextLength, HTTPStatus: 400}, keep: true},
	}
	for name, tc := range cases {
		for _, declinedFirst := range []bool{true, false} {
			order := name + ", then declined"
			first, other := "v2", "v1"
			if declinedFirst {
				order, first, other = "declined, then "+name, "v1", "v2"
			}
			t.Run(order, func(t *testing.T) {
				snap, r := world([]core.RouteVendor{rv("v1")}, []core.RouteVendor{rv("v2")})
				g := &gate{}
				f := &fakeSend{queue: map[string][]*core.VendorError{first: {declined()}}}
				if tc.refused != nil {
					g.refuse = map[string]*core.VendorError{other: tc.refused}
				} else {
					f.queue[other] = []*core.VendorError{tc.failed}
				}
				out := do(t, route.New(g), f, snap, r)
				var vErr *core.VendorError
				if !errors.As(out.err, &vErr) || len(out.reported) != 2 {
					t.Fatalf("err = %#v, reported %d", out.err, len(out.reported))
				}
				if tc.keep {
					if vErr.Declined != "aspect_ratio" || vErr.Kind != core.ErrUnavailable || vErr.HTTPStatus != 400 ||
						!strings.HasPrefix(vErr.Message, "Unknown parameter; tried ") {
						t.Fatalf("err %#v, want the declined vendor's, keeping Declined", vErr)
					}
				} else if vErr.Declined != "" {
					t.Fatalf("Declined = %q, want none (err %#v)", vErr.Declined, vErr)
				}
				for _, a := range out.reported {
					if a.Err.HTTPStatus == 400 && a.Err.Kind == core.ErrUnavailable && a.Err.Declined != "aspect_ratio" {
						t.Fatalf("the attempt's own error was changed: %+v", a.Err)
					}
				}
			})
		}
	}
}

// TestDeclinedThenOutOfTime: when the call's time ends after a vendor declined, before the route's next vendor, or
// during the wait before a later vendor's retry, a try was skipped for time, which a retry can change: the call's
// error does not keep Declined. A decline itself is never retried (TestRuleKeepsDeclinedPastARuleThatSkipsAVendor).
func TestDeclinedThenOutOfTime(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	snap, r := world([]core.RouteVendor{rv("v1")}, []core.RouteVendor{rv("v2")})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	send := func(_ context.Context, t core.Target) core.Attempt {
		cancel() // the call's time ends while v1 answers
		return core.Attempt{Target: t, Err: declined}
	}
	var reported []core.Attempt
	err := route.New(&gate{}).Do(ctx, snap, r, core.RouteHints{}, send, func(a core.Attempt) { reported = append(reported, a) })
	var vErr *core.VendorError
	if !errors.As(err, &vErr) || len(reported) != 1 || vErr.Declined != "" || reported[0].Err.Declined != "aspect_ratio" {
		t.Fatalf("err %#v, reported %d", err, len(reported))
	}

	// v2 serves the model no more, which no retry changes, but its rule retries it, and the wait is cut short.
	retry := rv("v2")
	retry.On = map[core.ErrorKind]core.Action{core.ErrUnavailable: core.ActionRetry}
	snap, r = world([]core.RouteVendor{rv("v1")}, []core.RouteVendor{retry})
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 },
		Sleep: func(context.Context, time.Duration) error { return context.DeadlineExceeded }}
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {declined}, "v2": {{Kind: core.ErrUnavailable, HTTPStatus: 404}}}}
	err = e.Do(context.Background(), snap, r, core.RouteHints{}, f.send, func(core.Attempt) {})
	if !errors.As(err, &vErr) || vErr.Declined != "" || !same(f.sent, []string{"v1", "v2"}) {
		t.Fatalf("a wait cut short: err %#v, sent %v", err, f.sent)
	}
}

func TestOnlyRefusals(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1")})
	refusal := &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 30 * time.Second, Message: "circuit open"}
	g := &gate{refuse: map[string]*core.VendorError{"v1": refusal}}
	f := &fakeSend{}
	out := do(t, route.New(g), f, snap, r)
	if len(out.reported) != 1 || len(f.sent) != 0 || g.done != 0 {
		t.Fatalf("reported %d, sent %v, done %d", len(out.reported), f.sent, g.done)
	}
	var vErr *core.VendorError
	if !errors.As(out.err, &vErr) || vErr.Kind != core.ErrCircuitOpen || vErr.RetryAfter != 30*time.Second || vErr.Message != "circuit open" {
		t.Fatalf("err = %#v", out.err)
	}
}

func TestGateRefusalThenSuccess(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1"), rv("v2")})
	refusal := &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 30 * time.Second}
	g := &gate{refuse: map[string]*core.VendorError{"v1": refusal}}
	f := &fakeSend{}
	out := do(t, route.New(g), f, snap, r)
	if out.err != nil {
		t.Fatalf("err = %v", out.err)
	}
	if !same(f.sent, []string{"v2"}) || !same(vendors(out.reported), []string{"v1", "v2"}) {
		t.Fatalf("sent %v, reported %v", f.sent, vendors(out.reported))
	}
	if out.reported[0].Err != refusal || out.reported[1].Err != nil || g.done != 1 {
		t.Fatalf("first err %+v, second err %+v, done %d", out.reported[0].Err, out.reported[1].Err, g.done)
	}
}

func TestTimeoutPerAttempt(t *testing.T) {
	slow := rv("v1")
	slow.TimeoutMS = 500
	snap, r := world([]core.RouteVendor{slow}, []core.RouteVendor{rv("v2")})
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {ve(core.ErrTimeout)}}}
	out := do(t, route.New(&gate{}), f, snap, r)
	if out.err != nil || !same(f.sent, []string{"v1", "v2"}) {
		t.Fatalf("err %v, sent %v", out.err, f.sent)
	}
	if f.left[0] <= 0 || f.left[0] > 500*time.Millisecond || f.left[1] != 0 {
		t.Fatalf("time left %v", f.left)
	}
	// The try's own context is cancelled once the try ends, so its timer does not outlive it.
	if f.ctxs[0].Err() == nil {
		t.Fatal("the first try's context was not cancelled")
	}
}

// TestHugeTimeout: a timeout_ms too large for a Duration does not wrap to a deadline in the past.
func TestHugeTimeout(t *testing.T) {
	huge := rv("v1")
	huge.TimeoutMS = math.MaxInt
	snap, r := world([]core.RouteVendor{huge})
	f := &fakeSend{}
	out := do(t, route.New(&gate{}), f, snap, r)
	if out.err != nil || len(f.left) != 1 || f.left[0] <= 0 {
		t.Fatalf("err %v, time left %v", out.err, f.left)
	}
}

// TestPanicIsAFailedTry: a send that panics is a try that failed with a server_error. It is reported, so its row
// is written; it ends at the gate and its context is cancelled; the route's rule for a server_error moves the call
// on to the next tier. Only the panic's type and the stack are logged, never its value.
func TestPanicIsAFailedTry(t *testing.T) {
	timed := rv("v1")
	timed.TimeoutMS = 60000
	snap, r := world([]core.RouteVendor{timed}, []core.RouteVendor{rv("v2")})
	g := &gate{}
	var sctx context.Context
	send := func(ctx context.Context, t core.Target) core.Attempt {
		if t.Vendor == "v1" {
			sctx = ctx
			panic("garbage from the vendor: secret-request-text")
		}
		return core.Attempt{Target: t}
	}
	var logs strings.Builder
	e := &route.Engine{Gate: g, Rand: func() float64 { return 0 }, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	var reported []core.Attempt
	err := e.Do(context.Background(), snap, r, core.RouteHints{CallID: "call-1"}, send, func(a core.Attempt) { reported = append(reported, a) })
	if err != nil {
		t.Fatalf("err = %v, want the second tier's success", err)
	}
	if len(reported) != 2 || reported[0].Target.Vendor != "v1" || reported[1].Target.Vendor != "v2" || reported[1].Err != nil {
		t.Fatalf("reported %+v", reported)
	}
	if e := reported[0].Err; e == nil || e.Kind != core.ErrServer || e.Message != "bobr: the attempt panicked" || reported[0].Committed {
		t.Fatalf("the panicked try reported %+v", reported[0])
	}
	if g.done != 2 || g.ended[0] == nil || g.ended[0].Kind != core.ErrServer || g.ended[0].Message != "bobr: the attempt panicked" {
		t.Fatalf("done %d, ended %+v", g.done, g.ended)
	}
	if sctx.Err() == nil {
		t.Fatal("the try's context was not cancelled")
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(logs.String()), &line); err != nil {
		t.Fatalf("log %q: %v", logs.String(), err)
	}
	if line["level"] != "ERROR" || line["msg"] != "panic" || line["call_id"] != "call-1" || line["vendor"] != "v1" ||
		line["type"] != "string" || !strings.Contains(line["stack"].(string), "TestPanicIsAFailedTry") {
		t.Fatalf("log line %v", line)
	}
	if strings.Contains(logs.String(), "secret-request-text") {
		t.Fatalf("the panic's value reached the log: %s", logs.String())
	}

	// With no other vendor, the call's error is the panicked try's.
	snap, r = world([]core.RouteVendor{rv("v1")})
	reported = nil
	err = e.Do(context.Background(), snap, r, core.RouteHints{}, send, func(a core.Attempt) { reported = append(reported, a) })
	var vErr *core.VendorError
	if !errors.As(err, &vErr) || vErr.Kind != core.ErrServer || len(reported) != 1 {
		t.Fatalf("err %v, reported %d", err, len(reported))
	}
}

// TestRetryOptions: MaxRetries below 0 makes no retry, a MaxRetries above 0 makes that many, and MaxWait
// replaces the 10-second cap on a wait.
func TestRetryOptions(t *testing.T) {
	retry := rv("v1")
	retry.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	rl := func(after time.Duration) *core.VendorError {
		return &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: after}
	}
	cases := []struct {
		name  string
		e     *route.Engine
		queue []*core.VendorError
		sent  []string
		waits []time.Duration
	}{
		{"no retries", &route.Engine{Gate: &gate{}, MaxRetries: -1},
			[]*core.VendorError{rl(0)}, []string{"v1", "v2"}, nil},
		{"one retry", &route.Engine{Gate: &gate{}, MaxRetries: 1},
			[]*core.VendorError{rl(0), rl(0)}, []string{"v1", "v1", "v2"}, []time.Duration{200 * time.Millisecond}},
		{"four retries", &route.Engine{Gate: &gate{}, MaxRetries: 4},
			[]*core.VendorError{rl(0), rl(0), rl(0), rl(0)}, []string{"v1", "v1", "v1", "v1", "v1"},
			[]time.Duration{200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, 1600 * time.Millisecond}},
		{"a wait under MaxWait", &route.Engine{Gate: &gate{}, MaxWait: 3 * time.Second},
			[]*core.VendorError{rl(3 * time.Second)}, []string{"v1", "v1"}, []time.Duration{3 * time.Second}},
		{"a wait over MaxWait", &route.Engine{Gate: &gate{}, MaxWait: 3 * time.Second},
			[]*core.VendorError{rl(4 * time.Second)}, []string{"v1", "v2"}, nil},
		{"a wait MaxWait allows over 10 seconds", &route.Engine{Gate: &gate{}, MaxWait: time.Minute},
			[]*core.VendorError{rl(30 * time.Second)}, []string{"v1", "v1"}, []time.Duration{30 * time.Second}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world([]core.RouteVendor{retry}, []core.RouteVendor{rv("v2")})
			f := &fakeSend{queue: map[string][]*core.VendorError{"v1": c.queue}}
			out := do(t, c.e, f, snap, r)
			if out.err != nil || !same(f.sent, c.sent) || len(out.waits) != len(c.waits) {
				t.Fatalf("err %v, sent %v, waits %v; want sent %v, waits %v", out.err, f.sent, out.waits, c.sent, c.waits)
			}
			for i := range c.waits {
				if out.waits[i] != c.waits[i] {
					t.Fatalf("waits %v, want %v", out.waits, c.waits)
				}
			}
		})
	}
}

// TestBuildsOn32Bit: the engine compiles where int has 32 bits. go test puts its own go command first on PATH.
func TestBuildsOn32Bit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the package for another platform")
	}
	cmd := exec.Command("go", "build", "-o", os.DevNull, ".")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=386", "CGO_ENABLED=0", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GOARCH=386 go build: %v\n%s", err, out)
	}
}

// TestRetryAsksTheGate: a retry of the same target asks the gate again, and a refusal there is the
// second reported attempt.
func TestRetryAsksTheGate(t *testing.T) {
	retry := rv("v1")
	retry.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	snap, r := world([]core.RouteVendor{retry})
	refusal := &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second, Message: "bobr: rpm limit"}
	g := &gate{refuseCall: map[int]*core.VendorError{2: refusal}}
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {ve(core.ErrRateLimit)}}}
	out := do(t, route.New(g), f, snap, r)
	if len(out.reported) != 2 || out.reported[1].Err != refusal || !same(f.sent, []string{"v1"}) {
		t.Fatalf("reported %+v, sent %v", out.reported, f.sent)
	}
	if g.calls != 2 || g.done != 1 || len(out.waits) != 1 {
		t.Fatalf("gate calls %d, done %d, waits %v", g.calls, g.done, out.waits)
	}
}

// TestDefaultSleepEndsWithTheContext: with no Sleep set, the wait before a retry ends as soon as the call's
// context ends.
func TestDefaultSleepEndsWithTheContext(t *testing.T) {
	retry := rv("v1")
	retry.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	snap, r := world([]core.RouteVendor{retry})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	send := func(_ context.Context, t core.Target) core.Attempt {
		cancel() // the caller goes away while the vendor answers
		return core.Attempt{Target: t, Err: &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: 5 * time.Second}}
	}
	var reported []core.Attempt
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }}
	start := time.Now()
	err := e.Do(ctx, snap, r, core.RouteHints{}, send, func(a core.Attempt) { reported = append(reported, a) })
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Do took %v: the wait did not end with the context", took)
	}
	var vErr *core.VendorError
	if len(reported) != 1 || !errors.As(err, &vErr) || vErr.Kind != core.ErrRateLimit {
		t.Fatalf("reported %d, err %v", len(reported), err)
	}
}

func TestJitter(t *testing.T) {
	retry := rv("v1")
	retry.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	for _, c := range []struct {
		u     float64
		check func(i int, base, got time.Duration) bool
	}{
		{0.5, func(_ int, base, got time.Duration) bool { return got == base }},
		{0.999, func(_ int, base, got time.Duration) bool { return got > base && got < base*6/5 }},
	} {
		snap, r := world([]core.RouteVendor{retry})
		f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {ve(core.ErrRateLimit), ve(core.ErrRateLimit)}}}
		u := c.u
		out := do(t, &route.Engine{Gate: &gate{}, Rand: func() float64 { return u }}, f, snap, r)
		if out.err != nil || len(out.waits) != 2 {
			t.Fatalf("u %v: err %v, waits %v", u, out.err, out.waits)
		}
		for i, base := range []time.Duration{250 * time.Millisecond, 500 * time.Millisecond} {
			if !c.check(i, base, out.waits[i]) {
				t.Fatalf("u %v: waits %v around %v", u, out.waits, base)
			}
		}
	}
}

func TestWeightCap(t *testing.T) {
	a, b := rv("v1"), rv("v2")
	a.Weight, b.Weight = math.MaxInt, 1
	snap, r := world([]core.RouteVendor{a, b})
	src := rand.New(rand.NewPCG(3, 4))
	for i := 0; i < 200; i++ {
		f := &fakeSend{}
		out := do(t, &route.Engine{Gate: &gate{}, Rand: src.Float64}, f, snap, r)
		if out.err != nil || len(out.reported) != 1 || out.reported[0].Target.Vendor != "v1" {
			t.Fatalf("run %d: err %v, reported %v", i, out.err, vendors(out.reported))
		}
	}
	// At the top of [0, 1) the pick reaches v2, so the sum did not overflow.
	f := &fakeSend{}
	out := do(t, &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0.9999999 }}, f, snap, r)
	if out.err != nil || !same(vendors(out.reported), []string{"v2"}) {
		t.Fatalf("top pick: err %v, reported %v", out.err, vendors(out.reported))
	}
}

func TestMissingVendor(t *testing.T) {
	gone := rv("v9")
	gone.On = map[core.ErrorKind]core.Action{core.ErrServer: core.ActionRetry}
	snap, r := world([]core.RouteVendor{gone}, []core.RouteVendor{rv("v1")})
	g := &gate{}
	f := &fakeSend{}
	out := do(t, route.New(g), f, snap, r)
	if out.err != nil || !same(vendors(out.reported), []string{"v9", "v1"}) || !same(f.sent, []string{"v1"}) || len(out.waits) != 0 {
		t.Fatalf("err %v, reported %v, sent %v, waits %v", out.err, vendors(out.reported), f.sent, out.waits)
	}
	miss := out.reported[0]
	if miss.Err == nil || miss.Err.Kind != core.ErrServer || !strings.Contains(miss.Err.Message, "v9 is not registered") ||
		miss.Target.Tier != 0 || miss.Target.Project != "demo" || miss.Target.Model != "small-1" || miss.Target.VendorModel != "small-1" || g.done != 1 {
		t.Fatalf("missing vendor attempt %+v, done %d", miss, g.done)
	}
}

func TestNoRoute(t *testing.T) {
	for _, tiers := range [][][]core.RouteVendor{nil, {{}}} {
		snap, r := world(tiers...)
		f := &fakeSend{}
		out := do(t, route.New(&gate{}), f, snap, r)
		if !errors.Is(out.err, core.ErrInvalid) || len(out.reported) != 0 || len(f.sent) != 0 {
			t.Fatalf("tiers %v: err %v, reported %d", tiers, out.err, len(out.reported))
		}
	}
}

func TestCommitted(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1"), rv("v2")})
	var sent []string
	send := func(_ context.Context, t core.Target) core.Attempt {
		sent = append(sent, t.Vendor)
		return core.Attempt{Target: t, Committed: true, Err: ve(core.ErrServer)}
	}
	var reported []core.Attempt
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }}
	err := e.Do(context.Background(), snap, r, core.RouteHints{}, send, func(a core.Attempt) { reported = append(reported, a) })
	if len(reported) != 1 || !same(sent, []string{"v1"}) {
		t.Fatalf("reported %d, sent %v", len(reported), sent)
	}
	var vErr *core.VendorError
	if !errors.As(err, &vErr) || vErr != reported[0].Err || vErr.Kind != core.ErrServer || strings.Contains(vErr.Message, "tried") {
		t.Fatalf("err = %#v", err)
	}
}

func TestDeadline(t *testing.T) {
	retry := rv("v1")
	retry.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	snap, r := world([]core.RouteVendor{retry})
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {{Kind: core.ErrRateLimit, RetryAfter: 2 * time.Second}}}}
	var waits []time.Duration
	var reported []core.Attempt
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 },
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := e.Do(ctx, snap, r, core.RouteHints{}, f.send, func(a core.Attempt) { reported = append(reported, a) })
	var vErr *core.VendorError
	if len(waits) != 0 || len(reported) != 1 || !errors.As(err, &vErr) || vErr.Kind != core.ErrRateLimit {
		t.Fatalf("waits %v, reported %d, err %v", waits, len(reported), err)
	}
}

func TestCanceledDuringTheWait(t *testing.T) {
	retry := rv("v1")
	retry.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	snap, r := world([]core.RouteVendor{retry, rv("v2")}, []core.RouteVendor{rv("v3")})
	first := &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429}
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {first}}}
	var reported []core.Attempt
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 },
		Sleep: func(context.Context, time.Duration) error { return context.Canceled }}
	err := e.Do(context.Background(), snap, r, core.RouteHints{}, f.send, func(a core.Attempt) { reported = append(reported, a) })
	if err != error(first) || len(reported) != 1 || !same(f.sent, []string{"v1"}) {
		t.Fatalf("err %v, reported %d, sent %v", err, len(reported), f.sent)
	}
}

func TestCanceledBeforeTheFirstTry(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1")})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &fakeSend{}
	var reported []core.Attempt
	err := route.New(&gate{}).Do(ctx, snap, r, core.RouteHints{}, f.send, func(a core.Attempt) { reported = append(reported, a) })
	var vErr *core.VendorError
	if len(reported) != 0 || len(f.sent) != 0 || !errors.As(err, &vErr) || vErr.Kind != core.ErrCanceled ||
		vErr.Message != "bobr: the call ended before an attempt could start" {
		t.Fatalf("reported %d, sent %v, err %#v", len(reported), f.sent, err)
	}

	// A passed deadline is a timeout.
	ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err = route.New(&gate{}).Do(ctx, snap, r, core.RouteHints{}, f.send, func(a core.Attempt) { reported = append(reported, a) })
	if len(reported) != 0 || !errors.As(err, &vErr) || vErr.Kind != core.ErrTimeout {
		t.Fatalf("reported %d, err %#v", len(reported), err)
	}
}

func TestSuccessIsAPlainNil(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1")})
	out := do(t, route.New(&gate{}), &fakeSend{}, snap, r)
	if out.err != nil {
		t.Fatalf("err = %#v, want a plain nil", out.err)
	}
}

func TestActionFor(t *testing.T) {
	over := rv("v1")
	over.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionStop}
	for _, c := range []struct {
		rv   core.RouteVendor
		kind core.ErrorKind
		want core.Action
	}{
		{over, core.ErrRateLimit, core.ActionStop},
		{rv("v1"), core.ErrRateLimit, core.ActionNextVendor},
		{rv("v1"), core.ErrContextLength, core.ActionNextVendor},
		{rv("v1"), core.ErrUnavailable, core.ActionNextVendor},
		{rv("v1"), core.ErrRefused, core.ActionStop},
		{rv("v1"), core.ErrorKind("something_new"), core.ActionNextVendor},
	} {
		if got := route.ActionFor(c.rv, c.kind); got != c.want {
			t.Errorf("ActionFor(%v, %s) = %s, want %s", c.rv.On, c.kind, got, c.want)
		}
	}
}
