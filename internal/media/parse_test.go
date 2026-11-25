// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"fmt"
	"mime"
	"mime/multipart"
	"net/textproto"
	"slices"
	"strings"
	"testing"
)

// formPart is one part of a test form: a text field, or a file when file is true.
type formPart struct {
	name, fileName, contentType, value string
	file                               bool
}

// buildForm writes parts as a multipart/form-data body and returns it with its Content-Type.
func buildForm(t *testing.T, parts ...formPart) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		disp := fmt.Sprintf(`form-data; name=%q`, p.name)
		if p.file {
			disp += fmt.Sprintf(`; filename=%q`, p.fileName)
		}
		h.Set("Content-Disposition", disp)
		if p.contentType != "" {
			h.Set("Content-Type", p.contentType)
		}
		pw, err := w.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = pw.Write([]byte(p.value))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

func TestAudioReadForm(t *testing.T) {
	body, ct := buildForm(t,
		formPart{name: "model", value: "whisper-1"},
		formPart{name: "file", fileName: `C:\Users\x\clips/a b.mp3`, contentType: "audio/mpeg; charset=binary", value: "ID3-bytes", file: true},
		formPart{name: "timestamp_granularities[]", value: "word"},
		formPart{name: "timestamp_granularities[]", value: "segment"},
	)
	f, err := ReadForm(body, ct, "file")
	if err != nil {
		t.Fatal(err)
	}
	if f.File == nil || string(f.File.Data) != "ID3-bytes" || f.File.Name != "a b.mp3" || f.File.MIME != "audio/mpeg" || f.File.URL != "" {
		t.Fatalf("file %+v", f.File)
	}
	if !slices.Equal(f.Values["model"], []string{"whisper-1"}) ||
		!slices.Equal(f.Values["timestamp_granularities[]"], []string{"word", "segment"}) || len(f.Values) != 2 {
		t.Fatalf("values %v", f.Values)
	}

	// application/octet-stream, and no Content-Type, take the type of the name's extension. Go's own table has
	// no .wav: the system's mime.types gives it, and a machine without one gets it here.
	if mime.TypeByExtension(".wav") == "" {
		_ = mime.AddExtensionType(".wav", "audio/wav")
	}
	wantWav := strings.Split(mime.TypeByExtension(".wav"), ";")[0]
	for _, partType := range []string{"application/octet-stream", ""} {
		body, ct = buildForm(t, formPart{name: "file", fileName: "a.wav", contentType: partType, value: "RIFF", file: true})
		if f, err = ReadForm(body, ct, "file"); err != nil {
			t.Fatal(err)
		}
		if f.File.MIME != wantWav || (f.File.MIME != "audio/wav" && f.File.MIME != "audio/x-wav") {
			t.Fatalf("%q: MIME %q, want %q", partType, f.File.MIME, wantWav)
		}
	}
	// An unknown extension leaves the type empty, and a long name is cut to 255 bytes.
	long := strings.Repeat("é", 200) + ".zzq"
	body, ct = buildForm(t, formPart{name: "file", fileName: long, value: "x", file: true})
	if f, err = ReadForm(body, ct, "file"); err != nil || f.File.MIME != "" || len(f.File.Name) > 255 || len(f.File.Name) < 254 ||
		!strings.HasPrefix(long, f.File.Name) {
		t.Fatalf("long name: %v %q (%d bytes) %q", err, f.File.Name, len(f.File.Name), f.File.MIME)
	}
	// No file part: File is nil.
	body, ct = buildForm(t, formPart{name: "model", value: "m"})
	if f, err = ReadForm(body, ct, "file"); err != nil || f.File != nil {
		t.Fatalf("no file: %v %+v", err, f)
	}

	file := formPart{name: "file", fileName: "a.wav", value: "RIFF", file: true}
	many := make([]formPart, 33)
	for i := range many {
		many[i] = formPart{name: fmt.Sprintf("f%d", i), value: "v"}
	}
	thirtyTwo, thirtyTwoType := buildForm(t, many[:32]...)
	if _, err := ReadForm(thirtyTwo, thirtyTwoType, "file"); err != nil {
		t.Fatalf("32 parts: %v", err)
	}
	longName := strings.Repeat("n", 100)
	cases := []struct {
		name  string
		parts []formPart
		ct    string // the Content-Type; "" means the form's own
		body  string // the body; "" means the form's own
		want  string
	}{
		{"json content type", []formPart{file}, "application/json", "", "the body must be multipart/form-data with a boundary"},
		{"no boundary", []formPart{file}, "multipart/form-data", "", "the body must be multipart/form-data with a boundary"},
		{"a bad content type", []formPart{file}, "multipart/form-data; boundary", "", "the body must be multipart/form-data with a boundary"},
		{"a broken body", nil, "multipart/form-data; boundary=xyz", "--xyz\r\nno headers end", "the multipart body could not be read"},
		{"33 parts", many, "", "", "the form has more than 32 parts"},
		{"a large field", []formPart{{name: longName, value: strings.Repeat("v", 64<<10+1)}}, "", "",
			"form field " + strings.Repeat("n", 64) + " is larger than 64 KiB"},
		{"two files", []formPart{file, file}, "", "", "the form has more than one file"},
		{"a second file by another name", []formPart{file, {name: "other", fileName: "b.wav", value: "x", file: true}}, "", "",
			"the form has more than one file"},
		{"an empty file", []formPart{{name: "file", fileName: "a.wav", file: true}}, "", "", "the file is empty"},
	}
	for _, c := range cases {
		body, ct := buildForm(t, c.parts...)
		if c.ct != "" {
			ct = c.ct
		}
		if c.body != "" {
			body = []byte(c.body)
		}
		_, err := ReadForm(body, ct, "file")
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	// A field of exactly 64 KiB is taken.
	body, ct = buildForm(t, formPart{name: "prompt", value: strings.Repeat("v", 64<<10)})
	if _, err := ReadForm(body, ct, "file"); err != nil {
		t.Fatalf("64 KiB field: %v", err)
	}
}

func TestAudioFromJSON(t *testing.T) {
	m, err := FromJSON("https://example.com/a.mp3?sig=1", "", "Audio/MPEG; x=1", `dir/a.mp3`)
	if err != nil || m.URL != "https://example.com/a.mp3?sig=1" || m.Data != nil || m.MIME != "audio/mpeg" || m.Name != "a.mp3" {
		t.Fatalf("url: %v %+v", err, m)
	}
	for _, data := range []string{"aGVsbG8=", "aGVsbG8"} { // "hello", padded and not
		if m, err = FromJSON("", data, "", ""); err != nil || string(m.Data) != "hello" || m.URL != "" || m.MIME != "" {
			t.Fatalf("%s: %v %+v", data, err, m)
		}
	}
	if m, err = FromJSON("", "data:audio/wav;base64,aGVsbG8=", "", ""); err != nil || string(m.Data) != "hello" || m.MIME != "audio/wav" {
		t.Fatalf("data URI: %v %+v", err, m)
	}
	if m, err = FromJSON("", "data:audio/wav;base64,aGVsbG8=", "audio/x-wav", ""); err != nil || m.MIME != "audio/x-wav" {
		t.Fatalf("mime wins: %v %+v", err, m)
	}

	const secret = "s3cretvalue"
	cases := []struct{ url, data, want string }{
		{"", "", "give exactly one of url and data"},
		{"https://example.com/" + secret, "aGVsbG8=", "give exactly one of url and data"},
		{"ftp://example.com/" + secret, "", "url must be an http or https URL"},
		{"https:///" + secret, "", "url must be an http or https URL"},
		{"https://user:" + secret + "@example.com/a", "", "url must be an http or https URL"},
		{"/a/" + secret, "", "url must be an http or https URL"},
		{"https://exa mple.com/" + secret, "", "url must be an http or https URL"},
		{"data:audio/wav;base64," + secret, "", "url must be an http or https URL; send a data URI in data"},
		{"", "!!" + secret + "!!", "data must be base64 or a base64 data URI"},
		{"", "data:text/plain," + secret, "data must be base64 or a base64 data URI"},
		{"", "data:audio/wav;base64,!!" + secret, "data must be base64 or a base64 data URI"},
		{"", "data:audio/wav;base64,", "data is empty"},
	}
	for _, c := range cases {
		_, err := FromJSON(c.url, c.data, "", "")
		if err == nil || err.Error() != c.want {
			t.Errorf("url %q data %q: %v, want %q", c.url, c.data, err, c.want)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error quotes the value: %v", err)
		}
	}
}

func TestAudioDataURI(t *testing.T) {
	data, typ, ok, err := DataURI("data:Audio/OGG;codecs=opus;base64,aGVsbG8=")
	if !ok || err != nil || string(data) != "hello" || typ != "audio/ogg" {
		t.Fatalf("valid: %q %q %v %v", data, typ, ok, err)
	}
	notBase64 := "a data URI must be base64 (data:<type>;base64,...)"
	for _, s := range []string{"data:text/plain,hi", "data:audio/wav;base64,!!!", "data:audio/wav;base64"} {
		if _, _, ok, err := DataURI(s); !ok || err == nil || err.Error() != notBase64 {
			t.Errorf("%s: ok %v, %v", s, ok, err)
		}
	}
	if _, _, ok, err := DataURI("https://x"); ok || err != nil {
		t.Fatalf("https://x: ok %v, %v", ok, err)
	}

	// A type that is not a clean media type is dropped, so a line break never reaches an adapter's headers.
	const junk = "data:audio/wav\r\nX-Evil: 1;base64,aGk="
	if data, typ, ok, err := DataURI(junk); !ok || err != nil || string(data) != "hi" || typ != "" {
		t.Fatalf("junk type: %q %q %v %v", data, typ, ok, err)
	}
	if m, err := FromJSON("", junk, "", ""); err != nil || string(m.Data) != "hi" || m.MIME != "" {
		t.Fatalf("junk type through FromJSON: %+v %v", m, err)
	}
}
