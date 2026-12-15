// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// tryLimiter counts the requests TakeTry takes and the ones given back; full makes TakeTry refuse.
type tryLimiter struct {
	simple.RateLimiter
	full          bool
	taken, given  int
	lastTakenFrom core.EntryBucket
}

func (l *tryLimiter) TakeTry(b core.EntryBucket) (func(), time.Duration) {
	if l.full {
		return nil, 30 * time.Second
	}
	l.taken++
	l.lastTakenFrom = b
	return func() { l.given++ }, 0
}

// TestLimitTry: a try takes its request before do runs, gives it back when do reports the request was never sent, and
// keeps it when the vendor got it, failed or not. A full bucket refuses the try as limited and not sent, with the
// bucket's wait, and do never runs.
func TestLimitTry(t *testing.T) {
	b := core.EntryBucket{Project: "demo", Limit: "per-entry", Bucket: "tenant=acme", RPM: 1}
	l := &tryLimiter{}
	a := &API{p: Parts{RateLimiter: l}}
	ran := 0
	for _, c := range []struct {
		name      string
		err       error
		wantGiven int
	}{
		{"served", nil, 0},
		{"failed at the vendor", &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}, 0},
		{"a plain error", errors.New("boom"), 0},
		{"never sent", &core.VendorError{Kind: core.ErrLimited, NotSent: true}, 1},
	} {
		l.taken, l.given, ran = 0, 0, 0
		do := func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
			ran++
			if l.taken != 1 {
				t.Errorf("%s: do ran with %d requests taken, want 1", c.name, l.taken)
			}
			return core.Usage{}, c.err
		}
		if _, err := a.limitTry(b, do)(context.Background(), nil, core.Target{}); !errors.Is(err, c.err) && err != c.err {
			t.Errorf("%s: error %v, want %v", c.name, err, c.err)
		}
		if ran != 1 || l.given != c.wantGiven || l.lastTakenFrom != b {
			t.Errorf("%s: ran %d, given %d (want %d), bucket %+v", c.name, ran, l.given, c.wantGiven, l.lastTakenFrom)
		}
	}
	l.full, ran = true, 0
	_, err := a.limitTry(b, func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
		ran++
		return core.Usage{}, nil
	})(context.Background(), nil, core.Target{})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrLimited || !ve.NotSent || !ve.EntryRate || ve.RetryAfter != 30*time.Second || ran != 0 ||
		ve.Message != "bobr: rate limit per-entry is full for tenant=acme (rpm 1)" {
		t.Fatalf("full bucket: ran %d, error %+v", ran, err)
	}
}
