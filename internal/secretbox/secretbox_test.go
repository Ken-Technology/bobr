// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package secretbox_test

import (
	"bytes"
	"crypto/rand"
	"testing"

	"github.com/Ken-Technology/bobr/internal/secretbox"
)

func newMaster() []byte {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	return key
}

func newBox(t *testing.T, master []byte, purpose string) *secretbox.Box {
	t.Helper()
	box, err := secretbox.New(master, purpose)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestSealOpen(t *testing.T) {
	master := newMaster()
	box := newBox(t, master, secretbox.PurposeSecrets)
	plain := []byte("sk-test-value")
	aad := secretbox.SecretAAD("a", "k")
	sealed, err := box.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if sealed[0] != 0x01 || len(sealed) != 1+12+len(plain)+16 {
		t.Fatalf("sealed form: version %#x, %d bytes", sealed[0], len(sealed))
	}
	if bytes.Contains(sealed, plain) {
		t.Fatal("the sealed form holds the plaintext")
	}
	opened, err := box.Open(sealed, aad)
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatalf("open: %q %v", opened, err)
	}
	if again, _ := newBox(t, master, secretbox.PurposeSecrets).Open(sealed, aad); !bytes.Equal(again, plain) {
		t.Fatal("a second box of the same master key and purpose did not open the seal")
	}

	again, _ := box.Seal(plain, aad)
	if bytes.Equal(again, sealed) {
		t.Fatal("two seals of the same input are equal")
	}

	for i := range sealed {
		bad := bytes.Clone(sealed)
		bad[i] ^= 0x01
		if _, err := box.Open(bad, aad); err == nil {
			t.Fatalf("open with byte %d flipped succeeded", i)
		}
	}
	if _, err := newBox(t, newMaster(), secretbox.PurposeSecrets).Open(sealed, aad); err == nil {
		t.Fatal("a box with another master key opened the seal")
	}
	for _, short := range [][]byte{nil, {0x01}, sealed[:1+12+15]} {
		if _, err := box.Open(short, aad); err == nil {
			t.Fatalf("open of %d bytes succeeded", len(short))
		}
	}

	empty, err := box.Seal(nil, aad)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := box.Open(empty, aad); err != nil || len(got) != 0 {
		t.Fatalf("empty round trip: %q %v", got, err)
	}
}

// A sealed value moved to another project or name does not open.
func TestAssociatedDataBindsTheSeal(t *testing.T) {
	box := newBox(t, newMaster(), secretbox.PurposeSecrets)
	sealed, err := box.Seal([]byte("sk-test"), secretbox.SecretAAD("a", "k"))
	if err != nil {
		t.Fatal(err)
	}
	for _, aad := range [][]byte{secretbox.SecretAAD("b", "k"), secretbox.SecretAAD("a", "k2"), nil} {
		if _, err := box.Open(sealed, aad); err == nil {
			t.Fatalf("a value sealed for (a, k) opened with associated data %q", aad)
		}
	}
}

// Two purposes on one master key seal with different keys.
func TestPurposesUseDifferentKeys(t *testing.T) {
	master := newMaster()
	secrets := newBox(t, master, "secrets")
	captures := newBox(t, master, "captures")
	sealed, err := secrets.Seal([]byte("sk-test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := captures.Open(sealed, nil); err == nil {
		t.Fatal("a box of purpose captures opened a seal of purpose secrets")
	}
	if _, err := secrets.Open(sealed, nil); err != nil {
		t.Fatalf("the sealing box: %v", err)
	}
}

func TestNewRefusesBadInput(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := secretbox.New(make([]byte, n), "secrets"); err == nil {
			t.Errorf("New with %d bytes succeeded", n)
		}
	}
	if _, err := secretbox.New(newMaster(), ""); err == nil {
		t.Error("New with no purpose succeeded")
	}
}
