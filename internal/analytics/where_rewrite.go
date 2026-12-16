// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RewriteWhere rewrites, in a filter written in the filter grammar (core.Filter), every exact value from of key (an
// alias of key in core.FilterAliases counts) to to. It is how a rename reaches the filters that name the old name.
// For key prompt, whose values are name@version, from@<version> and the prefix from@* are rewritten too: a prompt
// name holds no "@", so they name that prompt only. Every other prefix value is left alone, since it may match other
// names. Terms that do not change keep their text; when one changes, the terms are joined with single spaces.
//
// It reads the grammar, not a grain's keys, so a filter over the spans grain is rewritten the same way. It answers
// whether anything changed, and an error, with where unchanged, when where does not split into key:value terms.
func RewriteWhere(where, key, from, to string) (string, bool, error) {
	if strings.ContainsRune(where, 0) || !utf8.ValidString(where) {
		return where, false, invalid("a filter holds a NUL byte or text that is not UTF-8")
	}
	terms, err := splitTerms(where)
	if err != nil {
		return where, false, err
	}
	changed := false
	for i, t := range terms {
		neg, body := "", t
		if strings.HasPrefix(body, "-") {
			neg, body = "-", body[1:]
		}
		k, value, ok := strings.Cut(body, ":")
		if !ok || strings.Contains(k, `"`) {
			return where, false, invalid("%s is not key:value", t)
		}
		name := k
		if alias, ok := core.FilterAliases[k]; ok {
			name = alias
		}
		if name != key || value == "" || strings.ContainsAny(value[:1], "<>") {
			continue // a comparison holds a number, never a name
		}
		items := splitItems(value)
		hit := false
		for j, it := range items {
			if text, ok := rewriteItem(it, key, from, to); ok {
				items[j].text, hit = text, true
			}
		}
		if !hit {
			continue
		}
		parts := make([]string, len(items))
		for j, it := range items {
			parts[j] = writeItem(it)
		}
		terms[i] = neg + k + ":" + strings.Join(parts, ",")
		changed = true
	}
	if !changed {
		return where, false, nil
	}
	return strings.Join(terms, " "), true, nil
}

// rewriteItem is the text of it with from rewritten to to, and whether it names from: an exact value equal to from,
// or for key prompt, from@<version> exactly or as a prefix (from@ and from@<digits>).
func rewriteItem(it item, key, from, to string) (string, bool) {
	if it.empty {
		return "", false
	}
	if !it.prefix && it.text == from {
		return to, true
	}
	if key != "prompt" {
		return "", false
	}
	version, ok := strings.CutPrefix(it.text, from+"@")
	if !ok || version == "" && !it.prefix || strings.Trim(version, "0123456789") != "" {
		return "", false
	}
	return to + "@" + version, true
}

// writeItem writes one comma item back so splitItems reads the same item: bare when nothing in it needs quotes,
// else in double quotes with \ and " escaped; a prefix gets its * after the quotes. An item written as nothing
// stays nothing.
func writeItem(it item) string {
	if it.empty {
		return ""
	}
	text := it.text
	if text == "" || strings.ContainsAny(text, " \t,\"\\") || strings.HasSuffix(text, "*") || strings.HasPrefix(text, "<") ||
		strings.HasPrefix(text, ">") {
		text = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
	}
	if it.prefix {
		text += "*"
	}
	return text
}
