// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const pickChat = `{"model":"small-1","messages":[{"role":"user","content":"Where is my order?"}]}`

const pickNative = `"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Where is my order?"}]}]}`

// pickRecorder is a resolver tweak: it records the ResolveInput of each resolve before the inner resolver runs,
// and sets Picked on a copy of the answer when picked is set.
type pickRecorder struct {
	mu     sync.Mutex
	ins    []core.ResolveInput
	picked string
}

func (r *pickRecorder) wrap(p *api.Parts) { p.Resolver = pickResolver{inner: p.Resolver, r: r} }

// take answers the inputs recorded since the last take.
func (r *pickRecorder) take() []core.ResolveInput {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.ins
	r.ins = nil
	return out
}

func (r *pickRecorder) setPicked(model string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.picked = model
}

type pickResolver struct {
	inner core.Resolver
	r     *pickRecorder
}

func (x pickResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	x.r.mu.Lock()
	x.r.ins = append(x.r.ins, in)
	picked := x.r.picked
	x.r.mu.Unlock()
	res, err := x.inner.Resolve(ctx, snap, in)
	if err != nil || picked == "" {
		return res, err
	}
	cp := *res
	cp.Picked = picked
	return &cp, nil
}

// pickSlice starts bobr with the recorder and registers the slice.
func pickSlice(t *testing.T) (*servertest.Server, *pickRecorder) {
	t.Helper()
	rec := &pickRecorder{}
	srv := servertest.Start(t, rec.wrap)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	rec.take()
	return srv, rec
}

// wantPickReached fails the test unless the resolver ran once, with pick.
func wantPickReached(t *testing.T, rec *pickRecorder, pick string) {
	t.Helper()
	ins := rec.take()
	if len(ins) != 1 || ins[0].Pick != pick {
		t.Fatalf("the resolver got %+v, want one resolve with pick %q", ins, pick)
	}
}

// wantPickRefused fails the test unless the answer is 400 invalid and the resolver never ran.
func wantPickRefused(t *testing.T, rec *pickRecorder, resp *http.Response, body []byte) {
	t.Helper()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("answer = %d %s, want 400", resp.StatusCode, body)
	}
	if code := at(decode(t, body), "error", "code"); code != "invalid" {
		t.Fatalf("code = %v, want invalid: %s", code, body)
	}
	if ins := rec.take(); len(ins) != 0 {
		t.Fatalf("the resolver ran: %+v", ins)
	}
}

// TestPickHeaderReachesResolver: X-Bobr-Pick reaches the resolver as Pick; a value that is not a model name is
// refused before it.
func TestPickHeaderReachesResolver(t *testing.T) {
	srv, rec := pickSlice(t)
	srv.Do(t, "POST", "/v1/chat/completions", pickChat, core.HeaderOperation, "support.reply", core.HeaderPick, "alt-1")
	wantPickReached(t, rec, "alt-1")

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", pickChat, core.HeaderOperation, "support.reply", core.HeaderPick, "alt 1")
	wantPickRefused(t, rec, resp, body)
	rows := rowsOf(t, srv, resp)
	if len(rows) != 1 || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrBadRequest {
		t.Fatalf("rows = %+v, want one refused row of kind bad_request", rows)
	}

	srv.Do(t, "POST", "/v1/chat/completions", pickChat, core.HeaderOperation, "support.reply")
	wantPickReached(t, rec, "")
}

// TestNativePick: the native body's pick reaches the resolver; a header with another value is refused.
func TestNativePick(t *testing.T) {
	srv, rec := pickSlice(t)
	srv.Do(t, "POST", "/v1/calls", `{`+pickNative+`,"pick":"alt-1"}`)
	wantPickReached(t, rec, "alt-1")

	srv.Do(t, "POST", "/v1/calls", `{`+pickNative+`,"pick":"alt-1"}`, core.HeaderPick, "alt-1")
	wantPickReached(t, rec, "alt-1")

	srv.Do(t, "POST", "/v1/calls", `{`+pickNative+`}`, core.HeaderPick, "alt-1")
	wantPickReached(t, rec, "alt-1")

	resp, body := srv.Do(t, "POST", "/v1/calls", `{`+pickNative+`,"pick":"alt-1"}`, core.HeaderPick, "small-1")
	wantPickRefused(t, rec, resp, body)
	if msg := at(decode(t, body), "error", "message"); msg != "pick is set in the body and in X-Bobr-Pick with different values" {
		t.Fatalf("message = %v", msg)
	}

	resp, body = srv.Do(t, "POST", "/v1/calls", `{`+pickNative+`,"pick":"Alt 1"}`)
	wantPickRefused(t, rec, resp, body)
}

// TestResolvePickQuery: the resolve route's pick query reaches the resolver; one that is not a model name is 400.
func TestResolvePickQuery(t *testing.T) {
	srv, rec := pickSlice(t)
	srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&pick=alt-1", "")
	wantPickReached(t, rec, "alt-1")

	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&pick=a%20b", "")
	wantPickRefused(t, rec, resp, body)
}

// TestPickedOnRow: the row's picked is the answer's Picked.
func TestPickedOnRow(t *testing.T) {
	srv, rec := pickSlice(t)
	rec.setPicked("alt-1")
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", pickChat, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	if row := onlyRow(t, srv, resp); row.Picked != "alt-1" {
		t.Fatalf("picked = %q, want alt-1", row.Picked)
	}

	rec.setPicked("")
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", pickChat, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	if row := onlyRow(t, srv, resp); row.Picked != "" {
		t.Fatalf("picked = %q, want none", row.Picked)
	}
}
