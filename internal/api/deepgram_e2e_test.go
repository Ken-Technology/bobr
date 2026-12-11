// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// dgSetup starts bobr and a fake vendor that demands key k-dg, and registers vendor fake-dg (adapter
// deepgram, static query mip_opt_out=true) and group support.
func dgSetup(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fake := fakevendor.Start(t)
	fake.Key = "k-dg"
	srv.MustCLI(t, "vendor", "add", "fake-dg", "--adapter", "deepgram", "--base-url", fake.URL, "--query", "mip_opt_out=true")
	srv.MustCLI(t, "vendor", "key", "set", "fake-dg", "--value", "k-dg")
	srv.MustCLI(t, "group", "add", "support")
	return srv, fake
}

// dgFakeRequest is one request as the fake vendor's GET /_fake/requests lists it.
type dgFakeRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   string            `json:"query"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

// dgFakeRequests reads the fake vendor's request log over its control route.
func dgFakeRequests(t *testing.T, fake *fakevendor.Vendor) []dgFakeRequest {
	t.Helper()
	resp, err := http.Get(fake.URL + "/_fake/requests")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out struct {
		Requests []dgFakeRequest `json:"requests"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return out.Requests
}

// dgOneRow returns the one ledger row of the call resp answered.
func dgOneRow(t *testing.T, srv *servertest.Server, resp *http.Response) core.CallRow {
	t.Helper()
	r, body := srv.Do(t, "GET", "/admin/v1/calls/"+resp.Header.Get(core.HeaderCallID), "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("get call: %d %s", r.StatusCode, body)
	}
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Attempts) != 1 {
		t.Fatalf("attempts %s (%v)", body, err)
	}
	return out.Attempts[0]
}

// dgQuery parses a raw query, failing the test when it is not one.
func dgQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatalf("query %q: %v", raw, err)
	}
	return q
}

func TestDeepgramTranscriptionByURL(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "model", "add", "nova-x", "--type", "transcription", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "price", "set", "nova-x", "--per-unit", "0.0001", "--unit-kind", "second")
	srv.MustCLI(t, "op", "add", "call.dg", "--group", "support", "--type", "transcription", "--model", "nova-x")

	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", `{"url": "https://example.com/call.mp3", "model": "any", "diarize": true}`,
		core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-dg" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), raw)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Text != "hello world" {
		t.Fatalf("answer %s (%v)", raw, err)
	}

	// The fake got the URL to fetch itself: bobr fetched nothing and sent no bytes.
	got := dgFakeRequests(t, fake)
	if len(got) != 1 {
		t.Fatalf("the fake got %d requests", len(got))
	}
	q := dgQuery(t, got[0].Query)
	if got[0].Method != "POST" || got[0].Path != "/v1/listen" || q.Get("model") != "nova-3" || q.Get("diarize") != "true" ||
		q.Get("mip_opt_out") != "true" || q.Get("utterances") != "true" || q.Get("smart_format") != "true" {
		t.Fatalf("the fake got %s %s?%s", got[0].Method, got[0].Path, got[0].Query)
	}
	if got[0].Headers["Authorization"] != "Token k-dg" || string(got[0].Body) != `{"url":"https://example.com/call.mp3"}` {
		t.Fatalf("the fake got headers %v, body %s", got[0].Headers, got[0].Body)
	}

	row := dgOneRow(t, srv, resp)
	if row.Type != core.TypeTranscription || row.Status != "ok" || row.Vendor != "fake-dg" || row.Usage.Units != 12.5 ||
		row.Usage.UnitKind != core.UnitSecond || row.Usage.UnitsCounted || row.CostUSD != 0.00125 || row.Usage.Facts["diarize"] != "true" {
		t.Fatalf("row = %+v", row)
	}

	// verbose_json carries the diarized segments and words.
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions",
		`{"url": "https://example.com/call.mp3", "diarize": true, "response_format": "verbose_json"}`, core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `{"id":1,"start":0.6,"end":1,"text":"world.","speaker":"1"}`) ||
		!strings.Contains(string(raw), `{"word":"Hello","start":0,"end":0.5,"speaker":"0"}`) {
		t.Fatalf("verbose: %d %s", resp.StatusCode, raw)
	}
}

func TestDeepgramSpeech(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "model", "add", "aura-x", "--type", "speech", "--tier", "fake-dg=aura-2")
	srv.MustCLI(t, "price", "set", "aura-x", "--per-unit", "0.00005", "--unit-kind", "character")
	srv.MustCLI(t, "op", "add", "call.dgvoice", "--group", "support", "--type", "speech", "--model", "aura-x")

	resp, raw := srv.Do(t, "POST", "/v1/audio/speech",
		`{"model": "any", "input": "Hello there, this is a test.", "voice": "aura-2-thalia-en"}`, core.HeaderOperation, "call.dgvoice")
	if resp.StatusCode != http.StatusOK || len(raw) != 1024 || resp.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("status %d, %d bytes, headers %v", resp.StatusCode, len(raw), resp.Header)
	}
	got := dgFakeRequests(t, fake)
	if len(got) != 1 {
		t.Fatalf("the fake got %d requests", len(got))
	}
	q := dgQuery(t, got[0].Query)
	if got[0].Path != "/v1/speak" || q.Get("model") != "aura-2-thalia-en" || q.Get("encoding") != "mp3" || q.Get("mip_opt_out") != "true" ||
		got[0].Headers["Authorization"] != "Token k-dg" || got[0].Headers["Accept"] != "*/*" || string(got[0].Body) != `{"text":"Hello there, this is a test."}` {
		t.Fatalf("the fake got %s?%s, headers %v, body %s", got[0].Path, got[0].Query, got[0].Headers, got[0].Body)
	}

	// Billed by dg-char-count, not counted by bobr.
	row := dgOneRow(t, srv, resp)
	if row.Type != core.TypeSpeech || row.Status != "ok" || row.Usage.Units != 28 || row.Usage.UnitKind != core.UnitCharacter ||
		row.Usage.UnitsCounted || row.CostUSD != 0.0014 || row.Usage.Facts["voice"] != "aura-2-thalia-en" {
		t.Fatalf("row = %+v", row)
	}

	// A flux voice goes to /v2/speak with the same headers, and the speed goes in the query.
	resp, raw = srv.Do(t, "POST", "/v1/audio/speech", `{"input": "Hi", "voice": "flux-aria-en", "speed": 0.8}`, core.HeaderOperation, "call.dgvoice")
	if resp.StatusCode != http.StatusOK || len(raw) != 1024 {
		t.Fatalf("flux: status %d, %d bytes", resp.StatusCode, len(raw))
	}
	got = dgFakeRequests(t, fake)
	if len(got) != 2 {
		t.Fatalf("the fake got %d requests", len(got))
	}
	q = dgQuery(t, got[1].Query)
	if got[1].Method != "POST" || got[1].Path != "/v2/speak" || q.Get("model") != "flux-aria-en" || q.Get("speed") != "0.8" ||
		q.Get("encoding") != "mp3" || q.Get("mip_opt_out") != "true" || got[1].Headers["Accept"] != "*/*" || got[1].Headers["Authorization"] != "Token k-dg" {
		t.Fatalf("flux: the fake got %s %s?%s, headers %v", got[1].Method, got[1].Path, got[1].Query, got[1].Headers)
	}

	// voice_settings: Deepgram takes none, so the call fails unavailable before any vendor call.
	resp, raw = srv.Do(t, "POST", "/v1/audio/speech", `{"input": "Hi", "voice": "aura-2-thalia-en", "voice_settings": {"stability": 0.5}}`,
		core.HeaderOperation, "call.dgvoice")
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(raw), "unavailable") {
		t.Fatalf("voice_settings: %d %s", resp.StatusCode, raw)
	}
	if n := len(dgFakeRequests(t, fake)); n != 2 {
		t.Fatalf("voice_settings: the fake got %d requests, want 2", n)
	}
}

// TestDeepgramRefusalLeavesTheCircuitClosed: a call Deepgram cannot serve is refused before anything is sent, so
// however often a caller sends one, the vendor's circuit stays closed for the plain calls on the same model.
func TestDeepgramRefusalLeavesTheCircuitClosed(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "model", "add", "aura-x", "--type", "speech", "--tier", "fake-dg=aura-2")
	srv.MustCLI(t, "price", "set", "aura-x", "--per-unit", "0.00005", "--unit-kind", "character")
	srv.MustCLI(t, "op", "add", "call.dgvoice", "--group", "support", "--type", "speech", "--model", "aura-x")

	for i := range 6 {
		resp, raw := srv.Do(t, "POST", "/v1/audio/speech", `{"input": "Hi", "voice": "aura-2-thalia-en", "voice_settings": {"stability": 0.5}}`,
			core.HeaderOperation, "call.dgvoice")
		if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(raw), "unavailable") {
			t.Fatalf("voice_settings call %d: %d %s", i+1, resp.StatusCode, raw)
		}
	}
	resp, raw := srv.Do(t, "POST", "/v1/audio/speech", `{"input": "Hi", "voice": "aura-2-thalia-en"}`, core.HeaderOperation, "call.dgvoice")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-dg" {
		t.Fatalf("plain call after the refusals: %d %s", resp.StatusCode, raw)
	}
	if n := len(dgFakeRequests(t, fake)); n != 1 {
		t.Fatalf("the fake got %d requests, want 1", n)
	}
}

func TestDeepgramWrongTypeRefused(t *testing.T) {
	srv, _ := dgSetup(t)
	_, stderr, code := srv.CLI(t, "model", "add", "emb-x", "--type", "embedding", "--tier", "fake-dg=nova-3")
	if code == 0 || !strings.Contains(stderr, "adapter deepgram") || !strings.Contains(stderr, "embedding") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestDeepgramMultichannelByURL(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "model", "add", "nova-x", "--type", "transcription", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "price", "set", "nova-x", "--per-unit", "0.0001", "--unit-kind", "second")
	srv.MustCLI(t, "op", "add", "call.dg", "--group", "support", "--type", "transcription", "--model", "nova-x")
	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions",
		`{"url": "https://example.com/call.mp3", "multichannel": true, "response_format": "verbose_json"}`, core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		Text     string                   `json:"text"`
		Channels []core.TranscribeChannel `json:"channels"`
		Segments []core.TranscribeSegment `json:"segments"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Text != "hello\nworld." || len(out.Channels) != 2 ||
		out.Channels[1].Channel != 1 || out.Channels[1].Text != "world." || len(out.Segments) != 2 ||
		out.Segments[0].Channel == nil || *out.Segments[0].Channel != 0 || out.Segments[1].Channel == nil || *out.Segments[1].Channel != 1 {
		t.Fatalf("answer %s (%v)", raw, err)
	}
	if !strings.Contains(string(raw), `"channel":0`) || !strings.Contains(string(raw), `"channel":1`) {
		t.Fatalf("answer %s", raw)
	}
	got := dgFakeRequests(t, fake)
	if len(got) != 1 {
		t.Fatalf("the fake got %d requests", len(got))
	}
	q := dgQuery(t, got[0].Query)
	if q.Get("multichannel") != "true" || q.Get("utterances") != "true" || string(got[0].Body) != `{"url":"https://example.com/call.mp3"}` {
		t.Fatalf("the fake got %s %s", got[0].Query, got[0].Body)
	}
	// Deepgram bills each channel's audio: 12.5 seconds times 2 channels.
	if row := dgOneRow(t, srv, resp); row.Usage.Units != 25 || row.CostUSD != 0.0025 {
		t.Fatalf("row %+v", row)
	}

	// json answers the joined text only, and text the joined text as is.
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions",
		`{"url": "https://example.com/call.mp3", "multichannel": true}`, core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"text":"hello\nworld."}` {
		t.Fatalf("json: %d %q", resp.StatusCode, raw)
	}
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions",
		`{"url": "https://example.com/call.mp3", "multichannel": true, "response_format": "text"}`, core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusOK || string(raw) != "hello\nworld." {
		t.Fatalf("text: %d %q", resp.StatusCode, raw)
	}

	// A single-channel call answers no channels.
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions",
		`{"url": "https://example.com/call.mp3", "response_format": "verbose_json"}`, core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), `"channel`) {
		t.Fatalf("single channel: %d %s", resp.StatusCode, raw)
	}

	// multichannel must be a boolean.
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions",
		`{"url": "https://example.com/call.mp3", "multichannel": "yes"}`, core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "multichannel must be true or false") {
		t.Fatalf("bad multichannel: %d %s", resp.StatusCode, raw)
	}
}

// TestDeepgramMeteredForms: Deepgram reads multichannel and diarize in any case (True as true) and bills what it
// reads, so a vendor whose static query sets either in another form is refused when it is written, and a caller's
// multipart multichannel=True and diarize=TRUE go to Deepgram as true and are metered as such.
func TestDeepgramMeteredForms(t *testing.T) {
	srv, fake := dgSetup(t)
	for _, q := range []string{"multichannel=True", "diarize=TRUE"} {
		_, stderr, code := srv.CLI(t, "vendor", "add", "fake-dg-upper", "--adapter", "deepgram", "--base-url", fake.URL, "--query", q)
		if k, _, _ := strings.Cut(q, "="); code == 0 || !strings.Contains(stderr, "query."+k+": must be true or false, the form bobr meters") {
			t.Fatalf("%s: exit %d, stderr %q", q, code, stderr)
		}
	}

	srv.MustCLI(t, "model", "add", "nova-x", "--type", "transcription", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "price", "set", "nova-x", "--per-unit", "0.0001", "--unit-kind", "second")
	srv.MustCLI(t, "op", "add", "call.dg", "--group", "support", "--type", "transcription", "--model", "nova-x")
	body, ct := audioForm(t, "call.wav", "audio/wav", []byte("RIFF-fake-audio"), "multichannel", "True", "diarize", "TRUE")
	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", ct, core.HeaderOperation, "call.dg")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"text":"hello\nworld."}` {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	got := dgFakeRequests(t, fake)
	if len(got) != 1 {
		t.Fatalf("the fake got %d requests", len(got))
	}
	if q := dgQuery(t, got[0].Query); q.Get("multichannel") != "true" || q.Get("diarize") != "true" {
		t.Fatalf("the fake got %s", got[0].Query)
	}
	// 12.5 seconds times 2 channels, diarized.
	if row := dgOneRow(t, srv, resp); row.Usage.Units != 25 || row.Usage.Facts["diarize"] != "true" {
		t.Fatalf("row %+v", row)
	}
}

func TestDeepgramMipOptOutClaim(t *testing.T) {
	srv := servertest.Start(t)
	fake := fakevendor.Start(t)
	fake.Key = "k-dg"
	srv.MustCLI(t, "vendor", "add", "fake-dg", "--adapter", "deepgram", "--base-url", fake.URL)
	srv.MustCLI(t, "vendor", "key", "set", "fake-dg", "--value", "k-dg")
	srv.MustCLI(t, "set", "vendor", "fake-dg", "--patch",
		`{"privacy":{"no_training":"request","request":{"body":{"mip_opt_out":true}}}}`, "--reason", "mip_opt_out on request")
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "model", "add", "nova-x", "--type", "transcription", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "op", "add", "call.dg", "--group", "support", "--type", "transcription", "--model", "nova-x")
	body := `{"url": "https://example.com/call.mp3"}`
	if resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", body, core.HeaderOperation, "call.dg",
		core.HeaderPrivacy, "no-training"); resp.StatusCode != http.StatusOK {
		t.Fatalf("with the need: %d %s", resp.StatusCode, raw)
	}
	if resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", body, core.HeaderOperation, "call.dg"); resp.StatusCode != http.StatusOK {
		t.Fatalf("without: %d %s", resp.StatusCode, raw)
	}
	got := dgFakeRequests(t, fake)
	if len(got) != 2 || dgQuery(t, got[0].Query).Get("mip_opt_out") != "true" || dgQuery(t, got[1].Query).Has("mip_opt_out") {
		t.Fatalf("the fake got %+v", got)
	}

	// A static query that contradicts the claim fails the no-training call closed: nothing more reaches the fake.
	srv.MustCLI(t, "set", "vendor", "fake-dg", "--patch", `{"query":{"mip_opt_out":"false"}}`, "--reason", "contradict the claim")
	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", body, core.HeaderOperation, "call.dg", core.HeaderPrivacy, "no-training")
	if resp.StatusCode == http.StatusOK || !strings.Contains(string(raw), "which a privacy claim sets to another value") {
		t.Fatalf("contradicted: %d %s", resp.StatusCode, raw)
	}
	if row := dgOneRow(t, srv, resp); row.ErrorKind != core.ErrPrivacy {
		t.Fatalf("row %+v", row)
	}
	if got := dgFakeRequests(t, fake); len(got) != 2 {
		t.Fatalf("the fake got %d requests", len(got))
	}
}
