// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// ExcerptMax is the longest excerpt, in runes.
const ExcerptMax = 200

// FirstLine answers the first line of s that is not blank, trimmed of spaces, cut to max runes with "..." added
// when it was longer; "" when s has none. max <= 0 means ExcerptMax.
func FirstLine(s string, max int) string {
	if max <= 0 {
		max = ExcerptMax
	}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > max {
			return string(r[:max]) + "..."
		}
		return line
	}
	return ""
}

// partsText joins the text parts, one line each.
func partsText(parts []ContentPart) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Type == PartText {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// RequestLine answers FirstLine of the request's last user message's text parts, joined; "" when it has none.
func RequestLine(r Request) string {
	for _, m := range slices.Backward(r.Messages) {
		if m.Role == RoleUser {
			return FirstLine(partsText(m.Content), 0)
		}
	}
	return ""
}

// ResponseLine answers FirstLine of the answer's text parts, joined; with no text, "calls <name>" for its first
// tool call; "" for nil or an empty answer.
func ResponseLine(r *Response) string {
	if r == nil {
		return ""
	}
	if line := FirstLine(partsText(r.Content), 0); line != "" {
		return line
	}
	if len(r.ToolCalls) > 0 {
		return FirstLine("calls "+r.ToolCalls[0].Name, 0)
	}
	return ""
}

// ExpectedLine answers an expected value as one line: a JSON string's first line; an object's "key: value" pairs
// in key order joined by ", " (a string value unquoted, any other compact); an array of people's labels (a labels
// dataset's) as each person's choices and who gave them, "correct: no (reviewer-a)", joined by "; "; any other
// array's items joined by ", "; any other value as written; "" for none or null. The line is cut as FirstLine cuts.
func ExpectedLine(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	item := func(v json.RawMessage) string {
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
		var b bytes.Buffer
		if json.Compact(&b, v) != nil {
			return string(v)
		}
		return b.String()
	}
	switch raw[0] {
	case '{':
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) == nil {
			keys := slices.Sorted(maps.Keys(obj))
			pairs := make([]string, len(keys))
			for i, k := range keys {
				pairs[i] = k + ": " + item(obj[k])
			}
			return FirstLine(strings.Join(pairs, ", "), 0)
		}
	case '[':
		if line, ok := labelsLine(raw); ok {
			return FirstLine(line, 0)
		}
		var arr []json.RawMessage
		if json.Unmarshal(raw, &arr) == nil {
			items := make([]string, len(arr))
			for i, v := range arr {
				items[i] = item(v)
			}
			return FirstLine(strings.Join(items, ", "), 0)
		}
	}
	return FirstLine(item(raw), 0)
}

// labelsLine words a labels dataset's expected value, a JSON array of people's labels (CaseLabel): each person's
// choices by criterion name, "correct: no", then "codes: a and b" when they gave codes, then who labelled it in
// parentheses; people joined by "; ". ok is false when an item is not a label (no labeler or no choice), so any
// other array is written as ExpectedLine writes arrays.
func labelsLine(raw json.RawMessage) (string, bool) {
	var labels []CaseLabel
	if json.Unmarshal(raw, &labels) != nil || len(labels) == 0 {
		return "", false
	}
	people := make([]string, len(labels))
	for i, l := range labels {
		if l.Labeler == "" || len(l.Choices) == 0 {
			return "", false
		}
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(l.Choices)) {
			parts = append(parts, k+": "+l.Choices[k])
		}
		if len(l.Codes) > 0 {
			parts = append(parts, "codes: "+strings.Join(l.Codes, " and "))
		}
		people[i] = strings.Join(parts, ", ") + " (" + l.Labeler + ")"
	}
	return strings.Join(people, "; "), true
}
