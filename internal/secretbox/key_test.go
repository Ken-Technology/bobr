// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package secretbox

import (
	"bytes"
	"testing"
)

// The same master key and purpose derive the same 32-byte key, and a bad master key or an empty purpose none.
func TestKeyStable(t *testing.T) {
	master := bytes.Repeat([]byte{7}, 32)
	a, err := Key(master, "trace_media_upload")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Key(master, "trace_media_upload")
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 32 || !bytes.Equal(a, b) {
		t.Fatalf("keys %x and %x, want the same 32 bytes", a, b)
	}
	other, err := Key(bytes.Repeat([]byte{8}, 32), "trace_media_upload")
	if err != nil || bytes.Equal(a, other) {
		t.Fatalf("another master key derives %x (%v)", other, err)
	}
	if _, err := Key(master[:31], "trace_media_upload"); err == nil {
		t.Error("a 31-byte master key derives a key")
	}
	if _, err := Key(master, ""); err == nil {
		t.Error("an empty purpose derives a key")
	}
}

// Each purpose derives its own key.
func TestKeyDiffersByPurpose(t *testing.T) {
	master := bytes.Repeat([]byte{7}, 32)
	a, err := Key(master, "trace_media_upload")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Key(master, PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Fatal("two purposes derive the same key")
	}
}
