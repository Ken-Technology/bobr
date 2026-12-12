// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestGeminiRateLimitHoldsNoKey: a gateway in front of Gemini passes Gemini's per-minute rate limit on, a 429 that
// says "You exceeded your current quota". On the operator's shared key of fake-a, an openai vendor, that is a rate
// limit: each call's fake-a row has kind rate_limit, no hold is set, and the calls of every other tenant still go to
// fake-a. Read as billing, the first answer would hold the key for 10 minutes for the whole project.
func TestGeminiRateLimitHoldsNoKey(t *testing.T) {
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	a.SetDefault(fakevendor.Reply{Status: http.StatusTooManyRequests,
		Body: `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details.","status":"RESOURCE_EXHAUSTED"}}`})
	for i, tenant := range []string{"t-1", "t-2", "t-3", "t-4"} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.reply", core.HeaderTenant, tenant)
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("%s: answer %d %s, want an error", tenant, resp.StatusCode, body)
		}
		var kinds []core.ErrorKind
		for _, row := range rowsOf(t, srv, resp) {
			if row.Vendor == "fake-a" {
				kinds = append(kinds, row.ErrorKind)
			}
		}
		if len(kinds) != 1 || kinds[0] != core.ErrRateLimit {
			t.Fatalf("%s: fake-a rows of kinds %v, want one rate_limit", tenant, kinds)
		}
		if n := len(a.Requests()); n != i+1 {
			t.Fatalf("after the call of %s fake-a got %d requests, want %d", tenant, n, i+1)
		}
	}
	var holds int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM vendor_holds`).Scan(&holds); err != nil {
		t.Fatal(err)
	}
	if holds != 0 {
		t.Fatalf("vendor_holds holds %d rows, want none", holds)
	}
}
