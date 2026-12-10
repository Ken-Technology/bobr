// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// deepgramPost posts body to v's path with the Content-Type and Authorization given ("" sends none).
func deepgramPost(t *testing.T, v *Vendor, path, contentType, auth, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

func TestDeepgramListen(t *testing.T) {
	v := Start(t)
	v.Key = "k-dg"
	type speaker struct {
		Speaker *int `json:"speaker"`
	}
	type listenOut struct {
		Metadata struct {
			Duration float64 `json:"duration"`
		} `json:"metadata"`
		Results struct {
			Channels []struct {
				Alternatives []struct {
					Transcript string `json:"transcript"`
					Words      []struct {
						speaker
						Word           string  `json:"word"`
						Start          float64 `json:"start"`
						End            float64 `json:"end"`
						PunctuatedWord string  `json:"punctuated_word"`
					} `json:"words"`
				} `json:"alternatives"`
			} `json:"channels"`
			Utterances []struct {
				speaker
				Start      float64 `json:"start"`
				End        float64 `json:"end"`
				Transcript string  `json:"transcript"`
			} `json:"utterances"`
		} `json:"results"`
	}

	// A URL body, and a raw body, both get the transcript.
	for _, c := range []struct{ contentType, body string }{
		{"application/json", `{"url":"https://example.com/call.mp3"}`},
		{"audio/wav", "RIFF....WAVE"},
	} {
		var out listenOut
		resp, body := deepgramPost(t, v, "/v1/listen?model=nova-3&diarize=true", c.contentType, "Token k-dg", c.body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", c.contentType, resp.StatusCode, body)
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		if out.Metadata.Duration != 12.5 || len(out.Results.Channels) != 1 || len(out.Results.Channels[0].Alternatives) != 1 {
			t.Fatalf("answer %s", body)
		}
		alt := out.Results.Channels[0].Alternatives[0]
		ws, us := alt.Words, out.Results.Utterances
		if alt.Transcript != "hello world" || len(ws) != 2 || len(us) != 2 {
			t.Fatalf("answer %s", body)
		}
		if ws[0].Word != "hello" || ws[0].PunctuatedWord != "Hello" || ws[0].Start != 0 || ws[0].End != 0.5 || ws[0].Speaker == nil || *ws[0].Speaker != 0 ||
			ws[1].Word != "world" || ws[1].PunctuatedWord != "world." || ws[1].Start != 0.6 || ws[1].End != 1.0 || ws[1].Speaker == nil || *ws[1].Speaker != 1 {
			t.Fatalf("words %s", body)
		}
		if us[0].Transcript != "Hello" || us[0].Start != 0 || us[0].End != 0.5 || us[0].Speaker == nil || *us[0].Speaker != 0 ||
			us[1].Transcript != "world." || us[1].Start != 0.6 || us[1].End != 1.0 || us[1].Speaker == nil || *us[1].Speaker != 1 {
			t.Fatalf("utterances %s", body)
		}
	}

	// The key must come as Token: Bearer is refused, in Deepgram's error shape.
	resp, body := deepgramPost(t, v, "/v1/listen", "application/json", "Bearer k-dg", `{"url":"https://example.com/call.mp3"}`)
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), `"err_code":"FAKE_ERROR"`) ||
		!strings.Contains(string(body), `"err_msg":"fake vendor error 401"`) {
		t.Fatalf("bearer: %d %s", resp.StatusCode, body)
	}

	// An empty body, and a JSON body without a url, answer 400.
	for _, c := range []struct{ contentType, body string }{{"audio/wav", ""}, {"application/json", `{"uri":"x"}`}} {
		if resp, body := deepgramPost(t, v, "/v1/listen", c.contentType, "Token k-dg", c.body); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s %q: %d %s", c.contentType, c.body, resp.StatusCode, body)
		}
	}

	// The requests are recorded with their query.
	if got := v.Requests(); len(got) != 5 || got[0].Path != "/v1/listen" || got[0].Query != "model=nova-3&diarize=true" {
		t.Fatalf("requests %+v", got)
	}
}

func TestDeepgramListenMultichannel(t *testing.T) {
	v := Start(t)
	v.Key = "k-dg"
	var out struct {
		Metadata struct {
			Duration float64 `json:"duration"`
			Channels int     `json:"channels"`
		} `json:"metadata"`
		Results struct {
			Channels []struct {
				Alternatives []struct {
					Transcript string `json:"transcript"`
					Words      []struct {
						Word           string `json:"word"`
						PunctuatedWord string `json:"punctuated_word"`
					} `json:"words"`
				} `json:"alternatives"`
			} `json:"channels"`
			Utterances []struct {
				Channel    *int   `json:"channel"`
				Transcript string `json:"transcript"`
			} `json:"utterances"`
		} `json:"results"`
	}
	resp, body := deepgramPost(t, v, "/v1/listen?model=nova-3&multichannel=true", "application/json", "Token k-dg",
		`{"url":"https://example.com/call.mp3"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	chs, us := out.Results.Channels, out.Results.Utterances
	if out.Metadata.Duration != 12.5 || out.Metadata.Channels != 2 || len(chs) != 2 || len(chs[0].Alternatives) != 1 || len(chs[1].Alternatives) != 1 {
		t.Fatalf("answer %s", body)
	}
	a0, a1 := chs[0].Alternatives[0], chs[1].Alternatives[0]
	if a0.Transcript != "hello" || len(a0.Words) != 1 || a0.Words[0].PunctuatedWord != "Hello" ||
		a1.Transcript != "world." || len(a1.Words) != 1 || a1.Words[0].PunctuatedWord != "world." {
		t.Fatalf("channels %s", body)
	}
	if len(us) != 2 || us[0].Channel == nil || *us[0].Channel != 0 || us[0].Transcript != "Hello" ||
		us[1].Channel == nil || *us[1].Channel != 1 || us[1].Transcript != "world." {
		t.Fatalf("utterances %s", body)
	}

	// multichannel=false answers the usual single channel.
	_, body = deepgramPost(t, v, "/v1/listen?model=nova-3&multichannel=false", "application/json", "Token k-dg",
		`{"url":"https://example.com/call.mp3"}`)
	if err := json.Unmarshal(body, &out); err != nil || out.Metadata.Channels != 1 || len(out.Results.Channels) != 1 {
		t.Fatalf("multichannel=false: %s", body)
	}
}

func TestDeepgramSpeak(t *testing.T) {
	v := Start(t)
	v.Key = "k-dg"
	resp, body := deepgramPost(t, v, "/v1/speak?model=aura-2-thalia-en", "application/json", "Token k-dg", `{"text":"héllo"}`)
	if resp.StatusCode != http.StatusOK || len(body) != 1024 || resp.Header.Get("Content-Type") != "audio/mpeg" ||
		resp.Header.Get("dg-char-count") != "5" {
		t.Fatalf("%d %v, %d bytes", resp.StatusCode, resp.Header, len(body))
	}
	// Flux voices' /v2/speak answers the same way.
	resp, body = deepgramPost(t, v, "/v2/speak?model=flux-aria-en&speed=0.8", "application/json", "Token k-dg", `{"text":"héllo"}`)
	if resp.StatusCode != http.StatusOK || len(body) != 1024 || resp.Header.Get("Content-Type") != "audio/mpeg" ||
		resp.Header.Get("dg-char-count") != "5" {
		t.Fatalf("v2: %d %v, %d bytes", resp.StatusCode, resp.Header, len(body))
	}
	again, _ := deepgramPost(t, v, "/v1/speak", "application/json", "Token k-dg", `{"text":"other text"}`)
	if again.Header.Get("dg-char-count") != "10" {
		t.Fatalf("dg-char-count %q", again.Header.Get("dg-char-count"))
	}

	// No text answers 400; a scripted status answers in Deepgram's error shape.
	for _, b := range []string{`{}`, `{"text":""}`, `not json`} {
		if resp, body := deepgramPost(t, v, "/v1/speak", "application/json", "Token k-dg", b); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", b, resp.StatusCode, body)
		}
	}
	v.Script(Reply{Status: http.StatusPaymentRequired})
	resp, body = deepgramPost(t, v, "/v1/speak", "application/json", "Token k-dg", `{"text":"hi"}`)
	if resp.StatusCode != http.StatusPaymentRequired || strings.TrimSpace(string(body)) != `{"err_code":"FAKE_ERROR","err_msg":"fake vendor error 402"}` {
		t.Fatalf("402: %d %s", resp.StatusCode, body)
	}
}
