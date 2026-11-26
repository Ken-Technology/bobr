// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Reading a judge's answer. The JSON schema with an enum per criterion follows autoevals'
// select_choice (MIT); the rule that the last GRADE line per criterion wins follows Inspect AI's
// scorer/_model.py (MIT). See the top of template.go.

// Verdict is a judge's answer to one rubric for one output.
type Verdict struct {
	Choices map[string]string // criterion name to the choice key, as the rubric writes it
	Reasons map[string]string // criterion name to its reason
	Codes   []string          // the rubric's code keys the judge gave
	Missing []string          // criteria with no answer in the menu, in rubric order: each is a grader error
}

// Schema is the JSON schema of a JSON-mode answer: an object with one property per criterion
// ({"reason": string, "choice": enum of its keys}, reason only with reasoning) and codes (an array of
// the rubric's code keys) when the rubric has codes. Every property is required and no other is allowed.
func Schema(r core.RubricSpec, reasoning bool) json.RawMessage {
	props := map[string]any{}
	required := []string{}
	for _, c := range r.Criteria {
		keys := make([]string, len(c.Choices))
		for i, ch := range c.Choices {
			keys[i] = ch.Key
		}
		inner := map[string]any{"choice": map[string]any{"type": "string", "enum": keys}}
		innerRequired := []string{"choice"}
		if reasoning {
			inner["reason"] = map[string]any{"type": "string"}
			innerRequired = []string{"reason", "choice"}
		}
		props[c.Name] = map[string]any{
			"type": "object", "properties": inner, "required": innerRequired, "additionalProperties": false,
		}
		required = append(required, c.Name)
	}
	if len(r.Codes) > 0 {
		keys := make([]string, len(r.Codes))
		for i, c := range r.Codes {
			keys[i] = c.Key
		}
		props["codes"] = map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": keys}}
		required = append(required, "codes")
	}
	schema := map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	data, err := json.Marshal(schema)
	if err != nil {
		// Maps of strings, slices and bools always marshal.
		panic("judge: the schema does not marshal: " + err.Error())
	}
	return data
}

// ParseJSON reads a JSON-mode answer; ok is false when text is not one JSON object. The text is
// trimmed, and an answer fenced in three backticks is read inside its fence.
func ParseJSON(r core.RubricSpec, text string) (v Verdict, ok bool) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") && len(text) >= 6 {
		inner := text[3 : len(text)-3]
		// The opening fence may name a language, such as ```json.
		if nl := strings.IndexByte(inner, '\n'); nl >= 0 && !strings.ContainsAny(inner[:nl], "{[\"") {
			inner = inner[nl+1:]
		}
		text = strings.TrimSpace(inner)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &obj); err != nil || obj == nil {
		return Verdict{}, false
	}
	v = Verdict{Choices: map[string]string{}, Reasons: map[string]string{}}
	for _, c := range r.Criteria {
		var ans struct {
			Reason json.RawMessage `json:"reason"`
			Choice json.RawMessage `json:"choice"`
		}
		raw, found := obj[c.Name]
		if found {
			_ = json.Unmarshal(raw, &ans) // a property that is not an object answers nothing
		}
		var reason, choice string
		_ = json.Unmarshal(ans.Reason, &reason)
		_ = json.Unmarshal(ans.Choice, &choice)
		if reason != "" {
			v.Reasons[c.Name] = reason
		}
		if key, ok := matchChoice(c, choice); ok {
			v.Choices[c.Name] = key
		} else {
			v.Missing = append(v.Missing, c.Name)
		}
	}
	if raw, found := obj["codes"]; found {
		var given []string
		if err := json.Unmarshal(raw, &given); err == nil {
			v.Codes = codeKeys(r, given)
		}
	}
	return v, true
}

// ParseText reads GRADE, REASON and CODES lines; the last match per criterion wins. A GRADE line
// whose choice is outside the menu does not undo an earlier valid one.
func ParseText(r core.RubricSpec, text string) Verdict {
	v := Verdict{Choices: map[string]string{}, Reasons: map[string]string{}}
	var codes []string
	codesSeen := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := cutPrefixFold(line, "CODES:"); ok {
			codes, codesSeen = splitCodes(rest), true
			continue
		}
		if rest, ok := cutPrefixFold(line, "GRADE "); ok {
			if c, value, ok := criterionValue(r, rest); ok {
				if key, ok := matchChoice(c, value); ok {
					v.Choices[c.Name] = key
				}
			}
			continue
		}
		if rest, ok := cutPrefixFold(line, "REASON "); ok {
			if c, value, ok := criterionValue(r, rest); ok {
				v.Reasons[c.Name] = value
			}
		}
	}
	for _, c := range r.Criteria {
		if _, ok := v.Choices[c.Name]; !ok {
			v.Missing = append(v.Missing, c.Name)
		}
	}
	if codesSeen {
		v.Codes = codeKeys(r, codes)
	}
	return v
}

// cutPrefixFold answers s after prefix, matched without regard to case.
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// criterionValue reads "<criterion>: <value>": the criterion matched without regard to case, the value trimmed.
func criterionValue(r core.RubricSpec, s string) (core.Criterion, string, bool) {
	name, value, ok := strings.Cut(s, ":")
	if !ok {
		return core.Criterion{}, "", false
	}
	name = strings.TrimSpace(name)
	for _, c := range r.Criteria {
		if strings.EqualFold(c.Name, name) {
			return c, strings.TrimSpace(value), true
		}
	}
	return core.Criterion{}, "", false
}

// matchChoice answers the key of c that answer names: exactly, else without regard to case after
// trimming. The key is as the rubric writes it.
func matchChoice(c core.Criterion, answer string) (string, bool) {
	for _, ch := range c.Choices {
		if ch.Key == answer {
			return ch.Key, true
		}
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return "", false
	}
	for _, ch := range c.Choices {
		if strings.EqualFold(strings.TrimSpace(ch.Key), answer) {
			return ch.Key, true
		}
	}
	return "", false
}

// splitCodes reads the keys of a CODES line: separated by commas, "none" meaning no codes.
func splitCodes(s string) []string {
	var out []string
	for _, k := range strings.Split(s, ",") {
		k = strings.TrimSpace(k)
		if k == "" || strings.EqualFold(k, "none") {
			continue
		}
		out = append(out, k)
	}
	return out
}

// codeKeys answers the given keys that are the rubric's code keys (matched as choices are), in
// rubric order, once each.
func codeKeys(r core.RubricSpec, given []string) []string {
	var out []string
	for _, c := range r.Codes {
		if slices.ContainsFunc(given, func(g string) bool {
			return g == c.Key || strings.EqualFold(strings.TrimSpace(g), c.Key)
		}) {
			out = append(out, c.Key)
		}
	}
	return out
}
