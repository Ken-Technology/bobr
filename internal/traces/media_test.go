// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"bytes"
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/traces"
)

// b64 is n bytes of data, base64.
func b64(n int) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 0x01, 0x7f}, n/3+1)[:n])
}

// The data URIs past 1 KiB are found in one pass with their offsets and type; short ones and ones with no
// ;base64, are not.
func TestFindDataURIs(t *testing.T) {
	data := b64(2049) // no padding
	uri := "data:image/png;base64," + data
	s := "before " + uri + " after"
	got := traces.FindDataURIs(s)
	if len(got) != 1 {
		t.Fatalf("found %d, want 1", len(got))
	}
	if u := got[0]; u.Start != 7 || u.End != 7+len(uri) || s[u.Start:u.End] != uri || u.ContentType != "image/png" || u.Base64 != data {
		t.Fatalf("found %d..%d %q, want 7..%d image/png", u.Start, u.End, u.ContentType, 7+len(uri))
	}

	upper := "DATA:Image/PNG;charset=x;BASE64," + data
	if got := traces.FindDataURIs(`{"a":"` + upper + `"}`); len(got) != 1 || got[0].ContentType != "image/png" ||
		got[0].Base64 != data || got[0].Start != 6 {
		t.Fatalf("upper case with a parameter: %+v", got)
	}

	short := "data:image/png;base64," + strings.Repeat("A", 978)
	if got := traces.FindDataURIs("x " + short + " y"); len(got) != 0 {
		t.Fatalf("a 1,000-byte URI was found: %+v", got)
	}
	exact := "data:a/b;base64," + strings.Repeat("A", 1024-16) // exactly 1,024 bytes: not longer than the limit
	if got := traces.FindDataURIs(exact); len(got) != 0 {
		t.Fatalf("a 1,024-byte URI was found")
	}
	if got := traces.FindDataURIs(exact + "AAAA"); len(got) != 1 {
		t.Fatalf("a 1,028-byte URI was not found")
	}
	if got := traces.FindDataURIs("data:image/png," + data); len(got) != 0 {
		t.Fatalf("a URI with no ;base64, was found: %+v", got)
	}
	for _, bad := range []string{"data:/png;base64,", "data:image/;base64,", "data:-image/png;base64,", "data:image/png;x;base64,",
		"data:image/png;=x;base64,", "data:image/png;x=;base64,", "data:image png;base64,"} {
		if got := traces.FindDataURIs(bad + data); len(got) != 0 {
			t.Errorf("%q was found", bad)
		}
	}

	two := "data:image/png;base64," + data + "==, and data:audio/wav;rate=8000;base64," + data + "x"
	got = traces.FindDataURIs(two)
	if len(got) != 2 || got[0].ContentType != "image/png" || got[1].ContentType != "audio/wav" || got[0].Base64 != data+"==" ||
		got[1].Base64 != data+"x" || got[0].Start != 0 || got[1].Start != strings.LastIndex(two, "data:") || got[1].End != len(two) {
		t.Fatalf("two: %+v", got)
	}
	// At most two = end the base64; a third is text after it.
	if got := traces.FindDataURIs("data:image/png;base64," + data + "===;"); len(got) != 1 || got[0].Base64 != data+"==" {
		t.Fatalf("padding: %+v", got)
	}
	// A failed match does not stop the scan: the next data: is still read.
	if got := traces.FindDataURIs("data:bad data:x data:image/png;base64," + data); len(got) != 1 || got[0].Start != 16 {
		t.Fatalf("after a non-match: %+v", got)
	}
}

// The token is exact, and the ids of both token kinds come back in order, each once.
func TestMediaTokenAndIDs(t *testing.T) {
	const a, b = "01900000-0000-7000-8000-00000000000a", "01900000-0000-7000-8000-00000000000b"
	if got, want := traces.MediaToken("image/png", a), "@@@bobrMedia:type=image/png|id="+a+"|source=base64_data_uri@@@"; got != want {
		t.Fatalf("token %q, want %q", got, want)
	}
	text := `{"x":"see ` + traces.MediaToken("image/png", a) + ` and @@@langfuseMedia:type=image/jpeg|id=` + b +
		`|source=base64_data_uri@@@ and again ` + traces.MediaToken("image/png", a) + ` @@@other:id=c@@@ @@@bobrMedia:id=d"}`
	if got := traces.MediaIDs(text); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("ids %v, want [%s %s]", got, a, b)
	}
	if got := traces.MediaIDs("no tokens"); len(got) != 0 {
		t.Fatalf("ids %v, want none", got)
	}
}

// An item expires capture_days days after it is made, 30 when 0 or less, by AddDate.
func TestMediaExpiry(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for _, days := range []int{0, -1} {
		if got := traces.MediaExpiry(days, now); !got.Equal(now.AddDate(0, 0, 30)) {
			t.Errorf("%d days: %s", days, got)
		}
	}
	if got := traces.MediaExpiry(7, now); !got.Equal(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("7 days: %s", got)
	}
}

// The associated data binds sealed bytes to their project and SHA-256.
func TestMediaAAD(t *testing.T) {
	base := traces.MediaAAD("demo", strings.Repeat("a", 64))
	if string(base) != "demo\x00trace_media\x00"+strings.Repeat("a", 64) {
		t.Fatalf("aad %q", base)
	}
	if bytes.Equal(base, traces.MediaAAD("other", strings.Repeat("a", 64))) || bytes.Equal(base, traces.MediaAAD("demo", strings.Repeat("b", 64))) {
		t.Fatal("the associated data does not differ by project and SHA-256")
	}
}
