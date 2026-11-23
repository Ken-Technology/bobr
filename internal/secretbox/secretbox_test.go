// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package secretbox_test

import (
	"bytes"
	"crypto/rand"
	"testing"

	"github.com/Ken-Technology/bobr/internal/secretbox"
)

func newBox(t *testing.T) *secretbox.Box {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secretbox.New(key)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestSealOpen(t *testing.T) {
	box := newBox(t)
	plain := []byte("sk-test-value")
	sealed, err := box.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if sealed[0] != 0x01 || len(sealed) != 1+12+len(plain)+16 {
		t.Fatalf("sealed form: version %#x, %d bytes", sealed[0], len(sealed))
	}
	if bytes.Contains(sealed, plain) {
		t.Fatal("the sealed form holds the plaintext")
	}
	opened, err := box.Open(sealed)
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatalf("open: %q %v", opened, err)
	}

	again, _ := box.Seal(plain)
	if bytes.Equal(again, sealed) {
		t.Fatal("two seals of the same input are equal")
	}

	for i := range sealed {
		bad := bytes.Clone(sealed)
		bad[i] ^= 0x01
		if _, err := box.Open(bad); err == nil {
			t.Fatalf("open with byte %d flipped succeeded", i)
		}
	}
	if _, err := newBox(t).Open(sealed); err == nil {
		t.Fatal("a box with another key opened the seal")
	}
	for _, short := range [][]byte{nil, {0x01}, sealed[:1+12+15]} {
		if _, err := box.Open(short); err == nil {
			t.Fatalf("open of %d bytes succeeded", len(short))
		}
	}

	empty, err := box.Seal(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := box.Open(empty); err != nil || len(got) != 0 {
		t.Fatalf("empty round trip: %q %v", got, err)
	}
}

func TestNewRefusesKeyLength(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := secretbox.New(make([]byte, n)); err == nil {
			t.Errorf("New with %d bytes succeeded", n)
		}
	}
}
