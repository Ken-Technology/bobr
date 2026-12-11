// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

func TestJSONBEscape(t *testing.T) {
	for line, want := range map[string]string{
		`{"a":"plain"}`:                    "",
		`{"a":"\u00e9\n\"\\"}`:             "",
		`{"a":"\ud83d\ude00"}`:             "", // a pair
		`{"a":"\ud83d\ude00\ud83d\udc4d"}`: "",
		`{"a":"\\ud83d"}`:                  "", // an escaped backslash, then text
		`{"a":"\\\\ud83d"}`:                "",
		`{"a":"\ud83d"}`:                   escapeSurrogate, // a high half at the end of a string
		`{"a":"\ud83d\u0041"}`:             escapeSurrogate, // a high half, then no low half
		`{"a":"\ud83d\\ude00"}`:            escapeSurrogate, // a high half, then text
		`{"a":"\ud83dx\ude00"}`:            escapeSurrogate,
		`{"a":"\ude00"}`:                   escapeSurrogate, // a low half first
		`{"a":"\ude00\ud83d"}`:             escapeSurrogate,
		`{"a":"\ud83d\ud83d\ude00"}`:       escapeSurrogate, // two high halves
		`{"\udbff":1}`:                     escapeSurrogate, // in a key
		`{"a":"\\\ud83d"}`:                 escapeSurrogate, // an escaped backslash, then a high half
		`\ud83d`:                           escapeSurrogate, // the line's end
		`\ud8`:                             "",
		`{"a":"\u0000"}`:                   escapeNUL,
		`{"\u0000":1}`:                     escapeNUL, // in a key
		`{"a":"x\u0000y"}`:                 escapeNUL,
		`{"a":"\\\u0000"}`:                 escapeNUL, // an escaped backslash, then a NUL
		`{"a":"strip \\u0000 from input"}`: "",        // an escaped backslash, then text
		`{"a":"\\\\u0000"}`:                "",
		`{"a":"\u0001\u00000"}`:            escapeNUL,
		`{"a":"\u00001"}`:                  escapeNUL, // a NUL, then the text 1
		`{"a":"\u10000"}`:                  "",        // U+1000, then the text 0
	} {
		if got := jsonbEscape([]byte(line)); got != want {
			t.Errorf("jsonbEscape(%s) = %q, want %q", line, got, want)
		}
	}
}
