// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

type fakeRouter struct{ core.Router }

type fakeTransport struct{ http.RoundTripper }

func TestPassThrough(t *testing.T) {
	p := New(Options{Node: "n1"})
	inner := &fakeRouter{}
	if got := p.Wrap(inner); got != inner {
		t.Errorf("Wrap(inner) = %v, want inner", got)
	}
	if jobs := p.Jobs(); len(jobs) != 0 {
		t.Errorf("Jobs() = %v, want none", jobs)
	}
	p.Close(context.Background())

	rt := &fakeTransport{}
	if got := RateLimitTransport(rt); got == nil {
		t.Errorf("RateLimitTransport(rt) = nil, want a transport")
	}
	if got := RateLimitTransport(nil); got == nil {
		t.Errorf("RateLimitTransport(nil) = nil, want a transport")
	}
}
