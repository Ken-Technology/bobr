// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// declinedImageRoute is a server whose operation art.shape routes model img-f to host-a, then host-b: two fake
// vendors behind the openai adapter, each its own tier, priced 0.04 an image.
func declinedImageRoute(t *testing.T) (srv *servertest.Server, hostA, hostB *fakevendor.Vendor) {
	t.Helper()
	return imageRoute(t, "openai", "openai")
}

// imageRoute is declinedImageRoute with host-a on adapter a and host-b on adapter b: openai or wire.
func imageRoute(t *testing.T, a, b string) (srv *servertest.Server, hostA, hostB *fakevendor.Vendor) {
	t.Helper()
	srv = servertest.Start(t)
	hosts := map[string]*fakevendor.Vendor{}
	for name, adapter := range map[string]string{"host-a": a, "host-b": b} {
		fv := fakevendor.Start(t)
		fv.Key = "k-" + name
		base := fv.URL + "/v1"
		if adapter == "wire" {
			base = fv.URL + "/wire"
		}
		srv.MustCLI(t, "vendor", "add", name, "--adapter", adapter, "--base-url", base)
		srv.MustCLI(t, "vendor", "key", "set", name, "--value", "k-"+name)
		hosts[name] = fv
	}
	spec := `{"spec":{"types":["image"],"price":{"per_unit":0.04,"unit_kind":"image"},"route":[` +
		`{"vendors":[{"vendor":"host-a","vendor_model":"img-1"}]},{"vendors":[{"vendor":"host-b","vendor_model":"img-1"}]}]}}`
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/img-f", spec, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("model img-f: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "group", "add", "art")
	srv.MustCLI(t, "op", "add", "art.shape", "--group", "art", "--type", "image", "--model", "img-f")
	return srv, hosts["host-a"], hosts["host-b"]
}

// sentImageFields reads the aspect_ratio and resolution of an image body a fake vendor got.
func sentImageFields(t *testing.T, body []byte) (ratio, resolution string) {
	t.Helper()
	var sent struct {
		AspectRatio string `json:"aspect_ratio"`
		Resolution  string `json:"resolution"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatal(err)
	}
	return sent.AspectRatio, sent.Resolution
}

// A host that refuses an image field the call set (OpenAI's 400 unknown_parameter) is skipped: the route moves on
// to the next vendor, which takes it, and the caller gets its image. The refused attempt's row is unavailable with
// the fact declined, and such refusals never open host-a's circuit, so a call without the field still goes to
// host-a.
func TestImageFieldRefusedByHostMovesOn(t *testing.T) {
	srv, hostA, hostB := declinedImageRoute(t)
	refuse := fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "16:9",
		Body: `{"error":{"message":"Unknown parameter: 'aspect_ratio'.","type":"invalid_request_error","param":"aspect_ratio","code":"unknown_parameter"}}`}
	const calls = 6 // more than the 5 failures in a row that open a circuit
	for range calls {
		hostA.Script(refuse)
	}

	for i := range calls {
		resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9"}`,
			core.HeaderOperation, "art.shape")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "host-b" {
			t.Fatalf("call %d: %d from %q: %s", i+1, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
		if i > 0 {
			continue
		}
		rows := rowsOf(t, srv, resp)
		if len(rows) != 2 {
			t.Fatalf("rows %+v, want two attempts", rows)
		}
		byAttempt := map[int]core.CallRow{rows[0].Attempt: rows[0], rows[1].Attempt: rows[1]}
		a, b := byAttempt[1], byAttempt[2]
		if a.Vendor != "host-a" || a.Status != "error" || a.ErrorKind != core.ErrUnavailable || a.HTTPStatus != 400 ||
			a.Usage.Facts[core.FactDeclined] != "aspect_ratio" || a.CostUSD != 0 {
			t.Fatalf("host-a's row %+v", a)
		}
		if b.Vendor != "host-b" || b.Status != "ok" || !b.FellBack || b.Usage.Units != 1 || b.CostUSD != 0.04 {
			t.Fatalf("host-b's row %+v", b)
		}
	}
	if got := hostB.Requests(); len(got) != calls {
		t.Fatalf("host-b got %d requests, want %d", len(got), calls)
	} else if ratio, _ := sentImageFields(t, got[0].Body); ratio != "16:9" {
		t.Fatalf("host-b got %s", got[0].Body)
	}

	resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p"}`, core.HeaderOperation, "art.shape")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "host-a" {
		t.Fatalf("a call without the field: %d from %q, want host-a: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if got := len(hostA.Requests()); got != calls+1 {
		t.Fatalf("host-a got %d requests, want %d", got, calls+1)
	}
}

// A value of an image field that every host on the route refuses, each with OpenAI's 400 naming the field (code
// invalid_value), is the caller's own bad input: the route still tries each vendor, since one may take it, but the
// caller gets 400 bad_request, never retried, as from a single host, and not a 5xx that reads as a gateway outage.
// Each attempt's row stays error, unavailable, with the fact declined.
func TestImageValueRefusedEverywhereIs400(t *testing.T) {
	srv, hostA, hostB := declinedImageRoute(t)
	for _, fv := range []*fakevendor.Vendor{hostA, hostB} {
		fv.Script(fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "8K",
			Body: `{"error":{"message":"Invalid value: '8K'. Supported values are: '1K', '2K' and '4K'.","type":"invalid_request_error","param":"resolution","code":"invalid_value"}}`})
	}
	resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","resolution":"8K"}`,
		core.HeaderOperation, "art.shape")
	var answer struct {
		Error struct{ Message, Type, Code string } `json:"error"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("%d %s: %v", resp.StatusCode, body, err)
	}
	if resp.StatusCode != http.StatusBadRequest || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
		answer.Error.Code != "bad_request" || answer.Error.Type != "invalid_request_error" ||
		!strings.Contains(answer.Error.Message, "Invalid value: '8K'") {
		t.Fatalf("caller got %d x-should-retry=%s %s", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
	}
	if a, b := len(hostA.Requests()), len(hostB.Requests()); a != 1 || b != 1 {
		t.Fatalf("host-a got %d requests, host-b %d; want one each", a, b)
	}
	rows := rowsOf(t, srv, resp)
	if len(rows) != 2 {
		t.Fatalf("rows %+v, want two attempts", rows)
	}
	for _, r := range rows {
		if r.Status != "error" || r.ErrorKind != core.ErrUnavailable || r.HTTPStatus != 400 ||
			r.Usage.Facts[core.FactDeclined] != "resolution" || r.CostUSD != 0 {
			t.Errorf("row of %s: %+v", r.Vendor, r)
		}
	}
}

// A call that one host declines and the other fails for its own reason, a 500 outage, is not the caller's bad
// input: the host that failed never refused the field and may serve the same request once it recovers. So the
// caller gets a 5xx, in either route order, never 400 bad_request, and each attempt's row keeps its own kind.
func TestImageDeclinedWithAnOutageIs5xx(t *testing.T) {
	refuse := fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "16:9",
		Body: `{"error":{"message":"Unknown parameter: 'aspect_ratio'.","type":"invalid_request_error","param":"aspect_ratio","code":"unknown_parameter"}}`}
	outage := fakevendor.Reply{Status: http.StatusInternalServerError, Path: "/v1/images/generations",
		Body: `{"error":{"message":"The server had an error.","type":"server_error"}}`}
	for _, tc := range []struct {
		name         string
		first, last  fakevendor.Reply
		wantA, wantB core.ErrorKind
	}{
		{"5xx then declined", outage, refuse, core.ErrServer, core.ErrUnavailable},
		{"declined then 5xx", refuse, outage, core.ErrUnavailable, core.ErrServer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, hostA, hostB := declinedImageRoute(t)
			hostA.Script(tc.first)
			hostB.Script(tc.last)
			resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9"}`,
				core.HeaderOperation, "art.shape")
			var answer struct {
				Error struct{ Code string } `json:"error"`
			}
			if err := json.Unmarshal(body, &answer); err != nil {
				t.Fatalf("%d %s: %v", resp.StatusCode, body, err)
			}
			if resp.StatusCode < 500 || answer.Error.Code == "bad_request" {
				t.Fatalf("caller got %d x-should-retry=%s %s, want a 5xx", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
			}
			if a, b := len(hostA.Requests()), len(hostB.Requests()); a != 1 || b != 1 {
				t.Fatalf("host-a got %d requests, host-b %d; want one each", a, b)
			}
			rows := rowsOf(t, srv, resp)
			if len(rows) != 2 {
				t.Fatalf("rows %+v, want two attempts", rows)
			}
			for _, r := range rows {
				want := map[string]core.ErrorKind{"host-a": tc.wantA, "host-b": tc.wantB}[r.Vendor]
				declined := ""
				if want == core.ErrUnavailable {
					declined = "aspect_ratio"
				}
				if r.Status != "error" || r.ErrorKind != want || r.Usage.Facts[core.FactDeclined] != declined {
					t.Errorf("row of %s: %+v, want kind %s", r.Vendor, r, want)
				}
			}
		})
	}
}

// A call that host-a declines while host-b is skipped before sending, its circuit open, is not the caller's bad input
// either: host-b might serve it once its circuit closes. So the caller gets a 5xx, never 400 bad_request. Five calls
// that host-b fails with a 500 open its circuit; the sixth is skipped there.
func TestImageDeclinedWithACircuitSkipIs5xx(t *testing.T) {
	srv, hostA, hostB := declinedImageRoute(t)
	const opens = 5 // the gate's straight failures that open a circuit
	for range opens + 1 {
		hostA.Script(fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "16:9",
			Body: `{"error":{"message":"Unknown parameter: 'aspect_ratio'.","type":"invalid_request_error","param":"aspect_ratio","code":"unknown_parameter"}}`})
	}
	for range opens {
		hostB.Script(fakevendor.Reply{Status: http.StatusInternalServerError, Path: "/v1/images/generations",
			Body: `{"error":{"message":"The server had an error.","type":"server_error"}}`})
	}
	call := func() (*http.Response, []byte) {
		return srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9"}`,
			core.HeaderOperation, "art.shape")
	}
	for i := range opens {
		if resp, body := call(); resp.StatusCode < 500 {
			t.Fatalf("call %d: %d %s, want a 5xx", i+1, resp.StatusCode, body)
		}
	}
	resp, body := call()
	if resp.StatusCode < 500 || strings.Contains(string(body), "bad_request") {
		t.Fatalf("caller got %d x-should-retry=%s %s, want a 5xx", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
	}
	if a, b := len(hostA.Requests()), len(hostB.Requests()); a != opens+1 || b != opens {
		t.Fatalf("host-a got %d requests, host-b %d; want %d and %d", a, b, opens+1, opens)
	}
	rows := rowsOf(t, srv, resp)
	if len(rows) != 2 {
		t.Fatalf("rows %+v, want two attempts", rows)
	}
	for _, r := range rows {
		ok := r.Vendor == "host-a" && r.Status == "error" && r.ErrorKind == core.ErrUnavailable && r.Usage.Facts[core.FactDeclined] == "aspect_ratio" ||
			r.Vendor == "host-b" && r.ErrorKind == core.ErrCircuitOpen
		if !ok {
			t.Errorf("row of %s: %+v", r.Vendor, r)
		}
	}
}

// A call that one host declines while the other cannot take the request's shape at all, a wire vendor that takes no
// aspect_ratio and is skipped before any call, has no vendor that could serve it as asked, however often it is
// retried: the caller gets 400 bad_request with the declining host's message, in either route order.
func TestImageDeclinedWithAShapeSkipIs400(t *testing.T) {
	for _, adapters := range [][2]string{{"openai", "wire"}, {"wire", "openai"}} {
		t.Run(adapters[0]+" then "+adapters[1], func(t *testing.T) {
			srv, hostA, hostB := imageRoute(t, adapters[0], adapters[1])
			declining, skipped := hostA, hostB
			if adapters[0] == "wire" {
				declining, skipped = hostB, hostA
			}
			declining.Script(fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "16:9",
				Body: `{"error":{"message":"Unknown parameter: 'aspect_ratio'.","type":"invalid_request_error","param":"aspect_ratio","code":"unknown_parameter"}}`})
			resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9"}`,
				core.HeaderOperation, "art.shape")
			var answer struct {
				Error struct{ Message, Code string } `json:"error"`
			}
			if err := json.Unmarshal(body, &answer); err != nil {
				t.Fatalf("%d %s: %v", resp.StatusCode, body, err)
			}
			if resp.StatusCode != http.StatusBadRequest || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
				answer.Error.Code != "bad_request" || !strings.Contains(answer.Error.Message, "Unknown parameter: 'aspect_ratio'") {
				t.Fatalf("caller got %d x-should-retry=%s %s", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
			}
			if d, s := len(declining.Requests()), len(skipped.Requests()); d != 1 || s != 0 {
				t.Fatalf("the declining host got %d requests, the skipped one %d; want 1 and 0", d, s)
			}
			rows := rowsOf(t, srv, resp)
			if len(rows) != 2 {
				t.Fatalf("rows %+v, want two attempts", rows)
			}
			for _, r := range rows {
				declined := r.Status == "error" && r.Usage.Facts[core.FactDeclined] == "aspect_ratio"
				if r.ErrorKind != core.ErrUnavailable || !declined && r.Status != "refused" {
					t.Errorf("row of %s: %+v", r.Vendor, r)
				}
			}
		})
	}
}

// A host whose rule for unavailable is next_tier or stop, and which declines an image field the call set, still
// moves the call on to the next vendor of its tier: the field came from the caller's request, not from the host's
// health. host-b takes the field and serves the call, so the caller gets its image, not 400 bad_request. host-a's
// weight makes the draw pick it first (all but one draw in a million).
func TestImageDeclinedPastARuleThatSkipsAVendor(t *testing.T) {
	for _, action := range []string{"next_tier", "stop"} {
		t.Run(action, func(t *testing.T) {
			srv, hostA, hostB := declinedImageRoute(t)
			spec := `{"spec":{"types":["image"],"price":{"per_unit":0.04,"unit_kind":"image"},"route":[{"vendors":[` +
				`{"vendor":"host-a","vendor_model":"img-1","weight":1000000,"on":{"unavailable":"` + action + `"}},` +
				`{"vendor":"host-b","vendor_model":"img-1"}]}]}}`
			if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/img-f", spec, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
				t.Fatalf("model img-f: %d %s", resp.StatusCode, body)
			}
			hostA.Script(fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "16:9",
				Body: `{"error":{"message":"Unknown parameter: 'aspect_ratio'.","type":"invalid_request_error","param":"aspect_ratio","code":"unknown_parameter"}}`})
			resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9"}`,
				core.HeaderOperation, "art.shape")
			if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "host-b" {
				t.Fatalf("caller got %d from %q x-should-retry=%s %s, want host-b's image", resp.StatusCode,
					resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderShouldRetry), body)
			}
			if a, b := len(hostA.Requests()), len(hostB.Requests()); a != 1 || b != 1 {
				t.Fatalf("host-a got %d requests, host-b %d; want one each", a, b)
			}
		})
	}
}

// A host that ignores an image field it does not take answers its default shape, as a success, billed:bobr sends
// the field as the caller set it and cannot tell. This is documented: a route should list only hosts that take the
// fields its callers set.
func TestImageFieldIgnoredByHostIsSuccess(t *testing.T) {
	srv, hostA, hostB := declinedImageRoute(t)
	resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9","resolution":"4K"}`,
		core.HeaderOperation, "art.shape")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "host-a" {
		t.Fatalf("%d from %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	got := hostA.Requests()
	if len(got) != 1 {
		t.Fatalf("host-a got %d requests", len(got))
	}
	if ratio, res := sentImageFields(t, got[0].Body); ratio != "16:9" || res != "4K" {
		t.Fatalf("host-a got %s", got[0].Body)
	}
	if n := len(hostB.Requests()); n != 0 {
		t.Fatalf("host-b got %d requests", n)
	}
	row := oneRow(t, srv, resp)
	if row.Status != "ok" || row.Usage.Units != 1 || row.CostUSD != 0.04 {
		t.Fatalf("row %+v", row)
	}
}

// A budget that holds host-a back or drops it leaves the rule above as it is, over every vendor of the call: host-a's
// budget is spent by one call it serves, so the next call goes to host-b first, then to host-a, held back by a soft
// budget, or never to host-a, dropped by a hard one. A 5xx before the held-back host declines, or the hard budget's
// drop (the budget resets), answers a 5xx; when the held-back host declines too, the caller gets 400 bad_request.
func TestImageDeclinedAcrossBudgetPasses(t *testing.T) {
	refuse := fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/images/generations", Contains: "16:9",
		Body: `{"error":{"message":"Unknown parameter: 'aspect_ratio'.","type":"invalid_request_error","param":"aspect_ratio","code":"unknown_parameter"}}`}
	outage := fakevendor.Reply{Status: http.StatusInternalServerError, Path: "/v1/images/generations", Contains: "16:9",
		Body: `{"error":{"message":"The server had an error.","type":"server_error"}}`}
	const soft, hard = `{"match":{"vendor":["host-a"]},"metric":"calls","limit":1}`, `{"match":{"vendor":["host-a"]},"metric":"calls","limit":1,"hard":true}`
	for _, tc := range []struct {
		name         string
		budget       string
		hostA, hostB fakevendor.Reply
		status       int // 400, or 0 for a 5xx
		tried        []string
	}{
		{"soft budget, 5xx then held-back decline", soft, refuse, outage, 0, []string{"host-b", "host-a"}},
		{"soft budget, decline then held-back decline", soft, refuse, refuse, http.StatusBadRequest, []string{"host-b", "host-a"}},
		{"hard budget drop, then decline", hard, refuse, refuse, 0, []string{"host-b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, hostA, hostB := declinedImageRoute(t)
			putBudget(t, srv, "host-a-cap", tc.budget)
			srv.WaitBudgetState(t)
			if resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p"}`,
				core.HeaderOperation, "art.shape"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "host-a" {
				t.Fatalf("the call that spends host-a's budget: %d from %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
			}
			hostA.Script(tc.hostA)
			hostB.Script(tc.hostB)
			resp, body := srv.Do(t, "POST", "/v1/images/generations", `{"model":"img-f","prompt":"p","aspect_ratio":"16:9"}`,
				core.HeaderOperation, "art.shape")
			var answer struct {
				Error struct{ Code string } `json:"error"`
			}
			if err := json.Unmarshal(body, &answer); err != nil {
				t.Fatalf("%d %s: %v", resp.StatusCode, body, err)
			}
			switch {
			case tc.status == http.StatusBadRequest && (resp.StatusCode != http.StatusBadRequest || answer.Error.Code != "bad_request"):
				t.Fatalf("caller got %d %s, want 400 bad_request", resp.StatusCode, body)
			case tc.status == 0 && (resp.StatusCode < 500 || answer.Error.Code == "bad_request"):
				t.Fatalf("caller got %d x-should-retry=%s %s, want a 5xx", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
			}
			rows := rowsOf(t, srv, resp)
			slices.SortFunc(rows, func(a, b core.CallRow) int { return a.Attempt - b.Attempt })
			var tried []string
			for _, r := range rows {
				tried = append(tried, r.Vendor)
			}
			if !slices.Equal(tried, tc.tried) {
				t.Fatalf("rows %+v, want attempts on %v", rows, tc.tried)
			}
		})
	}
}
