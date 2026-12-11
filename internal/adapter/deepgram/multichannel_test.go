// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestListenMultichannel(t *testing.T) {
	srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_multichannel_answer.json"))
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}, Multichannel: true}
	out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", nil), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := srv.one(t); got.RawQuery != "model=nova-3&multichannel=true&smart_format=true&utterances=true" ||
		string(got.Body) != `{"url":"https://example.com/call.mp3"}` {
		t.Fatalf("got %s %s", got.RawQuery, got.Body)
	}
	zero, one := 0, 1
	want := &core.TranscribeResponse{
		Text: "hello\nworld.", Language: "en", Duration: 12.5,
		Channels: []core.TranscribeChannel{
			{Channel: 0, Text: "hello", Language: "en", Words: []core.TranscribeWord{{Word: "Hello", Start: 0, End: 0.5}}},
			{Channel: 1, Text: "world.", Words: []core.TranscribeWord{{Word: "world.", Start: 0.6, End: 1}}},
		},
		Segments: []core.TranscribeSegment{
			{ID: 0, Start: 0, End: 0.5, Text: "Hello", Channel: &zero},
			{ID: 1, Start: 0.6, End: 1, Text: "world.", Channel: &one},
		},
		Usage: core.Usage{Units: 25, UnitKind: core.UnitSecond},
	}
	if !reflect.DeepEqual(out, want) {
		g, _ := json.Marshal(out)
		w, _ := json.Marshal(want)
		t.Fatalf("answer\n %s\nwant\n %s", g, w)
	}
}

func TestListenMultichannelDiarized(t *testing.T) {
	srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_multichannel_answer.json"))
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}, Multichannel: true, Diarize: true}
	out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", nil), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := srv.one(t); got.RawQuery != "diarize=true&model=nova-3&multichannel=true&smart_format=true&utterances=true" {
		t.Fatalf("query %s", got.RawQuery)
	}
	// A diarized multichannel answer tags each segment with its channel and its speaker.
	if len(out.Segments) != 2 || out.Segments[1].Speaker != "0" || out.Segments[1].Channel == nil || *out.Segments[1].Channel != 1 ||
		out.Usage.Facts[core.FactDiarize] != "true" || out.Usage.Units != 25 || len(out.Words) != 0 {
		g, _ := json.Marshal(out)
		t.Fatalf("answer %s", g)
	}
}

func TestListenMultichannelStaticQuery(t *testing.T) {
	// A static multichannel=true makes Deepgram answer, and bill, each channel even when the request did not ask:
	// the answer and the units follow what was sent, so no channel's text is dropped.
	srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_multichannel_answer.json"))
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}}
	out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", map[string]string{"multichannel": "true"}), req)
	if err != nil {
		t.Fatal(err)
	}
	if out.Usage.Units != 25 || out.Text != "hello\nworld." || len(out.Channels) != 2 || len(out.Words) != 0 {
		g, _ := json.Marshal(out)
		t.Fatalf("answer %s", g)
	}

	// A static query that turns multichannel off would mix the channels: a multichannel request is unavailable, and
	// nothing is sent.
	srv = newRecorder(t, 200, jsonHead(), golden(t, "listen_multichannel_answer.json"))
	req = &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}, Multichannel: true}
	_, err = New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", map[string]string{"multichannel": "false"}), req)
	if ve := vendorError(t, err); ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != "bobr: vendor fake-dg's static query turns multichannel off" {
		t.Fatalf("multichannel=false: %+v", ve)
	}
	srv.none(t)
}

func TestListenMeteredForms(t *testing.T) {
	// Deepgram reads a boolean in any case: multichannel=True splits and bills every channel, and diarize=TRUE
	// bills diarization. The meter reads only true, so a static query or a privacy claim that sets either in
	// another form is refused before any call, and the meter never counts less than Deepgram bills.
	staticMsg := func(k string) string {
		return "bobr: vendor fake-dg's static query sets " + k + " in a form bobr does not meter; it must be true or false"
	}
	claimMsg := func(k string) string {
		return "bobr: the privacy claim's field " + k + " must be true or false, the form bobr meters: the call was not sent"
	}
	for _, c := range []struct {
		static map[string]string
		claim  map[string]json.RawMessage
		multi  bool // the request asks for multichannel
		kind   core.ErrorKind
		msg    string
	}{
		{static: map[string]string{"multichannel": "True"}, kind: core.ErrUnavailable, msg: staticMsg("multichannel")},
		{static: map[string]string{"multichannel": "True"}, multi: true, kind: core.ErrUnavailable, msg: staticMsg("multichannel")},
		{static: map[string]string{"multichannel": "1"}, kind: core.ErrUnavailable, msg: staticMsg("multichannel")},
		{static: map[string]string{"multichannel": "0"}, multi: true, kind: core.ErrUnavailable, msg: staticMsg("multichannel")},
		{static: map[string]string{"diarize": "TRUE"}, kind: core.ErrUnavailable, msg: staticMsg("diarize")},
		{claim: map[string]json.RawMessage{"multichannel": json.RawMessage(`"True"`)}, kind: core.ErrPrivacy, msg: claimMsg("multichannel")},
		{claim: map[string]json.RawMessage{"diarize": json.RawMessage(`"TRUE"`)}, kind: core.ErrPrivacy, msg: claimMsg("diarize")},
	} {
		srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_multichannel_answer.json"))
		tg := target(srv.URL, "nova-3", c.static)
		tg.ExtraBody = c.claim
		req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}, Multichannel: c.multi}
		out, err := New(srv.Client()).Transcribe(context.Background(), tg, req)
		if err == nil {
			// Deepgram answered 2 channels of 12.5 seconds: it bills 25 seconds, and diarization when asked.
			t.Fatalf("static %v claim %s: sent %s and metered %v units, facts %v", c.static, c.claim, srv.one(t).RawQuery, out.Usage.Units, out.Usage.Facts)
		}
		if ve := vendorError(t, err); ve.Kind != c.kind || !ve.NotSent || ve.Message != c.msg {
			t.Fatalf("static %v claim %s: %+v", c.static, c.claim, ve)
		}
		srv.none(t)
	}

	// A claim in the form the meter reads is sent and metered: a JSON boolean, or the string true.
	srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_multichannel_answer.json"))
	tg := target(srv.URL, "nova-3", nil)
	tg.ExtraBody = map[string]json.RawMessage{"multichannel": json.RawMessage("true"), "diarize": json.RawMessage(`"true"`)}
	out, err := New(srv.Client()).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}})
	if err != nil || out.Usage.Units != 25 || out.Usage.Facts[core.FactDiarize] != "true" {
		t.Fatalf("canonical claim: %+v (%v)", out, err)
	}
}

func TestVendorStaticQueryMeteredForms(t *testing.T) {
	// A deepgram vendor whose static query sets diarize or multichannel in a form the meters do not read is
	// refused when it is written.
	spec := func(query string) json.RawMessage {
		return json.RawMessage(`{"adapter": "deepgram", "base_url": "https://api.deepgram.com", "query": ` + query + `}`)
	}
	for _, c := range []struct{ query, problem string }{
		{`{"multichannel": "True"}`, "query.multichannel: must be true or false, the form bobr meters"},
		{`{"diarize": "TRUE"}`, "query.diarize: must be true or false, the form bobr meters"},
		{`{"multichannel": "1"}`, "query.multichannel: must be true or false, the form bobr meters"},
	} {
		if _, err := core.DecodeSpec(core.KindVendor, spec(c.query)); err == nil || !strings.Contains(err.Error(), c.problem) {
			t.Fatalf("%s: %v", c.query, err)
		}
	}
	// The meters' forms pass, and so do parameters a prerecorded meter does not read: a live socket refuses an
	// encoding in another form when it opens.
	if _, err := core.DecodeSpec(core.KindVendor, spec(`{"multichannel": "true", "diarize": "false", "mip_opt_out": "True", "encoding": "LINEAR16"}`)); err != nil {
		t.Fatal(err)
	}
}

func TestListenMultichannelFirstChannelEmpty(t *testing.T) {
	// A multichannel answer fails only when no channel holds a transcript: a first channel with none is empty text.
	srv := newRecorder(t, 200, jsonHead(), []byte(`{"metadata": {"duration": 2}, "results": {"channels": [
		{"alternatives": []}, {"alternatives": [{"transcript": "world."}]}]}}`))
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}, Multichannel: true}
	out, err := New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", nil), req)
	if err != nil || out.Text != "\nworld." || len(out.Channels) != 2 || out.Channels[0].Text != "" || out.Usage.Units != 4 {
		g, _ := json.Marshal(out)
		t.Fatalf("answer %s (%v)", g, err)
	}

	srv = newRecorder(t, 200, jsonHead(), []byte(`{"metadata": {"duration": 2}, "results": {"channels": [{"alternatives": []}, {"alternatives": []}]}}`))
	out, err = New(srv.Client()).Transcribe(context.Background(), target(srv.URL, "nova-3", nil), req)
	if ve := vendorError(t, err); ve.Kind != core.ErrBadOutput || out == nil || out.Usage.Units != 4 {
		t.Fatalf("no transcript: %+v %+v", out, ve)
	}
}

func TestPrivacyRequestFieldsAsQuery(t *testing.T) {
	if !core.SendsPrivacyRequest("deepgram") {
		t.Fatal("deepgram does not declare privacy request fields")
	}
	srv := newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
	tg := target(srv.URL, "nova-3", map[string]string{"smart_format": "false"})
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage("true"), "tag": json.RawMessage(`"a b"`),
		"model": json.RawMessage(`"nova-3"`), "smart_format": json.RawMessage("false"), "rate": json.RawMessage(" 1.5 ")}
	tg.Headers = map[string]string{"X-Claim": "on"}
	req := &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/a.mp3"}}
	if _, err := New(srv.Client()).Transcribe(context.Background(), tg, req); err != nil {
		t.Fatal(err)
	}
	got := srv.one(t)
	// The claim adds its fields; one the static query or bobr already set to the same value is sent once.
	if got.RawQuery != "mip_opt_out=true&model=nova-3&rate=1.5&smart_format=false&tag=a+b" || got.Header.Get("X-Claim") != "on" {
		t.Fatalf("query %q headers %v", got.RawQuery, got.Header)
	}

	// The same value in other text is the same value: a boolean in any case, a number by its value. The query's
	// text is sent, once.
	for _, c := range []struct {
		static map[string]string
		field  string
		value  string
		query  string
	}{
		{map[string]string{"x": "1"}, "x", "1.0", "x=1"},
		{map[string]string{"x": "1.0"}, "x", "1", "x=1.0"},
		{map[string]string{"x": "250"}, "x", "2.5e2", "x=250"},
		{map[string]string{"x": "-0"}, "x", "0", "x=-0"},
		{map[string]string{"mip_opt_out": "True"}, "mip_opt_out", "true", "mip_opt_out=True"},
		{map[string]string{"mip_opt_out": "FALSE"}, "mip_opt_out", "false", "mip_opt_out=FALSE"},
	} {
		srv = newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
		tg = target(srv.URL, "nova-3", c.static)
		tg.ExtraBody = map[string]json.RawMessage{c.field: json.RawMessage(c.value)}
		if _, err := New(srv.Client()).Transcribe(context.Background(), tg, req); err != nil {
			t.Fatalf("%v %s=%s: %v", c.static, c.field, c.value, err)
		}
		got, err := url.ParseQuery(srv.one(t).RawQuery)
		if err != nil || len(got[c.field]) != 1 || c.field+"="+got.Get(c.field) != c.query {
			t.Fatalf("%v %s=%s: sent %v (%v)", c.static, c.field, c.value, got, err)
		}
	}

	// A claim field the static query, or bobr's own parameters, set to another value fails closed: nothing is sent.
	// Only a boolean ignores case, and only a JSON number compares by value.
	for _, c := range []struct {
		static map[string]string
		field  string
		value  string
	}{
		{map[string]string{"mip_opt_out": "false"}, "mip_opt_out", "true"},
		{map[string]string{"mip_opt_out": "1"}, "mip_opt_out", "true"},
		{map[string]string{"mip_opt_out": "yes"}, "mip_opt_out", "true"},
		{map[string]string{"x": "2"}, "x", "1"},
		{map[string]string{"x": "0x10"}, "x", "16"},
		{map[string]string{"x": "+1"}, "x", "1"},
		{map[string]string{"x": "1/1"}, "x", "1"},
		{map[string]string{"x": "1 "}, "x", "1"},
		{map[string]string{"x": "12345678901234567891"}, "x", "12345678901234567890"},
		{map[string]string{"tag": "A"}, "tag", `"a"`},
		{map[string]string{"tag": "1.0"}, "tag", `"1"`},
		{map[string]string{"tag": "True"}, "tag", `"true"`},
		{nil, "model", `"other"`},
		{nil, "smart_format", "false"},
		{nil, "smart_format", `"TRUE"`},
	} {
		srv = newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
		tg = target(srv.URL, "nova-3", c.static)
		tg.ExtraBody = map[string]json.RawMessage{c.field: json.RawMessage(c.value)}
		_, err := New(srv.Client()).Transcribe(context.Background(), tg, req)
		if ve := vendorError(t, err); ve.Kind != core.ErrPrivacy ||
			ve.Message != "bobr: the query sets "+c.field+", which a privacy claim sets to another value: the call was not sent" {
			t.Fatalf("%v %s=%s: %+v", c.static, c.field, c.value, ve)
		}
		srv.none(t)
	}

	for _, bad := range []string{`{"x":1}`, `[1]`, `null`} {
		srv = newRecorder(t, 200, jsonHead(), golden(t, "listen_answer.json"))
		tg = target(srv.URL, "nova-3", nil)
		tg.ExtraBody = map[string]json.RawMessage{"bad": json.RawMessage(bad)}
		_, err := New(srv.Client()).Transcribe(context.Background(), tg, req)
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy ||
			ve.Message != "bobr: a deepgram request claim's body field bad must be a string, number or boolean: the call was not sent" {
			t.Fatalf("%s: %v", bad, err)
		}
		srv.none(t)
	}
}

func TestSpeakPrivacyRequestFields(t *testing.T) {
	srv := newRecorder(t, 200, mp3Head("2"), []byte("ID3"))
	tg := target(srv.URL, "aura-2", nil)
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage("true")}
	if _, err := New(srv.Client()).Speak(context.Background(), tg, &core.SpeakRequest{Input: "Hi", MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if got := srv.one(t); got.Path != "/v1/speak" || got.RawQuery != "encoding=mp3&mip_opt_out=true&model=aura-2" {
		t.Fatalf("got %s?%s", got.Path, got.RawQuery)
	}

	// A claim cannot change the model, nor so the path: another value fails closed.
	srv = newRecorder(t, 200, mp3Head("2"), []byte("ID3"))
	tg = target(srv.URL, "aura-2", nil)
	tg.ExtraBody = map[string]json.RawMessage{"model": json.RawMessage(`"flux-x"`)}
	_, err := New(srv.Client()).Speak(context.Background(), tg, &core.SpeakRequest{Input: "Hi", MaxBytes: 1 << 20})
	if ve := vendorError(t, err); ve.Kind != core.ErrPrivacy {
		t.Fatalf("model field: %+v", ve)
	}
	srv.none(t)

	srv = newRecorder(t, 200, mp3Head("2"), []byte("ID3"))
	tg = target(srv.URL, "aura-2", nil)
	tg.ExtraBody = map[string]json.RawMessage{"bad": json.RawMessage(`["x"]`)}
	_, err = New(srv.Client()).Speak(context.Background(), tg, &core.SpeakRequest{Input: "Hi", MaxBytes: 1 << 20})
	if ve := vendorError(t, err); ve.Kind != core.ErrPrivacy {
		t.Fatalf("array field: %+v", ve)
	}
	srv.none(t)
}
