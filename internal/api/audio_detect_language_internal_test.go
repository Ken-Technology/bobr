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
		`{"data":"aGk=","detect_language":"en"}`:                                      "detect_language must be an array of strings",
		`{"data":"aGk=","language":"en","detect_language":["en"]}`:                    "send language or detect_language, not both",
		`{"data":"aGk=","detect_language":["en",""]}`:                                 "each detect_language entry must be 1 to 32 bytes",
		`{"data":"aGk=","detect_language":["` + strings.Repeat("e", 33) + `"]}`:       "each detect_language entry must be 1 to 32 bytes",
		`{"data":"aGk=","detect_language":[` + strings.Repeat(`"en",`, 16) + `"en"]}`: "detect_language may list at most 16 languages",
	} {
		if _, _, err := transcribeRequest("application/json", []byte(body)); err == nil || err.Error() != msg {
			t.Errorf("%s: %v, want %s", body, err, msg)
		}
	}
}
