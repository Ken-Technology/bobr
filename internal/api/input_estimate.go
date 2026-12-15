// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The input estimate a route entry's max_input_tokens is checked against (step 3a's inputLimit). bobr runs no
// vendor's tokenizer: it counts the text a vendor reads by the kind of each character and the word it is in
// (tokenTally). Measured against five tokenizers (OpenAI's cl100k and o200k, Llama 3, Qwen 2.5 and DeepSeek V3) on the
// 66 samples in testdata (JSON, ids, code, tables, lists, and prose, emails, CRM records and evaluation bodies in
// English and 16 other languages), it stayed at or above every count but on Finnish text outside JSON (0.85 to 0.98
// of the largest), at 1.24 to 1.30 times their count on English prose. TestInputEstimateSamples holds the figures.

// tokenTally counts tokens in quarter tokens, by the kind of each character and the word it is in. A word is a run of
// letters, their combining marks and digits. Tokenizers split a word into more tokens the further it is from common
// English, so the rules weigh what they split finely:
//   - A word that holds a digit, such as an id, a hash or a date, is a whole token a character.
//   - A word of ASCII letters is a quarter token a letter, half for a letter after the word's 10th (longWord), as in
//     the long compound words of Dutch, German or Finnish, half for a capital after the word's first letter, and two
//     tokens for a capital right after a lower-case letter, as in a random id.
//   - A word with an accented Latin letter is a whole token each accented letter and half each other letter, a
//     Cyrillic word half a token a letter, and a word in another alphabet (Greek, Arabic, Hebrew, an Indic script,
//     Thai and the rest) 1.25 tokens a letter.
//   - A word is at least a whole token, with the space before it.
//   - A Chinese, Japanese or Korean character (Han, kana or Hangul) is 1.25 tokens.
//   - A run of ASCII punctuation and symbols is half a token a mark, and at least a whole token.
//   - White space is a quarter token a character, but the first line break of a run of white space a whole token.
//   - Any other character beyond ASCII, such as a symbol, a punctuation mark or an emoji, is half a token a byte.
type tokenTally struct {
	q int // quarter tokens counted; the open word and the open run of punctuation are not yet

	// The open word.
	plain    int  // ASCII letters
	caps     int  // ASCII capitals after the word's first letter
	humps    int  // ASCII capitals right after a lower-case letter
	digits   int  // digits
	accented int  // Latin letters beyond ASCII, and combining diacritics
	cyrillic int  // Cyrillic letters
	script   int  // letters of any other alphabet, and their marks
	lower    bool // the word's last character is a lower-case ASCII letter
	spaced   bool // the word follows a space, which counts with it

	punct int  // marks in the open run of ASCII punctuation
	space bool // the last character counted was a space
	br    bool // in a run of white space whose line break is counted
}

// longWord is the number of letters a word of ASCII letters counts a quarter token each; each letter after it counts
// qLongPlain. A tokenizer splits a long word into pieces of a few letters, but English rarely has one.
const longWord = 10

// Quarter tokens by kind.
const (
	qDigitChar    = 4 // each character of a word that holds a digit
	qCapital      = 2 // an ASCII capital after the word's first letter
	qHump         = 8 // an ASCII capital right after a lower-case letter
	qPlainAccent  = 2 // an ASCII letter of a word with an accented letter
	qAccented     = 4 // an accented Latin letter
	qCyrillic     = 2 // a Cyrillic letter
	qScript       = 5 // a letter of any other alphabet
	qLongPlain    = 2 // an ASCII letter after the longWord-th of a word of ASCII letters
	qWord         = 4 // the least a word counts, with the space before it
	qCJK          = 5 // a Han, kana or Hangul character
	qPunct        = 2 // an ASCII punctuation mark, in a run of at least qPunctRun
	qPunctRun     = 4
	qBreak        = 4 // the first line break of a run of white space
	qSpace        = 1 // any other white space character
	qOtherPerByte = 2 // any other character beyond ASCII, a byte
)

// ascii counts one ASCII character c.
func (t *tokenTally) ascii(c byte) {
	switch {
	case '0' <= c && c <= '9':
		t.endPunct()
		t.open()
		t.digits++
		t.lower = false
	case 'a' <= c && c <= 'z':
		t.endPunct()
		t.open()
		t.plain++
		t.lower = true
	case 'A' <= c && c <= 'Z':
		t.endPunct()
		t.open()
		if t.plain > 0 {
			t.caps++
		}
		if t.lower {
			t.humps++
		}
		t.plain++
		t.lower = false
	case c == '\n':
		t.endWord()
		t.endPunct()
		if t.br {
			t.q += qSpace
		} else {
			t.q += qBreak
		}
		t.br = true
	case c == ' ' || c == '\t' || c == '\r':
		t.endWord()
		t.endPunct()
		t.q += qSpace
	default:
		t.endWord()
		t.br = false
		t.punct++
	}
	if c > ' ' {
		t.br = false
	}
	t.space = c == ' '
}

// rune counts r, a character beyond ASCII n bytes long in UTF-8.
func (t *tokenTally) rune(r rune, n int) {
	t.endPunct()
	defer func() { t.space = false }()
	switch kindOf(r) {
	case kindCJK:
		t.endWord()
		t.br = false
		t.q += qCJK
	case kindAccented:
		t.open()
		t.br = false
		t.accented++
	case kindCyrillic:
		t.open()
		t.br = false
		t.cyrillic++
	case kindScript:
		t.open()
		t.br = false
		t.script++
	case kindSpace:
		t.endWord()
		t.q += qSpace
	default:
		t.endWord()
		t.br = false
		t.q += qOtherPerByte * n
	}
}

// The kinds of a character beyond ASCII, as tokenTally.rune counts them.
const (
	kindOther    = iota // a symbol, a punctuation mark, an emoji, or a byte that is not UTF-8
	kindSpace           // white space
	kindCJK             // a Han, kana or Hangul letter
	kindAccented        // a Latin letter, or a combining diacritic
	kindCyrillic        // a Cyrillic letter or mark
	kindScript          // a letter or mark of any other alphabet
)

// kindOf is r's kind. The ranges most text is made of (Latin-1 and Latin Extended, Vietnamese's letters, combining
// diacritics, Greek, Cyrillic, punctuation such as dashes and quotes, kana, CJK ideographs, Hangul syllables) are
// read by their bounds; any other character costs a few searches of Unicode's tables (kindByTable), which give the
// same kind.
func kindOf(r rune) int {
	switch {
	case r == 0xA0, r == 0x3000:
		return kindSpace
	case 0xC0 <= r && r <= 0x24F:
		if r == 0xD7 || r == 0xF7 { // × and ÷
			return kindOther
		}
		return kindAccented
	case 0x300 <= r && r <= 0x36F, 0x1E00 <= r && r <= 0x1EFF:
		return kindAccented
	case 0x391 <= r && r <= 0x3CE && r != 0x3A2:
		return kindScript
	case 0x400 <= r && r <= 0x481, 0x48A <= r && r <= 0x4FF:
		return kindCyrillic
	case 0x2010 <= r && r <= 0x2027, 0x3001 <= r && r <= 0x3002, r == utf8.RuneError:
		return kindOther
	case 0x3041 <= r && r <= 0x3096, 0x30A1 <= r && r <= 0x30FA, 0x4E00 <= r && r <= 0x9FFF, 0xAC00 <= r && r <= 0xD7A3:
		return kindCJK
	}
	return kindByTable(r)
}

// kindByTable is r's kind by Unicode's tables.
func kindByTable(r rune) int {
	letter := unicode.IsLetter(r)
	switch {
	case letter && unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
		return kindCJK
	case letter || unicode.IsMark(r):
		switch {
		case unicode.Is(unicode.Latin, r) || r < 0x370 && unicode.IsMark(r):
			return kindAccented
		case unicode.Is(unicode.Cyrillic, r):
			return kindCyrillic
		}
		return kindScript
	case unicode.Is(unicode.Z, r):
		return kindSpace
	}
	return kindOther
}

// open starts a word unless one is open, noting whether a space comes before it.
func (t *tokenTally) open() {
	if t.plain+t.digits+t.accented+t.cyrillic+t.script == 0 {
		t.spaced = t.space
	}
}

// endWord counts the open word, if any, and closes it.
func (t *tokenTally) endWord() {
	letters := t.plain + t.accented + t.cyrillic + t.script
	if letters+t.digits == 0 {
		return
	}
	var w int
	switch {
	case t.digits > 0:
		w = qDigitChar * (letters + t.digits)
	case t.script > 0:
		w = qScript * letters
	case t.accented > 0:
		w = qPlainAccent*t.plain + qAccented*t.accented + qCyrillic*t.cyrillic
	case t.cyrillic > 0:
		w = qCyrillic * letters
	default:
		w = t.plain + (qCapital-1)*t.caps + (qHump-qCapital)*t.humps + (qLongPlain-1)*max(0, t.plain-longWord)
	}
	least := qWord
	if t.spaced {
		least -= qSpace // the space before it counted already
	}
	t.q += max(w, least)
	t.plain, t.caps, t.humps, t.digits, t.accented, t.cyrillic, t.script = 0, 0, 0, 0, 0, 0, 0
	t.lower, t.spaced = false, false
}

// endPunct counts the open run of punctuation, if any, and closes it.
func (t *tokenTally) endPunct() {
	if t.punct > 0 {
		t.q += max(qPunct*t.punct, qPunctRun)
		t.punct = 0
	}
}

// flush closes the open word and run of punctuation, as the end of one text does: the next text starts afresh.
func (t *tokenTally) flush() {
	t.endWord()
	t.endPunct()
	t.space, t.br = false, false
}

// text counts s as the vendor reads it.
func (t *tokenTally) text(s string) {
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			t.ascii(c)
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		t.rune(r, n)
		i += n
	}
	t.flush()
}

// textBytes counts b as text, as text does, with no copy to a string.
func (t *tokenTally) textBytes(b []byte) {
	for i := 0; i < len(b); {
		if c := b[i]; c < utf8.RuneSelf {
			t.ascii(c)
			i++
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		t.rune(r, n)
		i += n
	}
	t.flush()
}

// json counts raw, a JSON text, as the text it holds rather than as written, whatever its layout: a string's escapes
// as the characters they stand for (& as one &, \n as a line break), white space between values as nothing, and
// a string that is a base64 data URL as its two quotes alone, since a vendor reads such media as far fewer tokens
// than its bytes. Keys, numbers, true, false, null and the punctuation count as written. Bytes that are not valid
// JSON still count, as written.
func (t *tokenTally) json(raw []byte) {
	for i := 0; i < len(raw); {
		switch c := raw[i]; {
		case c == '"':
			i = t.jsonString(raw, i) + 1
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			t.endWord() // a punctuation run goes on: ", " counts as ","
			i++
		case c < utf8.RuneSelf:
			t.ascii(c)
			i++
		default:
			r, n := utf8.DecodeRune(raw[i:])
			t.rune(r, n)
			i += n
		}
	}
	t.flush()
}

// jsonString counts the string whose opening quote is raw[i] and returns the index of its closing quote, or the last
// index when it does not close.
func (t *tokenTally) jsonString(raw []byte, i int) int {
	t.ascii('"')
	media := base64DataURLAt(raw[i+1:])
	for j := i + 1; j < len(raw); {
		c := raw[j]
		switch {
		case c == '"':
			t.ascii('"')
			return j
		case media:
			if c == '\\' {
				j++
			}
			j++
		case c == '\\' && j+1 < len(raw):
			j = t.jsonEscape(raw, j+1)
		case c < utf8.RuneSelf:
			t.ascii(c)
			j++
		default:
			r, n := utf8.DecodeRune(raw[j:])
			t.rune(r, n)
			j += n
		}
	}
	return len(raw) - 1
}

// jsonEscape counts the escape whose letter is raw[j], after its backslash, as the character it stands for, and
// returns the index after it. A pair of \u escapes that make one character beyond the BMP counts as that character.
func (t *tokenTally) jsonEscape(raw []byte, j int) int {
	switch e := raw[j]; e {
	case 'n':
		t.ascii('\n')
	case 't':
		t.ascii('\t')
	case 'r':
		t.ascii('\r')
	case 'b':
		t.ascii('\b')
	case 'f':
		t.ascii('\f')
	case 'u':
		r, ok := hex4(raw[j+1:])
		if !ok {
			t.ascii('u')
			break
		}
		j += 4
		if utf16.IsSurrogate(r) && len(raw) > j+2 && raw[j+1] == '\\' && raw[j+2] == 'u' {
			if lo, ok := hex4(raw[j+3:]); ok {
				if pair := utf16.DecodeRune(r, lo); pair != utf8.RuneError {
					r = pair
					j += 6
				}
			}
		}
		switch n := utf8.RuneLen(r); {
		case r < utf8.RuneSelf:
			t.ascii(byte(r))
		case n < 0: // a lone surrogate
			t.rune(utf8.RuneError, 3)
		default:
			t.rune(r, n)
		}
	default:
		t.ascii(e)
	}
	return j + 1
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
	t.flush()
	return (t.q + 3) / 4
}

// inputEstimate is the input estimate of a chat request: the text the vendor reads, counted by tokenTally. It counts
// more than inputTokens, which budgets price with, so that a large tool result or tool list is not missed: every
// part's text, each tool call's name and arguments as written, each tool's name, description and schema, the response
// format's schema, and each request field bobr passes through (Extra). A part bobr carries only as it came (Raw, with
// no text, image or document URL) counts as the JSON it is, such as a document with a text source, a search result
// or redacted thinking on /v1/messages, unless it is media sent as base64 (rawMedia). Media count nothing, as an image
// or a document URL does. Thinking text passed back from earlier turns counts, though some vendors drop it: an
// over-count, which only leaves out an entry sooner. It costs one pass over the request's text and one small decode
// of a raw document part.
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
			t.textBytes(tc.Arguments) // as written: a vendor reads the arguments as the text they are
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
