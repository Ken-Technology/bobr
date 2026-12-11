// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"strconv"
	"unicode/utf8"
)

// jsonbLine answers why an import line's JSON cannot be stored in a jsonb column, or "". A raw object (a payload,
// meta or config) reaches jsonb as sent, and Postgres refuses \u0000, invalid UTF-8 and a lone UTF-16 surrogate, so
// the line is refused before anything of the import is stored.
func jsonbLine(line []byte) string {
	switch {
	case bytes.Contains(line, []byte(`\u0000`)):
		return `\u0000 cannot be stored`
	case !utf8.Valid(line):
		return "not valid UTF-8"
	case loneSurrogate(line):
		return "a lone UTF-16 surrogate cannot be stored"
	}
	return ""
}

// loneSurrogate reports whether line holds a \u escape of a UTF-16 surrogate that is not half of a pair: a high one
// (D800 to DBFF) escaped right before a low one (DC00 to DFFF). JSON has a backslash only inside strings, so reading
// the escapes in turn is enough; an escaped backslash never starts one.
func loneSurrogate(line []byte) bool {
	for i := 0; i < len(line); i++ {
		if line[i] != '\\' {
			continue
		}
		u, ok := unicodeEscape(line[i:])
		switch {
		case !ok:
			i++ // the escaped byte
			continue
		case u >= 0xDC00 && u <= 0xDFFF:
			return true // a low half with no high half before it
		case u >= 0xD800 && u <= 0xDBFF:
			low, ok := unicodeEscape(line[i+6:])
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return true
			}
			i += 6 // the low half
		}
		i += 5
	}
	return false
}

// unicodeEscape answers the code unit of the \uXXXX escape b starts with, and whether it starts with one.
func unicodeEscape(b []byte) (uint64, bool) {
	if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
		return 0, false
	}
	u, err := strconv.ParseUint(string(b[2:6]), 16, 16)
	return u, err == nil
}
