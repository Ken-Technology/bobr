// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/url"
	"strings"
)

// CapturedMedia describes one piece of media (audio, an image, a PDF) in a capture, in place of its bytes,
// which are never stored. Nothing is fetched or re-read to build it.
type CapturedMedia struct {
	Role   string `json:"role"`             // "input" (in the request) or "output" (in the answer)
	MIME   string `json:"mime,omitempty"`   // the media type, such as "audio/wav"; "" when unknown
	Size   int64  `json:"size,omitempty"`   // the byte count, when bobr held the bytes
	SHA256 string `json:"sha256,omitempty"` // the SHA-256 of the bytes in lowercase hex, when bobr held them
	Host   string `json:"host,omitempty"`   // the URL's host only, when the media came by URL and bobr never held the bytes
}

// DescribeMedia describes m from what bobr already holds: m.Data when it is set (bytes the caller sent, or
// bytes an adapter fetched through Bytes); else a base64 data: URI in m.URL, hashed as it is decoded, with the
// URI's own media type when it looks like one; else only the host of m.URL, never its path, query or user.
func DescribeMedia(role string, m MediaInput) CapturedMedia {
	c := CapturedMedia{Role: role, MIME: m.MIME}
	if len(m.Data) > 0 {
		c.Size, c.SHA256 = describeBytes(m.Data)
		return c
	}
	if len(m.URL) >= 5 && strings.EqualFold(m.URL[:5], "data:") {
		meta, payload, ok := strings.Cut(m.URL[5:], ",")
		if !ok {
			return c // no comma: not a data: URI, so nothing in it is kept
		}
		if typ, _, _ := strings.Cut(meta, ";"); mediaTypeOK(typ) {
			c.MIME = typ
		}
		if len(meta) >= 7 && strings.EqualFold(meta[len(meta)-7:], ";base64") {
			// Hashed as it is decoded, so the bytes are never held a second time. The decoder skips line breaks;
			// the padding is trimmed with any line breaks after it, as a MIME-style encoder ends its output.
			h := sha256.New()
			n, err := io.Copy(h, base64.NewDecoder(base64.RawStdEncoding, strings.NewReader(strings.TrimRight(payload, "=\r\n"))))
			if err == nil && n > 0 {
				c.Size, c.SHA256 = n, hex.EncodeToString(h.Sum(nil))
			}
		}
		return c
	}
	if u, err := url.Parse(m.URL); err == nil {
		c.Host = u.Hostname()
	}
	return c
}

// mediaTypeOK reports whether s looks like a media type: type/subtype, at most 127 bytes, each part made of the
// characters RFC 6838 allows in a name. A data: URI's own type is kept only when it does, so a degenerate URI
// cannot put caller bytes into a capture.
func mediaTypeOK(s string) bool {
	if len(s) > 127 {
		return false
	}
	typ, sub, ok := strings.Cut(s, "/")
	return ok && typ != "" && sub != "" && strings.Trim(typ, mediaNameChars) == "" && strings.Trim(sub, mediaNameChars) == ""
}

// mediaNameChars are the characters of an RFC 6838 restricted name.
const mediaNameChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!#$&-^_.+"

// describeBytes is the size and the lowercase hex SHA-256 of b.
func describeBytes(b []byte) (int64, string) {
	sum := sha256.Sum256(b)
	return int64(len(b)), hex.EncodeToString(sum[:])
}
