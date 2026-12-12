// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// optOut is the static query of the tests' vendor.
var optOut = map[string]string{"mip_opt_out": "true"}

func jsonHead() map[string]string { return map[string]string{"Content-Type": "application/json"} }

func TestListenURLGolden(t *testing.T) {
	srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_diarized_answer.json"))
	fetched := false
	req := &core.TranscribeRequest{
		Media: core.MediaInput{URL: "https://example.com/call.mp3", Fetch: func(context.Context, string) ([]byte, string, error) {
			fetched = true
			return []byte("ID3"), "audio/mpeg", nil
		}},
		Language: "en", Diarize: true, Prompt: "Names: Ada, Brook.", TimestampGranularities: []string{"word"},
		ResponseFormat: core.TranscribeVerbose,
	}
	if _, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", optOut), req); err != nil {
		t.Fatal(err)
	}
	if fetched || req.Media.Data != nil {
		t.Fatal("the adapter fetched the media URL; Deepgram fetches it itself")
	}
	got := srv.one(t)
	if got.Method != "POST" || got.Path != "/v1/listen" ||
		got.RawQuery != "diarize=true&language=en&mip_opt_out=true&model=nova-3&smart_format=true&utterances=true" {
		t.Fatalf("got %s %s?%s", got.Method, got.Path, got.RawQuery)
	}
	if got.Header.Get("Authorization") != "Token k-dg" || got.Header.Get("Content-Type") != "application/json" ||
		got.Header.Get("Accept") != "application/json" {
		t.Fatalf("headers %v", got.Header)
	}
	if !sameJSON(t, got.Body, golden(t, "listen_url_request.json")) {
		t.Fatalf("body %s", got.Body)
	}
	if strings.Contains(got.RawQuery+string(got.Body), "Ada") {
		t.Fatalf("the prompt was sent: %s %s", got.RawQuery, got.Body)
	}
}

func TestListenBytes(t *testing.T) {
	answer := golden(t, "listen_answer.json")
	for _, c := range []struct {
		name, mime, wantType string
	}{
		{"wav", "audio/wav", "audio/wav"},
		{"no type", "", "application/octet-stream"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newRecorder(t, 200, jsonHead(), answer)
			req := &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("RIFF"), MIME: c.mime}}
			if _, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL+"/", "nova-3", optOut), req); err != nil {
				t.Fatal(err)
			}
			got := srv.one(t)
			if got.Path != "/v1/listen" || got.RawQuery != "mip_opt_out=true&model=nova-3&smart_format=true" ||
				string(got.Body) != "RIFF" || got.Header.Get("Content-Type") != c.wantType || got.Header.Get("Authorization") != "Token k-dg" {
				t.Fatalf("got %s?%s, Content-Type %q, body %q", got.Path, got.RawQuery, got.Header.Get("Content-Type"), got.Body)
			}
		})
	}
}

func TestListenAnswerGolden(t *testing.T) {
	transcribe := func(t *testing.T, answer string, diarize bool) *core.TranscribeResponse {
		t.Helper()
		srv := newRecorder(t, 200, jsonHead(), golden(t, answer))
		req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}, Diarize: diarize, Language: "fr"}
		out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", optOut), req)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Without diarize: the punctuated words (else the bare word), no speakers, no segments, no diarize fact.
	out := transcribe(t, "listen_answer.json", false)
	want := &core.TranscribeResponse{
		Text: "hello world", Language: "en", Duration: 12.5,
		Words: []core.TranscribeWord{{Word: "Hello", Start: 0, End: 0.5}, {Word: "world", Start: 0.6, End: 1.0}},
		Usage: core.Usage{Units: 12.5, UnitKind: core.UnitSecond},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("got %+v\nwant %+v", out, want)
	}

	// With diarize: the segments come from the utterances, with speakers; the language falls back to the
	// request's when Deepgram detected none.
	out = transcribe(t, "listen_diarized_answer.json", true)
	want = &core.TranscribeResponse{
		Text: "hello world", Language: "fr", Duration: 12.5,
		Segments: []core.TranscribeSegment{
			{ID: 0, Start: 0, End: 0.5, Text: "Hello", Speaker: "0"},
			{ID: 1, Start: 0.6, End: 1.0, Text: "world.", Speaker: "1"},
		},
		Words: []core.TranscribeWord{{Word: "Hello", Start: 0, End: 0.5, Speaker: "0"}, {Word: "world.", Start: 0.6, End: 1.0, Speaker: "1"}},
		Usage: core.Usage{Units: 12.5, UnitKind: core.UnitSecond, Facts: map[string]string{"diarize": "true"}},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("got %+v\nwant %+v", out, want)
	}

	// Speakers in an answer to a request that did not ask to diarize are left out.
	out = transcribe(t, "listen_diarized_answer.json", false)
	if out.Segments != nil || out.Words[0].Speaker != "" || out.Words[1].Speaker != "" || out.Usage.Facts != nil {
		t.Fatalf("got %+v", out)
	}
}

func TestListenStaticQueryWins(t *testing.T) {
	srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}}
	if _, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", map[string]string{"model": "nova-2"}), req); err != nil {
		t.Fatal(err)
	}
	if got := srv.one(t); got.RawQuery != "model=nova-2&smart_format=true" {
		t.Fatalf("query %s", got.RawQuery)
	}
}

// detect_language goes as one pair per language, in the caller's order, and changes nothing the meter reads. A
// vendor's static detect_language wins, as for any field, and so does a static language: Deepgram's detection
// would override it, so a caller could otherwise move a vendor pinned to English to another language.
func TestListenDetectLanguage(t *testing.T) {
	for _, c := range []struct {
		static map[string]string
		want   string
	}{
		{nil, "detect_language=en&detect_language=es&detect_language=fr&model=nova-3&multichannel=true&smart_format=true&utterances=true"},
		{map[string]string{"detect_language": "true"}, "detect_language=true&model=nova-3&multichannel=true&smart_format=true&utterances=true"},
		{map[string]string{"language": "en"}, "language=en&model=nova-3&multichannel=true&smart_format=true&utterances=true"},
	} {
		srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_multichannel_answer.json"))
		req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}, Multichannel: true,
			DetectLanguage: []string{"en", "es", "fr"}}
		out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", c.static), req)
		if err != nil {
			t.Fatal(err)
		}
		if got := srv.one(t); got.RawQuery != c.want {
			t.Fatalf("query %s, want %s", got.RawQuery, c.want)
		}
		if out.Usage.Units != 25 || out.Channels[0].Language != "en" {
			t.Fatalf("answer %+v", out)
		}
	}
}

// A vendor's static language=en is the vendor's pin: a caller's detect_language list is not sent with it, as a
// caller's own language is not, so Deepgram never detects another language on that vendor.
func TestListenStaticLanguageBeatsDetectLanguage(t *testing.T) {
	static := map[string]string{"language": "en"}
	for _, c := range []struct {
		req  core.TranscribeRequest
		want string
	}{
		{core.TranscribeRequest{DetectLanguage: []string{"es", "fr"}}, "language=en&model=nova-3&smart_format=true"},
		{core.TranscribeRequest{Language: "es"}, "language=en&model=nova-3&smart_format=true"},
	} {
		srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
		c.req.Media = core.MediaInput{URL: "https://example.com/call.mp3"}
		if _, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", static), &c.req); err != nil {
			t.Fatal(err)
		}
		if got := srv.one(t); got.RawQuery != c.want {
			t.Fatalf("language %q, detect_language %q: query %s, want %s", c.req.Language, c.req.DetectLanguage, got.RawQuery, c.want)
		}
	}
}

func TestListenKeyHeader(t *testing.T) {
	for _, c := range []struct{ keyHeader, header, value string }{
		{"X-Key", "X-Key", "k-dg"},
		{"authorization", "Authorization", "Token k-dg"},
	} {
		srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
		tg := target(srv.URL, "nova-3", optOut)
		tg.KeyHeader = c.keyHeader
		tg.Headers = map[string]string{"X-Team": "voice"}
		req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}}
		if _, err := New(srv.Client()).Transcribe(context.Background(), tg, req); err != nil {
			t.Fatal(err)
		}
		got := srv.one(t)
		if got.Header.Get(c.header) != c.value || got.Header.Get("X-Team") != "voice" {
			t.Fatalf("key_header %s: headers %v", c.keyHeader, got.Header)
		}
		if c.header != "Authorization" && got.Header.Get("Authorization") != "" {
			t.Fatalf("key_header %s: Authorization sent too: %v", c.keyHeader, got.Header)
		}
	}
}

func TestListenNoTranscript(t *testing.T) {
	for _, c := range []struct{ name, body, msg string }{
		{"no channel", `{"results": {"channels": []}}`, "the vendor's answer holds no transcript"},
		{"no alternative", `{"metadata": {"duration": 3}, "results": {"channels": [{"alternatives": []}]}}`, "the vendor's answer holds no transcript"},
		{"not JSON", `<html>ok</html>`, "the vendor's answer is not a JSON transcription"},
		{"a negative duration", `{"metadata": {"duration": -1}, "results": {"channels": [{"alternatives": [{"transcript": "hi"}]}]}}`,
			"the vendor's answer holds a negative duration"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newRecorder(t, 200, jsonHead(), []byte(c.body))
			req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}}
			out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", optOut), req)
			if ve := vendorError(t, err); ve.Kind != core.ErrBadOutput || ve.Message != c.msg {
				t.Fatalf("got %+v", ve)
			}
			// An answer Deepgram billed carries its seconds with the error.
			if c.name == "no alternative" && (out == nil || out.Usage.Units != 3 || out.Usage.UnitKind != core.UnitSecond) {
				t.Fatalf("out = %+v", out)
			}
		})
	}

	// An empty transcript is silence, a valid answer.
	srv := newRecorder(t, 200, jsonHead(), []byte(`{"metadata": {"duration": 2}, "results": {"channels": [{"alternatives": [{"transcript": ""}]}]}}`))
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}}
	out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", optOut), req)
	if err != nil || out.Text != "" || out.Usage.Units != 2 {
		t.Fatalf("silence: %+v, %v", out, err)
	}
}

func TestListenMediaError(t *testing.T) {
	for _, c := range []struct {
		name  string
		media core.MediaInput
		msg   string
	}{
		{"no media", core.MediaInput{}, "bobr: the media could not be read: the media has no url and no data"},
		{"a fetch error", core.MediaInput{URL: "ftp://example.com/call.mp3", Fetch: func(context.Context, string) ([]byte, string, error) {
			return nil, "", errors.New("no route")
		}}, "bobr: the media could not be read: no route"},
		{"fetching off", core.MediaInput{URL: "ftp://example.com/call.mp3"},
			"bobr: the media could not be read: the media is a URL and fetching media is off (BOBR_MEDIA_FETCH=off); send the bytes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
			req := &core.TranscribeRequest{Media: c.media}
			_, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", optOut), req)
			if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest || ve.Message != c.msg {
				t.Fatalf("got %+v", ve)
			}
			if n := len(srv.requests()); n != 0 {
				t.Fatalf("the server got %d requests", n)
			}
		})
	}
}

func TestListenRefusesPrivateURL(t *testing.T) {
	for _, u := range []string{
		"http://localhost:8080/call.mp3",
		"http://media.localhost./call.mp3",
		"http://127.0.0.1/call.mp3",
		"http://10.0.0.5/call.mp3",
		"https://192.168.1.2/call.mp3",
		"http://169.254.169.254/latest/meta-data",
		"http://100.64.0.1/call.mp3",
		"http://0.0.0.0/call.mp3",
		"http://[::1]:9000/call.mp3",
		"http://[fd00:ec2::254]/call.mp3",
		"http://[::ffff:10.0.0.1]/call.mp3",
	} {
		t.Run(u, func(t *testing.T) {
			srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
			req := &core.TranscribeRequest{Media: core.MediaInput{URL: u}}
			_, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", optOut), req)
			if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest || ve.Message != "bobr: the media URL names localhost or a private address" {
				t.Fatalf("got %+v", ve)
			}
			if n := len(srv.requests()); n != 0 {
				t.Fatalf("the server got %d requests", n)
			}
		})
	}

	// A public address, or a name, goes to Deepgram as sent.
	for _, u := range []string{"https://93.184.215.14/call.mp3", "https://media.example.com/call.mp3"} {
		srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
		req := &core.TranscribeRequest{Media: core.MediaInput{URL: u}}
		if _, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", optOut), req); err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		if got := srv.requests(); len(got) != 1 || string(got[0].Body) != `{"url":"`+u+`"}` {
			t.Fatalf("%s: the server got %+v", u, got)
		}
	}
}
