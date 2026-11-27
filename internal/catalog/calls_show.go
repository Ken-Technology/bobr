// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode"
)

func init() {
	register(Command{
		Path:    []string{"calls", "show"},
		Summary: "Show one call: every vendor attempt it made, field by field",
		Args: []Arg{{Name: "id", Kind: ArgString, Positional: true, Required: true,
			Help: "the call id, as the X-Bobr-Call-Id answer header gives it"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/calls/" + url.PathEscape(v.String("id"))}, nil
		},
		Print: printCall,
	})
}

// printCall prints each attempt of a call: its fields one per line, "name: value", in the order of the
// row's JSON, skipping empty ones (null, "", [] and {}). A blank line parts two attempts.
func printCall(w io.Writer, body []byte) error {
	var ans struct {
		Attempts []json.RawMessage `json:"attempts"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	for i, row := range ans.Attempts {
		if i > 0 {
			fmt.Fprintln(w)
		}
		if err := printFields(w, row); err != nil {
			return err
		}
	}
	return nil
}

// printFields prints the fields of one JSON object in their order: a string as itself, anything else as compact JSON.
// A string that holds a control character, such as a line break or an escape in a vendor's error_message, is
// printed as JSON too, so each field stays on its line and no control character reaches the terminal.
func printFields(w io.Writer, obj json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("a call row is not a JSON object: %s", obj)
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		var value bytes.Buffer
		if err := json.Compact(&value, raw); err != nil {
			return err
		}
		text := value.String()
		switch text {
		case "null", `""`, "[]", "{}":
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && !strings.ContainsFunc(s, unicode.IsControl) {
			text = s
		}
		if _, err := fmt.Fprintf(w, "%v: %s\n", t, escapeControls(text)); err != nil {
			return err
		}
	}
	return nil
}

// escapeControls writes each control character of compact JSON text as \uXXXX. JSON escapes the ones below
// 0x20, but may carry DEL and the C1 controls (0x80 to 0x9f) as they are; in compact JSON every control
// character is inside a string, so the text stays valid JSON.
func escapeControls(text string) string {
	if !strings.ContainsFunc(text, unicode.IsControl) {
		return text
	}
	var b strings.Builder
	for _, r := range text {
		if unicode.IsControl(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
