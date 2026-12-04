// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base

import "strings"

// SplitDataURI splits a base64 data URI, "data:<media type>[;<parameter>...];base64,<data>", without decoding it.
// The scheme and the base64 marker match in any case, as RFC 2397 allows. media is the media type alone,
// lowercased and without parameters; data is the text after the first comma, as written. ok is false when uri
// is not a data URI, is not base64, or names no media type.
func SplitDataURI(uri string) (media, data string, ok bool) {
	const scheme, marker = "data:", ";base64"
	if len(uri) < len(scheme) || !strings.EqualFold(uri[:len(scheme)], scheme) {
		return "", "", false
	}
	meta, data, found := strings.Cut(uri[len(scheme):], ",")
	if !found || len(meta) < len(marker) || !strings.EqualFold(meta[len(meta)-len(marker):], marker) {
		return "", "", false
	}
	media, _, _ = strings.Cut(meta[:len(meta)-len(marker)], ";")
	media = strings.ToLower(strings.TrimSpace(media))
	return media, data, media != ""
}
