// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"math"
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestCacheSavingsQuery is acceptance step 15: two calls whose answers read 800 of 1000 prompt tokens from the
// vendor's cache give cache_share 0.8 and cache_savings_usd 2 x 800 x (input - cache read) / 1e6 at small-1's
// price. A call made before small-1 had a cache read price saved nothing, and still does after the price
// changes: each row is priced at the model version it ran under.
func TestCacheSavingsQuery(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1 at input 1, output 2 USD per million tokens, no cache prices
	cached := fakevendor.Reply{Usage: &fakevendor.Usage{Prompt: 1000, Completion: 10, Cached: 800}}
	check := func(op string, share, savings float64) {
		t.Helper()
		res := queryResult(t, srv.MustCLI(t, "query", "--measure", "cache_share,cache_savings_usd", "--where", "operation:"+op,
			"--since", "1h", "--json"))
		if len(res.Totals.Values) != 2 || len(res.Rows) != 1 {
			t.Fatalf("%s: %+v, want one row of two measures", op, res)
		}
		if s, v := *res.Totals.Values[0], *res.Totals.Values[1]; math.Abs(s-share) > 1e-9 || math.Abs(v-savings) > 1e-9 {
			t.Fatalf("%s: cache_share %v and cache_savings_usd %v, want %v and %v", op, s, v, share, savings)
		}
	}

	// No cache read price: a cache read bills at the input price, so it saves nothing.
	fakeA.Script(cached)
	queryCall(t, srv, "support.nocache")
	check("support.nocache", 0.8, 0)

	srv.MustCLI(t, "price", "set", "small-1", "--cache-read", "0.1")
	fakeA.Script(cached, cached)
	queryCall(t, srv, "support.cache")
	queryCall(t, srv, "support.cache")
	check("support.cache", 0.8, 2*800*(1-0.1)/1e6)
	check("support.nocache", 0.8, 0)
}
