// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// panicAdapter wraps an adapter: its stream panics once after chunks with text have gone out, as an adapter
// that trips on a vendor's bytes would.
type panicAdapter struct {
	core.Adapter
	after *atomic.Int64 // how many chunks with text a stream passes on before it panics
}

func (a panicAdapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	st, err := a.Adapter.ChatStream(ctx, t, req)
	if err != nil {
		return nil, err
	}
	return &panicStream{Stream: st, left: a.after.Load()}, nil
}

type panicStream struct {
	core.Stream
	left int64
}

func (s *panicStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.left == 0 {
		panic("the test adapter trips")
	}
	c, err := s.Stream.Next(ctx)
	if err == nil && c != nil && len(c.Content) > 0 && c.Content[0].Text != "" {
		s.left--
	}
	return c, err
}

// An adapter's panic after a stream's headers is the attempt's server_error: the stream ends with its error event
// and no [DONE], never with a body that ends as if it were whole. The panic is logged once, at error level, with
// the call's id, its type and the stack, never its value. A panic before the headers is the attempt's
// server_error too, answered as a call that is not streamed, with the call's id.
func TestStreamPanicAfterContent(t *testing.T) {
	logs := &logBuffer{}
	after := &atomic.Int64{}
	after.Store(1)
	srv, _ := streamOneVendor(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewJSONHandler(logs, nil))
		p.Adapters["openai"] = panicAdapter{Adapter: p.Adapters["openai"], after: after}
	})

	resp := streamPost(t, srv, streamSayHi)
	events := streamEvents(t, resp)
	if len(events) != 3 || events[2] != "EOF" {
		t.Fatalf("events %q, want one chunk, the error event and the end", events)
	}
	if text, _, _ := streamText(t, events[:1]); text == "" {
		t.Fatalf("first event %s has no text", events[0])
	}
	streamErrorEvent(t, events[1], "server_error")
	if !strings.Contains(events[1], `"message":"vendor fake-a: server_error: bobr: the attempt panicked"`) {
		t.Fatalf("error event %s", events[1])
	}
	var panics []map[string]any
	for line := range strings.Lines(logs.String()) {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == "panic" {
			panics = append(panics, rec)
		}
	}
	if len(panics) != 1 {
		t.Fatalf("%d panic lines, want 1:\n%s", len(panics), logs.String())
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if p := panics[0]; p["level"] != "ERROR" || p["call_id"] != callID || p["vendor"] != "fake-a" || p["type"] != "string" ||
		p["panic"] != nil || !strings.Contains(p["stack"].(string), "panicStream") {
		t.Fatalf("panic line %v, want call id %s", p, callID)
	}

	after.Store(0)
	resp = streamPost(t, srv, streamSayHi)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), `"code":"server_error"`) ||
		resp.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("a panic before the headers: %d %v %s", resp.StatusCode, resp.Header, body)
	}
}
