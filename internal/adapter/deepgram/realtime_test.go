// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func relayOf(t *testing.T, tg core.Target, kind core.RealtimeKind, query string) (*core.RelayPlan, error) {
	t.Helper()
	q, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	return New(nil).Relay(tg, core.RelayRequest{Kind: kind, Query: q})
}

func TestRelayListenV1(t *testing.T) {
	tg := target("https://api.eu.deepgram.com", "nova-3", optOut)
	tg.Headers = map[string]string{"X-Bobr-Hop": "1"}
	plan, err := relayOf(t, tg, core.RealtimeListen, "encoding=linear16&sample_rate=16000&keyterm=Ada&keyterm=Brook&mip_opt_out=false")
	if err != nil {
		t.Fatal(err)
	}
	want := "wss://api.eu.deepgram.com/v1/listen?encoding=linear16&keyterm=Ada&keyterm=Brook&mip_opt_out=true&model=nova-3&sample_rate=16000"
	if plan.URL != want {
		t.Fatalf("URL %s\nwant %s", plan.URL, want)
	}
	if plan.Header.Get("Authorization") != "Token k-dg" || plan.Header.Get("X-Bobr-Hop") != "1" {
		t.Fatalf("header %v", plan.Header)
	}
	if len(plan.PassHeaders) != 1 || plan.PassHeaders[0] != "dg-request-id" || plan.Refused == nil || plan.FirstText != nil {
		t.Fatalf("plan %+v", plan)
	}
	if ve := plan.Refused(429, nil, []byte(`{"err_code":"TOO_MANY","err_msg":"slow down"}`)); ve.Kind != core.ErrRateLimit || ve.Message != "slow down" {
		t.Fatalf("a refused 429: %+v", ve)
	}
}

func TestRelayListenFluxAndKeyHeader(t *testing.T) {
	tg := target("http://127.0.0.1:9", "flux-general-en", nil)
	tg.KeyHeader = "X-Key"
	plan, err := relayOf(t, tg, core.RealtimeListen, "encoding=linear16&sample_rate=16000&eot_threshold=0.7")
	if err != nil {
		t.Fatal(err)
	}
	if plan.URL != "ws://127.0.0.1:9/v2/listen?encoding=linear16&eot_threshold=0.7&model=flux-general-en&sample_rate=16000" {
		t.Fatalf("URL %s", plan.URL)
	}
	if plan.Header.Get("X-Key") != "k-dg" || plan.Header.Get("Authorization") != "" {
		t.Fatalf("header %v", plan.Header)
	}
}

func TestRelayListenBaseURLPath(t *testing.T) {
	plan, err := relayOf(t, target("https://proxy.example.com/deepgram/", "nova-3", nil), core.RealtimeListen, "")
	if err != nil {
		t.Fatal(err)
	}
	if plan.URL != "wss://proxy.example.com/deepgram/v1/listen?model=nova-3" {
		t.Fatalf("URL %s", plan.URL)
	}
	for _, base := range []string{"ftp://example.com", "example.com", "https://"} {
		_, err := relayOf(t, target(base, "nova-3", nil), core.RealtimeListen, "")
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrServer {
			t.Fatalf("base URL %q: err = %v, want server_error", base, err)
		}
	}
}

func TestRelayListenRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		model, query string
		kind         core.ErrorKind
	}{
		"callback":             {"nova-3", "callback=https://example.com/x", core.ErrBadRequest},
		"v1 parameter on flux": {"flux-general-en", "smart_format=true", core.ErrBadRequest},
		"unknown":              {"nova-3", "shout=1", core.ErrBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := relayOf(t, target("https://api.deepgram.com", c.model, nil), core.RealtimeListen, c.query)
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != c.kind || !ve.NotSent {
				t.Fatalf("err = %v, want %s", err, c.kind)
			}
		})
	}
}

func TestRelayClaimWinsAndFailsClosed(t *testing.T) {
	tg := target("https://api.deepgram.com", "nova-3", map[string]string{"mip_opt_out": "false"})
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage(`true`), "tag": json.RawMessage(`"zdr"`)}
	plan, err := relayOf(t, tg, core.RealtimeListen, "mip_opt_out=false")
	if err != nil {
		t.Fatal(err)
	}
	if plan.URL != "wss://api.deepgram.com/v1/listen?mip_opt_out=true&model=nova-3&tag=zdr" || !plan.ExtraBodySent {
		t.Fatalf("URL %s, claim's body sent %v", plan.URL, plan.ExtraBodySent)
	}
	for _, field := range []string{`{"days":0}`, `[1]`, `null`} {
		tg.ExtraBody = map[string]json.RawMessage{"retention": json.RawMessage(field)}
		_, err = relayOf(t, tg, core.RealtimeListen, "")
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy || !ve.NotSent {
			t.Fatalf("claim field %s: err = %v, want privacy_unmet", field, err)
		}
	}
}

// TestRelayRouteModelOnly: a socket dials the route's model, which picks the path and prices the row. A vendor whose
// static query sets model to another one cannot serve a listen or speak socket: unavailable, so the route tries its
// next vendor. A claim that sets model to another one is privacy_unmet. Both refuse before the dial.
func TestRelayRouteModelOnly(t *testing.T) {
	for _, c := range []struct {
		kind  core.RealtimeKind
		model string
	}{{core.RealtimeListen, "nova-3"}, {core.RealtimeListen, "flux-general-en"}, {core.RealtimeSpeak, "aura-2-thalia-en"}} {
		for _, other := range []string{"flux-general-en", "nova-2", "Nova-3", c.model + " "} {
			if other == c.model {
				continue
			}
			_, err := relayOf(t, target("https://api.deepgram.com", c.model, map[string]string{"model": other}), c.kind, "")
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent ||
				ve.Message != "bobr: vendor fake-dg's static query sets model to another value than the route's, the one a deepgram socket dials" {
				t.Errorf("%s on %s with a static model=%q: err = %+v, want unavailable, not sent", c.kind, c.model, other, err)
			}
			tg := target("https://api.deepgram.com", c.model, nil)
			tg.ExtraBody = map[string]json.RawMessage{"model": json.RawMessage(strconv.Quote(other))}
			_, err = relayOf(t, tg, c.kind, "")
			if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy || !ve.NotSent {
				t.Errorf("%s on %s with a claim's model=%q: err = %+v, want privacy_unmet, not sent", c.kind, c.model, other, err)
			}
		}
		plan, err := relayOf(t, target("https://api.deepgram.com", c.model, map[string]string{"tag": "x"}), c.kind, "")
		if err != nil || !strings.Contains(plan.URL, "model="+c.model+"&") {
			t.Errorf("%s on %s: %v, %+v; want the route's model dialed", c.kind, c.model, err, plan)
		}
	}
}

// TestRelayStaticModelSameAsRoute: a vendor whose static query sets model to the route entry's own model, and a
// claim that sets it to the same, serve listen and speak sockets as on a prerecorded call: the dialed, path-picking
// and priced model are the same one, sent once.
func TestRelayStaticModelSameAsRoute(t *testing.T) {
	for _, c := range []struct {
		kind  core.RealtimeKind
		model string
		path  string
	}{
		{core.RealtimeListen, "nova-3", "/v1/listen"},
		{core.RealtimeListen, "flux-general-en", "/v2/listen"},
		{core.RealtimeSpeak, "aura-2-thalia-en", "/v1/speak"},
	} {
		static := target("https://api.deepgram.com", c.model, map[string]string{"model": c.model})
		claim := target("https://api.deepgram.com", c.model, nil)
		claim.ExtraBody = map[string]json.RawMessage{"model": json.RawMessage(strconv.Quote(c.model)), "mip_opt_out": json.RawMessage(`true`)}
		both := target("https://api.deepgram.com", c.model, map[string]string{"model": c.model})
		both.ExtraBody = claim.ExtraBody
		for name, tg := range map[string]core.Target{"static": static, "claim": claim, "static and claim": both} {
			plan, err := relayOf(t, tg, c.kind, "")
			if err != nil {
				t.Errorf("%s on %s, model=%s from the %s: %v", c.kind, c.model, c.model, name, err)
				continue
			}
			u, err := url.Parse(plan.URL)
			if err != nil {
				t.Fatal(err)
			}
			if u.Path != c.path || len(u.Query()["model"]) != 1 || u.Query().Get("model") != c.model {
				t.Errorf("%s on %s, model=%s from the %s: dialed %s, want %s with model=%s once", c.kind, c.model, c.model, name, plan.URL, c.path, c.model)
			}
		}
	}
}

func TestClaimScalar(t *testing.T) {
	for raw, want := range map[string]string{`"a b"`: "a b", `true`: "true", `false`: "false", `0.25`: "0.25", ` 7 `: "7", `1e3`: "1e3"} {
		if got, _, ok := claimScalar(json.RawMessage(raw)); !ok || got != want {
			t.Errorf("claimScalar(%s) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	for _, raw := range []string{`null`, `{}`, `[]`, `"a" "b"`, ``, `tru`} {
		if got, _, ok := claimScalar(json.RawMessage(raw)); ok {
			t.Errorf("claimScalar(%s) = %q, want not ok", raw, got)
		}
	}
}

func TestRelayKindsNotYetCarried(t *testing.T) {
	for _, kind := range []core.RealtimeKind{core.RealtimeSpeak, core.RealtimeAgent, "shout"} {
		if relayKinds[kind] != nil {
			continue // a later change carries it
		}
		_, err := relayOf(t, target("https://api.deepgram.com", "aura-2", nil), kind, "")
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || !ve.NotSent {
			t.Fatalf("%s: err = %v", kind, err)
		}
	}
}

func TestListenMeter(t *testing.T) {
	q := url.Values{"encoding": {"linear16"}, "sample_rate": {"16000"}, "channels": {"2"}, "multichannel": {"true"}}
	m := newListenMeter(q)
	m.Message(true, false, nil, 64000) // 1 second of 16 kHz stereo linear16
	u := m.Usage(9 * time.Second)
	if u.Units != 2 || !u.UnitsCounted || u.UnitKind != core.UnitSecond || u.Facts[core.FactRealtime] != "listen" {
		t.Fatalf("counted: %+v", u)
	}
	m.Message(false, true, []byte(`{"type":"Metadata","request_id":"r","duration":1.5,"channels":2}`), 64)
	if u := m.Usage(9 * time.Second); u.Units != 3 || u.UnitsCounted || len(u.Raw) == 0 {
		t.Fatalf("from Metadata: %+v", u)
	}
	life := newListenMeter(url.Values{"encoding": {"opus"}})
	life.Message(true, false, nil, 1000)
	if u := life.Usage(4 * time.Second); u.Units != 4 || !u.UnitsCounted {
		t.Fatalf("from life: %+v", u)
	}
}

func TestListenMeterEdges(t *testing.T) {
	// Without multichannel, Deepgram mixes the channels into one stream: one second of stereo audio is one second.
	mixed := newListenMeter(url.Values{"encoding": {"mulaw"}, "sample_rate": {"8000"}, "channels": {"2"}})
	mixed.Message(true, false, nil, 16000)
	mixed.Message(false, true, []byte(`{"type":"Results","duration":9}`), 32) // only Metadata counts
	mixed.Message(true, true, []byte(`{"type":"Metadata","duration":9}`), 32) // and only from the vendor
	if u := mixed.Usage(time.Minute); u.Units != 1 || !u.UnitsCounted {
		t.Fatalf("mixed: %+v", u)
	}
	// A Metadata message over 4 KiB still counts; the row keeps no raw copy of it.
	big := newListenMeter(url.Values{})
	msg := []byte(`{"type":"Metadata","duration":2,"pad":"` + strings.Repeat("x", maxMetadataRaw) + `"}`)
	big.Message(false, true, msg, int64(len(msg)))
	if u := big.Usage(time.Minute); u.Units != 2 || u.UnitsCounted || u.Raw != nil {
		t.Fatalf("big Metadata: units %v counted %v raw %d bytes", u.Units, u.UnitsCounted, len(u.Raw))
	}
	// multichannel follows the channels Deepgram's Metadata reports.
	multi := newListenMeter(url.Values{"multichannel": {"true"}})
	multi.Message(false, true, []byte(`{"type":"Metadata","duration":2,"channels":3}`), 48)
	if u := multi.Usage(time.Minute); u.Units != 6 {
		t.Fatalf("multichannel Metadata: %+v", u)
	}
}

func TestRelayListenOnceOnlyParameters(t *testing.T) {
	// A parameter Deepgram takes once is bad_request when it comes twice: bobr meters one value, and Deepgram may
	// read another.
	for name, c := range map[string]struct{ model, query string }{
		"sample_rate on flux": {"flux-general-en", "encoding=linear16&sample_rate=48000&sample_rate=16000"},
		"encoding on flux":    {"flux-general-en", "encoding=linear16&encoding=mulaw&sample_rate=16000"},
		"multichannel":        {"nova-3", "channels=2&multichannel=false&multichannel=true"},
		"channels":            {"nova-3", "channels=1&channels=2&multichannel=true"},
		"mip_opt_out":         {"nova-3", "mip_opt_out=false&mip_opt_out=true"},
		"the same value":      {"nova-3", "sample_rate=16000&sample_rate=16000"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := relayOf(t, target("https://api.deepgram.com", c.model, nil), core.RealtimeListen, c.query)
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || !ve.NotSent {
				t.Fatalf("err = %v, want bad_request", err)
			}
		})
	}
	// The parameters Deepgram documents as repeatable keep every value, in order.
	for model, names := range map[string][]string{
		"nova-3":          {"extra", "keyterm", "keywords", "redact", "replace", "search", "tag"},
		"flux-general-en": {"keyterm", "tag"},
	} {
		caller := url.Values{}
		for _, k := range names {
			caller[k] = []string{"a:1", "b:2"}
		}
		plan, err := relayOf(t, target("https://api.deepgram.com", model, nil), core.RealtimeListen, caller.Encode())
		if err != nil {
			t.Fatalf("%s: %v", model, err)
		}
		u, err := url.Parse(plan.URL)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range names {
			if got := u.Query()[k]; len(got) != 2 || got[0] != "a:1" || got[1] != "b:2" {
				t.Errorf("%s: %s = %q, want both values", model, k, got)
			}
		}
	}
}

func TestListenMeterLinear32AndLifeChannels(t *testing.T) {
	// linear32 is 4 bytes a sample: 60 seconds of 16 kHz audio sent in a 2-second socket are 60 seconds.
	l32 := newListenMeter(url.Values{"encoding": {"linear32"}, "sample_rate": {"16000"}})
	l32.Message(true, false, nil, 60*16000*4)
	if u := l32.Usage(2 * time.Second); u.Units != 60 || !u.UnitsCounted {
		t.Fatalf("linear32: %+v", u)
	}
	// A multichannel socket billed by its life is billed for each channel, as the other two counts are.
	multi := newListenMeter(url.Values{"encoding": {"opus"}, "channels": {"2"}, "multichannel": {"true"}})
	multi.Message(true, false, nil, 1000)
	if u := multi.Usage(10 * time.Second); u.Units != 20 || !u.UnitsCounted {
		t.Fatalf("multichannel life: %+v", u)
	}
	// Without multichannel, Deepgram mixes the channels: the life counts once.
	mixed := newListenMeter(url.Values{"encoding": {"opus"}, "channels": {"2"}})
	if u := mixed.Usage(10 * time.Second); u.Units != 10 || !u.UnitsCounted {
		t.Fatalf("mixed life: %+v", u)
	}
}

func TestListenMeterZeroMetadata(t *testing.T) {
	// A Metadata message that reports 0 seconds is Deepgram's count: a socket that sent no audio and stayed open
	// an hour on KeepAlive is billed 0, not its life.
	zero := newListenMeter(url.Values{"encoding": {"opus"}, "channels": {"2"}, "multichannel": {"true"}})
	msg := []byte(`{"type":"Metadata","request_id":"r","duration":0,"channels":2}`)
	zero.Message(false, true, msg, int64(len(msg)))
	if u := zero.Usage(time.Hour); u.Units != 0 || u.UnitsCounted || string(u.Raw) != string(msg) {
		t.Fatalf("zero Metadata: units %v counted %v raw %s", u.Units, u.UnitsCounted, u.Raw)
	}
	// A Metadata message with a negative duration, or none, is not a count: the socket's life is.
	for _, bad := range []string{`{"type":"Metadata","duration":-1}`, `{"type":"Metadata","channels":1}`, `{"type":"Metadata","duration":"5"}`} {
		m := newListenMeter(url.Values{"encoding": {"opus"}})
		m.Message(false, true, []byte(bad), int64(len(bad)))
		if u := m.Usage(4 * time.Second); u.Units != 4 || !u.UnitsCounted || u.Raw != nil {
			t.Fatalf("%s: %+v", bad, u)
		}
	}
}

// Deepgram may read a parameter's value in other forms than the meter does (multichannel=True as true), and then
// bill another usage than bobr counts. So a metered parameter goes only in the form the meter reads: a socket with
// multichannel=true and two channels bills both channels, and one that sends True is refused before the dial.
func TestRelayQueryMeteredForms(t *testing.T) {
	metadata := []byte(`{"type":"Metadata","duration":60,"channels":2}`)
	plan, err := relayOf(t, target("https://api.deepgram.com", "nova-3", nil), core.RealtimeListen,
		"multichannel=true&channels=2&encoding=linear16&sample_rate=16000")
	if err != nil {
		t.Fatal(err)
	}
	plan.Meter.Message(false, true, metadata, int64(len(metadata)))
	if u := plan.Meter.Usage(time.Minute); u.Units != 120 {
		t.Fatalf("multichannel=true: %v seconds, want 120", u.Units)
	}
	for name, c := range map[string]struct{ model, query string }{
		"multichannel True":        {"nova-3", "multichannel=True&channels=2"},
		"multichannel TRUE":        {"nova-3", "multichannel=TRUE&channels=2"},
		"multichannel 1":           {"nova-3", "multichannel=1"},
		"multichannel empty":       {"nova-3", "multichannel="},
		"encoding LINEAR16":        {"nova-3", "encoding=LINEAR16&sample_rate=16000"},
		"encoding with a space":    {"nova-3", "encoding=linear16%20&sample_rate=16000"},
		"sample_rate with a sign":  {"nova-3", "encoding=linear16&sample_rate=%2B16000"},
		"sample_rate leading zero": {"nova-3", "encoding=linear16&sample_rate=016000"},
		"sample_rate decimal":      {"nova-3", "encoding=linear16&sample_rate=16000.0"},
		"sample_rate too long":     {"nova-3", "encoding=linear16&sample_rate=1600000000"},
		"channels hex":             {"nova-3", "channels=0x2&multichannel=true"},
		"channels empty":           {"nova-3", "channels="},
		"flux encoding":            {"flux-general-en", "encoding=Linear16&sample_rate=16000"},
		"speak encoding":           {"aura-2-thalia-en", "encoding=MP3"},
	} {
		t.Run(name, func(t *testing.T) {
			kind := core.RealtimeListen
			if strings.HasPrefix(c.model, "aura") {
				kind = core.RealtimeSpeak
			}
			_, err := relayOf(t, target("https://api.deepgram.com", c.model, nil), kind, c.query)
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || !ve.NotSent {
				t.Fatalf("err = %+v, want bad_request, not sent", err)
			}
		})
	}
	for _, query := range []string{"multichannel=false&channels=1&encoding=ogg-opus&sample_rate=0", "encoding=amr_wb&sample_rate=8000"} {
		if _, err := relayOf(t, target("https://api.deepgram.com", "nova-3", nil), core.RealtimeListen, query); err != nil {
			t.Errorf("%s: %v", query, err)
		}
	}
	// The vendor's static query is its config: unavailable, so the route tries its next vendor. A claim's field
	// that cannot go in the metered form fails closed as privacy_unmet.
	_, err = relayOf(t, target("https://api.deepgram.com", "nova-3", map[string]string{"multichannel": "True"}), core.RealtimeListen, "")
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent {
		t.Fatalf("a static multichannel=True: %+v", err)
	}
	tg := target("https://api.deepgram.com", "nova-3", nil)
	tg.ExtraBody = map[string]json.RawMessage{"sample_rate": json.RawMessage(`16000.0`)}
	if _, err := relayOf(t, tg, core.RealtimeListen, ""); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy || !ve.NotSent {
		t.Fatalf("a claim's sample_rate 16000.0: %+v", err)
	}
}

// A live socket with diarize=true carries the fact diarize, as a prerecorded transcription does, so a price's
// diarize=true rule bills it: Deepgram told the speakers apart on the live audio too.
func TestListenMeterDiarizeFact(t *testing.T) {
	for _, c := range []struct {
		query  string
		static map[string]string
		want   string
	}{
		{"diarize=true&encoding=linear16&sample_rate=16000", nil, "true"},
		{"diarize=false", nil, ""},
		{"", nil, ""},
		{"", map[string]string{"diarize": "true"}, "true"}, // the static query is sent too
	} {
		plan, err := relayOf(t, target("https://api.deepgram.com", "nova-3", c.static), core.RealtimeListen, c.query)
		if err != nil {
			t.Fatal(err)
		}
		u := plan.Meter.Usage(time.Minute)
		if err := core.ValidFacts(u.Facts); err != nil || u.Facts[core.FactDiarize] != c.want || u.Facts[core.FactRealtime] != "listen" {
			t.Errorf("%q %v: facts %v (%v), want diarize %q", c.query, c.static, u.Facts, err, c.want)
		}
	}
	var ve *core.VendorError
	if _, err := relayOf(t, target("https://api.deepgram.com", "nova-3", nil), core.RealtimeListen, "diarize=True"); !errors.As(err, &ve) ||
		ve.Kind != core.ErrBadRequest {
		t.Fatalf("diarize=True: %+v, want bad_request", err)
	}
}
