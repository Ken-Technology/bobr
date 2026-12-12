// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// fastModel is small-1 with tier 0 vendor fast in fast mode, at the fast rate (input 8, output 40), and tier 1
// vendor standard at the standard speed, on the model's price (input 1, output 2). A vendor is on a lane once in a
// model's route, so the standard tier is another vendor.
func fastModel(fast, standard string) string {
	return `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},"route":[` +
		`{"vendors":[{"vendor":"` + fast + `","vendor_model":"small-1","speed":"fast","price":{"input":8,"output":40}}]},` +
		`{"vendors":[{"vendor":"` + standard + `","vendor_model":"small-1"}]}]}}`
}

// The cost of the fake's default answer (12 prompt and 5 completion tokens) at the fast rate.
const fastCostUSD = 12*8e-6 + 5*40e-6

func newFastSetup(t *testing.T) *flexSetup {
	t.Helper()
	s := &flexSetup{srv: servertest.Start(t), a: fakevendor.Start(t), b: fakevendor.Start(t)}
	s.srv.RegisterSlice(t, s.a, s.b)
	return s
}

// wantFastRow fails unless the call has one ledger row, at vendor at the fast rate from the price table.
func wantFastRow(t *testing.T, s *flexSetup, callID, vendor string) {
	t.Helper()
	rows := s.rows(t, callID)
	if len(rows) != 1 {
		t.Fatalf("call %s: %d rows, want 1: %+v", callID, len(rows), rows)
	}
	if r := rows[0]; r.Vendor != vendor || r.Status != "ok" || r.CostSource != core.CostPriceTable || math.Abs(r.CostUSD-fastCostUSD) > 1e-12 {
		t.Errorf("row %+v, want %s ok at %g from the price table", r, vendor, fastCostUSD)
	}
}

// A fast route entry on an anthropic vendor sends speed fast, and the ledger charges the call at the entry's
// price, the fast rate, not the model's.
func TestFastEntryBillsTheFastRate(t *testing.T) {
	s := newFastSetup(t)
	s.putModel(t, "small-1", fastModel("fake-b", "fake-a"))
	resp, out := s.call(t, "support.reply", 0)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("answer %d from %q: %+v", resp.StatusCode, resp.Header.Get(core.HeaderVendor), out)
	}
	if math.Abs(out.CostUSD-fastCostUSD) > 1e-12 {
		t.Errorf("cost_usd %g, want the fast rate's %g", out.CostUSD, fastCostUSD)
	}
	wantFastRow(t, s, out.CallID, "fake-b")
	reqs := s.b.Requests()
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"speed":"fast"`) {
		t.Fatalf("fake-b saw %d requests, want one with speed fast: %+v", len(reqs), reqs)
	}
}

// A fast entry goes only on a vendor whose adapter can send it: an openai vendor needs the dialect's speed, so the
// write is refused until the vendor's dialect says how its host takes fast mode. Then a streamed call sends the
// gateway's options, fast or fail, and the ledger charges the fast rate.
func TestFastEntryNeedsAHostThatTakesIt(t *testing.T) {
	s := newFastSetup(t)
	resp, body := s.srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", fastModel("fake-a", "fake-b"), core.HeaderReason, "test: a fast entry")
	if resp.StatusCode == http.StatusOK || !strings.Contains(string(body), "cannot send speed fast") {
		t.Fatalf("a fast entry on a host with no fast mode: %d %s, want refused", resp.StatusCode, body)
	}

	s.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"dialect":{"speed":"provider_options"}}`, "--reason", "test: the host's fast mode")
	s.putModel(t, "small-1", fastModel("fake-a", "fake-b"))
	resp, body = s.srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("streamed call: %d from %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	reqs := flexChats(s.a)
	if len(reqs) != 1 {
		t.Fatalf("fake-a saw %d chat requests, want 1", len(reqs))
	}
	var sent struct {
		Stream          bool `json:"stream"`
		ProviderOptions struct {
			Gateway map[string]any `json:"gateway"`
		} `json:"providerOptions"`
	}
	if err := json.Unmarshal(reqs[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if !sent.Stream || sent.ProviderOptions.Gateway["speed"] != "fast" || sent.ProviderOptions.Gateway["allowFallbackFromFast"] != false {
		t.Errorf("fake-a got %s, want a stream with providerOptions.gateway speed fast and allowFallbackFromFast false", reqs[0].Body)
	}
	wantFastRow(t, s, resp.Header.Get(core.HeaderCallID), "fake-a")
}
