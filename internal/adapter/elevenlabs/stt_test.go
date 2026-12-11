// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package elevenlabs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

const testBoundary = "bobr-golden-boundary"

// transcribe calls Transcribe with a fixed boundary on a stub vendor that answers body.
func transcribe(t *testing.T, body []byte, req *core.TranscribeRequest) (*stubVendor, *core.TranscribeResponse, error) {
	t.Helper()
	stub := newStub(t, 200, map[string]string{"Content-Type": "application/json"}, body)
	a := New(stub.Client())
	a.boundary = testBoundary
	resp, err := a.Transcribe(context.Background(), target(stub.URL, "scribe_v1"), req)
	return stub, resp, err
}

// goldenForm reads a multipart golden file, written with LF line ends, as the CRLF body it stands for.
func goldenForm(t *testing.T, name string) string {
	t.Helper()
	return strings.ReplaceAll(string(golden(t, name)), "\n", "\r\n")
}

// formParts reads a multipart body's parts: name to content, and name to file name.
func formParts(t *testing.T, s sent) (values, files map[string]string) {
	t.Helper()
	mt, params, err := mime.ParseMediaType(s.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		t.Fatalf("Content-Type %q", s.Header.Get("Content-Type"))
	}
	values, files = map[string]string{}, map[string]string{}
	mr := multipart.NewReader(bytes.NewReader(s.Body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return values, files
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		values[p.FormName()] = string(b)
		if p.FileName() != "" {
			files[p.FormName()] = p.FileName()
		}
	}
}

func TestTranscribeFileGolden(t *testing.T) {
	stub, _, err := transcribe(t, golden(t, "stt_answer.json"), &core.TranscribeRequest{
		Media: core.MediaInput{Data: []byte("RIFF"), MIME: "audio/wav", Name: "a.wav"}, Language: "en", Diarize: true,
		Prompt: "Names: Ada.", TimestampGranularities: []string{"word"}, ResponseFormat: core.TranscribeVerbose,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := stub.last(t)
	if got.Method != "POST" || got.Path != "/v1/speech-to-text" || got.RawQuery != "" || got.Header.Get("xi-api-key") != "k-el" ||
		got.Header.Get("Authorization") != "" || got.Header.Get("Content-Type") != "multipart/form-data; boundary="+testBoundary {
		t.Fatalf("sent %s %s?%s %v", got.Method, got.Path, got.RawQuery, got.Header)
	}
	if want := goldenForm(t, "stt_request_file.txt"); string(got.Body) != want {
		t.Fatalf("body\n%q\nwant\n%q", got.Body, want)
	}

	// With no name and no type, the part is "audio", application/octet-stream; the static query is sent.
	stub = newStub(t, 200, nil, golden(t, "stt_answer.json"))
	tg := target(stub.URL, "scribe_v1")
	tg.VendorSpec.Query = map[string]string{"enable_logging": "false"}
	if _, err := New(stub.Client()).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}}); err != nil {
		t.Fatal(err)
	}
	got = stub.last(t)
	values, files := formParts(t, got)
	if got.RawQuery != "enable_logging=false" || files["file"] != "audio" || values["model_id"] != "scribe_v1" ||
		!strings.Contains(string(got.Body), "Content-Type: application/octet-stream\r\n") {
		t.Fatalf("query %q, parts %v %v", got.RawQuery, values, files)
	}
	if _, ok := values["language_code"]; ok {
		t.Fatalf("language_code sent with no language: %v", values)
	}
	if _, ok := values["diarize"]; ok {
		t.Fatalf("diarize sent without diarize: %v", values)
	}
}

// Proves the never-fetch rule: an https URL goes to ElevenLabs as cloud_storage_url, and bobr never reads it.
func TestTranscribeHTTPSURL(t *testing.T) {
	fetched := false
	fetch := func(context.Context, string) ([]byte, string, error) {
		fetched = true
		return []byte("abc"), "audio/mpeg", nil
	}
	stub, resp, err := transcribe(t, golden(t, "stt_answer.json"), &core.TranscribeRequest{
		Media: core.MediaInput{URL: "https://example.com/a.mp3", Fetch: fetch},
	})
	if err != nil || resp.Text != "hello world" {
		t.Fatalf("%+v, %v", resp, err)
	}
	if want := goldenForm(t, "stt_request_url.txt"); string(stub.last(t).Body) != want {
		t.Fatalf("body\n%q\nwant\n%q", stub.last(t).Body, want)
	}
	if fetched {
		t.Fatal("bobr fetched an https URL ElevenLabs fetches itself")
	}
}

func TestTranscribeHTTPURLFetched(t *testing.T) {
	var asked string
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		asked = url
		return []byte("abc"), "audio/mpeg", nil
	}
	stub, _, err := transcribe(t, golden(t, "stt_answer.json"), &core.TranscribeRequest{
		Media: core.MediaInput{URL: "http://example.com/a.mp3", Fetch: fetch},
	})
	if err != nil {
		t.Fatal(err)
	}
	values, files := formParts(t, stub.last(t))
	if asked != "http://example.com/a.mp3" || values["file"] != "abc" || files["file"] != "audio" {
		t.Fatalf("fetched %q, parts %v %v", asked, values, files)
	}
	if _, ok := values["cloud_storage_url"]; ok {
		t.Fatalf("an http URL was sent as cloud_storage_url: %v", values)
	}
	if !strings.Contains(string(stub.last(t).Body), "Content-Type: audio/mpeg\r\n") {
		t.Fatalf("the part does not carry the fetched type: %q", stub.last(t).Body)
	}

	// Media that cannot be read is bad_request, and nothing is sent: a fetch error as it is, any other error
	// wrapped, and a URL while fetching is off.
	for _, c := range []struct {
		fetch func(context.Context, string) ([]byte, string, error)
		msg   string
	}{
		{func(context.Context, string) ([]byte, string, error) {
			return nil, "", &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media url answered HTTP 404"}
		}, "bobr: the media url answered HTTP 404"},
		{func(context.Context, string) ([]byte, string, error) { return nil, "", errors.New("disk full") },
			"bobr: the media could not be read: disk full"},
		{nil, "bobr: the media is a URL and fetching media is off (BOBR_MEDIA_FETCH=off); send the bytes"},
	} {
		stub, _, err := transcribe(t, golden(t, "stt_answer.json"), &core.TranscribeRequest{
			Media: core.MediaInput{URL: "http://example.com/a.mp3", Fetch: c.fetch},
		})
		if ve := vendorError(t, err, core.ErrBadRequest); ve.Message != c.msg || stub.requests() != 0 {
			t.Errorf("message %q, %d requests", ve.Message, stub.requests())
		}
	}
}

func TestTranscribeAnswerGolden(t *testing.T) {
	_, resp, err := transcribe(t, golden(t, "stt_answer.json"), &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("RIFF")}})
	if err != nil {
		t.Fatal(err)
	}
	want := &core.TranscribeResponse{
		Text: "hello world", Language: "en", Duration: 12.5,
		Words: []core.TranscribeWord{{Word: "hello", Start: 0, End: 0.5}, {Word: "world", Start: 0.6, End: 12.5}},
		Usage: core.Usage{Units: 12.5, UnitKind: core.UnitSecond},
	}
	if !reflect.DeepEqual(resp, want) {
		t.Fatalf("answer\n%+v\nwant\n%+v", resp, want)
	}

	_, resp, err = transcribe(t, golden(t, "stt_diarized_answer.json"),
		&core.TranscribeRequest{Media: core.MediaInput{Data: []byte("RIFF")}, Diarize: true})
	if err != nil {
		t.Fatal(err)
	}
	want = &core.TranscribeResponse{
		Text: "hello there (laughs) hi", Language: "en", Duration: 12.5,
		Words: []core.TranscribeWord{
			{Word: "hello", Start: 0, End: 0.5, Speaker: "speaker_0"},
			{Word: "there", Start: 0.6, End: 1.0, Speaker: "speaker_0"},
			{Word: "hi", Start: 1.4, End: 12.5, Speaker: "speaker_1"},
		},
		Segments: []core.TranscribeSegment{
			{ID: 0, Start: 0, End: 1.2, Text: "hello there", Speaker: "speaker_0"},
			{ID: 1, Start: 1.4, End: 12.5, Text: "hi", Speaker: "speaker_1"},
		},
		Usage: core.Usage{Units: 12.5, UnitKind: core.UnitSecond, Facts: map[string]string{core.FactDiarize: "true"}},
	}
	if !reflect.DeepEqual(resp, want) {
		t.Fatalf("diarized answer\n%+v\nwant\n%+v", resp, want)
	}

	// The duration is the largest end of any entry, not the last one's.
	_, resp, err = transcribe(t, []byte(`{"text":"a","words":[{"text":"a","start":0,"end":9,"type":"word"},`+
		`{"text":"(music)","start":1,"end":3,"type":"audio_event"}]}`), &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
	if err != nil || resp.Duration != 9 || resp.Usage.Units != 9 || len(resp.Words) != 1 {
		t.Fatalf("%+v, %v", resp, err)
	}

	// A negative time and an answer that is not JSON are bad_output.
	_, _, err = transcribe(t, []byte(`{"text":"a","words":[{"text":"a","start":-1,"end":2,"type":"word"}]}`),
		&core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
	vendorError(t, err, core.ErrBadOutput)
	_, _, err = transcribe(t, []byte(`<html>`), &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
	vendorError(t, err, core.ErrBadOutput)
}

func TestTranscribeMultichannelUnavailable(t *testing.T) {
	stub, resp, err := transcribe(t, []byte(`{"text": "a"}`),
		&core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/a.mp3"}, Multichannel: true})
	var ve *core.VendorError
	if resp != nil || !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != "bobr: elevenlabs cannot transcribe channels apart" {
		t.Fatalf("%+v, %v", resp, err)
	}
	if n := stub.requests(); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

func TestTranscribeEmpty(t *testing.T) {
	_, resp, err := transcribe(t, []byte(`{"text": "", "words": []}`), &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "" || resp.Duration != 0 || resp.Usage.Units != 0 || resp.Usage.UnitKind != core.UnitSecond || resp.Segments != nil {
		t.Fatalf("answer %+v", resp)
	}
}
