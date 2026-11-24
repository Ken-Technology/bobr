// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	for _, uri := range []string{"data:image/png;base64,iVBORw0KGgo=", "DATA:image/png;BASE64,iVBORw0KGgo"} {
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
