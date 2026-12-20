// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestPoolSpreadsBySpareCapacity is acceptance step 16 in small: a pool of two fake vendors, one that takes
// 2 requests at once and one that takes 6 and states its rate limits. 80 calls, 12 at a time, more than the
// 8 the vendors take together, all answer 200, the roomier vendor serves more than 1.5 times the calls of
// the other, no try meets a 429, and the pool's learned limits show fake-p1 held at 2 and fake-p2 grown
// past its initial 2.
//
// Each entry states what its vendor takes as its limits.concurrency, so the pool learns no limit past it:
// both members start at 2, and fake-p2 grows to 6 as its calls succeed. Learning a limit from a vendor's 429
// would cool the member down for its Retry-After, a second of real time, and whether a call then still fit
// its queue_ms would turn on goroutine scheduling (the learner and the cool-down have tests of their own in
// internal/pool). Here the answers don't turn on timing:
//   - The gate holds each vendor to its stated limit, on the pool's copies and on the route as configured,
//     so neither fake ever has more in flight than it takes, and none answers a 429.
//   - The calls past the 8 slots wait in the pool's queue. queue_ms is long, so a call waits until a slot
//     frees, never past it. The gate may still turn down a try on a slot the pool freed a moment before the
//     gate did (an error row of kind limited): the pool then runs the call again on a fresh copy, at the
//     front of its queue, instead of on the route as configured, which at full load is full too and would
//     answer 503 limited. So every call answers 200.
//   - fake-p1 holds at most 2 of the 8 calls in flight, so it serves about a quarter of them, some 24 with
//     fake-p2 still growing at the start; the spread check fails only from 32, far past what a slow call or
//     two can move.
//   - Only a pool passes: with the same entries and no pool, the gate turns down the calls past the 8 slots
//     with 503 limited, and the model has no pool members to list.
func TestPoolSpreadsBySpareCapacity(t *testing.T) {
	srv := servertest.Start(t)
	p1, p2 := fakevendor.Start(t), fakevendor.Start(t)
	p1.MaxInFlight, p2.MaxInFlight = 2, 6
	p2.RateLimit.Requests, p2.RateLimit.Tokens = 6000, 1000000
	p1.SetDefault(fakevendor.Reply{Delay: 200 * time.Millisecond})
	p2.SetDefault(fakevendor.Reply{Delay: 200 * time.Millisecond})
	for name, v := range map[string]*fakevendor.Vendor{"fake-p1": p1, "fake-p2": p2} {
		srv.MustCLI(t, "vendor", "add", name, "--adapter", "openai", "--base-url", v.URL+"/v1")
		srv.MustCLI(t, "vendor", "key", "set", name, "--value", "sk-"+name)
		v.Key = "sk-" + name
	}
	srv.MustCLI(t, "set", "model", "pooled-1", "--reason", "pool test", "--spec", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"route":[{"pool":{"initial":2,"queue_ms":30000},"vendors":[`+
		`{"vendor":"fake-p1","vendor_model":"m-1","limits":{"concurrency":2}},`+
		`{"vendor":"fake-p2","vendor_model":"m-1","limits":{"concurrency":6}}]}]}`)
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.pooled", "--group", "support", "--model", "pooled-1")

	// parallel passes the sum of the vendors' limits (2 + 6), so calls wait in the pool's queue and some meet
	// the gate's limited refusal on a slot the pool just freed.
	const calls, parallel = 80, 12
	statuses := make(chan string, calls)
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	start := time.Now()
	for range calls {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			statuses <- poolCall(srv)
		}()
	}
	wg.Wait()
	close(statuses)
	took := time.Since(start)

	bad := map[string]int{}
	for s := range statuses {
		if s != "200" {
			bad[s]++
		}
	}
	if len(bad) > 0 {
		t.Errorf("answers other than 200: %v", bad)
	}
	n1, n2 := len(p1.Requests()), len(p2.Requests())
	if n1 == 0 || float64(n2) <= 1.5*float64(n1) {
		t.Errorf("fake-p2 got %d requests and fake-p1 %d: want both served, fake-p2 more than 1.5 times", n2, n1)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/calls?operation=support.pooled&status=error&limit=500", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list calls: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	kinds := map[core.ErrorKind]int{}
	for _, row := range list.Calls {
		kinds[row.ErrorKind]++
	}
	if n := kinds[core.ErrRateLimit]; n > 0 {
		t.Errorf("%d tries met a 429, want none: a vendor got more calls at once than its limit", n)
	}

	// The pool's learned limits, saved by its capacity job: fake-p1 held at its stated 2, fake-p2 grown past
	// the initial 2 as its calls succeeded. A model with no pool lists no members.
	ran := false
	for _, j := range srv.Parts.Jobs {
		if j.Name == "budget.capacity" {
			if err := j.Run(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			ran = true
		}
	}
	if !ran {
		t.Fatal("no budget.capacity job")
	}
	cl, _ := capacityList(t, srv, "--model", "pooled-1")
	m1, m2 := capacityMember(t, cl, "fake-p1"), capacityMember(t, cl, "fake-p2")
	if m1.Concurrency != 2 || m2.Concurrency <= 2 {
		t.Errorf("learned limits: fake-p1 %v (%s), fake-p2 %v (%s); want fake-p1 held at 2 and fake-p2 past its initial 2",
			m1.Concurrency, m1.LimitsSource, m2.Concurrency, m2.LimitsSource)
	}
	t.Logf("%d calls in %v: fake-p1 %d requests, fake-p2 %d; error rows by kind %v; learned limits fake-p1 %v (%s), fake-p2 %v (%s)",
		calls, took.Round(time.Millisecond), n1, n2, kinds, m1.Concurrency, m1.LimitsSource, m2.Concurrency, m2.LimitsSource)
}

// poolCall sends one chat call on support.pooled and answers its status, or the error that stopped it with
// the call's attempts, decoded from X-Bobr-Attempts.
func poolCall(srv *servertest.Server) string {
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"pooled-1","messages":[{"role":"user","content":"Say hi"}]}`))
	if err != nil {
		return err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set(core.HeaderOperation, "support.pooled")
	req.Header.Set(core.HeaderAttempts, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		attempts := resp.Header.Get(core.HeaderAttempts)
		if js, err := base64.RawURLEncoding.DecodeString(attempts); err == nil {
			attempts = string(js)
		}
		return resp.Status + ": " + string(b) + " attempts: " + attempts
	}
	return "200"
}
