// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package secretbox encrypts secrets and captures at rest with AES-256-GCM.
// Each box seals with its own key, derived from the master key for one
// purpose, and binds every sealed text to associated data its caller passes:
// a sealed text opens only in a box of the same purpose, with the same data.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// version1 starts every sealed text: AES-256-GCM with a 12-byte random nonce,
// keyed by HKDF-SHA256 of the master key with info "bobr secretbox v1 " + purpose.
const version1 = 0x01

const nonceSize = 12

// PurposeSecrets is the purpose of the box that seals vendor secrets.
const PurposeSecrets = "secrets"

// PurposeTenantKeys is the purpose of the box that seals tenant vendor keys.
const PurposeTenantKeys = "tenant_keys"

// Box seals and opens with the key of one purpose.
type Box struct{ aead cipher.AEAD }

var _ core.SecretBox = (*Box)(nil)

// New returns the box of one purpose. The master key must be 32 bytes and the purpose not empty.
func New(master []byte, purpose string) (*Box, error) {
	key, err := deriveKey(master, purpose)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// deriveKey is the 32-byte key of a purpose: HKDF-SHA256 of the master key with info "bobr secretbox v1 " + purpose.
func deriveKey(master []byte, purpose string) ([]byte, error) {
	if len(master) != 32 {
		return nil, fmt.Errorf("secretbox: the master key must be 32 bytes, got %d", len(master))
	}
	if purpose == "" {
		return nil, errors.New("secretbox: a box needs a purpose")
	}
	return hkdf.Key(sha256.New, master, nil, "bobr secretbox v1 "+purpose, 32)
}

// SecretAAD is the associated data of a vendor secret: its project and name, so a
// sealed value copied to another project or name does not open.
func SecretAAD(project, name string) []byte { return []byte(project + "\x00" + name) }

// TenantKeyAAD binds a sealed tenant key to its row: project \0 tenant \0 vendor \0 id.
func TenantKeyAAD(project, tenant, vendor, id string) []byte {
	return []byte(project + "\x00" + tenant + "\x00" + vendor + "\x00" + id)
}

// Seal encrypts plaintext bound to aad. The result is the version byte 0x01, a 12-byte random nonce, then the ciphertext and tag.
func (b *Box) Seal(plaintext, aad []byte) ([]byte, error) {
	out := make([]byte, 1+nonceSize, 1+nonceSize+len(plaintext)+b.aead.Overhead())
	out[0] = version1
	if _, err := rand.Read(out[1:]); err != nil {
		return nil, err
	}
	return b.aead.Seal(out, out[1:], plaintext, aad), nil
}

// Open decrypts what Seal returned for the same aad. It refuses a short input, an unknown version and a failed tag check.
func (b *Box) Open(sealed, aad []byte) ([]byte, error) {
	if len(sealed) < 1+nonceSize+b.aead.Overhead() {
		return nil, errors.New("secretbox: sealed text too short")
	}
	if sealed[0] != version1 {
		return nil, fmt.Errorf("secretbox: unknown version %#x", sealed[0])
	}
	plain, err := b.aead.Open(nil, sealed[1:1+nonceSize], sealed[1+nonceSize:], aad)
	if err != nil {
		return nil, errors.New("secretbox: the sealed text does not open with this key and associated data")
	}
	return plain, nil
}
