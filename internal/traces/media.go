// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"strings"
	"time"
)

// The media rules of a span's text (observability task 44), shared with the Langfuse media upload (task 53):
// which data URIs become media items, the token that stands for one in the text, how its bytes are sealed and
// when it expires.

const (
	MediaBoxPurpose  = "trace_media" // the secretbox purpose media bytes are sealed with
	MediaMinURIBytes = 1 << 10       // a data URI must be longer than this to become media
	MediaMaxBytes    = 10 << 20      // the most bytes one item holds, decoded
	MediaMaxPerSpan  = 20            // the most items one span's text keeps
	MediaNotKept     = "[media not kept]"

	defaultMediaDays = 30 // an item's days when the project's capture_days is 0, as a capture's
)

// MediaAAD is the associated data an item's bytes are sealed with: its project and SHA-256, so sealed bytes
// copied to another item or project do not open. Uploads (task 53) seal the same way.
func MediaAAD(project, sha256Hex string) []byte {
	return []byte(project + "\x00" + MediaBoxPurpose + "\x00" + sha256Hex)
}

// MediaToken is the text that stands for a kept data URI in a span's text.
func MediaToken(contentType, id string) string {
	return "@@@bobrMedia:type=" + contentType + "|id=" + id + "|source=base64_data_uri@@@"
}

// MediaIDs answers the media ids a text names, in @@@bobrMedia:...@@@ and @@@langfuseMedia:...@@@ tokens (the
// id= field), in order, each once.
func MediaIDs(text string) []string {
	var ids []string
	seen := map[string]bool{}
	for {
		i := strings.Index(text, "@@@")
		if i < 0 {
			return ids
		}
		text = text[i+3:]
		var body string
		switch {
		case strings.HasPrefix(text, "bobrMedia:"):
			body = text[len("bobrMedia:"):]
		case strings.HasPrefix(text, "langfuseMedia:"):
			body = text[len("langfuseMedia:"):]
		default:
			continue
		}
		end := strings.Index(body, "@@@")
		if end < 0 {
			return ids
		}
		for f := range strings.SplitSeq(body[:end], "|") {
			if id, ok := strings.CutPrefix(f, "id="); ok && id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		text = body[end+3:]
	}
}

// DataURI is one base64 data URI found in a text.
type DataURI struct {
	Start, End  int    // byte offsets of the whole URI, from "data:" to the end of its base64
	ContentType string // type/subtype, lowercase, without parameters
	Base64      string // the encoded data
}

// FindDataURIs answers the base64 data URIs longer than MediaMinURIBytes in s, in order, in one forward pass.
// A URI is "data:" (any case), a type and a subtype of [A-Za-z0-9.+-] (the first character alphanumeric),
// zero or more ;name=value parameters of [A-Za-z0-9._+-], ";base64," (any case), then the longest run of
// [A-Za-z0-9+/] with at most two "=" after it. Anything else at a "data:" is not one; the scan goes on after it.
func FindDataURIs(s string) []DataURI {
	var out []DataURI
	for at := 0; ; {
		i := strings.IndexByte(s[at:], ':')
		if i < 0 {
			return out
		}
		colon := at + i
		at = colon + 1
		if colon < 4 || !strings.EqualFold(s[colon-4:colon], "data") {
			continue
		}
		if u, ok := dataURIAt(s, colon-4); ok {
			if u.End-u.Start > MediaMinURIBytes {
				out = append(out, u)
			}
			at = u.End
		}
	}
}

// dataURIAt reads the data URI that starts at s[start:] ("data:" already matched).
func dataURIAt(s string, start int) (DataURI, bool) {
	p := start + len("data:")
	typeEnd := tokenEnd(s, p, isTypeChar)
	if typeEnd == p || !isAlnum(s[p]) || typeEnd >= len(s) || s[typeEnd] != '/' {
		return DataURI{}, false
	}
	sub := typeEnd + 1
	subEnd := tokenEnd(s, sub, isTypeChar)
	if subEnd == sub || !isAlnum(s[sub]) {
		return DataURI{}, false
	}
	contentType := strings.ToLower(s[p:subEnd])
	p = subEnd
	for {
		if p+8 <= len(s) && strings.EqualFold(s[p:p+8], ";base64,") {
			p += 8
			break
		}
		if p >= len(s) || s[p] != ';' { // a parameter: ;name=value
			return DataURI{}, false
		}
		nameEnd := tokenEnd(s, p+1, isParamChar)
		if nameEnd == p+1 || nameEnd >= len(s) || s[nameEnd] != '=' {
			return DataURI{}, false
		}
		valueEnd := tokenEnd(s, nameEnd+1, isParamChar)
		if valueEnd == nameEnd+1 {
			return DataURI{}, false
		}
		p = valueEnd
	}
	dataStart := p
	p = tokenEnd(s, p, isBase64Char)
	for pad := 0; pad < 2 && p < len(s) && s[p] == '='; pad++ {
		p++
	}
	return DataURI{Start: start, End: p, ContentType: contentType, Base64: s[dataStart:p]}, true
}

// tokenEnd is the end of the run of bytes from s[p:] that ok takes.
func tokenEnd(s string, p int, ok func(byte) bool) int {
	for p < len(s) && ok(s[p]) {
		p++
	}
	return p
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func isTypeChar(c byte) bool   { return isAlnum(c) || c == '.' || c == '+' || c == '-' }
func isParamChar(c byte) bool  { return isTypeChar(c) || c == '_' }
func isBase64Char(c byte) bool { return isAlnum(c) || c == '+' || c == '/' }

// MediaExpiry answers when an item made at now expires: captureDays days later, 30 when captureDays is 0 or
// less, by AddDate as the capture writer computes a capture's expiry.
func MediaExpiry(captureDays int, now time.Time) time.Time {
	if captureDays <= 0 {
		captureDays = defaultMediaDays
	}
	return now.AddDate(0, 0, captureDays)
}
