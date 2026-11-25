// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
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
// 2 requests at once and one that takes 6 and states its rate limits. 80 calls, 8 at a time, all answer
// 200, the roomier vendor serves more than 1.5 times the calls of the other, and few tries meet a 429.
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
		`"route":[{"pool":{"initial":2,"queue_ms":2000},"vendors":[`+
		`{"vendor":"fake-p1","vendor_model":"m-1"},{"vendor":"fake-p2","vendor_model":"m-1"}]}]}`)
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.pooled", "--group", "support", "--model", "pooled-1")

	const calls, parallel = 80, 8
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
	if float64(n2) <= 1.5*float64(n1) {
		t.Errorf("fake-p2 got %d requests and fake-p1 %d: want more than 1.5 times", n2, n1)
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
	if kinds[core.ErrRateLimit] >= 10 {
		t.Errorf("%d tries met a 429, want fewer than 10", kinds[core.ErrRateLimit])
	}
	t.Logf("%d calls in %v: fake-p1 %d requests, fake-p2 %d; error rows by kind %v", calls, took.Round(time.Millisecond), n1, n2, kinds)
}

// poolCall sends one chat call on support.pooled and answers its status, or the error that stopped it.
func poolCall(srv *servertest.Server) string {
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"pooled-1","messages":[{"role":"user","content":"Say hi"}]}`))
	if err != nil {
		return err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set(core.HeaderOperation, "support.pooled")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return resp.Status + ": " + string(b)
	}
	return "200"
}
