// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// creditsSpec is budget chat-credits: hard on support.chat, one bucket per tenant, limit 2, switching to
// the model given ("" for none).
func creditsSpec(switchTo string) string {
	js := `{"match":{"operation":["support.chat"]},"split_by":["tenant"],"limit":2,"hard":true`
	if switchTo != "" {
		js += `,"switch_to":"` + switchTo + `"`
	}
	return js + "}"
}

// switchSlice starts a server with the slice and model metered-1 routed [fake-a] [fake-b], priced so a
// fake vendor's default answer costs exactly 1, and operation support.chat in group support on it with
// max tokens 5. It runs with no quality floor, so every pair clears from the start, unless a tweak sets one:
// the evals' floor wired in production answers only once its job has asked, up to a minute after a budget
// is written (TestBudgetSwitchFloor covers the floor).
func switchSlice(t *testing.T, tweaks ...func(*api.Parts)) *servertest.Server {
	t.Helper()
	noFloor := func(p *api.Parts) { p.QualityFloor = nil }
	srv := servertest.Start(t, append([]func(*api.Parts){noFloor}, tweaks...)...)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	srv.MustCLI(t, "model", "add", "metered-1", "--tier", "fake-a", "--tier", "fake-b", "--price-input", "50000", "--price-output", "80000")
	srv.MustCLI(t, "op", "add", "support.chat", "--group", "support", "--model", "metered-1", "--max-tokens", "5")
	return srv
}

// chatCall makes one chat call of support.chat for the tenant.
func chatCall(t *testing.T, srv *servertest.Server, tenant string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions", `{"model":"metered-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.chat", core.HeaderTenant, tenant)
}

// wantModel fails unless the call answered 200 on the model.
func wantModel(t *testing.T, what string, resp *http.Response, body []byte, model string) {
	t.Helper()
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != model {
		t.Fatalf("%s: %d model %q budget %q: %s; want 200 on %s", what, resp.StatusCode, resp.Header.Get(core.HeaderModel),
			resp.Header.Get(core.HeaderBudget), body, model)
	}
}

// wantSwitched fails unless the call answered 200 on small-1, switched by chat-credits, and its row says so.
func wantSwitched(t *testing.T, srv *servertest.Server, what string, resp *http.Response, body []byte) {
	t.Helper()
	wantModel(t, what, resp, body, "small-1")
	if hdr := resp.Header.Get(core.HeaderBudget); !strings.Contains(hdr, `name="chat-credits"`) || !strings.Contains(hdr, "action=switched") {
		t.Fatalf("%s: %s %q, want chat-credits and action=switched", what, core.HeaderBudget, hdr)
	}
	srv.Settle(t)
	rows := callRows(t, srv, resp)
	if len(rows) != 1 || rows[0].Model != "small-1" || rows[0].BudgetAction != core.BudgetSwitched || rows[0].BudgetName != "chat-credits" {
		t.Fatalf("%s rows %+v, want one on small-1 marked switched by chat-credits", what, rows)
	}
}

// wantExceeded fails unless the call answered 429 budget_exceeded.
func wantExceeded(t *testing.T, what string, resp *http.Response, body []byte) {
	t.Helper()
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusTooManyRequests || out.Error.Code != "budget_exceeded" {
		t.Fatalf("%s: %d %s (%v); want 429 budget_exceeded", what, resp.StatusCode, body, err)
	}
}

// spendTwo makes calls 1 and 2 for t-sw, each on metered-1.
func spendTwo(t *testing.T, srv *servertest.Server) {
	t.Helper()
	for call := 1; call <= 2; call++ {
		resp, body := chatCall(t, srv, "t-sw")
		wantModel(t, fmt.Sprintf("call %d", call), resp, body, "metered-1")
	}
}

// TestBudgetSwitchesModel is acceptance step 21.
func TestBudgetSwitchesModel(t *testing.T) {
	srv := switchSlice(t)
	putBudget(t, srv, "chat-credits", creditsSpec("small-1"))
	srv.WaitBudgetState(t)
	spendTwo(t, srv)
	resp, body := chatCall(t, srv, "t-sw")
	wantSwitched(t, srv, "call 3", resp, body)

	resp, body = chatCall(t, srv, "t-other")
	wantModel(t, "a call for t-other", resp, body, "metered-1")

	// One switched alert is kept for the bucket.
	var alerts []core.BudgetAlert
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		_, page, _ := getBudgetAlerts(t, srv, "?budget=chat-credits&kind=switched")
		if alerts = page.Alerts; len(alerts) > 0 {
			break
		}
	}
	if len(alerts) != 1 || alerts[0].Bucket != "tenant=t-sw" || alerts[0].Model != "small-1" {
		t.Fatalf("switched alerts %+v, want one for bucket tenant=t-sw naming small-1", alerts)
	}

	key := checkKey(t, srv, "app", core.RoleCall)
	if c, _ := getCheck(t, srv, key, checkQuery("support.chat", "t-sw")); c.SwitchTo != "small-1" || !c.WouldAdmit {
		t.Errorf("budget check for t-sw: %+v; want switch_to small-1 and would_admit true", c)
	}

	// With switch_to cleared, the budget blocks the next call.
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/budget/chat-credits", `{"patch":{"switch_to":null}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("patch chat-credits: %d %s", resp.StatusCode, body)
	}
	if err := srv.Parts.Registry.Refresh(context.Background(), srv.Project); err != nil {
		t.Fatal(err)
	}
	srv.WaitBudgetState(t)
	resp, body = chatCall(t, srv, "t-sw")
	wantExceeded(t, "the call after switch_to was cleared", resp, body)
}

func TestBudgetSwitchOperationModel(t *testing.T) {
	srv := switchSlice(t)
	putBudget(t, srv, "chat-credits", creditsSpec(""))
	srv.MustCLI(t, "set", "operation", "support.chat", "--patch", `{"budget_model":"small-1"}`, "--reason", "test")
	srv.WaitBudgetState(t)
	spendTwo(t, srv)
	resp, body := chatCall(t, srv, "t-sw")
	wantSwitched(t, srv, "call 3", resp, body)
}

// A switch_to naming a family whose current model is the call's own model never switches: switching
// would only lift the hard budget's cap, so call 3 is blocked.
func TestBudgetSwitchFamilyOnOwnModel(t *testing.T) {
	srv := switchSlice(t)
	srv.MustCLI(t, "set", "family", "cheap", "--spec", `{"catalog_family": "acme/cheap", "current": "metered-1"}`, "--reason", "test")
	putBudget(t, srv, "chat-credits", creditsSpec("cheap"))
	srv.WaitBudgetState(t)
	spendTwo(t, srv)
	resp, body := chatCall(t, srv, "t-sw")
	wantExceeded(t, "call 3, with switch_to on a family whose current model is metered-1", resp, body)
}

// switchFloor is a quality floor that clears small-1 for support.chat only while clears is set, and every
// other pair always. It records the pairs asked.
type switchFloor struct {
	clears atomic.Bool
	mu     sync.Mutex
	asked  map[string]int
}

func (f *switchFloor) Clears(_ context.Context, project, operation, model string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked[project+" "+operation+" "+model]++
	if operation == "support.chat" && model == "small-1" {
		return f.clears.Load(), nil
	}
	return true, nil
}

func (f *switchFloor) timesAsked(pair string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[pair]
}

func TestBudgetSwitchFloor(t *testing.T) {
	floor := &switchFloor{asked: map[string]int{}}
	var a atomic.Pointer[api.API]
	srv := switchSlice(t, func(p *api.Parts) {
		p.QualityFloor = floor
		p.Bind = append(p.Bind, func(x *api.API) { a.Store(x) })
	})
	var job api.Job
	for _, j := range srv.Parts.Jobs {
		if j.Name == "budget.floor" {
			job = j
		}
	}
	if job.Run == nil {
		t.Fatal("no budget.floor job")
	}
	// round runs the job until it has asked about (support.chat, small-1) once more: the state cache
	// lists the project within a refresh of the budget's write.
	round := func() {
		t.Helper()
		before := floor.timesAsked("demo support.chat small-1")
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			_ = job.Run(context.Background(), a.Load())
			if floor.timesAsked("demo support.chat small-1") > before {
				return
			}
		}
		t.Fatal("the floor job never asked about support.chat on small-1")
	}

	putBudget(t, srv, "chat-credits", creditsSpec("small-1"))
	srv.WaitBudgetState(t)
	spendTwo(t, srv)
	round()
	resp, body := chatCall(t, srv, "t-sw")
	wantExceeded(t, "call 3, with small-1 under the floor", resp, body)

	// Once the floor clears small-1, the next round lets the call switch.
	floor.clears.Store(true)
	round()
	resp, body = chatCall(t, srv, "t-sw")
	wantSwitched(t, srv, "call 4, with small-1 cleared", resp, body)
}
