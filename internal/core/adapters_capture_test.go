// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// DescribeMedia keeps a descriptor in place of the bytes: their size and hash when bobr holds them (as Data or
// as a base64 data: URI), else only the URL's host. It never fetches.
func TestAdaptersCapturedMedia(t *testing.T) {
	fetched := false
	fetch := func(context.Context, string) ([]byte, string, error) { fetched = true; return []byte("x"), "", nil }
	asJSON := func(c core.CapturedMedia) string {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	got := asJSON(core.DescribeMedia("input", core.MediaInput{Data: []byte("abc"), MIME: "audio/wav", URL: "https://example.com/a", Fetch: fetch}))
	if want := `{"role":"input","mime":"audio/wav","size":3,"sha256":"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}`; got != want {
		t.Errorf("data:\ngot  %s\nwant %s", got, want)
	}

	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	sum := sha256.Sum256(png)
	// Padded, unpadded, and wrapped with line breaks after the padding, as MIME-style encoders write it.
	for _, uri := range []string{"data:image/png;base64,iVBORw0KGgo=", "DATA:image/png;BASE64,iVBORw0KGgo",
		"data:image/png;base64,iVBORw0K\nGgo=\n", "data:image/png;base64,iVBORw0KGgo=\r\n"} {
		c := core.DescribeMedia("output", core.MediaInput{URL: uri, Fetch: fetch})
		if c != (core.CapturedMedia{Role: "output", MIME: "image/png", Size: 8, SHA256: hex.EncodeToString(sum[:])}) {
			t.Errorf("%s: %+v", uri, c)
		}
	}
	// A payload that does not decode, and a data: URI that is not base64, give the media type only.
	for _, uri := range []string{"data:image/png;base64,***", "data:text/plain,hello"} {
		c := core.DescribeMedia("input", core.MediaInput{URL: uri, MIME: "image/jpeg"})
		if c.Size != 0 || c.SHA256 != "" || c.Host != "" || c.MIME == "" || c.MIME == "image/jpeg" {
			t.Errorf("%s: %+v", uri, c)
		}
	}

	c := core.DescribeMedia("input", core.MediaInput{URL: "https://user:pw@example.com/a.mp3?sig=s3cret", MIME: "audio/mpeg", Fetch: fetch})
	if c != (core.CapturedMedia{Role: "input", MIME: "audio/mpeg", Host: "example.com"}) {
		t.Errorf("url: %+v", c)
	}
	for _, secret := range []string{"s3cret", "pw", "a.mp3"} {
		if j := asJSON(c); strings.Contains(j, secret) {
			t.Errorf("url descriptor %s holds %q", j, secret)
		}
	}
	if c := core.DescribeMedia("input", core.MediaInput{URL: "http://[::1"}); c != (core.CapturedMedia{Role: "input"}) {
		t.Errorf("a URL that does not parse: %+v", c)
	}
	if fetched {
		t.Error("DescribeMedia called Fetch")
	}
}

// A data: URI keeps its media type only when it looks like one, type/subtype of at most 127 bytes; a URI with no
// comma keeps none. Otherwise the caller's MIME stands, so no caller text but a media type reaches the capture.
func TestAdaptersCapturedMediaType(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	sum := sha256.Sum256(png)
	hashed := core.CapturedMedia{Role: "input", MIME: "image/jpeg", Size: 8, SHA256: hex.EncodeToString(sum[:])}
	long := strings.Repeat("a", 64) + "/" + strings.Repeat("b", 63) // 128 bytes
	for _, tc := range []struct {
		uri  string
		want core.CapturedMedia
	}{
		{"data:" + strings.Repeat("a", 1<<20), core.CapturedMedia{Role: "input", MIME: "image/jpeg"}},
		{"data:image/png", core.CapturedMedia{Role: "input", MIME: "image/jpeg"}},
		{"data:image/png;base64", core.CapturedMedia{Role: "input", MIME: "image/jpeg"}},
		{"data:" + long + ";base64,iVBORw0KGgo=", hashed},
		{"data:" + long[1:] + ";base64,iVBORw0KGgo=", core.CapturedMedia{Role: "input", MIME: long[1:], Size: 8, SHA256: hashed.SHA256}},
		{"data:not a type;base64,iVBORw0KGgo=", hashed},
		{"data:image/png/x;base64,iVBORw0KGgo=", hashed},
		{"data:image/;base64,iVBORw0KGgo=", hashed},
		{"data:/png;base64,iVBORw0KGgo=", hashed},
		{"data:image/p\u0000ng;base64,iVBORw0KGgo=", hashed},
		{"data:image/svg+xml;charset=utf-8,<svg/>", core.CapturedMedia{Role: "input", MIME: "image/svg+xml"}},
	} {
		if c := core.DescribeMedia("input", core.MediaInput{URL: tc.uri, MIME: "image/jpeg"}); c != tc.want {
			t.Errorf("%.40q: got MIME %.60q size %d, want %+v", tc.uri, c.MIME, c.Size, tc.want)
		}
	}
}

// A base64 data: URI is hashed as it is decoded: describing 8 MiB of media holds no second copy of it.
func TestAdaptersCapturedMediaStreams(t *testing.T) {
	raw := bytes.Repeat([]byte("bobr-pdf"), 1<<20)
	uri := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(raw)
	sum := sha256.Sum256(raw)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	c := core.DescribeMedia("input", core.MediaInput{URL: uri})
	runtime.ReadMemStats(&after)
	if c != (core.CapturedMedia{Role: "input", MIME: "application/pdf", Size: int64(len(raw)), SHA256: hex.EncodeToString(sum[:])}) {
		t.Errorf("descriptor %+v", c)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("describing %d bytes of media allocated %d bytes", len(raw), n)
	}
}
