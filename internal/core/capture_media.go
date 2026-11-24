// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
// bytes an adapter fetched through Bytes); else a base64 data: URI in m.URL, decoded in memory; else only the
// host of m.URL, never its path, query or user.
func DescribeMedia(role string, m MediaInput) CapturedMedia {
	c := CapturedMedia{Role: role, MIME: m.MIME}
	if len(m.Data) > 0 {
		c.Size, c.SHA256 = describeBytes(m.Data)
		return c
	}
	if len(m.URL) >= 5 && strings.EqualFold(m.URL[:5], "data:") {
		meta, payload, _ := strings.Cut(m.URL[5:], ",")
		if typ, _, _ := strings.Cut(meta, ";"); typ != "" {
			c.MIME = typ
		}
		if strings.HasSuffix(strings.ToLower(meta), ";base64") {
			if b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "=")); err == nil && len(b) > 0 {
				c.Size, c.SHA256 = describeBytes(b)
			}
		}
		return c
	}
	if u, err := url.Parse(m.URL); err == nil {
		c.Host = u.Hostname()
	}
	return c
}

// describeBytes is the size and the lowercase hex SHA-256 of b.
func describeBytes(b []byte) (int64, string) {
	sum := sha256.Sum256(b)
	return int64(len(b)), hex.EncodeToString(sum[:])
}
