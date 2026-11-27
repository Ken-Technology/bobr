// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A wire vendor that reports a usage pricing to 1,000,000,000 USD or more (units 1e15 at 0.00002) answered
// bad_output with its usage dropped: its row is stored with no cost instead of overflowing the ledger's
// numeric(18,9) column and being lost, and the call moves on to the next vendor, which is all it is billed.
func TestAbsurdUsageKeepsItsLedgerRow(t *testing.T) {
	srv := servertest.Start(t)
	w1, w2 := fakevendor.Start(t), fakevendor.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-w1", "--adapter", "wire", "--base-url", w1.URL+"/wire")
	srv.MustCLI(t, "vendor", "add", "fake-w2", "--adapter", "wire", "--base-url", w2.URL+"/wire")
	srv.MustCLI(t, "model", "add", "judge-1", "--type", "evaluation", "--tier", "fake-w1", "--tier", "fake-w2")
	srv.MustCLI(t, "price", "set", "judge-1", "--per-unit", "0.00002", "--unit-kind", "vendor_unit")
	srv.MustCLI(t, "group", "add", "leads")
	srv.MustCLI(t, "op", "add", "lead.fit", "--group", "leads", "--type", "evaluation", "--model", "judge-1")

	w1.Script(fakevendor.Reply{Body: `{"verdicts":[{"item":"c1","answers":[
		{"question":"b2b","kind":"boolean","boolean":true,"probability":0.9}]}],
		"usage":{"units":1e15,"unit_kind":"vendor_unit"}}`})
	resp, body := srv.Do(t, "POST", "/v1/evaluations", `{"items":[{"id":"c1","text":"Acme sells payroll software."}],
		"questions":[{"id":"b2b","kind":"boolean","instructions":"Does the company sell to businesses?"}]}`,
		core.HeaderOperation, "lead.fit")
	// fake-w2 answers 100 units for the one pair: 0.002 USD, the whole cost of the call.
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w2" ||
		resp.Header.Get(core.HeaderFellBack) != "true" || resp.Header.Get(core.HeaderCost) != "0.002" {
		t.Fatalf("call: %d vendor %q fell back %q cost %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor),
			resp.Header.Get(core.HeaderFellBack), resp.Header.Get(core.HeaderCost), body)
	}

	callID := resp.Header.Get(core.HeaderCallID)
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get call %s: %d %s", callID, resp.StatusCode, body)
	}
	var call struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &call); err != nil {
		t.Fatal(err)
	}
	rows := call.Attempts
	if len(rows) != 2 {
		t.Fatalf("the call has %d rows, want one per attempt: %s", len(rows), body)
	}
	if r := rows[0]; r.Vendor != "fake-w1" || r.Status != "error" || r.ErrorKind != core.ErrBadOutput ||
		r.Usage.Units != 0 || r.CostUSD != 0 || !strings.Contains(r.ErrorMessage, "ledger") {
		t.Errorf("fake-w1 row %+v, want bad_output with no usage and no cost", r)
	}
	if r := rows[1]; r.Vendor != "fake-w2" || r.Status != "ok" || r.Usage.Units != 100 || r.CostUSD != 0.002 {
		t.Errorf("fake-w2 row %+v", r)
	}
}
