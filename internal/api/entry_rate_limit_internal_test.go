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

// TestTakeTry: a try takes its request before it is admitted, and gives it back, once the try ended, when the vendor
// never got it: do reported it never sent, or never ran (a budget refused the try, or it ended before do). It keeps
// the request when the vendor got it, failed or not. A full bucket refuses the try as limited and not sent, with the
// bucket's wait.
func TestTakeTry(t *testing.T) {
	b := core.EntryBucket{Project: "demo", Limit: "per-entry", Bucket: "tenant=acme", RPM: 1}
	l := &tryLimiter{}
	a := &API{p: Parts{RateLimiter: l}}
	for _, c := range []struct {
		name      string
		run       bool
		err       error
		wantGiven int
	}{
		{"served", true, nil, 0},
		{"failed at the vendor", true, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}, 0},
		{"a plain error", true, errors.New("boom"), 0},
		{"never sent", true, &core.VendorError{Kind: core.ErrLimited, NotSent: true}, 1},
		{"never ran", false, nil, 1},
	} {
		l.taken, l.given = 0, 0
		do, giveBack, refused := a.takeTry(b, func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
			return core.Usage{}, c.err
		})
		if refused != nil || l.taken != 1 || l.lastTakenFrom != b {
			t.Fatalf("%s: refused %v, taken %d from %+v", c.name, refused, l.taken, l.lastTakenFrom)
		}
		if c.run {
			if _, err := do(context.Background(), nil, core.Target{}); !errors.Is(err, c.err) && err != c.err {
				t.Errorf("%s: error %v, want %v", c.name, err, c.err)
			}
		}
		giveBack()
		if l.given != c.wantGiven {
			t.Errorf("%s: given %d, want %d", c.name, l.given, c.wantGiven)
		}
	}
	l.full, l.taken = true, 0
	do, giveBack, ve := a.takeTry(b, func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
		t.Fatal("do ran for a full bucket")
		return core.Usage{}, nil
	})
	if do != nil || giveBack != nil || ve == nil || ve.Kind != core.ErrLimited || !ve.NotSent || !ve.EntryRate ||
		ve.RetryAfter != 30*time.Second || l.taken != 0 || ve.Message != "bobr: rate limit per-entry is full for tenant=acme (rpm 1)" {
		t.Fatalf("full bucket: taken %d, error %+v", l.taken, ve)
	}
}
