// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestAdaptersMediaBytes(t *testing.T) {
	ctx := context.Background()
	noFetch := func(context.Context, string) ([]byte, string, error) {
		t.Error("Bytes fetched although the media has data")
		return nil, "", nil
	}

	// Data comes back as it is, without a fetch.
	m := MediaInput{URL: "https://example.com/a.wav", Data: []byte("RIFF"), Fetch: noFetch}
	if got, err := m.Bytes(ctx); err != nil || string(got) != "RIFF" {
		t.Errorf("Bytes with data = %q, %v", got, err)
	}

	// A URL with fetching off, and media with neither a URL nor data, are bad_request.
	for _, c := range []struct {
		name string
		m    MediaInput
		want string
	}{
		{"fetching off", MediaInput{URL: "https://example.com/a.wav"}, "BOBR_MEDIA_FETCH=off"},
		{"no url and no data", MediaInput{MIME: "audio/wav"}, "bobr: the media has no url and no data"},
	} {
		_, err := c.m.Bytes(ctx)
		var ve *VendorError
		if !errors.As(err, &ve) || ve.Kind != ErrBadRequest || !strings.Contains(ve.Message, c.want) {
			t.Errorf("%s: Bytes error = %v, want a bad_request VendorError holding %q", c.name, err, c.want)
		}
	}

	// A fetch runs once over two calls, keeps the body, and fills an empty MIME type.
	calls := 0
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		calls++
		if url != "https://example.com/a.mp3" {
			t.Errorf("fetch url = %q", url)
		}
		return []byte("ID3"), "audio/mpeg", nil
	}
	m = MediaInput{URL: "https://example.com/a.mp3", Fetch: fetch}
	for range 2 {
		if got, err := m.Bytes(ctx); err != nil || !bytes.Equal(got, []byte("ID3")) {
			t.Errorf("Bytes = %q, %v", got, err)
		}
	}
	if calls != 1 || string(m.Data) != "ID3" || m.MIME != "audio/mpeg" {
		t.Errorf("after two calls: %d fetches, data %q, mime %q", calls, m.Data, m.MIME)
	}
	// A MIME type the caller set stays.
	m = MediaInput{URL: "https://example.com/a.mp3", MIME: "audio/mp3", Fetch: fetch}
	if _, err := m.Bytes(ctx); err != nil || m.MIME != "audio/mp3" {
		t.Errorf("caller's mime = %q, %v", m.MIME, err)
	}

	// A fetch error comes back as it is, and nothing is kept.
	failed := &VendorError{Kind: ErrBadRequest, Message: "bobr: the media is over the size cap"}
	m = MediaInput{URL: "https://example.com/big.wav", Fetch: func(context.Context, string) ([]byte, string, error) {
		return nil, "", failed
	}}
	if _, err := m.Bytes(ctx); err != failed || m.Data != nil || m.MIME != "" {
		t.Errorf("fetch error: %v, data %q, mime %q", err, m.Data, m.MIME)
	}

	// An empty fetched body is bad_request: it is never sent as the media, and nothing is kept.
	m = MediaInput{URL: "https://example.com/empty.wav", Fetch: func(context.Context, string) ([]byte, string, error) {
		return []byte{}, "audio/wav", nil
	}}
	_, err := m.Bytes(ctx)
	var ve *VendorError
	if !errors.As(err, &ve) || ve.Kind != ErrBadRequest || ve.Message != "bobr: the media URL answered an empty body" || m.Data != nil || m.MIME != "" {
		t.Errorf("empty body: %v, data %q, mime %q", err, m.Data, m.MIME)
	}
}
