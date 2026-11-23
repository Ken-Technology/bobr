// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package secretbox encrypts secrets and captures at rest with AES-256-GCM.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// version1 starts every sealed text: AES-256-GCM with a 12-byte random nonce.
const version1 = 0x01

const nonceSize = 12

// Box seals and opens with one 32-byte key.
type Box struct{ aead cipher.AEAD }

var _ core.SecretBox = (*Box)(nil)

// New returns a box for a 32-byte key, or an error for any other length.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secretbox: the key must be 32 bytes, got %d", len(key))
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

// Seal encrypts plaintext. The result is the version byte 0x01, a 12-byte random nonce, then the ciphertext and tag.
func (b *Box) Seal(plaintext []byte) ([]byte, error) {
	out := make([]byte, 1+nonceSize, 1+nonceSize+len(plaintext)+b.aead.Overhead())
	out[0] = version1
	if _, err := rand.Read(out[1:]); err != nil {
		return nil, err
	}
	return b.aead.Seal(out, out[1:], plaintext, nil), nil
}

// Open decrypts what Seal returned. It refuses a short input, an unknown version and a failed tag check.
func (b *Box) Open(sealed []byte) ([]byte, error) {
	if len(sealed) < 1+nonceSize+b.aead.Overhead() {
		return nil, errors.New("secretbox: sealed text too short")
	}
	if sealed[0] != version1 {
		return nil, fmt.Errorf("secretbox: unknown version %#x", sealed[0])
	}
	plain, err := b.aead.Open(nil, sealed[1:1+nonceSize], sealed[1+nonceSize:], nil)
	if err != nil {
		return nil, errors.New("secretbox: the sealed text does not open with this key")
	}
	return plain, nil
}
