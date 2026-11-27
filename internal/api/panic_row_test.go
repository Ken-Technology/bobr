// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// panicMarker is text a panic's value carries. It must never reach the log: the value might hold request text.
const panicMarker = "panic-marker-5d1e"

// panicOn wraps an adapter. For vendor, Chat panics, and a stream panics once after chunks with text have gone out,
// as an adapter that trips on a vendor's bytes would. Other vendors go to the wrapped adapter.
type panicOn struct {
	core.Adapter
	vendor string
	after  int64 // how many chunks with text a stream passes on before it panics
}

func (a panicOn) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	if t.Vendor == a.vendor {
		panic("the test adapter trips on " + panicMarker)
	}
	return a.Adapter.Chat(ctx, t, req)
}

func (a panicOn) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	st, err := a.Adapter.ChatStream(ctx, t, req)
	if err != nil || t.Vendor != a.vendor {
		return st, err
	}
	return &panicStream{Stream: st, left: a.after}, nil
}

// An attempt whose adapter panics is a failed attempt like any other: it has its row, with status error and kind
// server_error, the call falls back to the next tier, and with no other vendor the call answers the attempt's
// error with its call id, never the route's bare 500.
func TestPanickedAttemptLeavesARow(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Adapters["openai"] = panicOn{Adapter: p.Adapters["openai"], vendor: "fake-a"}
	})
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)

	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("%d %v %s, want fake-b's answer", resp.StatusCode, resp.Header, body)
	}
	rows := streamRows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrServer ||
		rows[0].ErrorMessage != "bobr: the attempt panicked" || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" {
		t.Fatalf("rows = %+v", rows)
	}
	if n := len(fakeB.Requests()); n != 1 {
		t.Fatalf("fake-b got %d requests", n)
	}

	routeOneTier(t, srv)
	resp, body = chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, http.StatusBadGateway, "server_error", "vendor fake-a: server_error: bobr: the attempt panicked")
	// The overhead ends where the panicked attempt does, so it is bobr's own time, not the time since year one.
	if ms, err := strconv.ParseInt(resp.Header.Get(core.HeaderOverheadMS), 10, 64); err != nil || ms < 0 || ms > 60_000 {
		t.Fatalf("%s = %q", core.HeaderOverheadMS, resp.Header.Get(core.HeaderOverheadMS))
	}
	if row := oneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrServer || row.Vendor != "fake-a" {
		t.Fatalf("row = %+v", row)
	}
}

// A stream whose adapter panics after its first content ends with the attempt's error event, and the committed
// attempt has its row. One that panics before any content falls back to the next tier, as any failure there does.
func TestPanickedStreamLeavesARow(t *testing.T) {
	srv, _ := streamOneVendor(t, func(p *api.Parts) {
		p.Adapters["openai"] = panicOn{Adapter: p.Adapters["openai"], vendor: "fake-a", after: 1}
	})
	resp := streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if len(events) != 3 || events[2] != "EOF" {
		t.Fatalf("events %q, want one chunk, the error event and the end", events)
	}
	streamErrorEvent(t, events[1], "server_error")
	if !strings.Contains(events[1], "bobr: the attempt panicked") {
		t.Fatalf("error event %s", events[1])
	}
	if row := oneRow(t, srv, resp); !row.Stream || row.Status != "error" || row.ErrorKind != core.ErrServer ||
		row.ErrorMessage != "bobr: the attempt panicked" {
		t.Fatalf("row = %+v", row)
	}

	srv, _, fakeB := streamTwoVendors(t, func(p *api.Parts) {
		p.Adapters["openai"] = panicOn{Adapter: p.Adapters["openai"], vendor: "fake-a", after: 0}
	})
	resp = streamPost(t, srv, streamSayHi)
	if resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("headers = %v", resp.Header)
	}
	if text, _, _ := streamText(t, streamEvents(t, resp)); text != "Hello from the fake vendor." {
		t.Fatalf("text %q", text)
	}
	rows := streamRows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrServer ||
		rows[1].Vendor != "fake-b" || rows[1].Status != "ok" || len(fakeB.Requests()) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
}

// panicLedger is a ledger whose Record panics with the marker in its value.
type panicLedger struct{ core.Ledger }

func (panicLedger) Record(core.CallRow) { panic("a row with " + panicMarker) }

// A panic outside an attempt is logged with its type and the stack, never its value: by the route's recover for
// a call not streamed, and by the stream's own after its headers.
func TestPanicValueStaysOutOfTheLog(t *testing.T) {
	logs := &logBuffer{}
	srv, _ := streamOneVendor(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewJSONHandler(logs, nil))
		p.Ledger = panicLedger{Ledger: p.Ledger}
	})

	resp, body := chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, http.StatusInternalServerError, "internal", "internal error; the server log has the details")
	resp = streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if len(events) < 3 || events[len(events)-1] != "EOF" {
		t.Fatalf("events %q", events)
	}
	streamErrorEvent(t, events[len(events)-2], "internal")

	if strings.Contains(logs.String(), panicMarker) {
		t.Fatalf("the panic's value reached the log:\n%s", logs.String())
	}
	var panics []map[string]any
	for line := range strings.Lines(logs.String()) {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == "panic" {
			panics = append(panics, rec)
		}
	}
	if len(panics) != 2 {
		t.Fatalf("%d panic lines, want 2:\n%s", len(panics), logs.String())
	}
	for _, p := range panics {
		if p["level"] != "ERROR" || p["route"] != "POST /v1/chat/completions" || p["type"] != "string" ||
			!strings.Contains(p["stack"].(string), "panicLedger") {
			t.Fatalf("panic line %v", p)
		}
	}
	if callID := resp.Header.Get(core.HeaderCallID); panics[1]["call_id"] != callID {
		t.Fatalf("the stream's panic line names call %v, want %s", panics[1]["call_id"], callID)
	}
}
