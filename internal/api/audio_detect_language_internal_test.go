// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"mime/multipart"
	"slices"
	"strings"
	"testing"
)

// detect_language comes from JSON as an array and from a form as repeated fields, in the caller's order, and is
// refused next to language, when it lists too many languages, or with a blank or overlong entry.
func TestTranscribeRequestDetectLanguage(t *testing.T) {
	want := []string{"en", "es", "fr"}
	req, _, err := transcribeRequest("application/json", []byte(`{"data":"aGk=","detect_language":["en","es","fr"]}`))
	if err != nil || !slices.Equal(req.DetectLanguage, want) {
		t.Fatalf("json: %v %v", req, err)
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("file", "a.wav")
	_, _ = part.Write([]byte("RIFF"))
	_ = w.WriteField("detect_language[]", "en")
	_ = w.WriteField("detect_language", "es")
	_ = w.WriteField("detect_language", "fr")
	_ = w.Close()
	if req, _, err = transcribeRequest(w.FormDataContentType(), buf.Bytes()); err != nil || !slices.Equal(req.DetectLanguage, want) {
		t.Fatalf("form: %v %v", req, err)
	}

	for body, msg := range map[string]string{
		`{"data":"aGk=","detect_language":"en"}`:                                      "detect_language must be an array of strings, or true or false",
		`{"data":"aGk=","detect_language":1}`:                                         "detect_language must be an array of strings, or true or false",
		`{"data":"aGk=","language":"en","detect_language":["en"]}`:                    "send language or detect_language, not both",
		`{"data":"aGk=","language":"en","detect_language":true}`:                      "send language or detect_language, not both",
		`{"data":"aGk=","detect_language":["en",""]}`:                                 "each detect_language entry must be 1 to 32 bytes",
		`{"data":"aGk=","detect_language":["` + strings.Repeat("e", 33) + `"]}`:       "each detect_language entry must be 1 to 32 bytes",
		`{"data":"aGk=","detect_language":[` + strings.Repeat(`"en",`, 16) + `"en"]}`: "detect_language may list at most 16 languages",
	} {
		if _, _, err := transcribeRequest("application/json", []byte(body)); err == nil || err.Error() != msg {
			t.Errorf("%s: %v, want %s", body, err, msg)
		}
	}
}

// Deepgram's own boolean detect_language reads the same in JSON as in a form: true is the code "true", which
// Deepgram takes as detecting among every language it knows, and JSON's false is no list. Sent with language it
// is refused in both, since the caller sent both.
func TestTranscribeRequestDetectLanguageBoolean(t *testing.T) {
	form := func(fields ...string) (string, []byte) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		part, _ := w.CreateFormFile("file", "a.wav")
		_, _ = part.Write([]byte("RIFF"))
		for i := 0; i+1 < len(fields); i += 2 {
			_ = w.WriteField(fields[i], fields[i+1])
		}
		_ = w.Close()
		return w.FormDataContentType(), buf.Bytes()
	}
	for _, c := range []struct {
		name, contentType string
		body              []byte
		want              []string
		err               string
	}{
		{name: "json true", contentType: "application/json", body: []byte(`{"data":"aGk=","detect_language":true}`), want: []string{"true"}},
		{name: "json false", contentType: "application/json", body: []byte(`{"data":"aGk=","detect_language":false}`)},
		{name: "json false with language", contentType: "application/json", body: []byte(`{"data":"aGk=","language":"en","detect_language":false}`)},
		{name: "json null", contentType: "application/json", body: []byte(`{"data":"aGk=","detect_language":null}`)},
		{name: "json true with language", contentType: "application/json", body: []byte(`{"data":"aGk=","language":"en","detect_language":true}`),
			err: "send language or detect_language, not both"},
	} {
		req, _, err := transcribeRequest(c.contentType, c.body)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%s: %v, want %s", c.name, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if !slices.Equal(req.DetectLanguage, c.want) {
			t.Errorf("%s: DetectLanguage %q, want %q", c.name, req.DetectLanguage, c.want)
		}
	}

	ct, body := form("detect_language", "true")
	if req, _, err := transcribeRequest(ct, body); err != nil {
		t.Errorf("form detect_language=true: %v", err)
	} else if !slices.Equal(req.DetectLanguage, []string{"true"}) {
		t.Errorf("form detect_language=true: DetectLanguage %q, want [true]", req.DetectLanguage)
	}
	ct, body = form("language", "en", "detect_language", "true")
	if _, _, err := transcribeRequest(ct, body); err == nil || err.Error() != "send language or detect_language, not both" {
		t.Errorf("form language=en detect_language=true: %v, want send language or detect_language, not both", err)
	}
	// The form's false is no list, as JSON's is, so it goes with language too.
	ct, body = form("language", "en", "detect_language", "false")
	if req, _, err := transcribeRequest(ct, body); err != nil || req.DetectLanguage != nil || req.Language != "en" {
		t.Errorf("form language=en detect_language=false: %v %v, want language en and no list", req, err)
	}
}
