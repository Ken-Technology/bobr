// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package redact masks keys and credentials in text bobr keeps or logs.
package redact

import (
	"regexp"
	"strings"
)

// Mask replaces what Text removes.
const Mask = "[redacted]"

// minSecret is the shortest secret Text replaces: a shorter one would mask common words.
const minSecret = 8

// A captured text is JSON, where a newline is the two characters \n and <, > and & are \u
// escapes, so a key pasted on its own line follows a letter. edge is what may come before a
// key or a name: the start, a character that is not a letter, digit or _, or a JSON escape.
// Each pattern keeps it as group 1 and puts it back.
const edge = `(^|[^0-9A-Za-z_]|\\[nrtbf]|\\u[0-9a-fA-F]{4})`

// space is one space character, plain or JSON-escaped.
const space = `(?:\s|\\[nrt])`

var (
	// A bobr API key: the prefix and 40 base62 characters.
	bobrKey = regexp.MustCompile(`bobr_[0-9A-Za-z]{40}`)
	// A vendor key in the sk- form; "sk-learn" and other short words stay.
	vendorKey = regexp.MustCompile(edge + `sk-[0-9A-Za-z_-]{16,}`)
	// The token after Bearer.
	bearer = regexp.MustCompile(`(?i)` + edge + `bearer` + space + `+[0-9A-Za-z._~+/=-]+`)
	// A credential header or field: its name, the separator (quotes may be JSON-escaped, as in a
	// captured body), an optional scheme, then the value up to a space, quote, comma, brace, & or
	// backslash. The scheme stays, so "Authorization: Basic <x>" masks <x> and not the word Basic.
	named = regexp.MustCompile(`(?i)` + edge + `(authorization|x-api-key|api[-_]key)((?:\\?")?` + space + `*[:=]` + space +
		`*(?:\\?")?)((?:bearer|basic|token|digest)` + space + `+)?[^\s",}&\\]+`)
)

// Text returns s with Mask in place of every secret given (8 bytes or longer), every bobr API key,
// every sk- vendor key, the token after "Bearer", and the value after an Authorization, x-api-key,
// api-key or api_key name followed by ":" or "=" (any case).
func Text(s string, secrets ...string) string {
	for _, secret := range secrets {
		if len(secret) >= minSecret {
			s = strings.ReplaceAll(s, secret, Mask)
		}
	}
	s = bobrKey.ReplaceAllLiteralString(s, Mask)
	s = vendorKey.ReplaceAllString(s, "${1}"+Mask)
	s = bearer.ReplaceAllString(s, "${1}Bearer "+Mask)
	s = named.ReplaceAllString(s, "${1}${2}${3}${4}"+Mask)
	return s
}
