// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

func TestLoneSurrogate(t *testing.T) {
	for line, want := range map[string]bool{
		`{"a":"plain"}`:                    false,
		`{"a":"\u00e9\n\"\\"}`:             false,
		`{"a":"\ud83d\ude00"}`:             false, // a pair
		`{"a":"\ud83d\ude00\ud83d\udc4d"}`: false,
		`{"a":"\\ud83d"}`:                  false, // an escaped backslash, then text
		`{"a":"\\\\ud83d"}`:                false,
		`{"a":"\ud83d"}`:                   true, // a high half at the end of a string
		`{"a":"\ud83d\u0041"}`:             true, // a high half, then no low half
		`{"a":"\ud83d\\ude00"}`:            true, // a high half, then text
		`{"a":"\ud83dx\ude00"}`:            true,
		`{"a":"\ude00"}`:                   true, // a low half first
		`{"a":"\ude00\ud83d"}`:             true,
		`{"a":"\ud83d\ud83d\ude00"}`:       true, // two high halves
		`{"\udbff":1}`:                     true, // in a key
		`{"a":"\\\ud83d"}`:                 true, // an escaped backslash, then a high half
		`\ud83d`:                           true, // the line's end
		`\ud8`:                             false,
	} {
		if got := loneSurrogate([]byte(line)); got != want {
			t.Errorf("loneSurrogate(%s) = %v, want %v", line, got, want)
		}
	}
}
