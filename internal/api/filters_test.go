// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Each bad value of a filter on the new ledger columns answers 400 invalid with a message naming it.
func TestCallFilterChecks(t *testing.T) {
	srv, _ := slice(t)
	const (
		source = "source must be gateway, ingest, import, playground, eval or otel"
		tagged = "tagged must be true or false"
	)
	for _, c := range []struct{ path, message string }{
		{"/admin/v1/calls?source=web", source},
		{"/admin/v1/calls?lane=fast", "lane must be sync, flex or batch"},
		{"/admin/v1/calls?tagged=yes", tagged},
		{"/admin/v1/calls?run=" + strings.Repeat("x", 257), "run must be at most 256 bytes of plain text"},
		{"/admin/v1/calls?trace_id=a%0Ab", "trace_id must be at most 256 bytes of plain text"},
		{"/admin/v1/calls?group=%ff", "group must be at most 256 bytes of plain text"},
		{"/admin/v1/calls?operation=%00", "operation must be at most 256 bytes of plain text"},
		{"/admin/v1/calls?tenant=%ff", "tenant must be at most 256 bytes of plain text"},
		{"/admin/v1/spend?by=job", "by must be group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller"},
		{"/admin/v1/spend?source=web", source},
		{"/admin/v1/spend?tagged=1", tagged},
	} {
		t.Run(c.path, func(t *testing.T) {
			resp, body := srv.Do(t, "GET", c.path, "")
			wantError(t, resp, body, http.StatusBadRequest, "invalid", c.message)
		})
	}
}

// A call through the gateway is an untagged gateway row on the sync lane, and the filters and the new
// spend keys read it that way.
func TestCallFilterReadsTheNewColumns(t *testing.T) {
	srv, _ := slice(t)
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	id := resp.Header.Get(core.HeaderCallID)
	srv.Settle(t)

	list := func(query string) []core.CallRow {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/calls"+query, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /admin/v1/calls%s: %d %s", query, resp.StatusCode, body)
		}
		var ans struct {
			Calls []core.CallRow `json:"calls"`
		}
		if err := json.Unmarshal(body, &ans); err != nil {
			t.Fatalf("GET /admin/v1/calls%s: %v, %s", query, err, body)
		}
		return ans.Calls
	}
	if rows := list("?source=gateway&tagged=false&lane=sync"); len(rows) != 1 || rows[0].CallID != id {
		t.Fatalf("untagged gateway sync rows: %+v, want call %s", rows, id)
	}
	for _, q := range []string{"?source=eval", "?tagged=true", "?run=r1", "?experiment=x1", "?job_id=j1", "?trace_id=" + strings.Repeat("b", 32)} {
		if rows := list(q); len(rows) != 0 {
			t.Errorf("GET /admin/v1/calls%s: %d rows, want none", q, len(rows))
		}
	}
	for _, q := range []string{"?source=eval", "?tagged=true", "?run=r1"} {
		if rows := spendGet(t, srv, q); len(rows) != 0 {
			t.Errorf("GET /admin/v1/spend%s: %+v, want no rows", q, rows)
		}
	}
	if rows := spendGet(t, srv, "?source=gateway&tagged=false"); len(rows) != 1 || rows[0].Calls != 1 {
		t.Errorf("GET /admin/v1/spend?source=gateway&tagged=false: %+v, want one row of one call", rows)
	}

	if rows := spendGet(t, srv, "?by=source"); len(rows) != 1 || rows[0].Key != core.SourceGateway {
		t.Fatalf("by source: %+v", rows)
	}
	if rows := spendGet(t, srv, "?by=lane"); len(rows) != 1 || rows[0].Key != core.LaneSync {
		t.Fatalf("by lane: %+v", rows)
	}
}
