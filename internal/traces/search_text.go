// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The words of the full-text search index (observability task 73): one rule splits indexed text and search
// values alike, so a value finds the text it was typed from.

// TextWords splits text into words as the index and the search terms both do: runs of letters and digits
// (unicode.IsLetter, unicode.IsDigit), lowercased, in order. Media tokens (@@@bobrMedia:...@@@ and
// @@@langfuseMedia:...@@@) are skipped. Only the first TextMaxSide bytes of text are read.
func TextWords(text string) []string {
	if len(text) > core.TextMaxSide {
		cut := core.TextMaxSide
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	var words []string
	start := -1
	flush := func(end int) {
		if start >= 0 {
			words = append(words, strings.ToLower(text[start:end]))
			start = -1
		}
	}
	for i := 0; i < len(text); {
		if end := mediaTokenEnd(text, i); end > 0 {
			flush(i)
			i = end
			continue
		}
		r, n := utf8.DecodeRuneInString(text[i:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
		} else {
			flush(i)
		}
		i += n
	}
	flush(len(text))
	return words
}

// mediaTokenEnd answers the end of the media token that starts at i, or 0 when none does.
func mediaTokenEnd(s string, i int) int {
	if !strings.HasPrefix(s[i:], "@@@bobrMedia:") && !strings.HasPrefix(s[i:], "@@@langfuseMedia:") {
		return 0
	}
	end := strings.Index(s[i+3:], "@@@")
	if end < 0 {
		return 0
	}
	return i + 3 + end + 3
}

// SpanSideText answers the text of one side of a span's capture, depth first, one value a line: every string and
// number in the JSON object (a text attribute that parsed as JSON is stored as JSON), and the keys of the objects
// nested in it. The side's own keys are attribute names and are never included, nor the keys of the exceptions
// bobr adds; booleans and nulls are not text. Not JSON: "".
func SpanSideText(side []byte) string {
	if !json.Valid(side) {
		return ""
	}
	var b strings.Builder
	line := func(s string) {
		b.WriteString(s)
		b.WriteByte('\n')
	}
	dec := json.NewDecoder(bytes.NewReader(side))
	dec.UseNumber()
	// walk reads one value at depth (the side itself is 0); keys says whether a nested object's keys are text.
	var walk func(depth int, keys bool) error
	walk = func(depth int, keys bool) error {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch x := t.(type) {
		case string:
			line(x)
		case json.Number:
			line(x.String())
		case json.Delim:
			for dec.More() {
				inner := keys
				if x == '{' {
					k, err := dec.Token()
					if err != nil {
						return err
					}
					key, _ := k.(string)
					switch {
					case depth == 0:
						inner = key != "exceptions" // [{type, message, ...}]: bobr's names, not text
					case keys:
						line(key)
					}
				}
				if err := walk(depth+1, inner); err != nil {
					return err
				}
			}
			_, err = dec.Token() // the closing delimiter
		}
		return err
	}
	if walk(0, true) != nil {
		return ""
	}
	return b.String()
}

// CallSidesText answers a model call's two sides: the request's system and message text parts, tool_result
// parts' text and tool call arguments; the response's text parts and tool calls (name and arguments). Not a
// request or response: "".
func CallSidesText(request, response []byte) (input, output string) {
	var req core.Request
	if json.Unmarshal(request, &req) == nil {
		var b strings.Builder
		parts(&b, req.System)
		for _, m := range req.Messages {
			parts(&b, m.Content)
			calls(&b, m.ToolCalls, false)
		}
		input = b.String()
	}
	var resp core.Response
	if json.Unmarshal(response, &resp) == nil {
		var b strings.Builder
		parts(&b, resp.Content)
		calls(&b, resp.ToolCalls, true)
		output = b.String()
	}
	return input, output
}

// parts writes the text of the text and tool_result parts, one a line.
func parts(b *strings.Builder, ps []core.ContentPart) {
	for _, p := range ps {
		if p.Type == core.PartText || p.Type == core.PartToolResult {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
	}
}

// calls writes each tool call's arguments (a JSON string's text, else the JSON as written), after its name
// when withName.
func calls(b *strings.Builder, cs []core.ToolCall, withName bool) {
	for _, c := range cs {
		if withName {
			b.WriteString(c.Name)
			b.WriteByte('\n')
		}
		var s string
		if json.Unmarshal(c.Arguments, &s) == nil {
			b.WriteString(s)
		} else {
			b.Write(c.Arguments)
		}
		b.WriteByte('\n')
	}
}
