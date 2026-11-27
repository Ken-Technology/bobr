// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

// The fixed vector: what the Python SDK computes for the bytes "hello".
func TestMediaID(t *testing.T) {
	sum := sha256.Sum256([]byte("hello"))
	if got := MediaID(sum); got != "LPJNul-wow4m6Dsqxbninh" {
		t.Fatalf("MediaID = %q", got)
	}
	if got := base64.StdEncoding.EncodeToString(sum[:]); got != "LPJNul+wow4m6DsqxbninhsWHlwfp0JecwQzYpOLmCQ=" {
		t.Fatalf("the SDK's sha256Hash = %q", got)
	}
}

func TestIsMediaID(t *testing.T) {
	for _, s := range []string{"LPJNul-wow4m6Dsqxbninh", "AAAAAAAAAAAAAAAAAAAAAA", "zz_--09azAZ_-_-_-_-_-_"} {
		if !IsMediaID(s) {
			t.Errorf("IsMediaID(%q) = false", s)
		}
	}
	for _, s := range []string{"", "LPJNul-wow4m6Dsqxbnin", "LPJNul-wow4m6Dsqxbninhs", "LPJNul+wow4m6Dsqxbninh",
		"LPJNul/wow4m6Dsqxbninh", "LPJNul=wow4m6Dsqxbninh", "01900000-0000-7000-8000-000000000001", strings.Repeat("é", 11)} {
		if IsMediaID(s) {
			t.Errorf("IsMediaID(%q) = true", s)
		}
	}
}

func TestMediaIDPrefix(t *testing.T) {
	got, err := MediaIDPrefix("LPJNul-wow4m6Dsqxbninh")
	if err != nil || hex.EncodeToString(got) != "2cf24dba5fb0a30e26e83b2ac5b9e29e" {
		t.Fatalf("MediaIDPrefix = %x, %v", got, err)
	}
	sum := sha256.Sum256([]byte("a PNG"))
	if got, err := MediaIDPrefix(MediaID(sum)); err != nil || hex.EncodeToString(got) != hex.EncodeToString(sum[:16]) {
		t.Fatalf("MediaIDPrefix(MediaID) = %x, %v; want %x", got, err, sum[:16])
	}
	if _, err := MediaIDPrefix("LPJNul+wow4m6Dsqxbninh"); err == nil {
		t.Error("a + is taken")
	}
}
