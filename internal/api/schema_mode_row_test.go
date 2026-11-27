// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestEveryAttemptRecordsSchemaMode: each attempt of a JSON output request says how it was sent, the one that
// failed without an answer and a streamed one too.
func TestEveryAttemptRecordsSchemaMode(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	// fake-a's bad request moves on to fake-b, which takes no JSON schema: it gets the forced tool.
	put(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high"]},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","on":{"bad_request":"next_tier"}}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1","capabilities":{"thinking_levels":["low","medium","high"],"json_schema":false}}]}]}`)

	fakeA.Script(fakevendor.Reply{Status: http.StatusBadRequest})
	resp, body := chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}],`+
		`"response_format":{"type":"json_schema","json_schema":{"name":"r","schema":{"type":"object"}}}}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("status %d, vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	rows := streamRows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrBadRequest ||
		rows[0].SchemaMode != "json_schema" || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" || rows[1].SchemaMode != "tool" {
		t.Fatalf("rows = %+v", rows)
	}

	// A streamed answer: the stream assembles its own response, which carries no mode.
	resp = streamPost(t, srv, `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}],`+
		`"response_format":{"type":"json_object"}}`)
	streamEvents(t, resp)
	if row := oneRow(t, srv, resp); row.Vendor != "fake-a" || row.Status != "ok" || !row.Stream || row.SchemaMode != "json_object" {
		t.Fatalf("row = %+v", row)
	}

	// A request that asks for no JSON output records none.
	resp = streamPost(t, srv, streamSayHi)
	streamEvents(t, resp)
	if row := oneRow(t, srv, resp); row.Status != "ok" || row.SchemaMode != "" {
		t.Fatalf("row = %+v", row)
	}
}
