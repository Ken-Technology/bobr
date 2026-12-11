// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// jsonbLine answers why an import line's JSON cannot be stored in a jsonb column, or "". A raw object (a payload,
// meta or config) reaches jsonb as sent, and Postgres refuses \u0000, invalid UTF-8, a lone UTF-16 surrogate and a
// number its numeric does not hold, so the line is refused before anything of the import is stored: an import writes
// in chunks, and one Postgres refused would leave the chunks before it written and answer 500.
func jsonbLine(line []byte) string {
	if !utf8.Valid(line) {
		return "not valid UTF-8"
	}
	if msg := jsonbEscape(line); msg != "" {
		return msg
	}
	if !jsonbLineNumbers(line) {
		return "a number cannot be stored: each must be a finite float64 written in at most 64 bytes, with an exponent " +
			"from -9999 to 9999"
	}
	return ""
}

// jsonbLineNumbers reports whether every number in line is one jsonb stores, as jsonbNumber decides. A line that is
// not JSON is read up to where it breaks; its decoding reports the rest.
func jsonbLineNumbers(line []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	for {
		t, err := dec.Token()
		if err != nil {
			return true
		}
		if n, ok := t.(json.Number); ok && !jsonbNumber(string(n)) {
			return false
		}
	}
}

// jsonbNumber reports whether n, a JSON number as written, is one Postgres's jsonb stores: a finite float64 written in
// at most 64 bytes, with an exponent from -9999 to 9999. jsonb refuses 1e999999, which strconv.ParseFloat refuses too,
// and also 1e-999999 and a fraction of 20,000 digits, which strconv.ParseFloat reads as 0 or rounds.
func jsonbNumber(n string) bool {
	if _, err := strconv.ParseFloat(n, 64); err != nil || len(n) > 64 {
		return false
	}
	if i := strings.IndexAny(n, "eE"); i >= 0 {
		if e, err := strconv.Atoi(n[i+1:]); err != nil || e < -9999 || e > 9999 {
			return false
		}
	}
	return true
}

const (
	escapeNUL       = `\u0000 cannot be stored`
	escapeSurrogate = "a lone UTF-16 surrogate cannot be stored"
)

// jsonbEscape answers why a \u escape in line cannot be stored, or "": \u0000, or a UTF-16 surrogate that is not half
// of a pair, a high one (D800 to DBFF) escaped right before a low one (DC00 to DFFF). JSON has a backslash only inside
// strings, so reading the escapes in turn is enough; an escaped backslash never starts one, so the text \\u0000 is a
// backslash and "u0000", which Postgres stores.
func jsonbEscape(line []byte) string {
	for i := 0; i < len(line); i++ {
		if line[i] != '\\' {
			continue
		}
		u, ok := unicodeEscape(line[i:])
		switch {
		case !ok:
			i++ // the escaped byte
			continue
		case u == 0:
			return escapeNUL
		case u >= 0xDC00 && u <= 0xDFFF:
			return escapeSurrogate // a low half with no high half before it
		case u >= 0xD800 && u <= 0xDBFF:
			low, ok := unicodeEscape(line[i+6:])
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return escapeSurrogate
			}
			i += 6 // the low half
		}
		i += 5
	}
	return ""
}

// unicodeEscape answers the code unit of the \uXXXX escape b starts with, and whether it starts with one.
func unicodeEscape(b []byte) (uint64, bool) {
	if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
		return 0, false
	}
	u, err := strconv.ParseUint(string(b[2:6]), 16, 16)
	return u, err == nil
}
