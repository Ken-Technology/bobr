// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// toolsStubStream sends its chunks in order, then io.EOF.
type toolsStubStream struct{ chunks []*core.Chunk }

func (s *toolsStubStream) Next(context.Context) (*core.Chunk, error) {
	if len(s.chunks) == 0 {
		return nil, io.EOF
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}
func (s *toolsStubStream) Close() error { return nil }

// toolsStubAdapter streams the chunks it holds.
type toolsStubAdapter struct{ chunks []*core.Chunk }

func (toolsStubAdapter) Name() string { return "stub" }
func (toolsStubAdapter) Chat(context.Context, core.Target, *core.Request) (*core.Response, error) {
	return nil, core.ErrUnsupported
}
func (a toolsStubAdapter) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return &toolsStubStream{chunks: a.chunks}, nil
}
func (toolsStubAdapter) Embed(context.Context, core.Target, *core.EmbedRequest) (*core.EmbedResponse, error) {
	return nil, core.ErrUnsupported
}
func (toolsStubAdapter) Rerank(context.Context, core.Target, *core.RerankRequest) (*core.RerankResponse, error) {
	return nil, core.ErrUnsupported
}

// toolsSink takes every chunk.
type toolsSink struct{}

func (toolsSink) Begin(StreamStart) error { return nil }
func (toolsSink) Chunk(*core.Chunk) error { return nil }

// The assembled answer of a stream carries its tool calls: fragments grouped by Index, the id and name from the
// fragment that has them, the arguments joined, in Index order, even when the calls arrive interleaved.
func TestSendStreamAssemblesToolCalls(t *testing.T) {
	a, _ := testAPI()
	delta := func(d ...core.ToolCallDelta) *core.Chunk { return &core.Chunk{ToolCalls: d} }
	ad := toolsStubAdapter{chunks: []*core.Chunk{
		{ID: "r1", VendorModel: "m-1", Content: []core.ContentPart{{Type: core.PartText, Text: "Checking."}}},
		delta(core.ToolCallDelta{Index: 1, ID: "call_2", Name: "lookup_order"}),
		delta(core.ToolCallDelta{Index: 0, ID: "call_1", Name: "lookup_order"}),
		delta(core.ToolCallDelta{Index: 0, Arguments: `{"order_id":`}),
		delta(core.ToolCallDelta{Index: 1, Arguments: `{"order_id":"B-2"}`}),
		delta(core.ToolCallDelta{Index: 0, Arguments: `"A-1"}`}),
		delta(core.ToolCallDelta{Index: 2, ID: "call_3", Name: "list_orders"}),               // no arguments: {}
		delta(core.ToolCallDelta{Index: 3, ID: "call_4", Name: "f", Arguments: "{not json"}), // kept as a JSON string
		{FinishReason: "tool_calls"},
	}}
	ctx := context.Background()
	out := a.sendStream(ctx, ctx, ad, core.Target{}, &core.Request{}, toolsSink{}, StreamStart{CallID: "c1"}, streamLimits{})
	if out.Err != nil || out.Response == nil {
		t.Fatalf("result = %+v", out)
	}
	want := []core.ToolCall{
		{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)},
		{ID: "call_2", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"B-2"}`)},
		{ID: "call_3", Name: "list_orders", Arguments: json.RawMessage(`{}`)},
		{ID: "call_4", Name: "f", Arguments: json.RawMessage(`"{not json"`)},
	}
	got := out.Response
	if !reflect.DeepEqual(got.ToolCalls, want) || got.FinishReason != "tool_calls" ||
		len(got.Content) != 1 || got.Content[0].Text != "Checking." || got.ID != "r1" {
		t.Fatalf("answer = %+v", got)
	}
	// The answer marshals, as capture needs.
	if _, err := json.Marshal(got); err != nil {
		t.Fatal(err)
	}
}
