// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// declineAspect is OpenAI's 400 for an image field the host does not take: the route skips the host, declined.
var declineAspect = fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "16:9",
	Body: `{"error":{"message":"Unknown parameter: 'aspect_ratio'.","type":"invalid_request_error","param":"aspect_ratio","code":"unknown_parameter"}}`}

// aspectCall makes one art.shape image call that sets aspect_ratio 16:9.
func aspectCall(t *testing.T, srv *servertest.Server) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9"}`, core.HeaderOperation, "art.shape")
}

// want5xx fails unless the call answered a 5xx, not 400 bad_request, with one attempt on each vendor of tried.
func want5xx(t *testing.T, srv *servertest.Server, resp *http.Response, body []byte, tried []string) {
	t.Helper()
	var answer struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("%d %s: %v", resp.StatusCode, body, err)
	}
	if resp.StatusCode < 500 || answer.Error.Code == "bad_request" {
		t.Fatalf("caller got %d x-should-retry=%s %s, want a 5xx", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
	}
	rows := rowsOf(t, srv, resp)
	slices.SortFunc(rows, func(a, b core.CallRow) int { return a.Attempt - b.Attempt })
	var got []string
	for _, r := range rows {
		got = append(got, r.Vendor)
	}
	if !slices.Equal(got, tried) {
		t.Fatalf("rows %+v, want attempts on %v", rows, tried)
	}
}

// A host whose key is held after it answered that its account has no money is left out of the route while another
// vendor remains, and may serve the call once the account is paid. So a call that host-b declines while host-a is
// held answers a 5xx, never 400 bad_request: the request need not change.
func TestImageDeclinedWithABillingHoldIs5xx(t *testing.T) {
	srv, hostA, hostB := declinedImageRoute(t)
	hostA.Script(fakevendor.Reply{Status: http.StatusPaymentRequired, Path: "/v1/images/generations",
		Body: `{"error":{"message":"Your account has no credit left.","type":"billing_error"}}`})
	if resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p"}`,
		core.HeaderOperation, "art.shape"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "host-b" {
		t.Fatalf("the call that holds host-a: %d from %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	hostB.Script(declineAspect)
	resp, body := aspectCall(t, srv)
	want5xx(t, srv, resp, body, []string{"host-b"})
	if n := len(hostA.Requests()); n != 1 {
		t.Fatalf("host-a got %d requests, want 1: the hold keeps the second call off it", n)
	}
}

// A call the budget switch moved to a cheaper model left its own model's vendor out for a spent budget, and that
// vendor may serve it once the budget resets. So when the cheaper model's vendor declines a field the caller set,
// the call answers a 5xx, never 400 bad_request. art.shape runs img-f on host-a, one call spends its hard budget, and
// the budget switches it to img-cheap on host-b.
func TestImageDeclinedAfterABudgetSwitchIs5xx(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.QualityFloor = nil })
	hosts := map[string]*fakevendor.Vendor{}
	for _, name := range []string{"host-a", "host-b"} {
		fv := fakevendor.Start(t)
		fv.Key = "k-" + name
		srv.MustCLI(t, "vendor", "add", name, "--adapter", "openai", "--base-url", fv.URL+"/v1")
		srv.MustCLI(t, "vendor", "key", "set", name, "--value", "k-"+name)
		hosts[name] = fv
	}
	for model, host := range map[string]string{"img-f": "host-a", "img-cheap": "host-b"} {
		spec := `{"spec":{"types":["image"],"price":{"per_unit":0.04,"unit_kind":"image"},"route":[{"vendors":[{"vendor":"` + host + `","vendor_model":"img-1"}]}]}}`
		if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/"+model, spec, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("model %s: %d %s", model, resp.StatusCode, body)
		}
	}
	srv.MustCLI(t, "group", "add", "art")
	srv.MustCLI(t, "op", "add", "art.shape", "--group", "art", "--type", "image", "--model", "img-f")
	putBudget(t, srv, "shape-cap", `{"match":{"operation":["art.shape"]},"metric":"calls","limit":1,"hard":true,"switch_to":"img-cheap"}`)
	srv.WaitBudgetState(t)
	if resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p"}`,
		core.HeaderOperation, "art.shape"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "host-a" {
		t.Fatalf("the call that spends the budget: %d from %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	hosts["host-b"].Script(declineAspect)
	resp, body := aspectCall(t, srv)
	want5xx(t, srv, resp, body, []string{"host-b"})
	if rows := rowsOf(t, srv, resp); rows[0].Model != "img-cheap" || rows[0].BudgetAction != core.BudgetSwitched {
		t.Fatalf("row %+v, want one on img-cheap marked switched", rows[0])
	}
}
