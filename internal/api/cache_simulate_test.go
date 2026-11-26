// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const cacheSimulatePath = "/admin/v1/cache/simulate"

func TestCacheSimulateRoute(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "POST", cacheSimulatePath, `{"operation":"support.reply","plans":[{"affinity":"signature"}]}`)
	v := decode(t, body)
	switch resp.StatusCode {
	case http.StatusOK:
		var res core.CacheSimulateResult
		if err := json.Unmarshal(body, &res); err != nil || res.Calls != 0 || len(res.Plans) != 1 ||
			res.Plans[0].Plan == nil || res.Plans[0].Plan.Affinity != "signature" {
			t.Errorf("simulate: %v %s, want 0 calls and one plan run", err, body)
		}
	case http.StatusNotFound:
		// Cache task 07's store is still a stub: its PrefixCalls answers not built.
		if at(v, "error", "code") != "not_found" || !strings.Contains(at(v, "error", "message").(string), "not built yet") {
			t.Errorf("simulate: 404 %s, want not built yet", body)
		}
	default:
		t.Errorf("simulate: %d %s", resp.StatusCode, body)
	}

	for _, c := range []struct{ body, message string }{
		{`{"plans":[{}]}`, "operation is required"},
		{`{"operation":"support.reply","plans":[]}`, "plans must hold 1 to 24 plans"},
		{`{"operation":"support.reply","since":"yesterday","plans":[{}]}`, "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z"},
		{`{"operation":"support.reply","until":"soon","plans":[{}]}`, "until must be an RFC 3339 time, like 2026-01-02T15:04:05Z"},
		{`{"operation":"support.reply","plans":[{"breakpoints":["tools"]}]}`, "plan 1: only the breakpoints system and message:-1 can be simulated, got tools"},
		{`{"operation":"support.reply","plans":[{}],"color":"red"}`, `unknown field "color"`},
	} {
		resp, body := srv.Do(t, "POST", cacheSimulatePath, c.body)
		v := decode(t, body)
		msg, _ := at(v, "error", "message").(string)
		if resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != "invalid" || !strings.Contains(msg, c.message) {
			t.Errorf("%s: %d %s, want 400 invalid %q", c.body, resp.StatusCode, body, c.message)
		}
	}
}

// cacheSimulateFake answers every simulation at once, except one of operation "block", which waits for release.
type cacheSimulateFake struct {
	started chan string
	release chan struct{}
}

func (f *cacheSimulateFake) Simulate(ctx context.Context, in core.CacheSimulateInput) (*core.CacheSimulateResult, error) {
	if in.Operation == "block" {
		f.started <- in.Project
		<-f.release
	}
	return &core.CacheSimulateResult{Plans: []core.CacheSimulatedRun{}}, nil
}

// cacheSimulatePost posts body with key, off the test goroutine, and returns the status.
func cacheSimulatePost(url, key, body string) (int, error) {
	req, err := http.NewRequest("POST", url+cacheSimulatePath, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

func TestCacheSimulateLimits(t *testing.T) {
	fake := &cacheSimulateFake{started: make(chan string, 1), release: make(chan struct{})}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.CacheSimulator = fake
		p.BootstrapToken = "tok"
	})
	const body = `{"operation":"support.reply","plans":[{}]}`
	limited := func(resp *http.Response, got []byte, message string) {
		t.Helper()
		v := decode(t, got)
		if resp.StatusCode != http.StatusTooManyRequests || at(v, "error", "code") != "limited" || at(v, "error", "message") != message {
			t.Errorf("%d %s, want 429 limited %q", resp.StatusCode, got, message)
		}
	}

	done := make(chan int, 1)
	go func() {
		code, err := cacheSimulatePost(srv.URL, srv.AdminKey, `{"operation":"block","plans":[{}]}`)
		if err != nil {
			code = -1
		}
		done <- code
	}()
	select {
	case <-fake.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the first simulation never started")
	}
	resp, got := srv.Do(t, "POST", cacheSimulatePath, body)
	limited(resp, got, "one simulation at a time per project: try again in a second")
	if ra := resp.Header.Get("Retry-After"); ra != "1" {
		t.Errorf("Retry-After %q while one runs, want 1", ra)
	}
	close(fake.release)
	if code := <-done; code != http.StatusOK {
		t.Fatalf("the first simulation answered %d", code)
	}

	for i := range 9 {
		if resp, got := srv.Do(t, "POST", cacheSimulatePath, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("simulation %d of the minute: %d %s", i+2, resp.StatusCode, got)
		}
	}
	resp, got = srv.Do(t, "POST", cacheSimulatePath, body)
	limited(resp, got, "10 simulations a minute per project: try again later")
	if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || ra < 1 || ra > 60 {
		t.Errorf("Retry-After %q after ten in a minute, want 1 to 60", resp.Header.Get("Retry-After"))
	}

	// Another project has its own limits.
	resp, got = srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, got)
	}
	other, _ := decode(t, got)["key"].(string)
	if resp, got := srv.Do(t, "POST", cacheSimulatePath, body, "Authorization", "Bearer "+other); resp.StatusCode != http.StatusOK {
		t.Errorf("another project: %d %s, want 200", resp.StatusCode, got)
	}
}
