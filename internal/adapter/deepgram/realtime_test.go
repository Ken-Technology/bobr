// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"errors"
	"net/url"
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
			if !errors.As(err, &ve) || ve.Kind != c.kind {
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
	if plan.URL != "wss://api.deepgram.com/v1/listen?mip_opt_out=true&model=nova-3&tag=zdr" {
		t.Fatalf("URL %s", plan.URL)
	}
	for _, field := range []string{`{"days":0}`, `[1]`, `null`} {
		tg.ExtraBody = map[string]json.RawMessage{"retention": json.RawMessage(field)}
		_, err = relayOf(t, tg, core.RealtimeListen, "")
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
			t.Fatalf("claim field %s: err = %v, want privacy_unmet", field, err)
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
	for _, kind := range []core.RealtimeKind{core.RealtimeSpeak, core.RealtimeAgent} {
		if relayKinds[kind] != nil {
			continue // a later change carries it
		}
		_, err := relayOf(t, target("https://api.deepgram.com", "aura-2", nil), kind, "")
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest {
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
