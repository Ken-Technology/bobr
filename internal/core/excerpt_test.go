// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestFirstLine(t *testing.T) {
	long := strings.Repeat("a", 250)
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"  \n\n  hello there  \nsecond", "hello there"},
		{"one line", "one line"},
		{long, strings.Repeat("a", 200) + "..."},
		{"é" + strings.Repeat("b", 199), "é" + strings.Repeat("b", 199)}, // 200 runes: not cut
	} {
		if got := core.FirstLine(c.in, 0); got != c.want {
			t.Errorf("FirstLine(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := core.FirstLine("abcdef", 3); got != "abc..." {
		t.Errorf("FirstLine max 3 = %q, want abc...", got)
	}
}

func TestRequestLine(t *testing.T) {
	text := func(s string) []core.ContentPart { return []core.ContentPart{{Type: core.PartText, Text: s}} }
	r := core.Request{Messages: []core.Message{
		{Role: core.RoleUser, Content: text("first question")},
		{Role: "assistant", Content: text("an answer")},
		{Role: core.RoleUser, Content: text("\nWhere is my refund?\nOrder 12")},
	}}
	if got := core.RequestLine(r); got != "Where is my refund?" {
		t.Errorf("RequestLine = %q, want the last user message's first line", got)
	}
	if got := core.RequestLine(core.Request{}); got != "" {
		t.Errorf("RequestLine of an empty request = %q", got)
	}
}

func TestResponseLine(t *testing.T) {
	if got := core.ResponseLine(nil); got != "" {
		t.Errorf("ResponseLine(nil) = %q", got)
	}
	out := &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GOOD reply\nmore"}}}
	if got := core.ResponseLine(out); got != "GOOD reply" {
		t.Errorf("ResponseLine = %q", got)
	}
	tool := &core.Response{ToolCalls: []core.ToolCall{{ID: "t1", Name: "lookup_order", Arguments: json.RawMessage(`{"id":1}`)}}}
	if got := core.ResponseLine(tool); got != "calls lookup_order" {
		t.Errorf("ResponseLine of a tool call = %q", got)
	}
}

func TestExpectedLine(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{``, ""},
		{`null`, ""},
		{`"refund\nsecond line"`, "refund"},
		{`{"intent":"refund","urgent":true,"tags":["a"]}`, `intent: refund, tags: ["a"], urgent: true`},
		{`["a","b",3]`, "a, b, 3"},
		{`42`, "42"},
		{`[{"labeler":"reviewer-a","choices":{"correct":"no"},"at":"2026-11-03T15:00:00Z"}]`, "correct: no (reviewer-a)"},
		{`[{"labeler":"reviewer-a","choices":{"tone":"warm","correct":"yes"},"codes":["too_formal"],"at":"2026-11-03T15:00:00Z"},` +
			`{"labeler":"reviewer-b","choices":{"correct":"no","tone":"cold"},"at":"2026-11-04T09:00:00Z"}]`,
			"correct: yes, tone: warm, codes: too_formal (reviewer-a); correct: no, tone: cold (reviewer-b)"},
		{`[{"labeler":"reviewer-a","choices":{"correct":"no"},"codes":["a","b"],"at":"2026-11-03T15:00:00Z"}]`, "correct: no, codes: a and b (reviewer-a)"},
		{`[{"a":1}]`, `{"a":1}`},
		{`[{"labeler":"reviewer-a","choices":{"correct":"no"}},{"a":1}]`, `{"labeler":"reviewer-a","choices":{"correct":"no"}}, {"a":1}`},
		{`[{"labeler":"","choices":{"correct":"no"}}]`, `{"labeler":"","choices":{"correct":"no"}}`},
		{`[]`, ""},
	} {
		if got := core.ExpectedLine(json.RawMessage(c.in)); got != c.want {
			t.Errorf("ExpectedLine(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestExcerptEdges: carriage returns and blank parts are skipped, a thinking or image part never shows, a last user
// message with no text answers "" rather than an older message, blank text falls to the tool call, and an expected
// value is cut at ExcerptMax runes as FirstLine cuts, with three dots.
func TestExcerptEdges(t *testing.T) {
	if got := core.FirstLine("\r\n  first\r\nsecond", 0); got != "first" {
		t.Errorf("FirstLine with CRLF = %q", got)
	}
	parts := []core.ContentPart{{Type: core.PartImage, ImageURL: "data:image/png;base64,AA"}, {Type: core.PartText, Text: " "},
		{Type: core.PartText, Text: "Where is my refund?"}, {Type: core.PartText, Text: "Order 12"}}
	if got := core.RequestLine(core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: parts}}}); got != "Where is my refund?" {
		t.Errorf("RequestLine over an image and a blank part = %q", got)
	}
	imageOnly := core.Request{Messages: []core.Message{
		{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "older question"}}},
		{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "https://example.com/a.png"}}},
		{Role: core.RoleTool, Content: []core.ContentPart{{Type: core.PartText, Text: "tool output"}}},
	}}
	if got := core.RequestLine(imageOnly); got != "" {
		t.Errorf("RequestLine whose last user message has no text = %q, want \"\"", got)
	}

	thinking := &core.Response{Content: []core.ContentPart{{Type: core.PartThinking, Text: "let me think"}, {Type: core.PartText, Text: "\nGOOD reply"}}}
	if got := core.ResponseLine(thinking); got != "GOOD reply" {
		t.Errorf("ResponseLine after a thinking part = %q", got)
	}
	blank := &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: " \n "}},
		ToolCalls: []core.ToolCall{{ID: "t1", Name: "lookup_order"}, {ID: "t2", Name: "refund"}}}
	if got := core.ResponseLine(blank); got != "calls lookup_order" {
		t.Errorf("ResponseLine of blank text and two tool calls = %q", got)
	}
	if got := core.ResponseLine(&core.Response{}); got != "" {
		t.Errorf("ResponseLine of an empty answer = %q", got)
	}

	long := `[` + strings.TrimSuffix(strings.Repeat(`"abc",`, 100), ",") + `]`
	got := core.ExpectedLine(json.RawMessage(long))
	if r := []rune(got); len(r) != core.ExcerptMax+3 || !strings.HasSuffix(got, "...") || strings.Contains(got, "…") {
		t.Errorf("ExpectedLine of a long array = %q (%d runes), want %d runes and three dots", got, len(r), core.ExcerptMax+3)
	}
	for _, c := range []struct{ in, want string }{
		{"  \"x\"  ", "x"},
		{`true`, "true"},
		{`{}`, ""},
		{`[]`, ""},
		{`{"a": {"b": 1,  "c": [1, 2]}}`, `a: {"b":1,"c":[1,2]}`},
		{`{"note":"<b>&</b>"}`, `note: <b>&</b>`},
		{`{oops`, "{oops"},
	} {
		if got := core.ExpectedLine(json.RawMessage(c.in)); got != c.want {
			t.Errorf("ExpectedLine(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}
