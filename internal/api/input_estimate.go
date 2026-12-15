// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The input estimate a route entry's max_input_tokens is checked against (step 3a's inputLimit). bobr runs no
// vendor's tokenizer: it counts the text a vendor reads by the kind of each byte (tokenTally), a rule that stays at or
// above what common tokenizers count for JSON, where a flat bytes/4 under-counts by up to a quarter, and over-counts
// English prose by about a tenth.

// tokenTally counts tokens in quarter tokens: a letter, a white space byte or a byte of a character beyond ASCII is a
// quarter of a token, any other ASCII byte (punctuation, a symbol, a control byte) half a token, and a digit a whole
// token, as is each letter of a word that holds a digit, such as an id, a hash or a date. A word is a run of ASCII
// letters and digits. Measured on JSON and prose against five tokenizers (OpenAI's cl100k and o200k, Llama 3,
// Qwen 2.5 and DeepSeek V3), it gave 1.03 to 1.56 times their count on JSON, ids and dates included, and 1.03 to 1.16
// times on English prose. A tokenizer with a small vocabulary, such as Mistral 7B v0.1's, counts up to an eighth
// more than it on JSON with white space, and scripts such as Japanese can count more too: limits keep headroom.
type tokenTally struct {
	q       int // quarter tokens counted, open word excluded
	letters int // letters of the open word
	digits  int // digits of the open word
}

// ascii counts one ASCII byte c.
func (t *tokenTally) ascii(c byte) {
	switch {
	case '0' <= c && c <= '9':
		t.digits++
		return
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		t.letters++
		return
	}
	t.end()
	if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
		t.q++
	} else {
		t.q += 2
	}
}

// other counts n bytes of a character beyond ASCII, which ends the open word.
func (t *tokenTally) other(n int) {
	t.end()
	t.q += n
}

// end closes the open word: a quarter token a letter, or a whole token a byte when it holds a digit.
func (t *tokenTally) end() {
	if t.digits > 0 {
		t.q += 4 * (t.letters + t.digits)
	} else {
		t.q += t.letters
	}
	t.letters, t.digits = 0, 0
}

// text counts s as the vendor reads it, byte by byte.
func (t *tokenTally) text(s string) {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x80 {
			t.ascii(c)
		} else {
			t.other(1)
		}
	}
	t.end()
}

// json counts raw, a JSON text, as the text it holds rather than as written: a string's escapes as the characters
// they stand for (\u0026 as one &), white space between values as nothing, and a string that is a base64 data URL as
// its two quotes alone, since a vendor reads such media as far fewer tokens than its bytes. Keys, numbers, true,
// false, null and the punctuation count as written. Bytes that are not valid JSON still count, as written.
func (t *tokenTally) json(raw []byte) {
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case c == '"':
			i = t.jsonString(raw, i)
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			t.end()
		case c >= 0x80:
			t.other(1)
		default:
			t.ascii(c)
		}
	}
	t.end()
}

// jsonString counts the string whose opening quote is raw[i] and returns the index of its closing quote, or the last
// index when it does not close.
func (t *tokenTally) jsonString(raw []byte, i int) int {
	t.ascii('"')
	media := base64DataURLAt(raw[i+1:])
	for j := i + 1; j < len(raw); j++ {
		c := raw[j]
		switch {
		case c == '"':
			t.ascii('"')
			return j
		case media:
			if c == '\\' {
				j++
			}
		case c == '\\' && j+1 < len(raw):
			j++
			switch e := raw[j]; e {
			case 'n', 't', 'r':
				t.ascii(' ')
			case 'b', 'f':
				t.ascii(0x08)
			case 'u':
				r, ok := hex4(raw[j+1:])
				switch {
				case !ok:
					t.ascii('u')
				case r < 0x80:
					j += 4
					t.ascii(byte(r))
				case r < 0x800:
					j += 4
					t.other(2)
				default:
					j += 4
					t.other(3)
				}
			default:
				t.ascii(e)
			}
		case c >= 0x80:
			t.other(1)
		default:
			t.ascii(c)
		}
	}
	return len(raw) - 1
}

// hex4 is the value of the 4 hex digits b starts with; false when it does not start with 4.
func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		switch {
		case '0' <= c && c <= '9':
			r = r<<4 | rune(c-'0')
		case 'a' <= c && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case 'A' <= c && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

// tokens is the count so far, rounded up to a whole token.
func (t *tokenTally) tokens() int {
	t.end()
	return (t.q + 3) / 4
}

// inputEstimate is the input estimate of a chat request: the text the vendor reads, counted by tokenTally. It counts
// more than inputTokens, which budgets price with, so that a large tool result or tool list is not missed: every
// part's text, each tool call's name and arguments, each tool's name, description and schema, the response format's
// schema, and each request field bobr passes through (Extra). A part bobr carries only as it came (Raw, with no text,
// image or document URL) counts as the JSON it is, such as a document with a text source, a search result or redacted
// thinking on /v1/messages, unless it is media sent as base64 (rawMedia). Media count nothing, as an image or a
// document URL does. Thinking text passed back from earlier turns counts, though some vendors drop it: an over-count,
// which only leaves out an entry sooner. It costs one pass over the request's text and one small decode of a raw
// document part.
func inputEstimate(req *core.Request) int {
	var t tokenTally
	count := func(parts []core.ContentPart) {
		for _, p := range parts {
			t.text(p.Text)
			if p.Text == "" && p.ImageURL == "" && p.DocumentURL == "" && !rawMedia(p) {
				t.json(p.Raw)
			}
		}
	}
	count(req.System)
	for _, m := range req.Messages {
		count(m.Content)
		for _, tc := range m.ToolCalls {
			t.text(tc.Name)
			t.json(tc.Arguments)
		}
	}
	for _, tl := range req.Tools {
		t.text(tl.Name)
		t.text(tl.Description)
		t.json(tl.Schema)
	}
	if rf := req.ResponseFormat; rf != nil {
		t.json(rf.Schema)
	}
	for _, v := range req.Extra {
		t.json(v)
	}
	return t.tokens()
}

// ChatInputSize is a CallInput.InputSize for a call Do makes that sends req at every entry, such as a batch warm: req's
// input estimate, made once.
func ChatInputSize(req *core.Request) func(context.Context, core.Adapter, core.Target) (int, bool) {
	n := sync.OnceValue(func() int { return inputEstimate(req) })
	return func(context.Context, core.Adapter, core.Target) (int, bool) { return n(), true }
}

// jsonEstimate is the input estimate of a JSON request body, such as the one an evaluation adapter sends: the text it
// holds, counted by tokenTally.json.
func jsonEstimate(body []byte) int {
	var t tokenTally
	t.json(body)
	return t.tokens()
}

// rawMedia reports whether inputEstimate leaves out a part's Raw: an image, an input_audio, file, video_url,
// audio_url or input_video part (the last three of OpenAI-compatible vendors that take video and audio), a document
// whose source is base64, or any part that holds a base64 data URL (hasBase64DataURL). A vendor reads such media as
// far fewer tokens than its base64 bytes: 10 s of 16 kHz WAV is about 107,000 tokens by its bytes, against a few
// hundred at a vendor, and a 1 MiB PDF about 350,000, against a few thousand a page. Counting them would leave out
// every entry with a limit for an ordinary file.
func rawMedia(p core.ContentPart) bool {
	switch p.Type {
	case core.PartImage, "input_audio", "file", "video_url", "audio_url", "input_video":
		return true
	case core.PartDocument:
		var d struct {
			Source struct {
				Type string `json:"type"`
			} `json:"source"`
		}
		if json.Unmarshal(p.Raw, &d) == nil && d.Source.Type == "base64" {
			return true
		}
	}
	return hasBase64DataURL(p.Raw)
}

// hasBase64DataURL reports whether raw, a part's JSON, holds a string that is a base64 data URL (base64DataURLAt). A
// data URL written inside a string's text has its quote escaped, so it is text and is not one. It searches raw once,
// with no decode.
func hasBase64DataURL(raw []byte) bool {
	const open = `"data:`
	for i := 0; ; {
		j := bytes.Index(raw[i:], []byte(open))
		if j < 0 {
			return false
		}
		j += i
		if (j == 0 || raw[j-1] != '\\') && base64DataURLAt(raw[j+1:]) {
			return true
		}
		i = j + len(open)
	}
}

// base64DataURLAt reports whether s, the bytes after a JSON string's opening quote, starts a base64 data URL: "data:",
// a media type of at most dataURLHead bytes with no quote or backslash, ";base64,", then the data.
func base64DataURLAt(s []byte) bool {
	const scheme = "data:"
	if !bytes.HasPrefix(s, []byte(scheme)) {
		return false
	}
	head := s[len(scheme):]
	head = head[:min(len(head), dataURLHead)]
	k := bytes.IndexByte(head, ',')
	return k >= 0 && bytes.HasSuffix(head[:k], []byte(";base64")) && !bytes.ContainsAny(head[:k], "\"\\")
}

// dataURLHead is the longest media type, with its parameters, base64DataURLAt reads before the comma of a data URL.
const dataURLHead = 256
