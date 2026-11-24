// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package media reads the media of a call (a multipart file, or a JSON url or data) and fetches a media
// URL for a vendor that needs the bytes. Nothing here stores, logs or quotes media.
package media

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Limits of a multipart form.
const (
	MaxFormParts     = 32
	MaxFormFieldSize = 64 << 10 // a text field
)

// maxNameBytes is the longest file name kept, in bytes.
const maxNameBytes = 255

// maxFieldNameRunes is how much of a field name an error names, in characters.
const maxFieldNameRunes = 64

// Form is a multipart form: its text fields and its one file.
type Form struct {
	Values map[string][]string
	File   *core.MediaInput // nil when the form has no file part named by ReadForm's fileField
}

// ReadForm reads a multipart/form-data body. fileField names the file part. The body is already capped by
// the route, so the file is read into memory.
//
// A part is a file when its name is fileField or it carries a file name; a form holds at most one. Every
// other part is a text field of at most 64 KiB. Its errors name a field, never a value.
func ReadForm(body []byte, contentType, fileField string) (*Form, error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return nil, errors.New("the body must be multipart/form-data with a boundary")
	}
	unreadable := errors.New("the multipart body could not be read")
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	form := &Form{Values: map[string][]string{}}
	seenFile := false
	for n := 1; ; n++ {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return form, nil
		}
		if err != nil {
			return nil, unreadable
		}
		if n > MaxFormParts {
			return nil, errors.New("the form has more than 32 parts")
		}
		name, fileName := part.FormName(), part.FileName()
		if name == fileField || fileName != "" {
			if seenFile {
				return nil, errors.New("the form has more than one file")
			}
			seenFile = true
			data, err := io.ReadAll(part)
			if err != nil {
				return nil, unreadable
			}
			if name != fileField {
				continue // a file under another name is not the file
			}
			if len(data) == 0 {
				return nil, errors.New("the file is empty")
			}
			m := &core.MediaInput{Data: data, Name: cleanName(fileName)}
			m.MIME = bareType(part.Header.Get("Content-Type"))
			if m.MIME == "" || m.MIME == "application/octet-stream" {
				m.MIME = bareType(mime.TypeByExtension(path.Ext(m.Name)))
			}
			form.File = m
			continue
		}
		value, err := io.ReadAll(io.LimitReader(part, MaxFormFieldSize+1))
		if err != nil {
			return nil, unreadable
		}
		if len(value) > MaxFormFieldSize {
			return nil, errors.New("form field " + cutRunes(name, maxFieldNameRunes) + " is larger than 64 KiB")
		}
		form.Values[name] = append(form.Values[name], string(value))
	}
}

// FromJSON builds a MediaInput from a JSON body's fields. Exactly one of url and data is set. data is
// standard base64 (padded or not) or a data URI; mimeType wins over a data URI's own type.
//
// mimeType is kept as its media type, lowercased and without parameters; one that does not parse is dropped.
func FromJSON(rawURL, data, mimeType, name string) (core.MediaInput, error) {
	if (rawURL == "") == (data == "") {
		return core.MediaInput{}, errors.New("give exactly one of url and data")
	}
	m := core.MediaInput{MIME: bareType(mimeType), Name: cleanName(name)}
	if rawURL != "" {
		if hasDataPrefix(rawURL) {
			return core.MediaInput{}, errors.New("url must be an http or https URL; send a data URI in data")
		}
		if !httpURL(rawURL) {
			return core.MediaInput{}, errors.New("url must be an http or https URL")
		}
		m.URL = rawURL
		return m, nil
	}
	notData := errors.New("data must be base64 or a base64 data URI")
	b, uriType, ok, err := DataURI(data)
	switch {
	case ok && err != nil:
		return core.MediaInput{}, notData
	case ok:
		if m.MIME == "" {
			m.MIME = uriType
		}
	default:
		if b, err = decodeBase64(data); err != nil {
			return core.MediaInput{}, notData
		}
	}
	if len(b) == 0 {
		return core.MediaInput{}, errors.New("data is empty")
	}
	m.Data = b
	return m, nil
}

// DataURI decodes "data:<mime>;base64,<data>". ok is false when s does not start with "data:".
// The MIME type is the part before ";base64", lowercased, without other parameters.
func DataURI(s string) (data []byte, mimeType string, ok bool, err error) {
	if !hasDataPrefix(s) {
		return nil, "", false, nil
	}
	notBase64 := errors.New("a data URI must be base64 (data:<type>;base64,...)")
	meta, payload, found := strings.Cut(s[len("data:"):], ",")
	if !found || !strings.HasSuffix(strings.ToLower(meta), ";base64") {
		return nil, "", true, notBase64
	}
	meta = meta[:len(meta)-len(";base64")]
	typ, _, _ := strings.Cut(meta, ";")
	data, err = decodeBase64(payload)
	if err != nil {
		return nil, "", true, notBase64
	}
	return data, strings.ToLower(strings.TrimSpace(typ)), true, nil
}

// httpURL reports whether s is an absolute http or https URL with a host and no user info.
func httpURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Host == "" || u.Hostname() == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

// hasDataPrefix reports whether s starts with "data:", in any case.
func hasDataPrefix(s string) bool {
	return len(s) >= len("data:") && strings.EqualFold(s[:len("data:")], "data:")
}

// decodeBase64 decodes standard base64, padded or not.
func decodeBase64(s string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// bareType is the media type of a Content-Type value, lowercased and without parameters; "" when it does
// not parse.
func bareType(contentType string) string {
	if strings.TrimSpace(contentType) == "" {
		return ""
	}
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	return mt
}

// cleanName is a file name with any path cut off (both / and \ separate), cut to 255 bytes.
func cleanName(name string) string {
	if name == "" {
		return ""
	}
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == "/" {
		return ""
	}
	if len(name) > maxNameBytes {
		cut := maxNameBytes
		for cut > 0 && !utf8.RuneStart(name[cut]) { // never cut a character in two
			cut--
		}
		name = name[:cut]
	}
	return name
}

// cutRunes is s cut to n characters.
func cutRunes(s string, n int) string {
	s = strings.ToValidUTF8(s, "?")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
